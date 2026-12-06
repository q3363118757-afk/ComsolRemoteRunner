package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"ComsolRemoteRunner/internal/config"
	"ComsolRemoteRunner/internal/mph"
	"ComsolRemoteRunner/internal/sshclient"
	"ComsolRemoteRunner/internal/store"

	"github.com/google/uuid"
)

// SubmitRequest defines user choices for launching a COMSOL remote simulation.
type SubmitRequest struct {
	LocalMphPath   string                `json:"localMphPath"`
	UserName       string                `json:"userName"`
	Note           string                `json:"note"`
	Studies        []store.SelectedStudy `json:"studies"` // Empty => run COMSOL default all studies
	NP             int                   `json:"np"`
	LocalOutputDir string                `json:"localOutputDir"`
	TransferMode   string                `json:"transferMode"` // download_and_clean | logs_only | download_keep
	ExtraArgs      string                `json:"extraArgs"`
	CustomTmpDir   string                `json:"customTmpDir"` // Optional override; defaults to <jobDir>\tmp
}

// Callbacks decouples the runner engine from Wails runtime & notification layer.
type Callbacks struct {
	OnJobUpdated        func(job store.Job)
	OnTransferProgress  func(p sshclient.TransferProgress)
	OnNotify            func(title, message string)
}

// Runner coordinates remote submission, polling, log streaming, retrieval, and cleanup.
type Runner struct {
	cfgMgr *config.Manager
	sshMgr *sshclient.Manager
	store  *store.Store
	cb     Callbacks

	syncMu       sync.Mutex
	downloading  map[string]bool
	downloadMu   sync.Mutex
	cancelActive map[string]context.CancelFunc
	cancelMu     sync.Mutex
}

func New(cfgMgr *config.Manager, sshMgr *sshclient.Manager, st *store.Store, cb Callbacks) *Runner {
	return &Runner{
		cfgMgr:       cfgMgr,
		sshMgr:       sshMgr,
		store:        st,
		cb:           cb,
		downloading:  make(map[string]bool),
		cancelActive: make(map[string]context.CancelFunc),
	}
}

var unsafePathRe = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)

func sanitizeName(name string, fallback string) string {
	s := strings.TrimSpace(name)
	s = unsafePathRe.ReplaceAllString(s, "_")
	s = strings.Trim(s, ". _")
	if s == "" {
		return fallback
	}
	if len([]rune(s)) > 48 {
		s = string([]rune(s)[:48])
	}
	return s
}

func modelBaseName(fileName string) string {
	ext := filepath.Ext(fileName)
	return strings.TrimSuffix(fileName, ext)
}

