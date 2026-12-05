package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDPAPIAndConfigRoundtrip(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	cfg := mgr.Get()
	cfg.Profiles[0].Password = "super-secret-123!"
	if err := mgr.Save(cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	// Verify plaintext secret is NOT stored on disk
	diskBytes, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if strings.Contains(string(diskBytes), "super-secret-123!") {
		t.Fatalf("plaintext password leaked to disk config.json!")
	}
	if !strings.Contains(string(diskBytes), "dpapi:") {
		t.Fatalf("expected dpapi: prefix in encrypted config.json")
	}

	// Reload in a fresh manager and verify transparent decryption
	mgr2, err := NewManager(dir)
	if err != nil {
		t.Fatalf("reload NewManager failed: %v", err)
	}
	p, ok := mgr2.ActiveProfile()
	if !ok || p.Password != "super-secret-123!" {
		t.Fatalf("expected decrypted password, got %q (ok=%v)", p.Password, ok)
	}
}
