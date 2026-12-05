package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ComsolRemoteRunner/internal/config"
	"ComsolRemoteRunner/internal/mph"
	"ComsolRemoteRunner/internal/runner"
	"ComsolRemoteRunner/internal/sshclient"
	"ComsolRemoteRunner/internal/store"
	"ComsolRemoteRunner/internal/tray"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// MphInspectResult combines locally parsed .mph metadata with workstation version compatibility.
type MphInspectResult struct {
	Metadata     *mph.ModelMetadata `json:"metadata"`
	VersionCheck mph.VersionCheck   `json:"versionCheck"`
}

// App is the main Wails-bound backend controller.
type App struct {
	ctx      context.Context
	cfgMgr   *config.Manager
	store    *store.Store
	sshMgr   *sshclient.Manager
	runner   *runner.Runner
	trayMgr  *tray.Manager

	envMu    sync.RWMutex
	lastEnv  *sshclient.EnvironmentReport

	telemMu      sync.Mutex
	telemCancel  context.CancelFunc
	telemEnabled bool
	windowHidden atomic.Bool

	stopPoll chan struct{}
	quitting atomic.Bool
}

// NewApp creates a new App instance.
func NewApp() *App {
	return &App{
		sshMgr:       sshclient.NewManager(),
		stopPoll:     make(chan struct{}),
		telemEnabled: false, // Activated only while viewing Workstation tab
	}
}

func (a *App) onSecondInstanceLaunch(data options.SecondInstanceData) {
	a.windowHidden.Store(false)
	if a.ctx != nil {
		runtime.WindowShow(a.ctx)
		runtime.WindowUnminimise(a.ctx)
		for _, arg := range data.Args {
			if strings.EqualFold(filepath.Ext(arg), ".mph") {
				runtime.EventsEmit(a.ctx, "file:open-arg", arg)
				break
			}
		}
	}
	a.ensureTelemetryState()
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	cfgMgr, err := config.NewManager("")
	if err != nil {
		runtime.LogErrorf(ctx, "init config manager failed: %v", err)
		return
	}
	a.cfgMgr = cfgMgr

	st, err := store.Open(cfgMgr.DataDir())
	if err != nil {
		runtime.LogErrorf(ctx, "open sqlite store failed: %v", err)
		return
	}
	a.store = st

	a.runner = runner.New(cfgMgr, a.sshMgr, st, runner.Callbacks{
		OnJobUpdated: func(job store.Job) {
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "job:updated", job)
			}
		},
		OnTransferProgress: func(p sshclient.TransferProgress) {
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "transfer:progress", p)
			}
		},
		OnNotify: func(title, message string) {
			if a.trayMgr != nil {
				a.trayMgr.Notify(title, message)
			}
		},
	})

	a.trayMgr = tray.Start("ComsolRemoteRunner — COMSOL 远程求解助手", func() {
		a.windowHidden.Store(false)
		if a.ctx != nil {
			runtime.WindowShow(a.ctx)
			runtime.WindowUnminimise(a.ctx)
		}
		a.ensureTelemetryState()
	}, func() {
		a.QuitApp()
	})

	// Auto-connect on startup if credentials are already saved
	go a.autoConnectAndPoll()
}

func (a *App) beforeClose(ctx context.Context) bool {
	if a.quitting.Load() {
		return false
	}
	if a.cfgMgr != nil && a.cfgMgr.Get().MinimizeToTray {
		a.windowHidden.Store(true)
		a.stopTelemetry()
		runtime.WindowHide(ctx)
		if a.trayMgr != nil {
			a.trayMgr.Notify("ComsolRemoteRunner 已最小化到托盘", "后台继续监控远程求解与自动回传，实时 CPU 监控已自动暂停以零占用运行。")
		}
		return true // Prevent exit; keep minimized in tray
	}
	return false
}

func (a *App) shutdown(ctx context.Context) {
	a.stopTelemetry()
	select {
	case <-a.stopPoll:
	default:
		close(a.stopPoll)
	}
	if a.trayMgr != nil {
		a.trayMgr.Stop()
	}
	if a.sshMgr != nil {
		a.sshMgr.Disconnect()
	}
	if a.store != nil {
		_ = a.store.Close()
	}
}

