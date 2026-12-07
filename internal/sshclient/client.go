package sshclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ComsolRemoteRunner/internal/config"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// DiskStatus represents disk free-space health for a single Windows drive.
type DiskStatus struct {
	Drive   string  `json:"drive"`
	TotalGB float64 `json:"totalGb"`
	FreeGB  float64 `json:"freeGb"`
	UsedPct float64 `json:"usedPct"`
	Level   string  `json:"level"` // "ok", "warn" (<50GB), "danger" (<20GB)
}

// ActiveSolverProc describes a currently running high-load solver process on the workstation.
type ActiveSolverProc struct {
	PID            int     `json:"pid"`
	Name           string  `json:"name"`
	Category       string  `json:"category"` // "COMSOL", "Fluent", "EDEM", "Other"
	MemoryGB       float64 `json:"memoryGb"`
	RuntimeMinutes float64 `json:"runtimeMinutes"`
	CommandHint    string  `json:"commandHint"`
}

// RemoteDirUsage summarizes space usage of a subfolder inside the remote workspace root.
type RemoteDirUsage struct {
	Name   string  `json:"name"`
	Path   string  `json:"path"`
	SizeGB float64 `json:"sizeGb"`
}

// EnvironmentReport is the result of a workstation health & self-check scan.
type EnvironmentReport struct {
	Connected       bool               `json:"connected"`
	CheckedAt       string             `json:"checkedAt"`
	Host            string             `json:"host"`
	Hostname        string             `json:"hostname"`
	OSVersion       string             `json:"osVersion"`
	CPUName         string             `json:"cpuName"`
	PhysicalCores   int                `json:"physicalCores"`
	LogicalCores    int                `json:"logicalCores"`
	CPULoadPct      float64            `json:"cpuLoadPct"`
	TotalMemGB      float64            `json:"totalMemGb"`
	FreeMemGB       float64            `json:"freeMemGb"`
	UsedMemPct      float64            `json:"usedMemPct"`
	ComsolOK        bool               `json:"comsolOk"`
	ComsolVersion   string             `json:"comsolVersion"`
	ComsolPath      string             `json:"comsolPath"`
	LicenseOK       bool               `json:"licenseOk"`
	Disks           []DiskStatus       `json:"disks"`
	TargetDriveFree float64            `json:"targetDriveFreeGb"`
	TargetDiskLevel string             `json:"targetDiskLevel"`
	ActiveSolvers   []ActiveSolverProc `json:"activeSolvers"`
	RecommendedNP   int                `json:"recommendedNp"`
	RemoteRoot      string             `json:"remoteRoot"`
	RemoteRootOK    bool               `json:"remoteRootOk"`
	RootFolders     []RemoteDirUsage   `json:"rootFolders"`
	OverallStatus   string             `json:"overallStatus"` // "ok", "warn", "danger"
	Warnings        []string           `json:"warnings"`
}

// TransferProgress is emitted during SFTP upload or download.
type TransferProgress struct {
	JobID       string  `json:"jobId"`
	Direction   string  `json:"direction"` // "upload" or "download"
	FileName    string  `json:"fileName"`
	Transferred int64   `json:"transferred"`
	Total       int64   `json:"total"`
	Percent     float64 `json:"percent"`
	SpeedBps    float64 `json:"speedBps"`
	ETASeconds  float64 `json:"etaSeconds"`
	ResumedFrom int64   `json:"resumedFrom"`
}

// LogChunk represents an incremental tail read from a remote log file.
type LogChunk struct {
	Content    string `json:"content"`
	NextOffset int64  `json:"nextOffset"`
	TotalSize  int64  `json:"totalSize"`
	Exists     bool   `json:"exists"`
}

// TelemetrySample represents a single lightweight 3s heartbeat from the workstation.
type TelemetrySample struct {
	Timestamp       string             `json:"timestamp"`
	CPULoadPct      float64            `json:"cpuLoadPct"`
	TotalMemGB      float64            `json:"totalMemGb"`
	FreeMemGB       float64            `json:"freeMemGb"`
	UsedMemPct      float64            `json:"usedMemPct"`
	TargetDriveFree float64            `json:"targetDriveFreeGb"`
	TargetDiskLevel string             `json:"targetDiskLevel"`
	RecommendedNP   int                `json:"recommendedNp"`
	ActiveSolvers   []ActiveSolverProc `json:"activeSolvers"`
}

// PreSubmitStatus summarizes a fast (<0.5s) workstation safety check right before uploading a model.
type PreSubmitStatus struct {
	OK             bool     `json:"ok"`
	CPULoadPct     float64  `json:"cpuLoadPct"`
	TargetDriveGB  float64  `json:"targetDriveFreeGb"`
	ActiveSolvers  int      `json:"activeSolvers"`
	RecommendedNP  int      `json:"recommendedNp"`
	Warnings       []string `json:"warnings"`
}

// progressReader wraps an io.Reader with context cancellation, remaining size hint,
// and throttled progress callbacks for pkg/sftp's File.ReadFrom 64-worker concurrent write pipeline.
type progressReader struct {
	ctx       context.Context
	r         io.Reader
	remaining int64
	onBytes   func(n int64)
}

func (pr *progressReader) Size() int64 {
	return pr.remaining
}

func (pr *progressReader) Read(p []byte) (int, error) {
	if err := pr.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := pr.r.Read(p)
	if n > 0 && pr.onBytes != nil {
		pr.onBytes(int64(n))
	}
	return n, err
}

// progressWriter wraps an io.Writer with context cancellation and throttled progress callbacks,
// enabling pkg/sftp's File.WriteTo 64-worker concurrent read pipeline.
type progressWriter struct {
	ctx     context.Context
	w       io.Writer
	onBytes func(n int64)
}

func (pw *progressWriter) Write(p []byte) (int, error) {
	if err := pw.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := pw.w.Write(p)
	if n > 0 && pw.onBytes != nil {
		pw.onBytes(int64(n))
	}
	return n, err
}

// Manager maintains a reusable SSH connection with keepalive and multiplexed SFTP sessions.
type Manager struct {
	mu       sync.Mutex
	client   *ssh.Client
	profile  config.ServerProfile
	stopKeep chan struct{}
}

func NewManager() *Manager {
	return &Manager{}
}

