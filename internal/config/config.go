package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

const (
	DefaultRemoteRoot      = `D:\comsol_jobs`
	DefaultComsolBatchPath = `C:\Program Files\COMSOL\COMSOL63\Multiphysics\bin\win64\comsolbatch.exe`
	DefaultHost            = ``
	DefaultUsername        = ``
)

// ServerProfile represents one saved workstation SSH connection profile (e.g. LAN vs VPN).
type ServerProfile struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Host            string `json:"host"`
	Port            int    `json:"port"`
	Username        string `json:"username"`
	AuthMethod      string `json:"authMethod"` // "password" or "privateKey"
	Password        string `json:"password"`   // Plaintext in memory/UI; DPAPI-encrypted on disk
	PrivateKeyPath  string `json:"privateKeyPath"`
	Passphrase      string `json:"passphrase"` // Plaintext in memory/UI; DPAPI-encrypted on disk
	RemoteRoot      string `json:"remoteRoot"`
	ComsolBatchPath string `json:"comsolBatchPath"`
	IsVPN           bool   `json:"isVPN"`
	TimeoutSec      int    `json:"timeoutSec"`
	WebhookURL      string `json:"webhookUrl"` // Optional Feishu/DingTalk/WeCom webhook
}

// AppConfig holds persistent user configuration and saved workstation profiles.
type AppConfig struct {
	ActiveProfileID     string          `json:"activeProfileId"`
	Profiles            []ServerProfile `json:"profiles"`
	LastUserName        string          `json:"lastUserName"`
	LastLocalOutputDir  string          `json:"lastLocalOutputDir"`
	Theme               string          `json:"theme"`               // "system", "light", "dark"
	DefaultTransferMode string          `json:"defaultTransferMode"` // "download_and_clean", "logs_only", "download_keep"
	MinimizeToTray      bool            `json:"minimizeToTray"`
	AutoConnectOnStart  bool            `json:"autoConnectOnStart"`
}

// Manager loads and saves AppConfig safely with DPAPI secret protection.
type Manager struct {
	mu       sync.RWMutex
	dataDir  string
	filePath string
	cfg      AppConfig
}

// AppDataDir returns the persistent per-user data directory for ComsolRemoteRunner.
func AppDataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	dir := filepath.Join(base, "ComsolRemoteRunner")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// DefaultConfig returns sensible lab defaults.
func DefaultConfig() AppConfig {
	home, _ := os.UserHomeDir()
	defaultOut := filepath.Join(home, "Desktop", "COMSOL_Results")
	if docs := filepath.Join(home, "Documents"); dirExists(docs) {
		defaultOut = filepath.Join(docs, "COMSOL_Results")
	}

	return AppConfig{
		ActiveProfileID: "lab-lan",
		Profiles: []ServerProfile{
			{
				ID:              "lab-lan",
				Name:            "工作站（内网直连）",
				Host:            DefaultHost,
				Port:            22,
				Username:        DefaultUsername,
				AuthMethod:      "password",
				Password:        "",
				RemoteRoot:      DefaultRemoteRoot,
				ComsolBatchPath: DefaultComsolBatchPath,
				IsVPN:           false,
				TimeoutSec:      15,
			},
		},
		LastUserName:        "",
		LastLocalOutputDir:  defaultOut,
		Theme:               "system",
		DefaultTransferMode: "download_and_clean",
		MinimizeToTray:      true,
		AutoConnectOnStart:  true,
	}
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// NewManager initializes the config manager and loads existing config if present.
func NewManager(dataDir string) (*Manager, error) {
	if dataDir == "" {
		var err error
		dataDir, err = AppDataDir()
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	m := &Manager{
		dataDir:  dataDir,
		filePath: filepath.Join(dataDir, "config.json"),
		cfg:      DefaultConfig(),
	}
	if err := m.Load(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) DataDir() string {
	return m.dataDir
}

func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	raw, err := os.ReadFile(m.filePath)
	if os.IsNotExist(err) {
		m.cfg = DefaultConfig()
		return m.saveLocked()
	}
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}

	var loaded AppConfig
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return fmt.Errorf("parse config: %w", err)
	}

	// Decrypt secrets in profiles
	for i := range loaded.Profiles {
		p := &loaded.Profiles[i]
		if p.Port <= 0 {
			p.Port = 22
		}
		if p.AuthMethod == "" {
			p.AuthMethod = "password"
		}
		if p.RemoteRoot == "" {
			p.RemoteRoot = DefaultRemoteRoot
		}
		if p.ComsolBatchPath == "" {
			p.ComsolBatchPath = DefaultComsolBatchPath
		}
		if p.TimeoutSec <= 0 {
			if p.IsVPN {
				p.TimeoutSec = 30
			} else {
				p.TimeoutSec = 15
			}
		}
		if plain, err := UnprotectSecret(p.Password); err == nil {
			p.Password = plain
		} else {
			p.Password = ""
		}
		if plain, err := UnprotectSecret(p.Passphrase); err == nil {
			p.Passphrase = plain
		} else {
			p.Passphrase = ""
		}
	}

	if len(loaded.Profiles) == 0 {
		loaded.Profiles = DefaultConfig().Profiles
	}
	if loaded.ActiveProfileID == "" {
		loaded.ActiveProfileID = loaded.Profiles[0].ID
	}
	if loaded.Theme == "" {
		loaded.Theme = "system"
	}
	if loaded.DefaultTransferMode == "" {
		loaded.DefaultTransferMode = "download_and_clean"
	}
	if loaded.LastLocalOutputDir == "" {
		loaded.LastLocalOutputDir = DefaultConfig().LastLocalOutputDir
	}

	m.cfg = loaded
	return nil
}

