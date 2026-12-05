package runner

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ComsolRemoteRunner/internal/config"
	"ComsolRemoteRunner/internal/sshclient"
	"ComsolRemoteRunner/internal/store"
)

func createTinyMockMph(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create mock mph: %v", err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	w1, _ := zw.Create("fileversion")
	_, _ = w1.Write([]byte("1979:COMSOL 6.3.0.290"))
	w2, _ := zw.Create("dmodel.xml")
	_, _ = w2.Write([]byte(`<model><Study tag="std1" name="研究 1"><StudyFeature op="Stationary" tag="stat" name="稳态"/></Study></model>`))
	if err := zw.Close(); err != nil {
		t.Fatalf("close mock mph: %v", err)
	}
}

func TestLiveRunnerEndToEndLifecycle(t *testing.T) {
	if os.Getenv("CRR_LIVE_TEST") != "1" {
		t.Skip("set CRR_LIVE_TEST=1 and CRR_LIVE_PASS to run live runner E2E test")
	}

	host := os.Getenv("CRR_LIVE_HOST")
	user := os.Getenv("CRR_LIVE_USER")
	pass := os.Getenv("CRR_LIVE_PASS")
	root := os.Getenv("CRR_LIVE_ROOT")
	if root == "" {
		root = config.DefaultRemoteRoot
	}
	if host == "" || user == "" || pass == "" {
		t.Skip("set CRR_LIVE_HOST, CRR_LIVE_USER, and CRR_LIVE_PASS to run live runner E2E test")
	}

	tmpDir := t.TempDir()
	cfgMgr, err := config.NewManager(tmpDir)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	cfg := cfgMgr.Get()
	cfg.Profiles[0].Host = host
	cfg.Profiles[0].Username = user
	cfg.Profiles[0].Password = pass
	cfg.Profiles[0].RemoteRoot = root
	if err := cfgMgr.Save(cfg); err != nil {
		t.Fatalf("Save config: %v", err)
	}

	st, err := store.Open(tmpDir)
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer st.Close()

	sshMgr := sshclient.NewManager()
	defer sshMgr.Disconnect()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	prof, _ := cfgMgr.ActiveProfile()
	if err := sshMgr.Connect(ctx, prof); err != nil {
		t.Fatalf("SSH Connect: %v", err)
	}

	// Clean any prior E2E test artifact and ensure our test user folder is removed afterwards
	cleanCmd := `Get-ChildItem -LiteralPath ` + psQuote(root) + ` -Directory -Filter 'e2e_*' -ErrorAction SilentlyContinue | Remove-Item -Recurse -Force -ErrorAction SilentlyContinue`
	_, _, _ = sshMgr.RunPowerShell(context.Background(), cleanCmd)
	defer func() {
		_, _, _ = sshMgr.RunPowerShell(context.Background(), cleanCmd)
	}()

	r := New(cfgMgr, sshMgr, st, Callbacks{})

	mockMph := filepath.Join(tmpDir, "测试算例.mph")
	createTinyMockMph(t, mockMph)
	localOut := filepath.Join(tmpDir, "out")

	job, err := r.SubmitJob(ctx, SubmitRequest{
		LocalMphPath:   mockMph,
		UserName:       "_e2e_测试用户",
		Note:           "E2E验证",
		Studies:        []store.SelectedStudy{{Tag: "std1", Name: "研究 1"}},
		NP:             4,
		LocalOutputDir: localOut,
		TransferMode:   store.TransferDownloadAndClean,
	})
	if err != nil {
		t.Fatalf("SubmitJob failed: %v", err)
	}
	t.Logf("Submitted job %s -> remote %s (launcher pid=%d)", job.ID, job.RemoteJobDir, job.RemotePID)

	// Poll until detached runner.ps1 + comsolbatch.exe finishes (mock mph should fail cleanly within ~5-15s)
	var finalJob *store.Job
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		if _, err := r.SyncJobs(ctx); err != nil {
			t.Logf("SyncJobs warning: %v", err)
		}
		j, err := st.Get(job.ID)
		if err != nil {
			t.Fatalf("store.Get: %v", err)
		}
		t.Logf("Poll status=%s detail=%q exit=%d summary_len=%d", j.Status, j.StatusDetail, j.ExitCode, len(j.ErrorSummary))
		if j.Status == store.StatusFailed && j.ErrorSummary != "" {
			finalJob = j
			break
		}
	}

	if finalJob == nil {
		// Inspect remote state for diagnosis
		diagOut, diagErr, _ := sshMgr.RunPowerShell(context.Background(), `
			$dir = `+psQuote(job.RemoteJobDir)+`
			Get-ChildItem -LiteralPath $dir -Recurse -ErrorAction SilentlyContinue | Select-Object FullName, Length | Format-Table -AutoSize | Out-String
			$r = Join-Path $dir 'runner.ps1'
			$errs = $null
			[void][System.Management.Automation.Language.Parser]::ParseFile($r, [ref]$null, [ref]$errs)
			if ($errs) { $errs | ForEach-Object { Write-Output ("PARSE_ERR: " + $_.ToString()) } } else { Write-Output "PARSE_OK" }
			$jpath = Join-Path $dir 'job.json'
			if (Test-Path -LiteralPath $jpath) { Write-Output ("JOB_JSON: " + (Get-Content -LiteralPath $jpath -Raw -Encoding UTF8)) }
			Get-Process -Id `+fmt.Sprintf("%d", job.RemotePID)+` -ErrorAction SilentlyContinue | Out-String
		`)
		chunk, _ := r.ReadLogChunk(ctx, job.ID, 0)
		t.Fatalf("timed out waiting for job failure + error summary; log chunk=%+v\nDIAG_OUT:\n%s\nDIAG_ERR:\n%s", chunk, diagOut, diagErr)
	}

	t.Logf("Auto-extracted error summary:\n%s", finalJob.ErrorSummary)

	// Verify solve.log was auto-retrieved locally
	localLog := filepath.Join(finalJob.LocalJobDir, "logs", "solve.log")
	logBytes, err := os.ReadFile(localLog)
	if err != nil || len(logBytes) == 0 {
		t.Fatalf("expected non-empty local solve.log at %s, err=%v", localLog, err)
	}
	t.Logf("Local solve.log retrieved (%d bytes)", len(logBytes))

	// Verify CleanRemoteJob works cleanly
	if err := r.CleanRemoteJob(ctx, job.ID); err != nil {
		t.Fatalf("CleanRemoteJob failed: %v", err)
	}
}