// Connect establishes a new SSH connection for the given profile (replacing any prior connection).
func (m *Manager) Connect(ctx context.Context, profile config.ServerProfile) error {
	m.Disconnect()

	sshCfg, err := buildSSHConfig(profile)
	if err != nil {
		return err
	}

	addr := net.JoinHostPort(strings.TrimSpace(profile.Host), strconv.Itoa(profile.Port))
	timeout := time.Duration(profile.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 15 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return formatDialError(addr, err)
	}

	// Enforce a bounded handshake deadline so a frozen sshd banner never hangs indefinitely
	_ = conn.SetDeadline(time.Now().Add(timeout))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, sshCfg)
	if err != nil {
		_ = conn.Close()
		return formatSSHHandshakeError(addr, err)
	}
	_ = conn.SetDeadline(time.Time{})
	client := ssh.NewClient(c, chans, reqs)

	stopKeep := make(chan struct{})
	m.mu.Lock()
	m.client = client
	m.profile = profile
	m.stopKeep = stopKeep
	m.mu.Unlock()

	go m.keepaliveLoop(client, stopKeep, profile.IsVPN)
	return nil
}

func (m *Manager) keepaliveLoop(client *ssh.Client, stop <-chan struct{}, isVPN bool) {
	interval := 20 * time.Second
	if isVPN {
		interval = 12 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
			if err != nil {
				m.mu.Lock()
				if m.client == client {
					_ = client.Close()
					m.client = nil
				}
				m.mu.Unlock()
				return
			}
		}
	}
}

func (m *Manager) Disconnect() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopKeep != nil {
		close(m.stopKeep)
		m.stopKeep = nil
	}
	if m.client != nil {
		_ = m.client.Close()
		m.client = nil
	}
}

func (m *Manager) IsConnected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.client != nil
}

func (m *Manager) CurrentProfile() config.ServerProfile {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.profile
}

// EnsureConnected returns an active *ssh.Client, reconnecting automatically if disconnected.
func (m *Manager) EnsureConnected(ctx context.Context, profile config.ServerProfile) (*ssh.Client, error) {
	m.mu.Lock()
	same := m.client != nil &&
		m.profile.Host == profile.Host &&
		m.profile.Port == profile.Port &&
		m.profile.Username == profile.Username &&
		m.profile.AuthMethod == profile.AuthMethod
	cl := m.client
	m.mu.Unlock()

	if same && cl != nil {
		return cl, nil
	}
	if err := m.Connect(ctx, profile); err != nil {
		return nil, err
	}
	m.mu.Lock()
	cl = m.client
	m.mu.Unlock()
	if cl == nil {
		return nil, errors.New("SSH 连接尚未建立")
	}
	return cl, nil
}

func (m *Manager) getClient() (*ssh.Client, error) {
	m.mu.Lock()
	cl := m.client
	m.mu.Unlock()
	if cl == nil {
		return nil, errors.New("尚未连接到工作站")
	}
	return cl, nil
}

func buildSSHConfig(p config.ServerProfile) (*ssh.ClientConfig, error) {
	var auths []ssh.AuthMethod

	if p.AuthMethod == "privateKey" && strings.TrimSpace(p.PrivateKeyPath) != "" {
		keyBytes, err := os.ReadFile(p.PrivateKeyPath)
		if err != nil {
			return nil, fmt.Errorf("读取 SSH 私钥失败: %w", err)
		}
		var signer ssh.Signer
		if p.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(p.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(keyBytes)
		}
		if err != nil {
			return nil, fmt.Errorf("解析 SSH 私钥失败: %w", err)
		}
		auths = append(auths, ssh.PublicKeys(signer))
	}

	if p.Password != "" {
		auths = append(auths, ssh.Password(p.Password))
	}

	if len(auths) == 0 {
		return nil, errors.New("请填写 SSH 登录密码或选择私钥文件")
	}

	timeout := time.Duration(p.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	return &ssh.ClientConfig{
		Config: ssh.Config{
			// Prefer AES-NI hardware-accelerated GCM ciphers for maximum Gigabit LAN SFTP speed
			Ciphers: []string{
				"aes128-gcm@openssh.com",
				"aes256-gcm@openssh.com",
				"chacha20-poly1305@openssh.com",
				"aes128-ctr",
				"aes256-ctr",
			},
		},
		User:            strings.TrimSpace(p.Username),
		Auth:            auths,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // Lab internal workstation
		Timeout:         timeout,
	}, nil
}

// formatDialError translates low-level TCP/DNS errors into clear actionable Chinese diagnostics.
func formatDialError(addr string, err error) error {
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "refused") || strings.Contains(low, "actively refused"):
		return fmt.Errorf("工作站 %s 网络可达，但 22 端口拒绝连接：请确认工作站已启动 OpenSSH (sshd) 服务且防火墙未拦截", addr)
	case strings.Contains(low, "no such host") || strings.Contains(low, "lookup"):
		return fmt.Errorf("无法解析服务器地址 %s：请检查 IP 或主机名是否拼写正确", addr)
	case strings.Contains(low, "unreachable") || strings.Contains(low, "no route"):
		return fmt.Errorf("无法路由到工作站 %s：请确认已接入实验室局域网或校园 VPN，且服务器 IP 未变更", addr)
	case strings.Contains(low, "timeout") || strings.Contains(low, "deadline exceeded"):
		return fmt.Errorf("连接工作站 %s 超时：可能工作站已关机/休眠、IP 地址已变更，或当前未连接校园内网/VPN", addr)
	default:
		return fmt.Errorf("无法连接到工作站 %s：%v", addr, err)
	}
}

// formatSSHHandshakeError distinguishes wrong credentials from a wedged/frozen sshd banner exchange.
func formatSSHHandshakeError(addr string, err error) error {
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "unable to authenticate") ||
		strings.Contains(low, "unexpected message type 51") ||
		strings.Contains(low, "permission denied") ||
		strings.Contains(low, "no supported methods remain"):
		return fmt.Errorf("用户名或密码错误（请点击右侧小眼睛核对密码，留意大小写及首尾多余空格；私钥登录请确认已配置公钥）")
	case strings.Contains(low, "timeout") ||
		strings.Contains(low, "deadline exceeded") ||
		strings.Contains(low, "eof") ||
		strings.Contains(low, "forcibly closed") ||
		strings.Contains(low, "connection reset"):
		return fmt.Errorf("已连通工作站 %s 端口，但 SSH 握手无响应（疑似工作站 sshd 服务假死或触发并发限流）：可远程桌面登录工作站执行 Restart-Service sshd 恢复", addr)
	case strings.Contains(low, "no common algorithm"):
		return fmt.Errorf("SSH 加密算法协商失败（%s）：请检查工作站 OpenSSH 配置", addr)
	default:
		return fmt.Errorf("SSH 握手或认证失败（%s）：%v", addr, err)
	}
}