func (m *Manager) Get() AppConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()

	cp := m.cfg
	cp.Profiles = make([]ServerProfile, len(m.cfg.Profiles))
	copy(cp.Profiles, m.cfg.Profiles)
	return cp
}

func (m *Manager) ActiveProfile() (ServerProfile, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, p := range m.cfg.Profiles {
		if p.ID == m.cfg.ActiveProfileID {
			return p, true
		}
	}
	if len(m.cfg.Profiles) > 0 {
		return m.cfg.Profiles[0], true
	}
	return ServerProfile{}, false
}

func (m *Manager) Save(cfg AppConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(cfg.Profiles) == 0 {
		return fmt.Errorf("至少需要保留一个服务器配置")
	}
	// Ensure ActiveProfileID is valid
	found := false
	for i := range cfg.Profiles {
		if cfg.Profiles[i].Port <= 0 {
			cfg.Profiles[i].Port = 22
		}
		if cfg.Profiles[i].RemoteRoot == "" {
			cfg.Profiles[i].RemoteRoot = DefaultRemoteRoot
		}
		if cfg.Profiles[i].ComsolBatchPath == "" {
			cfg.Profiles[i].ComsolBatchPath = DefaultComsolBatchPath
		}
		if cfg.Profiles[i].TimeoutSec <= 0 {
			if cfg.Profiles[i].IsVPN {
				cfg.Profiles[i].TimeoutSec = 30
			} else {
				cfg.Profiles[i].TimeoutSec = 15
			}
		}
		if cfg.Profiles[i].ID == cfg.ActiveProfileID {
			found = true
		}
	}
	if !found {
		cfg.ActiveProfileID = cfg.Profiles[0].ID
	}

	m.cfg = cfg
	return m.saveLocked()
}

func (m *Manager) UpdatePreferences(userName, localOutDir, theme, transferMode string, minimizeToTray *bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if userName != "" {
		m.cfg.LastUserName = userName
	}
	if localOutDir != "" {
		m.cfg.LastLocalOutputDir = localOutDir
	}
	if theme != "" {
		m.cfg.Theme = theme
	}
	if transferMode != "" {
		m.cfg.DefaultTransferMode = transferMode
	}
	if minimizeToTray != nil {
		m.cfg.MinimizeToTray = *minimizeToTray
	}
	return m.saveLocked()
}

func (m *Manager) saveLocked() error {
	diskCopy := m.cfg
	diskCopy.Profiles = make([]ServerProfile, len(m.cfg.Profiles))
	for i, p := range m.cfg.Profiles {
		if enc, err := ProtectSecret(p.Password); err == nil {
			p.Password = enc
		}
		if enc, err := ProtectSecret(p.Passphrase); err == nil {
			p.Passphrase = enc
		}
		diskCopy.Profiles[i] = p
	}

	raw, err := json.MarshalIndent(diskCopy, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	tmpPath := m.filePath + ".tmp"
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmpPath, m.filePath); err != nil {
		// Fallback overwrite on Windows if needed
		_ = os.Remove(m.filePath)
		if err2 := os.Rename(tmpPath, m.filePath); err2 != nil {
			return fmt.Errorf("replace config file: %w", err2)
		}
	}
	return nil
}
