package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()

	// Architecture defaults to empty string (triggers auto-detection)
	if cfg.Arch != "" {
		t.Errorf("Expected arch to be empty (auto-detect), got %s", cfg.Arch)
	}

	if cfg.CPU != 2 {
		t.Errorf("Expected CPU to be 2, got %d", cfg.CPU)
	}

	if cfg.RAMGb != 2 {
		t.Errorf("Expected RAMGb to be 2, got %d", cfg.RAMGb)
	}

	if cfg.SSHBind != DefaultSSHBind {
		t.Errorf("Expected SSHBind to be %s, got %s", DefaultSSHBind, cfg.SSHBind)
	}

	if cfg.SSHPort != 2222 {
		t.Errorf("Expected SSHPort to be 2222, got %d", cfg.SSHPort)
	}

	if cfg.UEFIVars != "" {
		t.Errorf("Expected UEFIVars to be empty, got %s", cfg.UEFIVars)
	}

	if cfg.DryRun != false {
		t.Errorf("Expected DryRun to be false, got %t", cfg.DryRun)
	}

	if cfg.LogFile != defaultLogFile() {
		t.Errorf("Expected LogFile to be %s, got %s", defaultLogFile(), cfg.LogFile)
	}

	if cfg.WriteMode != false {
		t.Errorf("Expected WriteMode to be false, got %t", cfg.WriteMode)
	}

	if cfg.Graphical != false {
		t.Errorf("Expected Graphical to be false, got %t", cfg.Graphical)
	}

	if cfg.Confirm != false {
		t.Errorf("Expected Confirm to be false, got %t", cfg.Confirm)
	}
}