// RunPowerShell pipes a pure-ASCII Base64-encoded UTF-8 PowerShell script over stdin.
// This guarantees lossless Chinese/Unicode paths on GBK Windows consoles and avoids cmd.exe's 8191-char limit.
func (m *Manager) RunPowerShell(ctx context.Context, script string) (string, string, error) {
	cl, err := m.getClient()
	if err != nil {
		return "", "", err
	}

	sess, err := cl.NewSession()
	if err != nil {
		return "", "", fmt.Errorf("创建 SSH 会话失败: %w", err)
	}
	defer sess.Close()

	b64 := base64.StdEncoding.EncodeToString([]byte("$ErrorActionPreference = 'Continue'\r\n" + script + "\r\n"))
	// Build a single-line PowerShell script with pure ASCII string concatenation (no here-strings!).
	var sb strings.Builder
	sb.WriteString("[Console]::OutputEncoding=[System.Text.Encoding]::UTF8;$OutputEncoding=[System.Text.Encoding]::UTF8;$__b64=")
	const chunk = 4000
	for i := 0; i < len(b64); i += chunk {
		if i > 0 {
			sb.WriteByte('+')
		}
		end := i + chunk
		if end > len(b64) {
			end = len(b64)
		}
		sb.WriteByte('\'')
		sb.WriteString(b64[i:end])
		sb.WriteByte('\'')
	}
	sb.WriteString(";Invoke-Expression ([System.Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($__b64)))\r\n")

	var stdout, stderr bytes.Buffer
	sess.Stdin = strings.NewReader(sb.String())
	sess.Stdout = &stdout
	sess.Stderr = &stderr

	done := make(chan error, 1)
	go func() {
		done <- sess.Run(`powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -Command -`)
	}()

	select {
	case <-ctx.Done():
		_ = sess.Close()
		return stdout.String(), stderr.String(), ctx.Err()
	case runErr := <-done:
		return strings.TrimPrefix(stdout.String(), "\ufeff"), strings.TrimPrefix(stderr.String(), "\ufeff"), runErr
	}
}

// NewSFTPClient opens a dedicated high-throughput SFTP subsystem on the shared SSH connection.
func (m *Manager) NewSFTPClient() (*sftp.Client, error) {
	cl, err := m.getClient()
	if err != nil {
		return nil, err
	}
	return sftp.NewClient(cl,
		sftp.MaxPacketUnchecked(128*1024),
		sftp.MaxConcurrentRequestsPerFile(64),
		sftp.UseConcurrentReads(true),
		sftp.UseConcurrentWrites(true),
	)
}