// QuitApp exits the application completely (bypassing minimize-to-tray).
func (a *App) QuitApp() {
	a.quitting.Store(true)
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

func (a *App) autoConnectAndPoll() {
	// Wait briefly for WebView frontend to finish binding listeners
	time.Sleep(500 * time.Millisecond)

	if a.cfgMgr != nil && a.cfgMgr.Get().AutoConnectOnStart {
		if prof, ok := a.cfgMgr.ActiveProfile(); ok {
			hasCred := prof.Password != "" || (prof.AuthMethod == "privateKey" && prof.PrivateKeyPath != "")
			if prof.Host != "" && hasCred {
				if env, err := a.ConnectActive(); err == nil && env != nil {
					if a.ctx != nil {
						runtime.EventsEmit(a.ctx, "env:updated", env)
					}
					if jobs, err := a.SyncJobs(); err == nil && a.ctx != nil {
						runtime.EventsEmit(a.ctx, "jobs:synced", jobs)
					}
				}
			}
		}
	}

	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-a.stopPoll:
			return
		case <-ticker.C:
			if a.sshMgr != nil && a.sshMgr.IsConnected() && a.runner != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				_, _ = a.runner.SyncJobs(ctx)
				cancel()
			}
		}
	}
}

// --- Configuration & Server Connection ---

func (a *App) GetConfig() config.AppConfig {
	if a.cfgMgr == nil {
		return config.DefaultConfig()
	}
	return a.cfgMgr.Get()
}

func (a *App) SaveConfig(cfg config.AppConfig) error {
	if a.cfgMgr == nil {
		return fmt.Errorf("配置管理器未初始化")
	}
	return a.cfgMgr.Save(cfg)
}

func (a *App) UpdateTheme(theme string) error {
	if a.cfgMgr == nil {
		return nil
	}
	return a.cfgMgr.UpdatePreferences("", "", theme, "", nil)
}

func (a *App) UpdateMinimizeToTray(enabled bool) error {
	if a.cfgMgr == nil {
		return nil
	}
	return a.cfgMgr.UpdatePreferences("", "", "", "", &enabled)
}

func (a *App) TestAndConnect(profile config.ServerProfile) (*sshclient.EnvironmentReport, error) {
	timeout := time.Duration(profile.TimeoutSec+15) * time.Second
	if timeout < 25*time.Second {
		timeout = 25 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if err := a.sshMgr.Connect(ctx, profile); err != nil {
		a.setEnv(nil)
		return nil, err
	}
	env, err := a.sshMgr.CheckEnvironment(ctx, profile)
	if err != nil {
		return nil, err
	}
	a.setEnv(env)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "env:updated", env)
	}
	a.ensureTelemetryState()
	go func() {
		sCtx, sCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer sCancel()
		if jobs, err := a.runner.SyncJobs(sCtx); err == nil && a.ctx != nil {
			runtime.EventsEmit(a.ctx, "jobs:synced", jobs)
		}
	}()
	return env, nil
}

func (a *App) ConnectActive() (*sshclient.EnvironmentReport, error) {
	if a.cfgMgr == nil {
		return nil, fmt.Errorf("配置尚未初始化")
	}
	prof, ok := a.cfgMgr.ActiveProfile()
	if !ok {
		return nil, fmt.Errorf("未找到服务器配置")
	}
	return a.TestAndConnect(prof)
}

func (a *App) RefreshEnvironment() (*sshclient.EnvironmentReport, error) {
	if a.cfgMgr == nil {
		return nil, fmt.Errorf("配置尚未初始化")
	}
	prof, ok := a.cfgMgr.ActiveProfile()
	if !ok {
		return nil, fmt.Errorf("未找到服务器配置")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := a.sshMgr.EnsureConnected(ctx, prof); err != nil {
		a.setEnv(nil)
		return nil, err
	}
	env, err := a.sshMgr.CheckEnvironment(ctx, prof)
	if err != nil {
		return nil, err
	}
	a.setEnv(env)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "env:updated", env)
	}
	a.ensureTelemetryState()
	return env, nil
}

func (a *App) GetCachedEnvironment() *sshclient.EnvironmentReport {
	a.envMu.RLock()
	defer a.envMu.RUnlock()
	if a.lastEnv == nil {
		return nil
	}
	cp := *a.lastEnv
	cp.Connected = a.sshMgr != nil && a.sshMgr.IsConnected()
	return &cp
}