func TestValidate(t *testing.T) {
	tempDir := t.TempDir()
	tempFile := filepath.Join(tempDir, "test.img")
	if err := os.WriteFile(tempFile, []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create temp file for testing: %v", err)
	}

	tests := []struct {
		name    string
		config  *VMConfig
		wantErr bool
	}{
		{
			name: "valid config",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    4,
				SSHBind:  DefaultSSHBind,
				SSHPort:  2222,
				DiskPath: tempFile,
			},
			wantErr: false,
		},
		{
			name: "invalid CPU - too low",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      0,
				RAMGb:    4,
				SSHBind:  DefaultSSHBind,
				SSHPort:  2222,
				DiskPath: tempFile,
			},
			wantErr: true,
		},
		{
			name: "invalid CPU - too high",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      65,
				RAMGb:    4,
				SSHBind:  DefaultSSHBind,
				SSHPort:  2222,
				DiskPath: tempFile,
			},
			wantErr: true,
		},
		{
			name: "invalid RAM - too low",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    0,
				SSHBind:  DefaultSSHBind,
				SSHPort:  2222,
				DiskPath: tempFile,
			},
			wantErr: true,
		},
		{
			name: "invalid RAM - too high",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    129,
				SSHBind:  DefaultSSHBind,
				SSHPort:  2222,
				DiskPath: tempFile,
			},
			wantErr: true,
		},
		{
			name: "invalid SSHBind - not an IP",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    4,
				SSHBind:  "not-an-ip",
				SSHPort:  2222,
				DiskPath: tempFile,
			},
			wantErr: true,
		},
		{
			name: "invalid SSHBind - empty",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    4,
				SSHBind:  "",
				SSHPort:  2222,
				DiskPath: tempFile,
			},
			wantErr: true,
		},
		{
			name: "valid SSHBind - default",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    4,
				SSHBind:  DefaultSSHBind,
				SSHPort:  2222,
				DiskPath: tempFile,
			},
			wantErr: false,
		},
		{
			name: "valid SSHBind - 127.0.0.1",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    4,
				SSHBind:  "127.0.0.1",
				SSHPort:  2222,
				DiskPath: tempFile,
			},
			wantErr: false,
		},
		{
			name: "valid SSHBind - 0.0.0.0",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    4,
				SSHBind:  "0.0.0.0",
				SSHPort:  2222,
				DiskPath: tempFile,
			},
			wantErr: false,
		},
		{
			name: "invalid SSHBind - IPv6",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    4,
				SSHBind:  "::1",
				SSHPort:  2222,
				DiskPath: tempFile,
			},
			wantErr: true,
		},
		{
			name: "invalid SSH port - too low",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    4,
				SSHBind:  DefaultSSHBind,
				SSHPort:  1023,
				DiskPath: tempFile,
			},
			wantErr: true,
		},
		{
			name: "valid SSH port - high value",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    4,
				SSHBind:  DefaultSSHBind,
				SSHPort:  65535,
				DiskPath: tempFile,
			},
			wantErr: false,
		},
		{
			name: "invalid monitor port - too low",
			config: &VMConfig{
				Arch:        "x86_64",
				CPU:         2,
				RAMGb:       4,
				SSHBind:     DefaultSSHBind,
				SSHPort:     2222,
				MonitorPort: 1023,
				DiskPath:    tempFile,
			},
			wantErr: true,
		},
		{
			name: "valid monitor port - disabled",
			config: &VMConfig{
				Arch:        "x86_64",
				CPU:         2,
				RAMGb:       4,
				SSHBind:     DefaultSSHBind,
				SSHPort:     2222,
				MonitorPort: 0,
				DiskPath:    tempFile,
			},
			wantErr: false,
		},
		{
			name: "valid monitor port - enabled",
			config: &VMConfig{
				Arch:        "x86_64",
				CPU:         2,
				RAMGb:       4,
				SSHBind:     DefaultSSHBind,
				SSHPort:     2222,
				MonitorPort: 1024,
				DiskPath:    tempFile,
			},
			wantErr: false,
		},
		{
			name: "invalid disk path - empty",
			config: &VMConfig{
				Arch:     "x86_64",
				CPU:      2,
				RAMGb:    4,
				SSHBind:  DefaultSSHBind,
				SSHPort:  2222,
				DiskPath: "",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}

	// Verify exact error message for invalid SSHBind
	invalidBindCfg := &VMConfig{
		Arch:     "x86_64",
		CPU:      2,
		RAMGb:    4,
		SSHBind:  "not-an-ip",
		SSHPort:  2222,
		DiskPath: tempFile,
	}
	expectedErr := `ssh bind address "not-an-ip" must be an IPv4 address`
	if err := invalidBindCfg.Validate(); err == nil || err.Error() != expectedErr {
		t.Errorf("Validate() error = %v, want %q", err, expectedErr)
	}

	ipv6BindCfg := &VMConfig{
		Arch:     "x86_64",
		CPU:      2,
		RAMGb:    4,
		SSHBind:  "::1",
		SSHPort:  2222,
		DiskPath: tempFile,
	}
	expectedIPv6Err := `ssh bind address "::1" must be an IPv4 address`
	if err := ipv6BindCfg.Validate(); err == nil || err.Error() != expectedIPv6Err {
		t.Errorf("Validate() error = %v, want %q", err, expectedIPv6Err)
	}
}