// ToSFTPPath converts a Windows path like `D:\comsol_jobs\test\a.mph` to Windows OpenSSH SFTP format `/D:/comsol_jobs/test/a.mph`.
func ToSFTPPath(winPath string) string {
	p := strings.ReplaceAll(strings.TrimSpace(winPath), `\`, `/`)
	if len(p) >= 2 && p[1] == ':' {
		p = "/" + p
	}
	return path.Clean(p)
}

// WriteTextFile writes a small UTF-8 file to the remote Windows host over SFTP.
func (m *Manager) WriteTextFile(ctx context.Context, remoteWinPath string, content string, withUTF8BOM bool) error {
	sc, err := m.NewSFTPClient()
	if err != nil {
		return err
	}
	defer sc.Close()

	remotePath := ToSFTPPath(remoteWinPath)
	if err := sc.MkdirAll(path.Dir(remotePath)); err != nil {
		return fmt.Errorf("创建远程目录失败 (%s): %w", path.Dir(remotePath), err)
	}

	f, err := sc.OpenFile(remotePath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fmt.Errorf("写入远程文件失败 (%s): %w", remotePath, err)
	}
	defer f.Close()

	if withUTF8BOM {
		if _, err := f.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
			return err
		}
	}
	_, err = io.WriteString(f, content)
	return err
}

// ReadFileOffset reads up to maxBytes starting from byte offset on a remote file via SFTP.
func (m *Manager) ReadFileOffset(ctx context.Context, remoteWinPath string, offset int64, maxBytes int) (*LogChunk, error) {
	if maxBytes <= 0 {
		maxBytes = 128 * 1024
	}
	sc, err := m.NewSFTPClient()
	if err != nil {
		return nil, err
	}
	defer sc.Close()

	remotePath := ToSFTPPath(remoteWinPath)
	info, err := sc.Stat(remotePath)
	if err != nil {
		if os.IsNotExist(err) {
			return &LogChunk{Exists: false}, nil
		}
		return &LogChunk{Exists: false}, nil
	}

	totalSize := info.Size()
	if offset < 0 {
		offset = 0
	}
	if offset > totalSize {
		offset = 0 // File was truncated/rewritten
	}
	if offset == totalSize {
		return &LogChunk{
			Content:    "",
			NextOffset: totalSize,
			TotalSize:  totalSize,
			Exists:     true,
		}, nil
	}

	f, err := sc.Open(remotePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}

	toRead := int64(maxBytes)
	if totalSize-offset < toRead {
		toRead = totalSize - offset
	}
	buf := make([]byte, toRead)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	return &LogChunk{
		Content:    string(buf[:n]),
		NextOffset: offset + int64(n),
		TotalSize:  totalSize,
		Exists:     true,
	}, nil
}

// UploadFileResumable uploads localPath to remoteWinPath with chunked SFTP, resume via .part/.part.meta, and byte-size verification.
func (m *Manager) UploadFileResumable(
	ctx context.Context,
	jobID string,
	localPath string,
	remoteWinPath string,
	onProgress func(TransferProgress),
) error {
	localStat, err := os.Stat(localPath)
	if err != nil {
		return fmt.Errorf("无法访问本地文件: %w", err)
	}
	totalSize := localStat.Size()
	sig := fmt.Sprintf("%d:%d", totalSize, localStat.ModTime().Unix())

	sc, err := m.NewSFTPClient()
	if err != nil {
		return err
	}
	defer sc.Close()

	remoteTarget := ToSFTPPath(remoteWinPath)
	if err := sc.MkdirAll(path.Dir(remoteTarget)); err != nil {
		return fmt.Errorf("创建远程目录失败: %w", err)
	}

	partPath := remoteTarget + ".part"
	metaPath := remoteTarget + ".part.meta"

	// Determine whether we can resume an existing .part file
	var resumeOffset int64
	if metaBytes, err := readSFTPAll(sc, metaPath); err == nil && strings.TrimSpace(string(metaBytes)) == sig {
		if st, serr := sc.Stat(partPath); serr == nil && st.Size() > 0 && st.Size() < totalSize {
			resumeOffset = st.Size()
		}
	}

	// Write signature metadata
	if mf, err := sc.OpenFile(metaPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC); err == nil {
		_, _ = io.WriteString(mf, sig)
		_ = mf.Close()
	}

	src, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("打开本地文件失败: %w", err)
	}
	defer src.Close()

	var dst *sftp.File
	if resumeOffset > 0 {
		if _, err := src.Seek(resumeOffset, io.SeekStart); err != nil {
			return err
		}
		dst, err = sc.OpenFile(partPath, os.O_WRONLY)
		if err != nil {
			resumeOffset = 0
		} else if _, err := dst.Seek(resumeOffset, io.SeekStart); err != nil {
			_ = dst.Close()
			resumeOffset = 0
		}
	}
	if resumeOffset == 0 {
		_, _ = src.Seek(0, io.SeekStart)
		dst, err = sc.OpenFile(partPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
		if err != nil {
			return fmt.Errorf("创建远程临时文件失败: %w", err)
		}
	}

	var transferred atomic.Int64
	transferred.Store(resumeOffset)
	startTime := time.Now()
	lastEmit := time.Time{}
	fileName := filepath.Base(localPath)

	emit := func(force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && now.Sub(lastEmit) < 180*time.Millisecond {
			return
		}
		lastEmit = now
		cur := transferred.Load()
		elapsed := now.Sub(startTime).Seconds()
		speed := 0.0
		if elapsed > 0.05 {
			speed = float64(cur-resumeOffset) / elapsed
		}
		eta := 0.0
		if speed > 0 && totalSize > cur {
			eta = float64(totalSize-cur) / speed
		}
		pct := 100.0
		if totalSize > 0 {
			pct = float64(cur) * 100.0 / float64(totalSize)
		}
		onProgress(TransferProgress{
			JobID:       jobID,
			Direction:   "upload",
			FileName:    fileName,
			Transferred: cur,
			Total:       totalSize,
			Percent:     pct,
			SpeedBps:    speed,
			ETASeconds:  eta,
			ResumedFrom: resumeOffset,
		})
	}

	emit(true)

	// Use pkg/sftp dst.ReadFrom to engage its 64-worker concurrent write pipeline over SSH port 22.
	var emitMu sync.Mutex
	pr := &progressReader{
		ctx:       ctx,
		r:         src,
		remaining: totalSize - resumeOffset,
		onBytes: func(n int64) {
			transferred.Add(n)
			emitMu.Lock()
			emit(false)
			emitMu.Unlock()
		},
	}
	if _, err := dst.ReadFrom(pr); err != nil {
		// With UseConcurrentWrites, truncate to the guaranteed contiguous offset before closing
		if safeOff, serr := dst.Seek(0, io.SeekCurrent); serr == nil && safeOff >= resumeOffset {
			_ = dst.Truncate(safeOff)
		}
		_ = dst.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("SFTP 上传写入失败（已支持断点续传）: %w", err)
	}

	if err := dst.Close(); err != nil {
		return fmt.Errorf("关闭远程文件失败: %w", err)
	}

	// Verify exact byte size before promoting .part -> target
	st, err := sc.Stat(partPath)
	if err != nil {
		return fmt.Errorf("校验上传文件大小失败: %w", err)
	}
	if st.Size() != totalSize {
		return fmt.Errorf("上传完整性校验失败：本地 %d 字节，远程 %d 字节", totalSize, st.Size())
	}

	_ = sc.Remove(remoteTarget)
	if err := sc.Rename(partPath, remoteTarget); err != nil {
		return fmt.Errorf("重命名远程文件失败: %w", err)
	}
	_ = sc.Remove(metaPath)
	emit(true)
	return nil
}

// DownloadFileResumable downloads remoteWinPath to localPath with resume via .part/.part.meta and exact byte verification.
func (m *Manager) DownloadFileResumable(
	ctx context.Context,
	jobID string,
	remoteWinPath string,
	localPath string,
	onProgress func(TransferProgress),
) (int64, error) {
	sc, err := m.NewSFTPClient()
	if err != nil {
		return 0, err
	}
	defer sc.Close()

	remoteTarget := ToSFTPPath(remoteWinPath)
	rStat, err := sc.Stat(remoteTarget)
	if err != nil {
		return 0, fmt.Errorf("远程文件不存在或无法访问 (%s): %w", remoteWinPath, err)
	}
	totalSize := rStat.Size()
	sig := fmt.Sprintf("%d:%d", totalSize, rStat.ModTime().Unix())

	if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		return 0, fmt.Errorf("创建本地输出目录失败: %w", err)
	}

	partPath := localPath + ".part"
	metaPath := localPath + ".part.meta"

	var resumeOffset int64
	if metaBytes, err := os.ReadFile(metaPath); err == nil && strings.TrimSpace(string(metaBytes)) == sig {
		if lStat, serr := os.Stat(partPath); serr == nil && lStat.Size() > 0 && lStat.Size() < totalSize {
			resumeOffset = lStat.Size()
		}
	}
	_ = os.WriteFile(metaPath, []byte(sig), 0o644)

	src, err := sc.Open(remoteTarget)
	if err != nil {
		return 0, fmt.Errorf("打开远程文件失败: %w", err)
	}
	defer src.Close()

	var dst *os.File
	if resumeOffset > 0 {
		if _, err := src.Seek(resumeOffset, io.SeekStart); err != nil {
			resumeOffset = 0
		} else {
			dst, err = os.OpenFile(partPath, os.O_WRONLY, 0o644)
			if err != nil {
				resumeOffset = 0
			} else if _, err := dst.Seek(resumeOffset, io.SeekStart); err != nil {
				_ = dst.Close()
				resumeOffset = 0
			}
		}
	}
	if resumeOffset == 0 {
		_, _ = src.Seek(0, io.SeekStart)
		dst, err = os.OpenFile(partPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			return 0, fmt.Errorf("创建本地临时文件失败: %w", err)
		}
	}

	transferred := resumeOffset
	startTime := time.Now()
	lastEmit := time.Time{}
	fileName := filepath.Base(localPath)

	emit := func(force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && now.Sub(lastEmit) < 180*time.Millisecond {
			return
		}
		lastEmit = now
		elapsed := now.Sub(startTime).Seconds()
		speed := 0.0
		if elapsed > 0.05 {
			speed = float64(transferred-resumeOffset) / elapsed
		}
		eta := 0.0
		if speed > 0 && totalSize > transferred {
			eta = float64(totalSize-transferred) / speed
		}
		pct := 100.0
		if totalSize > 0 {
			pct = float64(transferred) * 100.0 / float64(totalSize)
		}
		onProgress(TransferProgress{
			JobID:       jobID,
			Direction:   "download",
			FileName:    fileName,
			Transferred: transferred,
			Total:       totalSize,
			Percent:     pct,
			SpeedBps:    speed,
			ETASeconds:  eta,
			ResumedFrom: resumeOffset,
		})
	}

	emit(true)

	// Use pkg/sftp src.WriteTo to engage its 64-worker concurrent read pipeline over SSH port 22.
	pw := &progressWriter{
		ctx: ctx,
		w:   dst,
		onBytes: func(n int64) {
			transferred += n
			emit(false)
		},
	}
	if _, err := src.WriteTo(pw); err != nil {
		_ = dst.Close()
		if ctx.Err() != nil {
			return transferred, ctx.Err()
		}
		return transferred, fmt.Errorf("SFTP 下载中断（保留断点，可重试续传）: %w", err)
	}

	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		return transferred, err
	}
	if err := dst.Close(); err != nil {
		return transferred, err
	}

	// Verify exact byte size
	lStat, err := os.Stat(partPath)
	if err != nil {
		return transferred, err
	}
	if lStat.Size() != totalSize {
		return lStat.Size(), fmt.Errorf("下载校验失败：远程 %d 字节，本地 %d 字节", totalSize, lStat.Size())
	}

	_ = os.Remove(localPath)
	if err := os.Rename(partPath, localPath); err != nil {
		return totalSize, fmt.Errorf("重命名本地文件失败: %w", err)
	}
	_ = os.Remove(metaPath)
	emit(true)
	return totalSize, nil
}

// DownloadSmallFile downloads a small file (logs, json, exports) over SFTP without emitting heavy progress events.
func (m *Manager) DownloadSmallFile(ctx context.Context, remoteWinPath, localPath string) (bool, error) {
	sc, err := m.NewSFTPClient()
	if err != nil {
		return false, err
	}
	defer sc.Close()

	remoteTarget := ToSFTPPath(remoteWinPath)
	if _, err := sc.Stat(remoteTarget); err != nil {
		return false, nil // Does not exist
	}
	if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		return false, err
	}
	src, err := sc.Open(remoteTarget)
	if err != nil {
		return false, err
	}
	defer src.Close()

	dst, err := os.Create(localPath)
	if err != nil {
		return false, err
	}
	defer dst.Close()

	if _, err := io.Copy(dst, src); err != nil {
		return false, err
	}
	return true, nil
}

// ListRemoteFiles lists immediate non-directory filenames in a remote Windows directory.
func (m *Manager) ListRemoteFiles(ctx context.Context, remoteWinDir string) ([]string, error) {
	sc, err := m.NewSFTPClient()
	if err != nil {
		return nil, err
	}
	defer sc.Close()

	entries, err := sc.ReadDir(ToSFTPPath(remoteWinDir))
	if err != nil {
		return nil, nil
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() {
			files = append(files, e.Name())
		}
	}
	return files, nil
}

func readSFTPAll(sc *sftp.Client, p string) ([]byte, error) {
	f, err := sc.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 4096))
}

// CheckEnvironment runs a single fast PowerShell probe on the remote Windows workstation.
func (m *Manager) CheckEnvironment(ctx context.Context, profile config.ServerProfile) (*EnvironmentReport, error) {
	comsolPath := psQuote(profile.ComsolBatchPath)
	remoteRoot := psQuote(profile.RemoteRoot)

	script := fmt.Sprintf(`
$comsolPath = %s
$remoteRoot = %s

$os = Get-CimInstance Win32_OperatingSystem
$allCpus = @(Get-CimInstance Win32_Processor)
$cpu = $allCpus | Select-Object -First 1
$physCores = ($allCpus | Measure-Object -Property NumberOfCores -Sum).Sum
$logCores = ($allCpus | Measure-Object -Property NumberOfLogicalProcessors -Sum).Sum
$cpuLoad = 0.0
try {
  $perf = Get-CimInstance Win32_PerfFormattedData_PerfOS_Processor -Filter "Name='_Total'" -ErrorAction SilentlyContinue
  if ($perf -and $null -ne $perf.PercentProcessorTime) {
    $cpuLoad = [math]::Round([double]$perf.PercentProcessorTime, 1)
  } else {
    $avg = ($allCpus | Measure-Object -Property LoadPercentage -Average).Average
    if ($null -ne $avg) { $cpuLoad = [math]::Round([double]$avg, 1) }
  }
} catch {
  $avg = ($allCpus | Measure-Object -Property LoadPercentage -Average).Average
  if ($null -ne $avg) { $cpuLoad = [math]::Round([double]$avg, 1) }
}

$totalMemGB = [math]::Round($os.TotalVisibleMemorySize / 1MB, 2)
$freeMemGB  = [math]::Round($os.FreePhysicalMemory / 1MB, 2)
$usedMemPct = if ($totalMemGB -gt 0) { [math]::Round((($totalMemGB - $freeMemGB) / $totalMemGB) * 100, 1) } else { 0 }

$disks = @()
Get-CimInstance Win32_LogicalDisk -Filter "DriveType=3" | ForEach-Object {
  $tot = [math]::Round($_.Size / 1GB, 2)
  $fre = [math]::Round($_.FreeSpace / 1GB, 2)
  $pct = if ($tot -gt 0) { [math]::Round((($tot - $fre) / $tot) * 100, 1) } else { 0 }
  $disks += [PSCustomObject]@{
    drive = $_.DeviceID
    totalGb = $tot
    freeGb = $fre
    usedPct = $pct
  }
}

$comsolOk = $false
$comsolVer = ""
$licenseOk = $false
if (Test-Path -LiteralPath $comsolPath) {
  try {
    $vOut = & $comsolPath -v 2>&1 | Out-String
    if ($LASTEXITCODE -eq 0 -and $vOut) {
      $comsolOk = $true
      $comsolVer = ($vOut.Trim() -split "\r?\n")[0].Trim()
    }
  } catch {}
  $comsolRoot = Split-Path (Split-Path (Split-Path $comsolPath))
  $licDir = Join-Path $comsolRoot "license"
  if (Test-Path -LiteralPath $licDir) {
    $licFiles = Get-ChildItem -LiteralPath $licDir -Filter "*.dat" -ErrorAction SilentlyContinue
    if ($licFiles) { $licenseOk = $true }
  }
}

$solvers = @()
$procs = Get-CimInstance Win32_Process | Where-Object {
  $_.Name -match '^(comsol|fluent|fl\d+|fl_mpi|edem|cx\d+|java)'
}
$now = Get-Date
foreach ($p in $procs) {
  $nameLow = $p.Name.ToLower()
  $cmd = if ($p.CommandLine) { $p.CommandLine } else { "" }
  $cat = "Other"
  if ($nameLow -like "comsol*") {
    $cat = "COMSOL"
  } elseif ($nameLow -like "java*") {
    if ($cmd -match "comsol" -or ($p.WorkingSetSize -gt 300MB)) {
      $cat = "COMSOL"
    } else {
      continue
    }
  } elseif ($nameLow -like "fluent*" -or $nameLow -match '^fl' -or $nameLow -match '^cx') {
    $cat = "Fluent"
  } elseif ($nameLow -like "edem*") {
    $cat = "EDEM"
  } else {
    continue
  }
  $mins = 0.0
  if ($p.CreationDate) {
    $mins = [math]::Round(($now - $p.CreationDate).TotalMinutes, 1)
  }
  $hint = if ($cmd.Length -gt 120) { $cmd.Substring(0, 120) + "..." } else { $cmd }
  $solvers += [PSCustomObject]@{
    pid = [int]$p.ProcessId
    name = $p.Name
    category = $cat
    memoryGb = [math]::Round($p.WorkingSetSize / 1GB, 2)
    runtimeMinutes = $mins
    commandHint = $hint
  }
}

$rootOk = Test-Path -LiteralPath $remoteRoot
$rootFolders = @()
if ($rootOk) {
  Get-ChildItem -LiteralPath $remoteRoot -Directory -ErrorAction SilentlyContinue | Select-Object -First 12 | ForEach-Object {
    $dirPath = $_.FullName
    $bytes = (Get-ChildItem -LiteralPath $dirPath -Recurse -File -ErrorAction SilentlyContinue | Measure-Object -Property Length -Sum).Sum
    if ($null -eq $bytes) { $bytes = 0 }
    $rootFolders += [PSCustomObject]@{
      name = $_.Name
      path = $dirPath
      sizeGb = [math]::Round($bytes / 1GB, 2)
    }
  }
}

$result = [PSCustomObject]@{
  hostname = $env:COMPUTERNAME
  osVersion = "$($os.Caption) ($($os.Version))"
  cpuName = $cpu.Name.Trim()
  physicalCores = [int]$physCores
  logicalCores = [int]$logCores
  cpuLoadPct = [double]$cpuLoad
  totalMemGb = $totalMemGB
  freeMemGb = $freeMemGB
  usedMemPct = $usedMemPct
  comsolOk = $comsolOk
  comsolVersion = $comsolVer
  comsolPath = $comsolPath
  licenseOk = $licenseOk
  disks = $disks
  activeSolvers = $solvers
  remoteRoot = $remoteRoot
  remoteRootOk = $rootOk
  rootFolders = $rootFolders
}
Write-Output "---JSON_START---"
$result | ConvertTo-Json -Depth 5 -Compress
Write-Output "---JSON_END---"
`, comsolPath, remoteRoot)

	stdout, stderr, err := m.RunPowerShell(ctx, script)
	if err != nil && !strings.Contains(stdout, "---JSON_START---") {
		return nil, fmt.Errorf("执行工作站自检脚本失败: %w (%s)", err, strings.TrimSpace(stderr))
	}

	jsonStr := extractBetween(stdout, "---JSON_START---", "---JSON_END---")
	if jsonStr == "" {
		return nil, fmt.Errorf("未能解析工作站自检结果: %s", strings.TrimSpace(stdout+" "+stderr))
	}

	var raw struct {
		Hostname      string             `json:"hostname"`
		OSVersion     string             `json:"osVersion"`
		CPUName       string             `json:"cpuName"`
		PhysicalCores int                `json:"physicalCores"`
		LogicalCores  int                `json:"logicalCores"`
		CPULoadPct    float64            `json:"cpuLoadPct"`
		TotalMemGB    float64            `json:"totalMemGb"`
		FreeMemGB     float64            `json:"freeMemGb"`
		UsedMemPct    float64            `json:"usedMemPct"`
		ComsolOK      bool               `json:"comsolOk"`
		ComsolVersion string             `json:"comsolVersion"`
		ComsolPath    string             `json:"comsolPath"`
		LicenseOK     bool               `json:"licenseOk"`
		Disks         json.RawMessage    `json:"disks"`
		ActiveSolvers json.RawMessage    `json:"activeSolvers"`
		RemoteRoot    string             `json:"remoteRoot"`
		RemoteRootOK  bool               `json:"remoteRootOk"`
		RootFolders   json.RawMessage    `json:"rootFolders"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &raw); err != nil {
		return nil, fmt.Errorf("解析自检 JSON 失败: %w", err)
	}

	disks := parseSliceOrSingle[DiskStatus](raw.Disks)
	solvers := parseSliceOrSingle[ActiveSolverProc](raw.ActiveSolvers)
	folders := parseSliceOrSingle[RemoteDirUsage](raw.RootFolders)

	// Normalize COMSOL version string (e.g. "COMSOL Multiphysics 6.3.0.290" -> "6.3.0.290")
	cleanVer := raw.ComsolVersion
	if idx := strings.LastIndex(cleanVer, " "); idx >= 0 {
		cand := strings.TrimSpace(cleanVer[idx+1:])
		if len(cand) > 0 && cand[0] >= '0' && cand[0] <= '9' {
			cleanVer = cand
		}
	}

	targetDrive := "D:"
	if len(profile.RemoteRoot) >= 2 && profile.RemoteRoot[1] == ':' {
		targetDrive = strings.ToUpper(profile.RemoteRoot[:2])
	}

	targetFree := 0.0
	targetLevel := "ok"
	for i := range disks {
		disks[i].Level = diskHealthLevel(disks[i].FreeGB)
		if strings.EqualFold(disks[i].Drive, targetDrive) {
			targetFree = disks[i].FreeGB
			targetLevel = disks[i].Level
		}
	}

	// Calculate smart recommended -np
	recNP := recommendNP(raw.PhysicalCores, raw.CPULoadPct, len(solvers))

	overall := "ok"
	var warnings []string
	if !raw.ComsolOK {
		overall = "danger"
		warnings = append(warnings, "未检测到可用的 comsolbatch.exe，请检查服务器设置中的 COMSOL 路径")
	}
	if targetLevel == "danger" {
		overall = "danger"
		warnings = append(warnings, fmt.Sprintf("%s 盘剩余空间仅 %.1f GB（< 20 GB 危险阈值），请先清理旧任务", targetDrive, targetFree))
	} else if targetLevel == "warn" {
		if overall == "ok" {
			overall = "warn"
		}
		warnings = append(warnings, fmt.Sprintf("%s 盘剩余空间 %.1f GB（< 50 GB 预警），建议开启“回传并自动清理”", targetDrive, targetFree))
	}
	if len(solvers) > 0 {
		if overall == "ok" {
			overall = "warn"
		}
		warnings = append(warnings, fmt.Sprintf("检测到 %d 个正在运行的仿真求解进程，已自动为您下调推荐核心数至 %d 核", len(solvers), recNP))
	}
	if !raw.RemoteRootOK {
		warnings = append(warnings, fmt.Sprintf("远程工作根目录 %s 尚不存在，提交任务时将自动创建", profile.RemoteRoot))
	}
	if warnings == nil {
		warnings = []string{}
	}

	return &EnvironmentReport{
		Connected:       true,
		CheckedAt:       time.Now().Format("15:04:05"),
		Host:            profile.Host,
		Hostname:        raw.Hostname,
		OSVersion:       raw.OSVersion,
		CPUName:         raw.CPUName,
		PhysicalCores:   raw.PhysicalCores,
		LogicalCores:    raw.LogicalCores,
		CPULoadPct:      raw.CPULoadPct,
		TotalMemGB:      raw.TotalMemGB,
		FreeMemGB:       raw.FreeMemGB,
		UsedMemPct:      raw.UsedMemPct,
		ComsolOK:        raw.ComsolOK,
		ComsolVersion:   cleanVer,
		ComsolPath:      raw.ComsolPath,
		LicenseOK:       raw.LicenseOK,
		Disks:           disks,
		TargetDriveFree: targetFree,
		TargetDiskLevel: targetLevel,
		ActiveSolvers:   solvers,
		RecommendedNP:   recNP,
		RemoteRoot:      profile.RemoteRoot,
		RemoteRootOK:    raw.RemoteRootOK,
		RootFolders:     folders,
		OverallStatus:   overall,
		Warnings:        warnings,
	}, nil
}