// BuildCommandPreview generates a readable preview of the comsolbatch.exe command(s).
func (r *Runner) BuildCommandPreview(req SubmitRequest) string {
	prof, ok := r.cfgMgr.ActiveProfile()
	if !ok {
		return ""
	}
	user := sanitizeName(req.UserName, "user")
	fileName := filepath.Base(req.LocalMphPath)
	if fileName == "" || fileName == "." {
		fileName = "model.mph"
	}
	base := sanitizeName(modelBaseName(fileName), "model")
	remoteJobDir := fmt.Sprintf(`%s\%s\<时间戳>_%s`, strings.TrimRight(prof.RemoteRoot, `\`), user, base)
	inFile := remoteJobDir + `\` + fileName
	outFile := remoteJobDir + `\` + base + `_solved.mph`
	tmpDir := remoteJobDir + `\tmp`
	if strings.TrimSpace(req.CustomTmpDir) != "" {
		tmpDir = strings.TrimSpace(req.CustomTmpDir)
	}
	recDir := remoteJobDir + `\rec`
	logFile := remoteJobDir + `\logs\solve.log`

	np := req.NP
	if np <= 0 {
		np = 16
	}
	extra := strings.TrimSpace(req.ExtraArgs)

	formatCmd := func(in, out, studyTag string) string {
		parts := []string{
			fmt.Sprintf(`"%s"`, prof.ComsolBatchPath),
			fmt.Sprintf(`-inputfile "%s"`, in),
			fmt.Sprintf(`-outputfile "%s"`, out),
		}
		if studyTag != "" {
			parts = append(parts, "-study "+studyTag)
		}
		parts = append(parts,
			fmt.Sprintf("-np %d", np),
			"-3drend sw",
			fmt.Sprintf(`-tmpdir "%s"`, tmpDir),
			fmt.Sprintf(`-recoverydir "%s"`, recDir),
			fmt.Sprintf(`-batchlog "%s"`, logFile),
		)
		if extra != "" {
			parts = append(parts, extra)
		}
		return strings.Join(parts, " ")
	}

	if len(req.Studies) == 0 {
		return formatCmd(inFile, outFile, "")
	}
	if len(req.Studies) == 1 {
		return formatCmd(inFile, outFile, req.Studies[0].Tag)
	}

	var lines []string
	curIn := inFile
	for i, st := range req.Studies {
		curOut := outFile
		if i < len(req.Studies)-1 {
			curOut = fmt.Sprintf(`%s\_step%d_%s.mph`, remoteJobDir, i+1, sanitizeName(st.Tag, "std"))
		}
		lines = append(lines, fmt.Sprintf("# 步骤 %d/%d (%s): %s", i+1, len(req.Studies), st.Tag, st.Name))
		lines = append(lines, formatCmd(curIn, curOut, st.Tag))
		curIn = curOut
	}
	return strings.Join(lines, "\n")
}

// SubmitJob uploads the .mph file, writes runner.ps1, launches COMSOL detached, and persists the job.
func (r *Runner) SubmitJob(ctx context.Context, req SubmitRequest) (*store.Job, error) {
	prof, ok := r.cfgMgr.ActiveProfile()
	if !ok {
		return nil, fmt.Errorf("未配置目标服务器，请先在右上角连接设置中配置工作站")
	}
	if strings.TrimSpace(req.LocalMphPath) == "" {
		return nil, fmt.Errorf("请先选择或拖入 .mph 模型文件")
	}
	meta, err := mph.ParseFile(req.LocalMphPath)
	if err != nil {
		return nil, err
	}
	if _, err := r.sshMgr.EnsureConnected(ctx, prof); err != nil {
		return nil, err
	}

	userDir := sanitizeName(req.UserName, "labuser")
	baseModel := sanitizeName(modelBaseName(meta.FileName), "model")
	stamp := time.Now().Format("20060102_150405")
	folderName := fmt.Sprintf("%s_%s", stamp, baseModel)

	remoteRoot := strings.TrimRight(prof.RemoteRoot, `\`)
	remoteJobDir := fmt.Sprintf(`%s\%s\%s`, remoteRoot, userDir, folderName)
	remoteInputPath := fmt.Sprintf(`%s\%s`, remoteJobDir, meta.FileName)
	remoteOutputPath := fmt.Sprintf(`%s\%s_solved.mph`, remoteJobDir, baseModel)

	localOutRoot := strings.TrimSpace(req.LocalOutputDir)
	if localOutRoot == "" {
		localOutRoot = r.cfgMgr.Get().LastLocalOutputDir
	}
	localJobDir := filepath.Join(localOutRoot, folderName)

	np := req.NP
	if np <= 0 {
		np = 16
	}
	transferMode := req.TransferMode
	if transferMode == "" {
		transferMode = store.TransferDownloadAndClean
	}

	studyTotal := len(req.Studies)
	if studyTotal == 0 {
		studyTotal = 1
	}

	jobID := uuid.NewString()[:12]
	job := &store.Job{
		ID:               jobID,
		ProfileID:        prof.ID,
		Host:             prof.Host,
		UserName:         strings.TrimSpace(req.UserName),
		Note:             strings.TrimSpace(req.Note),
		ModelName:        meta.FileName,
		LocalMphPath:     req.LocalMphPath,
		LocalMphSize:     meta.FileSize,
		LocalOutputDir:   localOutRoot,
		LocalJobDir:      localJobDir,
		RemoteJobDir:     remoteJobDir,
		RemoteInputPath:  remoteInputPath,
		RemoteOutputPath: remoteOutputPath,
		Studies:          req.Studies,
		NP:               np,
		ExtraArgs:        strings.TrimSpace(req.ExtraArgs),
		TransferMode:     transferMode,
		Status:           store.StatusUploading,
		StatusDetail:     "正在上传模型至工作站...",
		StudyTotal:       studyTotal,
		ComsolVersion:    meta.ComsolVersion,
		FullCommand:      r.BuildCommandPreview(req),
		CreatedAt:        time.Now().Format(time.RFC3339),
	}

	// Remember user preferences
	_ = r.cfgMgr.UpdatePreferences(job.UserName, localOutRoot, "", transferMode, nil)

	if err := r.store.Upsert(job); err != nil {
		return nil, fmt.Errorf("保存本地任务记录失败: %w", err)
	}
	r.emitJob(*job)

	// Allow cancelling active upload
	uploadCtx, cancel := context.WithCancel(ctx)
	r.registerCancel(job.ID, cancel)
	defer r.unregisterCancel(job.ID)

	// 1. Create remote job subdirectories
	mkScript := fmt.Sprintf(`
$dirs = @(%s, %s, %s, %s, %s)
foreach ($d in $dirs) { New-Item -ItemType Directory -Path $d -Force | Out-Null }
`,
		psQuote(remoteJobDir),
		psQuote(remoteJobDir+`\tmp`),
		psQuote(remoteJobDir+`\rec`),
		psQuote(remoteJobDir+`\logs`),
		psQuote(remoteJobDir+`\exports`),
	)
	if _, stderr, err := r.sshMgr.RunPowerShell(uploadCtx, mkScript); err != nil {
		job.Status = store.StatusFailed
		job.StatusDetail = "创建工作站任务目录失败"
		job.ErrorSummary = fmt.Sprintf("%v %s", err, strings.TrimSpace(stderr))
		_ = r.store.Upsert(job)
		r.emitJob(*job)
		return nil, fmt.Errorf("创建工作站目录失败: %w", err)
	}

	// 2. Upload .mph via resumable chunked SFTP
	if err := r.sshMgr.UploadFileResumable(uploadCtx, job.ID, req.LocalMphPath, remoteInputPath, func(p sshclient.TransferProgress) {
		if r.cb.OnTransferProgress != nil {
			r.cb.OnTransferProgress(p)
		}
	}); err != nil {
		if uploadCtx.Err() != nil {
			job.Status = store.StatusStopped
			job.StatusDetail = "用户已取消上传（已自动清理远程残余临时文件）"
			job.CleanedRemote = true
			job.RemoteDiskBytes = 0
			go func(dir string) {
				cCtx, cCancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cCancel()
				_ = r.cleanRemoteLargeFiles(cCtx, dir)
			}(remoteJobDir)
		} else {
			job.Status = store.StatusFailed
			job.StatusDetail = "上传模型失败"
			job.ErrorSummary = err.Error()
		}
		_ = r.store.Upsert(job)
		r.emitJob(*job)
		return nil, err
	}

	// 3. Write runner.ps1 (WITH UTF-8 BOM for PowerShell 5.1 Chinese path compatibility!)
	runnerScript := generateRunnerPS1(prof, job, req.CustomTmpDir)
	runnerPath := remoteJobDir + `\runner.ps1`
	if err := r.sshMgr.WriteTextFile(ctx, runnerPath, runnerScript, true); err != nil {
		job.Status = store.StatusFailed
		job.StatusDetail = "写入远程执行脚本失败"
		job.ErrorSummary = err.Error()
		_ = r.store.Upsert(job)
		r.emitJob(*job)
		return nil, err
	}

	// Write initial job.json (UTF-8 without BOM)
	initMeta := map[string]any{
		"jobId":        job.ID,
		"status":       "starting",
		"pid":          0,
		"currentStudy": "",
		"studyIndex":   0,
		"studyTotal":   studyTotal,
		"startedAt":    time.Now().Format(time.RFC3339),
	}
	initJSON, _ := json.MarshalIndent(initMeta, "", "  ")
	_ = r.sshMgr.WriteTextFile(ctx, remoteJobDir+`\job.json`, string(initJSON), false)

	// 4. Launch runner.ps1 completely detached via Win32_Process.Create (escapes OpenSSH Job Object cleanly!)
	launchScript := fmt.Sprintf(`
$runner = %s
$workDir = %s
$cmdLine = 'powershell.exe -NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File "' + $runner + '"'
$res = Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{
  CommandLine = $cmdLine
  CurrentDirectory = $workDir
}
if ($res.ReturnValue -eq 0 -and $res.ProcessId -gt 0) {
  Write-Output ("LAUNCHER_PID=" + $res.ProcessId)
} else {
  $p = Start-Process -FilePath 'powershell.exe' -ArgumentList @('-NoProfile','-ExecutionPolicy','Bypass','-WindowStyle','Hidden','-File',$runner) -WorkingDirectory $workDir -PassThru
  Write-Output ("LAUNCHER_PID=" + $p.Id)
}
`, psQuote(runnerPath), psQuote(remoteJobDir))

	stdout, stderr, err := r.sshMgr.RunPowerShell(ctx, launchScript)
	if err != nil {
		job.Status = store.StatusFailed
		job.StatusDetail = "拉起远程求解进程失败"
		job.ErrorSummary = fmt.Sprintf("%v %s", err, strings.TrimSpace(stderr))
		_ = r.store.Upsert(job)
		r.emitJob(*job)
		return nil, fmt.Errorf("拉起远程计算失败: %w", err)
	}

	var launcherPID int
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "LAUNCHER_PID=") {
			_, _ = fmt.Sscanf(strings.TrimPrefix(line, "LAUNCHER_PID="), "%d", &launcherPID)
		}
	}

	job.Status = store.StatusRunning
	job.StatusDetail = "正在工作站后台求解..."
	job.RemotePID = launcherPID
	job.StartedAt = time.Now().Format(time.RFC3339)
	job.RemoteDiskBytes = meta.FileSize
	_ = r.store.Upsert(job)
	r.emitJob(*job)

	return job, nil
}

// CancelUpload aborts an in-progress upload or download for a job.
func (r *Runner) CancelActiveTransfer(jobID string) {
	r.cancelMu.Lock()
	cancel, ok := r.cancelActive[jobID]
	r.cancelMu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
}

func (r *Runner) registerCancel(jobID string, cancel context.CancelFunc) {
	r.cancelMu.Lock()
	r.cancelActive[jobID] = cancel
	r.cancelMu.Unlock()
}

func (r *Runner) unregisterCancel(jobID string) {
	r.cancelMu.Lock()
	delete(r.cancelActive, jobID)
	r.cancelMu.Unlock()
}

// SyncJobs polls all running and pending remote jobs in a single lightweight PowerShell call.
func (r *Runner) SyncJobs(ctx context.Context) ([]store.Job, error) {
	r.syncMu.Lock()
	defer r.syncMu.Unlock()

	if !r.sshMgr.IsConnected() {
		return r.store.ListAll()
	}

	jobs, err := r.store.ListAll()
	if err != nil {
		return nil, err
	}

	var toProbe []store.Job
	for _, j := range jobs {
		if j.Status == store.StatusRunning || j.Status == store.StatusCompletedPending || j.Status == store.StatusCompletedKept {
			if j.RemoteJobDir != "" && !j.CleanedRemote {
				toProbe = append(toProbe, j)
			}
		}
	}
	if len(toProbe) == 0 {
		return jobs, nil
	}

	// Build single batched PowerShell probe for all active/pending jobs
	var items []string
	for _, j := range toProbe {
		items = append(items, fmt.Sprintf("@{ id=%s; dir=%s; out=%s }",
			psQuote(j.ID), psQuote(j.RemoteJobDir), psQuote(j.RemoteOutputPath)))
	}

	probeScript := fmt.Sprintf(`
$targets = @(%s)
$results = @()
foreach ($t in $targets) {
  $dir = $t.dir
  $exists = Test-Path -LiteralPath $dir
  $metaRaw = ""
  $pidAlive = $false
  $wrapperAlive = $false
  $dirBytes = [int64]0
  $outBytes = [int64]0
  $outExists = $false

  if ($exists) {
    $jpath = Join-Path $dir "job.json"
    if (Test-Path -LiteralPath $jpath) {
      try {
        $metaRaw = [System.IO.File]::ReadAllText($jpath, [System.Text.Encoding]::UTF8)
        $obj = $metaRaw | ConvertFrom-Json
        if ($obj.pid -and [int]$obj.pid -gt 0) {
          if (Get-Process -Id ([int]$obj.pid) -ErrorAction SilentlyContinue) { $pidAlive = $true }
        }
        if ($obj.wrapperPid -and [int]$obj.wrapperPid -gt 0) {
          if (Get-Process -Id ([int]$obj.wrapperPid) -ErrorAction SilentlyContinue) { $wrapperAlive = $true }
        }
      } catch {}
    }
    if (Test-Path -LiteralPath $t.out) {
      $outExists = $true
      $outBytes = (Get-Item -LiteralPath $t.out -ErrorAction SilentlyContinue).Length
    }
    $sum = (Get-ChildItem -LiteralPath $dir -Recurse -File -ErrorAction SilentlyContinue | Measure-Object -Property Length -Sum).Sum
    if ($null -ne $sum) { $dirBytes = [int64]$sum }
  }
  $results += [PSCustomObject]@{
    id = $t.id
    dirExists = $exists
    metaRaw = $metaRaw
    pidAlive = $pidAlive
    wrapperAlive = $wrapperAlive
    dirBytes = $dirBytes
    outExists = $outExists
    outBytes = $outBytes
  }
}
Write-Output "---PROBE_START---"
[PSCustomObject]@{ items = $results } | ConvertTo-Json -Depth 4 -Compress
Write-Output "---PROBE_END---"
`, strings.Join(items, ", "))

	stdout, _, err := r.sshMgr.RunPowerShell(ctx, probeScript)
	if err != nil {
		return jobs, err
	}

	rawJSON := extractTag(stdout, "---PROBE_START---", "---PROBE_END---")
	if rawJSON == "" {
		return jobs, fmt.Errorf("sync probe empty output: %q", strings.TrimSpace(stdout))
	}

	type probeResult struct {
		ID           string `json:"id"`
		DirExists    bool   `json:"dirExists"`
		MetaRaw      string `json:"metaRaw"`
		PIDAlive     bool   `json:"pidAlive"`
		WrapperAlive bool   `json:"wrapperAlive"`
		DirBytes     int64  `json:"dirBytes"`
		OutExists    bool   `json:"outExists"`
		OutBytes     int64  `json:"outBytes"`
	}
	var envelope struct {
		Items json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(rawJSON)), &envelope); err != nil {
		return jobs, fmt.Errorf("sync probe unmarshal envelope: %w (raw=%s)", err, rawJSON)
	}
	var probes []probeResult
	trimmedItems := strings.TrimSpace(string(envelope.Items))
	if strings.HasPrefix(trimmedItems, "[") {
		if err := json.Unmarshal([]byte(trimmedItems), &probes); err != nil {
			return jobs, fmt.Errorf("sync probe unmarshal array: %w (items=%s)", err, trimmedItems)
		}
	} else if strings.HasPrefix(trimmedItems, "{") {
		var single probeResult
		if err := json.Unmarshal([]byte(trimmedItems), &single); err != nil {
			return jobs, fmt.Errorf("sync probe unmarshal single: %w (items=%s)", err, trimmedItems)
		}
		probes = []probeResult{single}
	} else {
		return jobs, fmt.Errorf("sync probe unexpected items: %q", trimmedItems)
	}

	probeMap := make(map[string]int, len(probes))
	for i, p := range probes {
		probeMap[p.ID] = i
	}

	for _, j := range toProbe {
		idx, ok := probeMap[j.ID]
		if !ok {
			continue
		}
		p := probes[idx]
		jobCopy := j
		jobCopy.RemoteDiskBytes = p.DirBytes
		if p.OutExists {
			jobCopy.OutputFileBytes = p.OutBytes
		}

		if !p.DirExists {
			jobCopy.CleanedRemote = true
			jobCopy.RemoteDiskBytes = 0
			if jobCopy.Status == store.StatusRunning {
				jobCopy.Status = store.StatusFailed
				jobCopy.StatusDetail = "远程任务目录不存在（可能已被手动删除）"
			}
			_ = r.store.Upsert(&jobCopy)
			r.emitJob(jobCopy)
			continue
		}

		var meta struct {
			Status       string `json:"status"`
			PID          int    `json:"pid"`
			WrapperPID   int    `json:"wrapperPid"`
			ExitCode     int    `json:"exitCode"`
			CurrentStudy string `json:"currentStudy"`
			StudyIndex   int    `json:"studyIndex"`
			StudyTotal   int    `json:"studyTotal"`
			FinishedAt   string `json:"finishedAt"`
			Message      string `json:"message"`
		}
		if p.MetaRaw != "" {
			_ = json.Unmarshal([]byte(strings.TrimPrefix(p.MetaRaw, "\ufeff")), &meta)
		}

		if meta.PID > 0 {
			jobCopy.RemotePID = meta.PID
		}
		if meta.CurrentStudy != "" {
			jobCopy.CurrentStudy = meta.CurrentStudy
		}
		if meta.StudyIndex > 0 {
			jobCopy.StudyIndex = meta.StudyIndex
		}
		if meta.StudyTotal > 0 {
			jobCopy.StudyTotal = meta.StudyTotal
		}

		if jobCopy.Status == store.StatusRunning {
			switch meta.Status {
			case "starting", "running", "":
				// PID-alive anti-stale verification (give 20s grace period right after submit)
				justStarted := false
				if t, err := time.Parse(time.RFC3339, jobCopy.StartedAt); err == nil && time.Since(t) < 20*time.Second {
					justStarted = true
				}
				if !justStarted && !p.PIDAlive && !p.WrapperAlive && meta.Status == "running" {
					// Process vanished unexpectedly!
					jobCopy.Status = store.StatusFailed
					jobCopy.StatusDetail = "异常中止：远程求解进程意外退出"
					jobCopy.FinishedAt = time.Now().Format(time.RFC3339)
					_ = r.store.Upsert(&jobCopy)
					r.emitJob(jobCopy)
					go r.handleFailureCleanup(jobCopy, "远程 COMSOL 求解进程意外消失，可能是工作站内存不足 (OOM)、被他人手动终止或系统重启。")
				} else {
					if jobCopy.CurrentStudy != "" && jobCopy.StudyTotal > 1 {
						jobCopy.StatusDetail = fmt.Sprintf("正在求解 [%d/%d] %s", jobCopy.StudyIndex, jobCopy.StudyTotal, jobCopy.CurrentStudy)
					} else if jobCopy.CurrentStudy != "" {
						jobCopy.StatusDetail = fmt.Sprintf("正在求解 %s", jobCopy.CurrentStudy)
					} else {
						jobCopy.StatusDetail = "正在工作站后台求解..."
					}
					_ = r.store.Upsert(&jobCopy)
					r.emitJob(jobCopy)
				}

			case "completed":
				jobCopy.ExitCode = meta.ExitCode
				jobCopy.FinishedAt = meta.FinishedAt
				if jobCopy.FinishedAt == "" {
					jobCopy.FinishedAt = time.Now().Format(time.RFC3339)
				}
				jobCopy.Status = store.StatusCompletedPending
				jobCopy.StatusDetail = "求解完成，准备回传结果..."
				_ = r.store.Upsert(&jobCopy)
				r.emitJob(jobCopy)
				go r.handleCompletedJob(jobCopy)

			case "stopped":
				jobCopy.Status = store.StatusStopped
				jobCopy.StatusDetail = "已中止"
				jobCopy.FinishedAt = meta.FinishedAt
				_ = r.store.Upsert(&jobCopy)
				r.emitJob(jobCopy)
				go r.pullLogsAndCleanTemp(jobCopy)

			case "failed":
				jobCopy.Status = store.StatusFailed
				jobCopy.ExitCode = meta.ExitCode
				jobCopy.FinishedAt = meta.FinishedAt
				if jobCopy.FinishedAt == "" {
					jobCopy.FinishedAt = time.Now().Format(time.RFC3339)
				}
				jobCopy.StatusDetail = fmt.Sprintf("求解失败（退出码 %d），正在拉取报错日志...", meta.ExitCode)
				_ = r.store.Upsert(&jobCopy)
				r.emitJob(jobCopy)
				go r.handleFailureCleanup(jobCopy, meta.Message)
			}
		} else {
			// Still update remote disk usage for pending/kept jobs
			_ = r.store.Upsert(&jobCopy)
			r.emitJob(jobCopy)
		}
	}

	return r.store.ListAll()
}

func (r *Runner) markDownloading(jobID string) bool {
	r.downloadMu.Lock()
	defer r.downloadMu.Unlock()
	if r.downloading[jobID] {
		return false
	}
	r.downloading[jobID] = true
	return true
}

func (r *Runner) unmarkDownloading(jobID string) {
	r.downloadMu.Lock()
	defer r.downloadMu.Unlock()
	delete(r.downloading, jobID)
}

func (r *Runner) handleCompletedJob(job store.Job) {
	ctx := context.Background()
	switch job.TransferMode {
	case store.TransferLogsOnly:
		// VPN low-traffic mode: pull only logs + exports, clean tmp/rec, leave _solved.mph pending
		if !r.markDownloading(job.ID) {
			return
		}
		defer r.unmarkDownloading(job.ID)

		_ = r.downloadLogsAndExports(ctx, job)
		_ = r.cleanRemoteTempOnly(ctx, job.RemoteJobDir)
		job.Status = store.StatusCompletedPending
		job.StatusDetail = "求解完成（已回传日志，大文件暂存工作站等待回传）"
		_ = r.store.Upsert(&job)
		r.emitJob(job)
		r.notify("COMSOL 求解完成（省流量模式）", fmt.Sprintf("%s 已计算完成，日志已回传，回内网后可一键补传结果文件。", job.ModelName))

	case store.TransferDownloadKeep:
		_ = r.DownloadJobResults(ctx, job.ID, false)

	default: // store.TransferDownloadAndClean
		_ = r.DownloadJobResults(ctx, job.ID, true)
	}
}

func (r *Runner) handleFailureCleanup(job store.Job, extraHint string) {
	ctx := context.Background()
	if !r.markDownloading(job.ID) {
		return
	}
	defer r.unmarkDownloading(job.ID)

	_ = r.downloadLogsAndExports(ctx, job)
	_ = r.cleanRemoteTempOnly(ctx, job.RemoteJobDir)

	solveLogBytes, _ := os.ReadFile(filepath.Join(job.LocalJobDir, "logs", "solve.log"))
	stderrBytes, _ := os.ReadFile(filepath.Join(job.LocalJobDir, "logs", "stderr.log"))
	summary := ExtractErrorSummary(string(solveLogBytes), string(stderrBytes), job.ExitCode)
	if extraHint != "" && !strings.Contains(summary, extraHint) {
		summary = extraHint + "\n" + summary
	}

	latest, err := r.store.Get(job.ID)
	if err == nil {
		job = *latest
	}
	job.Status = store.StatusFailed
	job.StatusDetail = "求解失败（错误日志已自动回传本地）"
	job.ErrorSummary = summary
	_ = r.store.Upsert(&job)
	r.emitJob(job)

	r.notify("COMSOL 求解异常/未收敛", fmt.Sprintf("%s 求解失败，已自动拉回日志与报错摘要。", job.ModelName))
}

func (r *Runner) pullLogsAndCleanTemp(job store.Job) {
	ctx := context.Background()
	_ = r.downloadLogsAndExports(ctx, job)
	_ = r.cleanRemoteTempOnly(ctx, job.RemoteJobDir)
}

// DownloadJobResults downloads logs, exports, and the solved .mph with resumable SFTP,
// verifies byte size, and optionally cleans large remote files.
func (r *Runner) DownloadJobResults(ctx context.Context, jobID string, cleanRemoteAfter bool) error {
	if !r.markDownloading(jobID) {
		return fmt.Errorf("该任务正在回传中")
	}
	defer r.unmarkDownloading(jobID)

	job, err := r.store.Get(jobID)
	if err != nil {
		return fmt.Errorf("未找到任务记录: %w", err)
	}
	prof, ok := r.cfgMgr.ActiveProfile()
	if !ok {
		return fmt.Errorf("未配置服务器")
	}
	if _, err := r.sshMgr.EnsureConnected(ctx, prof); err != nil {
		return err
	}

	dlCtx, cancel := context.WithCancel(ctx)
	r.registerCancel(job.ID, cancel)
	defer r.unregisterCancel(job.ID)

	job.Status = store.StatusDownloading
	job.StatusDetail = "正在断点续传下载结果文件..."
	_ = r.store.Upsert(job)
	r.emitJob(*job)

	// 1. Download logs & exports
	_ = r.downloadLogsAndExports(dlCtx, *job)

	// 2. Download solved .mph with resumable chunked SFTP & exact byte verification
	localSolvedPath := filepath.Join(job.LocalJobDir, filepath.Base(job.RemoteOutputPath))
	dlSize, err := r.sshMgr.DownloadFileResumable(dlCtx, job.ID, job.RemoteOutputPath, localSolvedPath, func(p sshclient.TransferProgress) {
		if r.cb.OnTransferProgress != nil {
			r.cb.OnTransferProgress(p)
		}
	})
	if err != nil {
		job.Status = store.StatusCompletedPending
		if dlCtx.Err() != nil {
			job.StatusDetail = "回传已暂停（已保留断点，可随时继续）"
		} else {
			job.StatusDetail = "回传中断：" + err.Error()
		}
		_ = r.store.Upsert(job)
		r.emitJob(*job)
		return err
	}

	job.OutputFileBytes = dlSize

	// 3. Clean remote according to policy
	if cleanRemoteAfter {
		if err := r.cleanRemoteLargeFiles(ctx, job.RemoteJobDir); err != nil {
			job.Status = store.StatusCompletedKept
			job.StatusDetail = "结果已回传并校验，但清理远程目录失败：" + err.Error()
			_ = r.store.Upsert(job)
			r.emitJob(*job)
			return err
		}
		job.CleanedRemote = true
		job.RemoteDiskBytes = 0
		job.Status = store.StatusCompletedCleaned
		job.StatusDetail = "已校验回传本地，工作站空间已自动释放"
		_ = r.store.Upsert(job)
		r.emitJob(*job)
		r.notify("COMSOL 求解并回传完成", fmt.Sprintf("%s 已完整回传至本地并释放工作站空间。", job.ModelName))
	} else {
		_ = r.cleanRemoteTempOnly(ctx, job.RemoteJobDir)
		job.Status = store.StatusCompletedKept
		job.StatusDetail = "结果已校验回传（远程大文件仍保留，请注意及时清理）"
		_ = r.store.Upsert(job)
		r.emitJob(*job)
		r.notify("COMSOL 结果回传完成", fmt.Sprintf("%s 已回传至本地（远程文件暂未删除）。", job.ModelName))
	}
	return nil
}

// CleanRemoteJob explicitly frees workstation disk space for a job.
func (r *Runner) CleanRemoteJob(ctx context.Context, jobID string) error {
	job, err := r.store.Get(jobID)
	if err != nil {
		return err
	}
	prof, ok := r.cfgMgr.ActiveProfile()
	if !ok {
		return fmt.Errorf("未配置服务器")
	}
	if _, err := r.sshMgr.EnsureConnected(ctx, prof); err != nil {
		return err
	}
	if job.Status == store.StatusRunning {
		return fmt.Errorf("任务仍在运行中，请先停止计算后再清理")
	}

	// Ensure logs are saved locally before removing remote files
	_ = r.downloadLogsAndExports(ctx, *job)
	if err := r.cleanRemoteLargeFiles(ctx, job.RemoteJobDir); err != nil {
		return err
	}
	job.CleanedRemote = true
	job.RemoteDiskBytes = 0
	if job.Status == store.StatusCompletedKept || job.Status == store.StatusCompletedPending {
		job.Status = store.StatusCompletedCleaned
		job.StatusDetail = "已清理工作站远程文件"
	}
	_ = r.store.Upsert(job)
	r.emitJob(*job)
	return nil
}

// StopJob writes cancel.flag, requests graceful stop / terminates remote PID tree, pulls logs, and cleans temp files.
func (r *Runner) StopJob(ctx context.Context, jobID string) error {
	job, err := r.store.Get(jobID)
	if err != nil {
		return err
	}
	if job.Status == store.StatusUploading || job.Status == store.StatusDownloading {
		r.CancelActiveTransfer(jobID)
		return nil
	}

	prof, ok := r.cfgMgr.ActiveProfile()
	if !ok {
		return fmt.Errorf("未配置服务器")
	}
	if _, err := r.sshMgr.EnsureConnected(ctx, prof); err != nil {
		return err
	}

	// 1. Drop cancel.flag so runner.ps1 will not start any subsequent study step
	_ = r.sshMgr.WriteTextFile(ctx, job.RemoteJobDir+`\cancel.flag`, "stopped by user", false)

	// 2. Kill tracked COMSOL & wrapper PIDs cleanly via PowerShell
	stopScript := fmt.Sprintf(`
$dir = %s
$jpath = Join-Path $dir "job.json"
$pids = @()
if (Test-Path -LiteralPath $jpath) {
  try {
    $obj = Get-Content -LiteralPath $jpath -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($obj.pid -and [int]$obj.pid -gt 0) { $pids += [int]$obj.pid }
    if ($obj.wrapperPid -and [int]$obj.wrapperPid -gt 0) { $pids += [int]$obj.wrapperPid }
  } catch {}
}
foreach ($p in ($pids | Select-Object -Unique)) {
  try {
    & taskkill /PID $p /T /F 2>$null | Out-Null
  } catch {}
}
`, psQuote(job.RemoteJobDir))

	_, _, _ = r.sshMgr.RunPowerShell(ctx, stopScript)

	// Update local record immediately & pull logs
	job.Status = store.StatusStopped
	job.StatusDetail = "已手动中止求解，正在回收日志并清理临时目录"
	job.FinishedAt = time.Now().Format(time.RFC3339)
	_ = r.store.Upsert(job)
	r.emitJob(*job)

	go r.pullLogsAndCleanTemp(*job)
	return nil
}

// ReadLogChunk fetches incremental bytes from remote solve.log (or local archived log if cleaned).
func (r *Runner) ReadLogChunk(ctx context.Context, jobID string, offset int64) (*sshclient.LogChunk, error) {
	job, err := r.store.Get(jobID)
	if err != nil {
		return nil, err
	}

	const logChunkBytes = 512 * 1024

	// Prefer remote SFTP incremental read when connected and not yet cleaned
	if r.sshMgr.IsConnected() && !job.CleanedRemote && job.RemoteJobDir != "" {
		chunk, err := r.sshMgr.ReadFileOffset(ctx, job.RemoteJobDir+`\logs\solve.log`, offset, logChunkBytes)
		if err == nil && chunk.Exists {
			return chunk, nil
		}
		// Fallback to stderr.log if solve.log hasn't been created yet
		if err == nil && !chunk.Exists {
			if errChunk, err2 := r.sshMgr.ReadFileOffset(ctx, job.RemoteJobDir+`\logs\stderr.log`, offset, logChunkBytes); err2 == nil && errChunk.Exists {
				return errChunk, nil
			}
		}
	}

	// Local fallback (always works for archived / offline history!)
	localLog := filepath.Join(job.LocalJobDir, "logs", "solve.log")
	return readLocalFileOffset(localLog, offset, logChunkBytes)
}

func readLocalFileOffset(path string, offset int64, maxBytes int) (*sshclient.LogChunk, error) {
	st, err := os.Stat(path)
	if err != nil {
		return &sshclient.LogChunk{Exists: false}, nil
	}
	total := st.Size()
	if offset < 0 || offset > total {
		offset = 0
	}
	if offset == total {
		return &sshclient.LogChunk{Content: "", NextOffset: total, TotalSize: total, Exists: true}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, 0); err != nil {
		return nil, err
	}
	toRead := int64(maxBytes)
	if total-offset < toRead {
		toRead = total - offset
	}
	buf := make([]byte, toRead)
	n, _ := f.Read(buf)
	return &sshclient.LogChunk{
		Content:    string(buf[:n]),
		NextOffset: offset + int64(n),
		TotalSize:  total,
		Exists:     true,
	}, nil
}

func (r *Runner) downloadLogsAndExports(ctx context.Context, job store.Job) error {
	_ = os.MkdirAll(filepath.Join(job.LocalJobDir, "logs"), 0o755)
	_, _ = r.sshMgr.DownloadSmallFile(ctx, job.RemoteJobDir+`\job.json`, filepath.Join(job.LocalJobDir, "job.json"))
	_, _ = r.sshMgr.DownloadSmallFile(ctx, job.RemoteJobDir+`\logs\solve.log`, filepath.Join(job.LocalJobDir, "logs", "solve.log"))
	_, _ = r.sshMgr.DownloadSmallFile(ctx, job.RemoteJobDir+`\logs\stderr.log`, filepath.Join(job.LocalJobDir, "logs", "stderr.log"))

	// Also download any exported lightweight files (CSV, TXT, PNG, etc.) from exports\
	expFiles, _ := r.sshMgr.ListRemoteFiles(ctx, job.RemoteJobDir+`\exports`)
	if len(expFiles) > 0 {
		_ = os.MkdirAll(filepath.Join(job.LocalJobDir, "exports"), 0o755)
		for _, name := range expFiles {
			_, _ = r.sshMgr.DownloadSmallFile(ctx, job.RemoteJobDir+`\exports\`+name, filepath.Join(job.LocalJobDir, "exports", name))
		}
	}
	return nil
}

func (r *Runner) cleanRemoteTempOnly(ctx context.Context, remoteJobDir string) error {
	script := fmt.Sprintf(`
$dir = %s
foreach ($sub in @("tmp", "rec")) {
  $p = Join-Path $dir $sub
  if (Test-Path -LiteralPath $p) {
    Remove-Item -LiteralPath $p -Recurse -Force -ErrorAction SilentlyContinue
  }
}
`, psQuote(remoteJobDir))
	_, _, err := r.sshMgr.RunPowerShell(ctx, script)
	return err
}

func (r *Runner) cleanRemoteLargeFiles(ctx context.Context, remoteJobDir string) error {
	// Logs, exports, and solved .mph are already saved locally (or upload was cancelled);
	// remove the entire isolated remote job directory to leave 0.00 GB and zero empty folders.
	script := fmt.Sprintf(`
$dir = %s
if (Test-Path -LiteralPath $dir) {
  Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue
}
`, psQuote(remoteJobDir))
	_, _, err := r.sshMgr.RunPowerShell(ctx, script)
	return err
}

func (r *Runner) emitJob(j store.Job) {
	if r.cb.OnJobUpdated != nil {
		r.cb.OnJobUpdated(j)
	}
}

func (r *Runner) notify(title, msg string) {
	if r.cb.OnNotify != nil {
		r.cb.OnNotify(title, msg)
	}
}

// generateRunnerPS1 creates a self-contained PowerShell script executed detached on the workstation.
func generateRunnerPS1(prof config.ServerProfile, job *store.Job, customTmpDir string) string {
	tmpDir := job.RemoteJobDir + `\tmp`
	if strings.TrimSpace(customTmpDir) != "" {
		tmpDir = strings.TrimSpace(customTmpDir)
	}
	recDir := job.RemoteJobDir + `\rec`
	logFile := job.RemoteJobDir + `\logs\solve.log`
	stderrFile := job.RemoteJobDir + `\logs\stderr.log`
	jobJsonFile := job.RemoteJobDir + `\job.json`
	cancelFlag := job.RemoteJobDir + `\cancel.flag`

	// Build step list for PowerShell
	type psStep struct {
		Tag    string
		Name   string
		In     string
		Out    string
		Remove string // intermediate file to clean up after this step finishes
	}
	var steps []psStep
	if len(job.Studies) == 0 {
		steps = append(steps, psStep{
			Tag:  "",
			Name: "默认全部研究",
			In:   job.RemoteInputPath,
			Out:  job.RemoteOutputPath,
		})
	} else {
		curIn := job.RemoteInputPath
		prevTemp := ""
		for i, st := range job.Studies {
			curOut := job.RemoteOutputPath
			if i < len(job.Studies)-1 {
				curOut = fmt.Sprintf(`%s\_step%d_%s.mph`, job.RemoteJobDir, i+1, sanitizeName(st.Tag, "std"))
			}
			steps = append(steps, psStep{
				Tag:    st.Tag,
				Name:   st.Name,
				In:     curIn,
				Out:    curOut,
				Remove: prevTemp,
			})
			if i < len(job.Studies)-1 {
				prevTemp = curOut
			} else {
				prevTemp = ""
			}
			curIn = curOut
		}
	}

	var stepDefs []string
	for _, s := range steps {
		stepDefs = append(stepDefs, fmt.Sprintf(
			"  @{ tag=%s; name=%s; in=%s; out=%s; removeAfter=%s }",
			psQuote(s.Tag), psQuote(s.Name), psQuote(s.In), psQuote(s.Out), psQuote(s.Remove),
		))
	}

	extraTokens := splitShellArgs(job.ExtraArgs)
	var extraPS []string
	for _, tok := range extraTokens {
		extraPS = append(extraPS, psQuote(tok))
	}
	extraArray := "@(" + strings.Join(extraPS, ", ") + ")"

	return fmt.Sprintf(`$ErrorActionPreference = 'Continue'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8
$utf8NoBom = New-Object System.Text.UTF8Encoding($false)

$jobId       = %s
$modelName   = %s
$jobDir      = %s
$comsolBatch = %s
$tmpDir      = %s
$recDir      = %s
$logFile     = %s
$stderrFile  = %s
$jobJsonFile = %s
$cancelFlag  = %s
$np          = %d
$extraArgs   = %s
$webhookUrl  = %s

$steps = @(
%s
)

function Write-JobState($status, $comsolPid, $exitCode, $curStudy, $idx, $total, $msg) {
  $outSize = [int64]0
  $finalOut = %s
  if (Test-Path -LiteralPath $finalOut) {
    $outSize = (Get-Item -LiteralPath $finalOut -ErrorAction SilentlyContinue).Length
  }
  $payload = [ordered]@{
    jobId = $jobId
    status = $status
    pid = [int]$comsolPid
    wrapperPid = [int]$PID
    exitCode = [int]$exitCode
    currentStudy = $curStudy
    studyIndex = [int]$idx
    studyTotal = [int]$total
    outputSizeBytes = [int64]$outSize
    startedAt = $script:startedAt
    finishedAt = if ($status -in @("completed","failed","stopped")) { (Get-Date).ToString("o") } else { "" }
    message = $msg
  } | ConvertTo-Json -Depth 4
  [System.IO.File]::WriteAllText($jobJsonFile, $payload, $utf8NoBom)
}

function Append-Log($text) {
  [System.IO.File]::AppendAllText($logFile, ($text + [Environment]::NewLine), $utf8NoBom)
}

function Send-Webhook($title, $body) {
  if (-not $webhookUrl) { return }
  try {
    $nl = [Environment]::NewLine
    $full = $title + $nl + $body
    $msg = @{ msg_type = "text"; content = @{ text = $full }; msgtype = "text"; text = @{ content = $full } } | ConvertTo-Json -Depth 4
    Invoke-RestMethod -Uri $webhookUrl -Method Post -ContentType "application/json; charset=utf-8" -Body ([System.Text.Encoding]::UTF8.GetBytes($msg)) -TimeoutSec 10 | Out-Null
  } catch {}
}

$script:startedAt = (Get-Date).ToString("o")
New-Item -ItemType Directory -Path $tmpDir -Force | Out-Null
New-Item -ItemType Directory -Path $recDir -Force | Out-Null
New-Item -ItemType Directory -Path (Split-Path $logFile) -Force | Out-Null

Append-Log "============================================================"
Append-Log "ComsolRemoteRunner Job $jobId | Model: $modelName"
Append-Log "Started: $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') | Cores: -np $np"
Append-Log "============================================================"

$totalSteps = $steps.Count
$finalExit = 0
$finalStatus = "completed"
$finalMsg = "求解成功"

for ($i = 0; $i -lt $totalSteps; $i++) {
  if (Test-Path -LiteralPath $cancelFlag) {
    $finalStatus = "stopped"
    $finalMsg = "用户已中止求解"
    Append-Log "[CANCELLED] Detected cancel.flag before step $($i+1)"
    break
  }

  $st = $steps[$i]
  $stepIdx = $i + 1
  $stepLabel = if ($st.tag) { "$($st.name) ($($st.tag))" } else { $st.name }
  $stepLog = Join-Path (Split-Path $logFile) ("step_" + $stepIdx + ".log")

  Append-Log ""
  Append-Log ">>> [步骤 $stepIdx/$totalSteps] 开始求解: $stepLabel"

  $argList = @(
    "-inputfile", $st.in,
    "-outputfile", $st.out
  )
  if ($st.tag) {
    $argList += @("-study", $st.tag)
  }
  $argList += @(
    "-np", "$np",
    "-3drend", "sw",
    "-tmpdir", $tmpDir,
    "-recoverydir", $recDir,
    "-batchlog", $stepLog
  )
  foreach ($ea in $extraArgs) {
    if ($ea) { $argList += $ea }
  }

  # Quote arguments safely for ProcessStartInfo
  $quotedArgs = ($argList | ForEach-Object {
    if ($_ -match '[\s"]') { '"' + ($_ -replace '"', '\"') + '"' } else { $_ }
  }) -join ' '

  $psi = New-Object System.Diagnostics.ProcessStartInfo
  $psi.FileName = $comsolBatch
  $psi.Arguments = $quotedArgs
  $psi.WorkingDirectory = $jobDir
  $psi.UseShellExecute = $false
  $psi.CreateNoWindow = $true
  $psi.RedirectStandardOutput = $true
  $psi.RedirectStandardError = $true

  $proc = New-Object System.Diagnostics.Process
  $proc.StartInfo = $psi

  try {
    [void]$proc.Start()
  } catch {
    $finalStatus = "failed"
    $finalExit = -1
    $finalMsg = "无法启动 comsolbatch.exe: $($_.Exception.Message)"
    Append-Log "[ERROR] $finalMsg"
    break
  }

  Write-JobState "running" $proc.Id 0 $stepLabel $stepIdx $totalSteps "正在求解 $stepLabel"

  # Stream stdout/stderr while mirroring stepLog incrementally into unified solve.log
  $stdOutTask = $proc.StandardOutput.ReadToEndAsync()
  $stdErrTask = $proc.StandardError.ReadToEndAsync()
  $logOffset = [int64]0

  while (-not $proc.HasExited) {
    Start-Sleep -Milliseconds 900
    if (Test-Path -LiteralPath $stepLog) {
      try {
        $fs = [System.IO.File]::Open($stepLog, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, [System.IO.FileShare]::ReadWrite)
        if ($fs.Length -gt $logOffset) {
          $fs.Seek($logOffset, [System.IO.SeekOrigin]::Begin) | Out-Null
          $buf = New-Object byte[] ($fs.Length - $logOffset)
          $read = $fs.Read($buf, 0, $buf.Length)
          if ($read -gt 0) {
            $chunk = [System.Text.Encoding]::UTF8.GetString($buf, 0, $read)
            [System.IO.File]::AppendAllText($logFile, $chunk, $utf8NoBom)
            $logOffset += $read
          }
        }
        $fs.Close()
      } catch {}
    }
  }

  $proc.WaitForExit()

  # Flush remaining bytes of stepLog
  if (Test-Path -LiteralPath $stepLog) {
    try {
      $fs = [System.IO.File]::Open($stepLog, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, [System.IO.FileShare]::ReadWrite)
      if ($fs.Length -gt $logOffset) {
        $fs.Seek($logOffset, [System.IO.SeekOrigin]::Begin) | Out-Null
        $buf = New-Object byte[] ($fs.Length - $logOffset)
        $read = $fs.Read($buf, 0, $buf.Length)
        if ($read -gt 0) {
          $chunk = [System.Text.Encoding]::UTF8.GetString($buf, 0, $read)
          [System.IO.File]::AppendAllText($logFile, $chunk, $utf8NoBom)
        }
      }
      $fs.Close()
    } catch {}
  }

  $outTxt = $stdOutTask.Result
  $errTxt = $stdErrTask.Result
  if ($errTxt) {
    [System.IO.File]::AppendAllText($stderrFile, $errTxt, $utf8NoBom)
    Append-Log $errTxt
  }
  if ($outTxt -and ($logOffset -eq 0)) {
    Append-Log $outTxt
  }

  $exitCode = $proc.ExitCode
  Append-Log "<<< [步骤 $stepIdx/$totalSteps] 结束，ExitCode = $exitCode"

  if (Test-Path -LiteralPath $cancelFlag) {
    $finalStatus = "stopped"
    $finalExit = $exitCode
    $finalMsg = "用户已中止求解"
    break
  }

  # COMSOL 6.3 comsolbatch.exe may return ExitCode=0 even on errors; check .status file, error banner, and output .mph
  $stepFailed = ($exitCode -ne 0)
  $failReason = "步骤 $stepLabel 求解失败（ExitCode=$exitCode）"

  $statusFile = $st.out + ".status"
  if (-not $stepFailed -and (Test-Path -LiteralPath $statusFile)) {
    $stTxt = (Get-Content -LiteralPath $statusFile -Raw -ErrorAction SilentlyContinue)
    if ($stTxt -and ($stTxt -match '(?i)error|fail|exception')) {
      $stepFailed = $true
      $failReason = "步骤 $stepLabel 求解报错（status: $($stTxt.Trim())）"
    }
  }
  if (-not $stepFailed -and (Test-Path -LiteralPath $stepLog)) {
    $logTxt = (Get-Content -LiteralPath $stepLog -Raw -Encoding UTF8 -ErrorAction SilentlyContinue)
    if ($logTxt -and ($logTxt -match '/\*{3,}\s*(错误|Error)\s*\*{3,}/')) {
      $stepFailed = $true
      $failReason = "步骤 $stepLabel 求解日志中检测到 COMSOL 错误"
    }
  }
  if (-not $stepFailed -and -not (Test-Path -LiteralPath $st.out)) {
    $stepFailed = $true
    $failReason = "步骤 $stepLabel 未生成输出模型文件"
  }

  if ($stepFailed) {
    $finalStatus = "failed"
    $finalExit = if ($exitCode -ne 0) { $exitCode } else { 1 }
    $finalMsg = $failReason
    break
  }

  # Clean intermediate step .mph file immediately to protect workstation disk space
  if ($st.removeAfter -and (Test-Path -LiteralPath $st.removeAfter)) {
    Remove-Item -LiteralPath $st.removeAfter -Force -ErrorAction SilentlyContinue
  }
}

# Always clean tmp directory upon completion/exit
if (Test-Path -LiteralPath $tmpDir) {
  Remove-Item -LiteralPath $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
}
if ($finalStatus -eq "completed" -and (Test-Path -LiteralPath $recDir)) {
  Remove-Item -LiteralPath $recDir -Recurse -Force -ErrorAction SilentlyContinue
}

Write-JobState $finalStatus 0 $finalExit "" $totalSteps $totalSteps $finalMsg
Append-Log "============================================================"
Append-Log "Finished: $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') | Status: $finalStatus | ExitCode: $finalExit"
Append-Log "============================================================"

if ($finalStatus -eq "completed") {
  $nl = [Environment]::NewLine
  Send-Webhook "COMSOL 求解完成" ("模型：" + $modelName + $nl + "状态：求解成功" + $nl + "请打开客户端回传结果。")
} elseif ($finalStatus -eq "failed") {
  $nl = [Environment]::NewLine
  Send-Webhook "COMSOL 求解失败" ("模型：" + $modelName + $nl + "状态：" + $finalMsg + $nl + "请打开客户端查看报错日志。")
}
`,
		psQuote(job.ID),
		psQuote(job.ModelName),
		psQuote(job.RemoteJobDir),
		psQuote(prof.ComsolBatchPath),
		psQuote(tmpDir),
		psQuote(recDir),
		psQuote(logFile),
		psQuote(stderrFile),
		psQuote(jobJsonFile),
		psQuote(cancelFlag),
		job.NP,
		extraArray,
		psQuote(prof.WebhookURL),
		strings.Join(stepDefs, ",\n"),
		psQuote(job.RemoteOutputPath),
	)
}

// splitShellArgs splits extra CLI arguments respecting double and single quotes.
func splitShellArgs(s string) []string {
	var args []string
	var cur strings.Builder
	var quote rune
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if cur.Len() > 0 {
				args = append(args, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		args = append(args, cur.String())
	}
	return args
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func extractTag(s, start, end string) string {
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
