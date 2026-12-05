package sshclient

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ComsolRemoteRunner/internal/config"
)

func TestLiveWorkstationCheckAndSFTP(t *testing.T) {
	if os.Getenv("CRR_LIVE_TEST") != "1" {
		t.Skip("set CRR_LIVE_TEST=1 and CRR_LIVE_PASS to run live workstation verification")
	}

	host := os.Getenv("CRR_LIVE_HOST")
	user := os.Getenv("CRR_LIVE_USER")
	pass := os.Getenv("CRR_LIVE_PASS")
	root := os.Getenv("CRR_LIVE_ROOT")
	if root == "" {
		root = config.DefaultRemoteRoot
	}
	if host == "" || user == "" || pass == "" {
		t.Skip("set CRR_LIVE_HOST, CRR_LIVE_USER, and CRR_LIVE_PASS to run live workstation verification")
	}

	prof := config.ServerProfile{
		ID:              "live-test",
		Name:            "Live Test",
		Host:            host,
		Port:            22,
		Username:        user,
		AuthMethod:      "password",
		Password:        pass,
		RemoteRoot:      root,
		ComsolBatchPath: config.DefaultComsolBatchPath,
		TimeoutSec:      15,
	}

	mgr := NewManager()
	defer mgr.Disconnect()

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	if err := mgr.Connect(ctx, prof); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}

	// 1. Verify workstation environment self-check
	report, err := mgr.CheckEnvironment(ctx, prof)
	if err != nil {
		t.Fatalf("CheckEnvironment failed: %v", err)
	}
	t.Logf("Env: host=%s cpu=%s (%dP/%dL load=%.1f%%) mem=%.1f/%.1fGB comsol=%v(%s) lic=%v targetFree=%.1fGB(%s) recNP=%d solvers=%d folders=%d",
		report.Hostname, report.CPUName, report.PhysicalCores, report.LogicalCores, report.CPULoadPct,
		report.FreeMemGB, report.TotalMemGB, report.ComsolOK, report.ComsolVersion, report.LicenseOK,
		report.TargetDriveFree, report.TargetDiskLevel, report.RecommendedNP, len(report.ActiveSolvers), len(report.RootFolders))

	if !report.ComsolOK || report.ComsolVersion == "" {
		t.Errorf("expected COMSOL OK on workstation, got ok=%v ver=%q", report.ComsolOK, report.ComsolVersion)
	}
	if report.PhysicalCores <= 0 || report.TotalMemGB <= 0 {
		t.Errorf("expected positive CPU/RAM stats, got cores=%d mem=%.1f", report.PhysicalCores, report.TotalMemGB)
	}
	if len(report.Disks) == 0 {
		t.Errorf("expected at least 1 disk")
	}

	// 2. Verify SFTP write (Chinese filename), byte-offset tailing, resumable upload/download, and full cleanup
	remoteTestDir := root + `\_crr_selftest`
	defer func() {
		_, _, _ = mgr.RunPowerShell(context.Background(), `Remove-Item -LiteralPath `+psQuote(remoteTestDir)+` -Recurse -Force -ErrorAction SilentlyContinue`)
	}()

	tmpLocal := t.TempDir()
	srcFile := filepath.Join(tmpLocal, "测试模型.bin")
	payload := make([]byte, 512*1024) // 512 KB
	for i := range payload {
		payload[i] = byte((i*31 + 7) % 251)
	}
	if err := os.WriteFile(srcFile, payload, 0o644); err != nil {
		t.Fatalf("write local payload: %v", err)
	}

	remoteBin := remoteTestDir + `\测试模型.bin`
	if err := mgr.UploadFileResumable(ctx, "test-job", srcFile, remoteBin, nil); err != nil {
		t.Fatalf("UploadFileResumable failed: %v", err)
	}

	dstFile := filepath.Join(tmpLocal, "回传模型.bin")
	dlBytes, err := mgr.DownloadFileResumable(ctx, "test-job", remoteBin, dstFile, nil)
	if err != nil {
		t.Fatalf("DownloadFileResumable failed: %v", err)
	}
	if dlBytes != int64(len(payload)) {
		t.Fatalf("downloaded bytes=%d, want %d", dlBytes, len(payload))
	}

	// Verify incremental log reading
	remoteLog := remoteTestDir + `\logs\solve.log`
	if err := mgr.WriteTextFile(ctx, remoteLog, "line1: 开始求解\nline2: Step 1 OK\n", false); err != nil {
		t.Fatalf("WriteTextFile failed: %v", err)
	}
	chunk1, err := mgr.ReadFileOffset(ctx, remoteLog, 0, 10)
	if err != nil || !chunk1.Exists || chunk1.NextOffset != 10 {
		t.Fatalf("ReadFileOffset chunk1 unexpected: %+v err=%v", chunk1, err)
	}
	chunk2, err := mgr.ReadFileOffset(ctx, remoteLog, chunk1.NextOffset, 4096)
	if err != nil || chunk1.Content+chunk2.Content != "line1: 开始求解\nline2: Step 1 OK\n" {
		t.Fatalf("ReadFileOffset combined mismatch: %q + %q err=%v", chunk1.Content, chunk2.Content, err)
	}

	// 3. Verify lightweight persistent telemetry stream receives samples & exits cleanly on cancel
	tCtx, tCancel := context.WithTimeout(ctx, 10*time.Second)
	defer tCancel()
	gotSamples := 0
	_ = mgr.StreamTelemetry(tCtx, report.PhysicalCores, prof.RemoteRoot, 2, func(s TelemetrySample) {
		gotSamples++
		t.Logf("Telemetry #%d: ts=%s cpu=%.1f%% mem=%.1f/%.1fGB freeD=%.1fGB recNP=%d solvers=%d",
			gotSamples, s.Timestamp, s.CPULoadPct, s.FreeMemGB, s.TotalMemGB, s.TargetDriveFree, s.RecommendedNP, len(s.ActiveSolvers))
		if gotSamples >= 2 {
			tCancel()
		}
	})
	if gotSamples < 1 {
		t.Fatalf("expected at least 1 live telemetry sample, got %d", gotSamples)
	}
}