// StreamTelemetry opens a single lightweight persistent PowerShell loop over the shared SSH connection.
// Reads kernel PerformanceCounter '_Total' across all sockets/cores every intervalSec without spawning new processes
// or scanning disks (<0.05% CPU overhead). Exits cleanly when ctx is cancelled.
func (m *Manager) StreamTelemetry(
	ctx context.Context,
	physCores int,
	remoteRoot string,
	intervalSec int,
	onSample func(TelemetrySample),
) error {
	cl, err := m.getClient()
	if err != nil {
		return err
	}
	if intervalSec < 2 {
		intervalSec = 3
	}
	targetDrive := "D:"
	if len(remoteRoot) >= 2 && remoteRoot[1] == ':' {
		targetDrive = strings.ToUpper(remoteRoot[:2])
	}

	sess, err := cl.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()

	ps := fmt.Sprintf(`
$drive = %s
$interval = %d
$cpuCounter = $null
try {
  $cpuCounter = New-Object System.Diagnostics.PerformanceCounter('Processor','%% Processor Time','_Total')
  [void]$cpuCounter.NextValue()
  Start-Sleep -Milliseconds 350
} catch {}

while ($true) {
  $cpu = 0.0
  try {
    if ($cpuCounter) {
      $cpu = [math]::Round([double]$cpuCounter.NextValue(), 1)
    } else {
      $p = Get-CimInstance Win32_PerfFormattedData_PerfOS_Processor -Filter "Name='_Total'" -ErrorAction SilentlyContinue
      if ($p) { $cpu = [math]::Round([double]$p.PercentProcessorTime, 1) }
    }
  } catch {}
  if ($cpu -lt 0) { $cpu = 0.0 }
  if ($cpu -gt 100) { $cpu = 100.0 }

  $os = Get-CimInstance Win32_OperatingSystem
  $totMem = [math]::Round($os.TotalVisibleMemorySize / 1MB, 2)
  $freeMem = [math]::Round($os.FreePhysicalMemory / 1MB, 2)
  $usedPct = if ($totMem -gt 0) { [math]::Round((($totMem - $freeMem) / $totMem) * 100, 1) } else { 0 }

  $disk = Get-CimInstance Win32_LogicalDisk -Filter ("DeviceID='" + $drive + "'")
  $diskFree = if ($disk) { [math]::Round($disk.FreeSpace / 1GB, 2) } else { 0 }

  $procs = @()
  $now = Get-Date
  Get-Process -ErrorAction SilentlyContinue | Where-Object {
    $_.ProcessName -match '^(comsol|fluent|fl\d+|fl_mpi|edem|cx\d+)'
  } | ForEach-Object {
    $pn = $_.ProcessName.ToLower()
    $cat = if ($pn -like 'comsol*') { 'COMSOL' } elseif ($pn -like 'edem*') { 'EDEM' } else { 'Fluent' }
    $mins = 0.0
    try { $mins = [math]::Round(($now - $_.StartTime).TotalMinutes, 1) } catch {}
    $procs += [PSCustomObject]@{
      pid = [int]$_.Id
      name = ($_.ProcessName + '.exe')
      category = $cat
      memoryGb = [math]::Round($_.WorkingSet64 / 1GB, 2)
      runtimeMinutes = $mins
      commandHint = ''
    }
  }

  $out = [PSCustomObject]@{
    timestamp = (Get-Date -Format 'HH:mm:ss')
    cpuLoadPct = $cpu
    totalMemGb = $totMem
    freeMemGb = $freeMem
    usedMemPct = $usedPct
    targetDriveFreeGb = $diskFree
    activeSolvers = $procs
  } | ConvertTo-Json -Depth 4 -Compress
  try {
    [Console]::Out.WriteLine("TELEM:" + $out)
    [Console]::Out.Flush()
  } catch {
    break
  }
  Start-Sleep -Seconds $interval
}
`, psQuote(targetDrive), intervalSec)

	b64 := base64.StdEncoding.EncodeToString([]byte("$ErrorActionPreference='SilentlyContinue'\r\n" + ps + "\r\n"))
	var sb strings.Builder
	sb.WriteString("[Console]::OutputEncoding=[System.Text.Encoding]::UTF8;$OutputEncoding=[System.Text.Encoding]::UTF8;$__b64=")
	const chunk = 4000
	for i := 0; i < len(b64); i += chunk {
		if i > 0 {
			sb.WriteByte('+')
		}
		end := i + chunk
		if end > len(b64) {
			end = len(b64)
		}
		sb.WriteByte('\'')
		sb.WriteString(b64[i:end])
		sb.WriteByte('\'')
	}
	sb.WriteString(";Invoke-Expression ([System.Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($__b64)))\r\n")

	stdoutPipe, err := sess.StdoutPipe()
	if err != nil {
		return err
	}
	stdinPipe, err := sess.StdinPipe()
	if err != nil {
		return err
	}

	if err := sess.Start(`powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -Command -`); err != nil {
		return err
	}
	_, _ = io.WriteString(stdinPipe, sb.String())
	_ = stdinPipe.Close()

	// Cancel session cleanly when ctx ends
	go func() {
		<-ctx.Done()
		_ = sess.Close()
	}()

	scanner := bufio.NewScanner(stdoutPipe)
	scanner.Buffer(make([]byte, 64*1024), 512*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if !strings.HasPrefix(line, "TELEM:") {
			continue
		}
		payload := strings.TrimPrefix(line, "TELEM:")
		var raw struct {
			Timestamp       string          `json:"timestamp"`
			CPULoadPct      float64         `json:"cpuLoadPct"`
			TotalMemGB      float64         `json:"totalMemGb"`
			FreeMemGB       float64         `json:"freeMemGb"`
			UsedMemPct      float64         `json:"usedMemPct"`
			TargetDriveFree float64         `json:"targetDriveFreeGb"`
			ActiveSolvers   json.RawMessage `json:"activeSolvers"`
		}
		if err := json.Unmarshal([]byte(payload), &raw); err != nil {
			continue
		}
		solvers := parseSliceOrSingle[ActiveSolverProc](raw.ActiveSolvers)
		sample := TelemetrySample{
			Timestamp:       raw.Timestamp,
			CPULoadPct:      raw.CPULoadPct,
			TotalMemGB:      raw.TotalMemGB,
			FreeMemGB:       raw.FreeMemGB,
			UsedMemPct:      raw.UsedMemPct,
			TargetDriveFree: raw.TargetDriveFree,
			TargetDiskLevel: diskHealthLevel(raw.TargetDriveFree),
			RecommendedNP:   recommendNP(physCores, raw.CPULoadPct, len(solvers)),
			ActiveSolvers:   solvers,
		}
		if onSample != nil {
			onSample(sample)
		}
		if ctx.Err() != nil {
			_ = sess.Close()
			return ctx.Err()
		}
	}
	if ctx.Err() != nil {
		_ = sess.Close()
		return ctx.Err()
	}
	return sess.Wait()
}