func TestLoad(t *testing.T) {
	tempDir := t.TempDir()

	tests := []struct {
		name         string
		content      string
		missing      bool
		wantErr      bool
		errContains  string
		checkErr     func(t *testing.T, err error)
		wantMigrated bool
		checkCfg     func(t *testing.T, cfg *VMConfig)
	}{
		{
			name:         "migrate string monitor_port and legacy ram",
			content:      `{"monitor_port":"2323","ram":0,"cpu":4}`,
			wantErr:      false,
			wantMigrated: true,
			checkCfg: func(t *testing.T, cfg *VMConfig) {
				if cfg.MonitorPort != 2323 {
					t.Errorf("MonitorPort = %d, want 2323", cfg.MonitorPort)
				}
				if cfg.CPU != 4 {
					t.Errorf("CPU = %d, want 4", cfg.CPU)
				}
				if cfg.RAMGb != DefaultRAMGb {
					t.Errorf("RAMGb = %d, want default %d", cfg.RAMGb, DefaultRAMGb)
				}
			},
		},
		{
			name:         "migrate string ssh_port",
			content:      `{"ssh_port":"2222"}`,
			wantErr:      false,
			wantMigrated: true,
			checkCfg: func(t *testing.T, cfg *VMConfig) {
				if cfg.SSHPort != 2222 {
					t.Errorf("SSHPort = %d, want 2222", cfg.SSHPort)
				}
			},
		},
		{
			name:        "invalid string ssh_port",
			content:     `{"ssh_port":"abc"}`,
			wantErr:     true,
			errContains: "ssh_port",
		},
		{
			name:        "invalid string monitor_port",
			content:     `{"monitor_port":"abc"}`,
			wantErr:     true,
			errContains: "monitor_port",
		},
		{
			name:         "plain valid file",
			content:      `{"cpu":4,"ssh_port":2222}`,
			wantErr:      false,
			wantMigrated: false,
			checkCfg: func(t *testing.T, cfg *VMConfig) {
				if cfg.CPU != 4 {
					t.Errorf("CPU = %d, want 4", cfg.CPU)
				}
				if cfg.SSHPort != 2222 {
					t.Errorf("SSHPort = %d, want 2222", cfg.SSHPort)
				}
			},
		},
		{
			name:         "legacy ram only",
			content:      `{"ram":4}`,
			wantErr:      false,
			wantMigrated: true,
			checkCfg: func(t *testing.T, cfg *VMConfig) {
				if cfg.RAMGb != DefaultRAMGb {
					t.Errorf("RAMGb = %d, want default %d", cfg.RAMGb, DefaultRAMGb)
				}
			},
		},
		{
			name:    "missing file",
			missing: true,
			wantErr: true,
			checkErr: func(t *testing.T, err error) {
				if !errors.Is(err, os.ErrNotExist) {
					t.Errorf("expected errors.Is(err, os.ErrNotExist), got: %v", err)
				}
			},
		},
		{
			name:        "invalid json syntax",
			content:     `{"cpu": `,
			wantErr:     true,
			errContains: "parse",
		},
		{
			name:         "unknown keys ignored",
			content:      `{"unknown_key":"value","cpu":3}`,
			wantErr:      false,
			wantMigrated: false,
			checkCfg: func(t *testing.T, cfg *VMConfig) {
				if cfg.CPU != 3 {
					t.Errorf("CPU = %d, want 3", cfg.CPU)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(tempDir, strings.ReplaceAll(tt.name, " ", "_")+".json")
			if !tt.missing {
				if err := os.WriteFile(path, []byte(tt.content), 0644); err != nil {
					t.Fatalf("failed to write test file: %v", err)
				}
			} else {
				path = filepath.Join(tempDir, "nonexistent.json")
			}

			cfg, migrated, err := Load(path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.errContains != "" {
				if err == nil || !strings.Contains(err.Error(), tt.errContains) {
					t.Errorf("Load() error = %v, want error containing %q", err, tt.errContains)
				}
			}
			if tt.checkErr != nil {
				tt.checkErr(t, err)
			}
			if err != nil {
				return
			}
			if migrated != tt.wantMigrated {
				t.Errorf("Load() migrated = %v, wantMigrated %v", migrated, tt.wantMigrated)
			}
			if tt.checkCfg != nil {
				tt.checkCfg(t, cfg)
			}
		})
	}
}

func TestSave(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "save_test.json")

	cfg := DefaultConfig()
	cfg.CPU = 4
	cfg.UEFIVars = "ignored"
	cfg.DryRun = true

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save() failed: %v", err)
	}

	loaded, migrated, err := Load(path)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if migrated {
		t.Errorf("Load() migrated = true, want false")
	}
	if loaded.CPU != 4 {
		t.Errorf("loaded.CPU = %d, want 4", loaded.CPU)
	}
	if loaded.UEFIVars != "" {
		t.Errorf("loaded.UEFIVars = %q, want empty", loaded.UEFIVars)
	}
	if loaded.DryRun != false {
		t.Errorf("loaded.DryRun = %v, want false", loaded.DryRun)
	}
}