func (a *App) Disconnect() {
	a.stopTelemetry()
	if a.sshMgr != nil {
		a.sshMgr.Disconnect()
	}
	a.setEnv(nil)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "env:updated", nil)
	}
}

// SetTelemetryEnabled toggles the lightweight 3s live workstation CPU/RAM heartbeat stream.
func (a *App) SetTelemetryEnabled(enabled bool) {
	a.telemMu.Lock()
	a.telemEnabled = enabled
	a.telemMu.Unlock()
	a.ensureTelemetryState()
}

func (a *App) stopTelemetry() {
	a.telemMu.Lock()
	if a.telemCancel != nil {
		a.telemCancel()
		a.telemCancel = nil
	}
	a.telemMu.Unlock()
}

func (a *App) ensureTelemetryState() {
	a.telemMu.Lock()
	wantRun := a.telemEnabled && !a.windowHidden.Load() && a.sshMgr != nil && a.sshMgr.IsConnected()
	alreadyRunning := a.telemCancel != nil
	if !wantRun {
		if a.telemCancel != nil {
			a.telemCancel()
			a.telemCancel = nil
		}
		a.telemMu.Unlock()
		return
	}
	if alreadyRunning {
		a.telemMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.telemCancel = cancel
	a.telemMu.Unlock()

	go func() {
		defer func() {
			a.telemMu.Lock()
			if a.telemCancel != nil {
				// Clear only if still our context
				select {
				case <-ctx.Done():
					a.telemCancel = nil
				default:
					a.telemCancel = nil
				}
			}
			a.telemMu.Unlock()
		}()

		env := a.GetCachedEnvironment()
		physCores := 48
		remoteRoot := config.DefaultRemoteRoot
		if env != nil {
			if env.PhysicalCores > 0 {
				physCores = env.PhysicalCores
			}
			if env.RemoteRoot != "" {
				remoteRoot = env.RemoteRoot
			}
		}

		_ = a.sshMgr.StreamTelemetry(ctx, physCores, remoteRoot, 3, func(sample sshclient.TelemetrySample) {
			// Merge lightweight sample into cached EnvironmentReport
			a.envMu.Lock()
			if a.lastEnv != nil {
				a.lastEnv.CheckedAt = sample.Timestamp
				a.lastEnv.CPULoadPct = sample.CPULoadPct
				a.lastEnv.TotalMemGB = sample.TotalMemGB
				a.lastEnv.FreeMemGB = sample.FreeMemGB
				a.lastEnv.UsedMemPct = sample.UsedMemPct
				a.lastEnv.TargetDriveFree = sample.TargetDriveFree
				a.lastEnv.TargetDiskLevel = sample.TargetDiskLevel
				a.lastEnv.RecommendedNP = sample.RecommendedNP
				a.lastEnv.ActiveSolvers = sample.ActiveSolvers
				if !a.lastEnv.ComsolOK || sample.TargetDiskLevel == "danger" {
					a.lastEnv.OverallStatus = "danger"
				} else if sample.TargetDiskLevel == "warn" || len(sample.ActiveSolvers) > 0 {
					a.lastEnv.OverallStatus = "warn"
				} else {
					a.lastEnv.OverallStatus = "ok"
				}
			}
			a.envMu.Unlock()

			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "telemetry:tick", sample)
			}
		})
	}()
}

func (a *App) setEnv(env *sshclient.EnvironmentReport) {
	a.envMu.Lock()
	a.lastEnv = env
	a.envMu.Unlock()
}

// --- Local .mph Inspection & Native Dialogs ---

func (a *App) InspectMphFile(filePath string) (*MphInspectResult, error) {
	meta, err := mph.ParseFile(filePath)
	if err != nil {
		return nil, err
	}
	serverVer := ""
	if env := a.GetCachedEnvironment(); env != nil {
		serverVer = env.ComsolVersion
	}
	vc := mph.CheckVersionCompatibility(meta.ComsolVersion, serverVer)
	return &MphInspectResult{
		Metadata:     meta,
		VersionCheck: vc,
	}, nil
}

func (a *App) PickMphFile() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择 COMSOL 模型文件 (.mph)",
		Filters: []runtime.FileFilter{
			{DisplayName: "COMSOL 模型 (*.mph)", Pattern: "*.mph"},
			{DisplayName: "所有文件 (*.*)", Pattern: "*.*"},
		},
	})
}