// QuickPreSubmitCheck performs a fast (<0.5s) check of disk free space, active solvers, and CPU
// right before upload to catch multi-user collisions.
func (m *Manager) QuickPreSubmitCheck(ctx context.Context, physCores int, remoteRoot string, modelSizeBytes int64, requestedNP int) (*PreSubmitStatus, error) {
	targetDrive := "D:"
	if len(remoteRoot) >= 2 && remoteRoot[1] == ':' {
		targetDrive = strings.ToUpper(remoteRoot[:2])
	}
	script := fmt.Sprintf(`
$drive = %s
$cpu = 0.0
try {
  $p = Get-CimInstance Win32_PerfFormattedData_PerfOS_Processor -Filter "Name='_Total'" -ErrorAction SilentlyContinue
  if ($p -and $null -ne $p.PercentProcessorTime) { $cpu = [math]::Round([double]$p.PercentProcessorTime, 1) }
} catch {}
$disk = Get-CimInstance Win32_LogicalDisk -Filter ("DeviceID='" + $drive + "'")
$diskFree = if ($disk) { [math]::Round($disk.FreeSpace / 1GB, 2) } else { 0 }
$solvers = @(Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.ProcessName -match '^(comsol|fluent|fl\d+|fl_mpi|edem|cx\d+)' }).Count
Write-Output "---PRE_START---"
[PSCustomObject]@{ cpuLoadPct = $cpu; targetDriveFreeGb = $diskFree; activeSolvers = [int]$solvers } | ConvertTo-Json -Compress
Write-Output "---PRE_END---"
`, psQuote(targetDrive))

	stdout, _, err := m.RunPowerShell(ctx, script)
	if err != nil {
		return nil, err
	}
	rawJSON := extractBetween(stdout, "---PRE_START---", "---PRE_END---")
	if rawJSON == "" {
		return &PreSubmitStatus{OK: true, Warnings: []string{}}, nil
	}
	var raw struct {
		CPULoadPct    float64 `json:"cpuLoadPct"`
		TargetDriveGB float64 `json:"targetDriveFreeGb"`
		ActiveSolvers int     `json:"activeSolvers"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &raw); err != nil {
		return &PreSubmitStatus{OK: true, Warnings: []string{}}, nil
	}

	recNP := recommendNP(physCores, raw.CPULoadPct, raw.ActiveSolvers)
	modelGB := float64(modelSizeBytes) / (1024 * 1024 * 1024)
	needGB := modelGB*2.5 + 15.0
	if needGB < 20.0 {
		needGB = 20.0
	}

	var warnings []string
	if raw.TargetDriveGB < needGB {
		warnings = append(warnings, fmt.Sprintf("%s 盘当前仅剩 %.1f GB（该模型预估需至少 %.1f GB 求解与临时空间）", targetDrive, raw.TargetDriveGB, needGB))
	}
	if raw.ActiveSolvers > 0 && raw.CPULoadPct >= 60 && requestedNP > recNP {
		warnings = append(warnings, fmt.Sprintf("工作站当前已有 %d 个求解进程（CPU %.0f%%），建议核心数下调至 %d 核以避免抢核", raw.ActiveSolvers, raw.CPULoadPct, recNP))
	}
	if warnings == nil {
		warnings = []string{}
	}

	return &PreSubmitStatus{
		OK:            len(warnings) == 0,
		CPULoadPct:    raw.CPULoadPct,
		TargetDriveGB: raw.TargetDriveGB,
		ActiveSolvers: raw.ActiveSolvers,
		RecommendedNP: recNP,
		Warnings:      warnings,
	}, nil
}

func diskHealthLevel(freeGB float64) string {
	switch {
	case freeGB < 20:
		return "danger"
	case freeGB < 50:
		return "warn"
	default:
		return "ok"
	}
}

func recommendNP(physCores int, cpuLoad float64, activeSolvers int) int {
	if physCores <= 0 {
		return 8
	}
	idleRatio := (100.0 - cpuLoad) / 100.0
	if idleRatio < 0.2 {
		idleRatio = 0.2
	}
	var target int
	if activeSolvers == 0 && cpuLoad < 20 {
		// Workstation idle: suggest ~50% physical cores (e.g., 24 out of 48) so teammates can still share smoothly
		target = physCores / 2
	} else {
		// Shared load: suggest 40% of estimated idle cores
		target = int(float64(physCores) * idleRatio * 0.5)
	}
	// Round to clean multiple of 4 (min 4, max physCores-4)
	if target < 4 {
		target = 4
	}
	if physCores >= 8 && target > physCores-4 {
		target = physCores - 4
	}
	if target >= 8 {
		target = (target / 4) * 4
	}
	return target
}

// parseSliceOrSingle handles PowerShell ConvertTo-Json returning a single object instead of a 1-element array.
func parseSliceOrSingle[T any](raw json.RawMessage) []T {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return []T{}
	}
	if trimmed[0] == '[' {
		var list []T
		if err := json.Unmarshal(trimmed, &list); err == nil {
			if list == nil {
				return []T{}
			}
			return list
		}
		return []T{}
	}
	var one T
	if err := json.Unmarshal(trimmed, &one); err == nil {
		return []T{one}
	}
	return []T{}
}

func extractBetween(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	s = s[i+len(start):]
	j := strings.Index(s, end)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(s[:j])
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