func existingDirOrParent(dir string) string {
	cur := strings.TrimSpace(dir)
	for cur != "" {
		if st, err := os.Stat(cur); err == nil && st.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return ""
}

func (a *App) PickOutputDirectory() (string, error) {
	defaultDir := ""
	if a.cfgMgr != nil {
		defaultDir = existingDirOrParent(a.cfgMgr.Get().LastLocalOutputDir)
	}
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "选择本地结果保存目录",
		DefaultDirectory: defaultDir,
	})
}

func (a *App) PickPrivateKeyFile() (string, error) {
	home, _ := os.UserHomeDir()
	sshDir := existingDirOrParent(filepath.Join(home, ".ssh"))
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "选择 SSH 私钥文件",
		DefaultDirectory: sshDir,
	})
}

func (a *App) OpenLocalFolder(dirPath string) error {
	if strings.TrimSpace(dirPath) == "" {
		return fmt.Errorf("本地目录路径为空")
	}
	target := dirPath
	if _, err := os.Stat(target); os.IsNotExist(err) {
		parent := filepath.Dir(target)
		if _, err2 := os.Stat(parent); err2 == nil {
			target = parent
		} else {
			return fmt.Errorf("目录尚不存在: %s", dirPath)
		}
	}
	return exec.Command("explorer.exe", target).Start()
}

// PreSubmitCheck runs a fast (<0.5s) multi-user collision check for disk space & CPU before upload.
func (a *App) PreSubmitCheck(modelSizeBytes int64, requestedNP int) (*sshclient.PreSubmitStatus, error) {
	if a.cfgMgr == nil || a.sshMgr == nil || !a.sshMgr.IsConnected() {
		return &sshclient.PreSubmitStatus{OK: true, Warnings: []string{}}, nil
	}
	prof, ok := a.cfgMgr.ActiveProfile()
	if !ok {
		return &sshclient.PreSubmitStatus{OK: true, Warnings: []string{}}, nil
	}
	physCores := 48
	if env := a.GetCachedEnvironment(); env != nil && env.PhysicalCores > 0 {
		physCores = env.PhysicalCores
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	return a.sshMgr.QuickPreSubmitCheck(ctx, physCores, prof.RemoteRoot, modelSizeBytes, requestedNP)
}

// --- Jobs & Remote Control ---

func (a *App) PreviewCommand(req runner.SubmitRequest) string {
	if a.runner == nil {
		return ""
	}
	return a.runner.BuildCommandPreview(req)
}

func (a *App) SubmitJob(req runner.SubmitRequest) (*store.Job, error) {
	if a.runner == nil {
		return nil, fmt.Errorf("任务执行引擎未初始化")
	}
	return a.runner.SubmitJob(context.Background(), req)
}

func (a *App) ListJobs() ([]store.Job, error) {
	if a.store == nil {
		return []store.Job{}, nil
	}
	return a.store.ListAll()
}

func (a *App) SyncJobs() ([]store.Job, error) {
	if a.runner == nil {
		return []store.Job{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return a.runner.SyncJobs(ctx)
}

func (a *App) DownloadJobResults(jobID string, cleanRemoteAfter bool) error {
	if a.runner == nil {
		return fmt.Errorf("任务执行引擎未初始化")
	}
	return a.runner.DownloadJobResults(context.Background(), jobID, cleanRemoteAfter)
}

func (a *App) CleanRemoteJob(jobID string) error {
	if a.runner == nil {
		return fmt.Errorf("任务执行引擎未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return a.runner.CleanRemoteJob(ctx, jobID)
}

func (a *App) StopJob(jobID string) error {
	if a.runner == nil {
		return fmt.Errorf("任务执行引擎未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return a.runner.StopJob(ctx, jobID)
}

func (a *App) CancelActiveTransfer(jobID string) {
	if a.runner != nil {
		a.runner.CancelActiveTransfer(jobID)
	}
}

func (a *App) DeleteJobRecord(jobID string) error {
	if a.store == nil {
		return nil
	}
	return a.store.Delete(jobID)
}

func (a *App) ReadJobLog(jobID string, offset int64) (*sshclient.LogChunk, error) {
	if a.runner == nil {
		return &sshclient.LogChunk{Exists: false}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return a.runner.ReadLogChunk(ctx, jobID, offset)
}
