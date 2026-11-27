//go:build !e2e

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/ilmanzo/q2boot/internal/config"
	"github.com/ilmanzo/q2boot/internal/detector"
	"github.com/ilmanzo/q2boot/internal/vm"
)

type runResult struct {
	*vm.MockVM
	Stdout *bytes.Buffer
	Stderr *bytes.Buffer
	Cmd    *cobra.Command
}

func run(t *testing.T, cfg *config.VMConfig, args ...string) (*runResult, error) {
	if os.Getenv("XDG_CONFIG_HOME") == "" {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	}

	var capturedMock *vm.MockVM
	origCreateVM := vm.CreateVM
	vm.CreateVM = func(arch string) (vm.VM, error) {
		mock := vm.NewMockVM()
		mock.ValidateFunc = func() error { return nil }
		capturedMock = mock
		return mock, nil
	}
	t.Cleanup(func() { vm.CreateVM = origCreateVM })

	origDetector := detector.DetectArchitecture
	detector.DetectArchitecture = func(diskPath string) (string, error) {
		return "x86_64", nil
	}
	t.Cleanup(func() { detector.DetectArchitecture = origDetector })

	origLUKS := detector.HasLUKSPartition
	detector.HasLUKSPartition = func(diskPath string) bool {
		return false
	}
	t.Cleanup(func() { detector.HasLUKSPartition = origLUKS })

	var stdout, stderr bytes.Buffer

	var cmd *cobra.Command
	if cfg == nil {
		c, path, state := loadConfig()
		cmd = newRootCmd(c, path, state)
	} else {
		cmd = newRootCmd(cfg, configPath(), configStateOK)
	}

	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)

	err := cmd.Execute()
	return &runResult{
		MockVM: capturedMock,
		Stdout: &stdout,
		Stderr: &stderr,
		Cmd:    cmd,
	}, err
}

func TestPrecedence(t *testing.T) {
	tempDisk := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(tempDisk, []byte("disk"), 0644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		fileCPU int
		args    []string
		wantCPU int
	}{
		{
			name:    "file cfg cpu=4, no flag",
			fileCPU: 4,
			args:    []string{tempDisk},
			wantCPU: 4,
		},
		{
			name:    "file cfg cpu=4, -c 8 flag override",
			fileCPU: 4,
			args:    []string{"-c", "8", tempDisk},
			wantCPU: 8,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.CPU = tc.fileCPU
			res, err := run(t, cfg, tc.args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.MockVM == nil {
				t.Fatal("expected mock VM to be created")
			}
			if res.CPU != tc.wantCPU {
				t.Errorf("expected CPU=%d, got %d", tc.wantCPU, res.CPU)
			}
		})
	}
}

func TestQemuExtraStringArray(t *testing.T) {
	tempDisk := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(tempDisk, []byte("disk"), 0644); err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultConfig()
	res, err := run(t, cfg, "-e", "-device,virtio-rng-pci", "-e", "x", tempDisk)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.MockVM == nil {
		t.Fatal("expected mock VM to be created")
	}

	want := []string{"-device,virtio-rng-pci", "x"}
	if len(res.ExtraQemuArgs) != len(want) {
		t.Fatalf("ExtraQemuArgs len=%d, want %d: %v", len(res.ExtraQemuArgs), len(want), res.ExtraQemuArgs)
	}
	for i, v := range want {
		if res.ExtraQemuArgs[i] != v {
			t.Errorf("ExtraQemuArgs[%d]=%q, want %q", i, res.ExtraQemuArgs[i], v)
		}
	}
}

func TestPassthrough(t *testing.T) {
	tempDisk := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(tempDisk, []byte("disk"), 0644); err != nil {
		t.Fatal(err)
	}

	t.Run("passthrough after -- appended", func(t *testing.T) {
		cfg := config.DefaultConfig()
		res, err := run(t, cfg, "-e", "opt1", tempDisk, "--", "-device", "usb-tablet", "-display", "gtk")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.MockVM == nil {
			t.Fatal("expected mock VM to be created")
		}
		want := []string{"opt1", "-device", "usb-tablet", "-display", "gtk"}
		if len(res.ExtraQemuArgs) != len(want) {
			t.Fatalf("ExtraQemuArgs len=%d, want %d: %v", len(res.ExtraQemuArgs), len(want), res.ExtraQemuArgs)
		}
		for i, v := range want {
			if res.ExtraQemuArgs[i] != v {
				t.Errorf("ExtraQemuArgs[%d]=%q, want %q", i, res.ExtraQemuArgs[i], v)
			}
		}
	})

	t.Run("two positionals before -- rejected", func(t *testing.T) {
		cfg := config.DefaultConfig()
		_, err := run(t, cfg, "disk1.img", "disk2.img")
		if err == nil {
			t.Fatal("expected error for two positionals before --, got nil")
		}
	})
}

func TestNewFlags(t *testing.T) {
	tempDisk := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(tempDisk, []byte("disk"), 0644); err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultConfig()
	res, err := run(t, cfg,
		"--dry-run",
		"--ssh-bind", "192.168.1.100",
		"--uefi-vars", "/path/to/vars.fd",
		tempDisk,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.MockVM == nil {
		t.Fatal("expected mock VM to be created")
	}

	if !res.DryRun {
		t.Errorf("expected DryRun=true, got %v", res.DryRun)
	}
	if res.SSHBind != "192.168.1.100" {
		t.Errorf("expected SSHBind=%q, got %q", "192.168.1.100", res.SSHBind)
	}
	if res.UEFIVars != "/path/to/vars.fd" {
		t.Errorf("expected UEFIVars=%q, got %q", "/path/to/vars.fd", res.UEFIVars)
	}
}

func TestVersionNoFilesystemWrites(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tempDir)

	cfg, path, state := loadConfig()
	cmd := newRootCmd(cfg, path, state)
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"version"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("version subcommand failed: %v", err)
	}

	entries, err := os.ReadDir(tempDir)
	if err != nil {
		t.Fatalf("failed to read tempDir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected XDG_CONFIG_HOME to be empty, found %d entries", len(entries))
	}
}

func TestConfigLifecycle(t *testing.T) {
	t.Run("missing config writes default file with defaults only", func(t *testing.T) {
		tempDir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", tempDir)

		tempDisk := filepath.Join(tempDir, "disk.img")
		if err := os.WriteFile(tempDisk, []byte("disk"), 0644); err != nil {
			t.Fatal(err)
		}

		res, err := run(t, nil, "-c", "8", tempDisk)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.MockVM == nil {
			t.Fatal("expected mock VM to be created")
		}
		if res.CPU != 8 {
			t.Errorf("expected VM CPU=8 from flag override, got %d", res.CPU)
		}

		configPath := filepath.Join(tempDir, "q2boot", "config.json")
		data, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatalf("failed to read created config file %s: %v", configPath, err)
		}

		var savedCfg config.VMConfig
		if err := json.Unmarshal(data, &savedCfg); err != nil {
			t.Fatalf("failed to parse saved config: %v", err)
		}

		if savedCfg.CPU != config.DefaultCPU {
			t.Errorf("saved config CPU=%d, want default %d", savedCfg.CPU, config.DefaultCPU)
		}
	})

	t.Run("migrated legacy file creates bak and writes numeric monitor_port", func(t *testing.T) {
		tempDir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", tempDir)

		q2bootDir := filepath.Join(tempDir, "q2boot")
		if err := os.MkdirAll(q2bootDir, 0700); err != nil {
			t.Fatal(err)
		}

		legacyContent := `{"monitor_port":"2323","ram":0}`
		configPath := filepath.Join(q2bootDir, "config.json")
		if err := os.WriteFile(configPath, []byte(legacyContent), 0600); err != nil {
			t.Fatal(err)
		}

		tempDisk := filepath.Join(tempDir, "disk.img")
		if err := os.WriteFile(tempDisk, []byte("disk"), 0644); err != nil {
			t.Fatal(err)
		}

		res, err := run(t, nil, tempDisk)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.MockVM == nil {
			t.Fatal("expected mock VM to be created")
		}

		bakPath := configPath + ".bak"
		bakData, err := os.ReadFile(bakPath)
		if err != nil {
			t.Fatalf("expected .bak file at %s: %v", bakPath, err)
		}
		if string(bakData) != legacyContent {
			t.Errorf(".bak content = %q, want %q", string(bakData), legacyContent)
		}

		newData, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatalf("failed to read rewritten config file: %v", err)
		}

		var rawMap map[string]json.RawMessage
		if err := json.Unmarshal(newData, &rawMap); err != nil {
			t.Fatalf("failed to parse rewritten config: %v", err)
		}

		if _, ok := rawMap["ram"]; ok {
			t.Errorf("expected 'ram' key to be removed from migrated config, but was present: %s", string(newData))
		}

		rawPort, ok := rawMap["monitor_port"]
		if !ok {
			t.Fatal("expected 'monitor_port' key in migrated config")
		}
		if strings.TrimSpace(string(rawPort)) != "2323" {
			t.Errorf("expected monitor_port to be numeric 2323, got %s", string(rawPort))
		}
	})

	t.Run("migrate with .bak path pre-created as a directory fails backup and leaves config untouched", func(t *testing.T) {
		tempDir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", tempDir)

		q2bootDir := filepath.Join(tempDir, "q2boot")
		if err := os.MkdirAll(q2bootDir, 0700); err != nil {
			t.Fatal(err)
		}

		legacyContent := []byte(`{"monitor_port":"2323","ram":0}`)
		configPath := filepath.Join(q2bootDir, "config.json")
		if err := os.WriteFile(configPath, legacyContent, 0600); err != nil {
			t.Fatal(err)
		}

		bakPath := configPath + ".bak"
		if err := os.Mkdir(bakPath, 0700); err != nil {
			t.Fatal(err)
		}

		tempDisk := filepath.Join(tempDir, "disk.img")
		if err := os.WriteFile(tempDisk, []byte("disk"), 0644); err != nil {
			t.Fatal(err)
		}

		res, err := run(t, nil, tempDisk)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.MockVM == nil {
			t.Fatal("expected mock VM to be created")
		}

		dataAfter, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatalf("failed to read config file %s: %v", configPath, err)
		}
		if !bytes.Equal(dataAfter, legacyContent) {
			t.Fatalf("config.json modified despite backup failure; got %q, want %q", string(dataAfter), string(legacyContent))
		}
	})

	t.Run("pre-existing config.json.bak preserves original .bak and creates timestamped backup", func(t *testing.T) {
		tempDir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", tempDir)

		q2bootDir := filepath.Join(tempDir, "q2boot")
		if err := os.MkdirAll(q2bootDir, 0700); err != nil {
			t.Fatal(err)
		}

		legacyContent := `{"monitor_port":"2323","ram":0}`
		configPath := filepath.Join(q2bootDir, "config.json")
		if err := os.WriteFile(configPath, []byte(legacyContent), 0600); err != nil {
			t.Fatal(err)
		}

		bakPath := configPath + ".bak"
		origBakContent := "original-bak-file-content"
		if err := os.WriteFile(bakPath, []byte(origBakContent), 0600); err != nil {
			t.Fatal(err)
		}

		tempDisk := filepath.Join(tempDir, "disk.img")
		if err := os.WriteFile(tempDisk, []byte("disk"), 0644); err != nil {
			t.Fatal(err)
		}

		res, err := run(t, nil, tempDisk)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.MockVM == nil {
			t.Fatal("expected mock VM to be created")
		}

		bakData, err := os.ReadFile(bakPath)
		if err != nil {
			t.Fatalf("failed to read .bak file: %v", err)
		}
		if string(bakData) != origBakContent {
			t.Errorf("original .bak was modified: got %q, want %q", string(bakData), origBakContent)
		}

		matches, err := filepath.Glob(configPath + ".bak.*")
		if err != nil {
			t.Fatalf("filepath.Glob failed: %v", err)
		}
		if len(matches) != 1 {
			t.Fatalf("expected 1 timestamped backup file, found %d: %v", len(matches), matches)
		}

		tsData, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatalf("failed to read timestamped backup %s: %v", matches[0], err)
		}
		if string(tsData) != legacyContent {
			t.Errorf("timestamped backup content = %q, want %q", string(tsData), legacyContent)
		}
	})

	t.Run("dry-run with missing config creates no config.json", func(t *testing.T) {
		tempDir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", tempDir)

		tempDisk := filepath.Join(tempDir, "disk.img")
		if err := os.WriteFile(tempDisk, []byte("disk"), 0644); err != nil {
			t.Fatal(err)
		}

		res, err := run(t, nil, "--dry-run", tempDisk)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.MockVM == nil {
			t.Fatal("expected mock VM to be created")
		}

		configPath := filepath.Join(tempDir, "q2boot", "config.json")
		if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected config.json not to exist under --dry-run, got stat err: %v", err)
		}
	})

	t.Run("dry-run with legacy config leaves file unchanged and creates no .bak", func(t *testing.T) {
		tempDir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", tempDir)

		q2bootDir := filepath.Join(tempDir, "q2boot")
		if err := os.MkdirAll(q2bootDir, 0700); err != nil {
			t.Fatal(err)
		}

		legacyContent := []byte(`{"monitor_port":"2323","ram":0}`)
		configPath := filepath.Join(q2bootDir, "config.json")
		if err := os.WriteFile(configPath, legacyContent, 0600); err != nil {
			t.Fatal(err)
		}

		tempDisk := filepath.Join(tempDir, "disk.img")
		if err := os.WriteFile(tempDisk, []byte("disk"), 0644); err != nil {
			t.Fatal(err)
		}

		res, err := run(t, nil, "--dry-run", tempDisk)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.MockVM == nil {
			t.Fatal("expected mock VM to be created")
		}

		dataAfter, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatalf("failed to read config file %s: %v", configPath, err)
		}
		if !bytes.Equal(dataAfter, legacyContent) {
			t.Errorf("config.json was modified under --dry-run: got %q, want %q", string(dataAfter), string(legacyContent))
		}

		bakPath := configPath + ".bak"
		if _, err := os.Stat(bakPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected .bak not to exist under --dry-run, got stat err: %v", err)
		}

		matches, err := filepath.Glob(configPath + ".bak.*")
		if err != nil {
			t.Fatalf("filepath.Glob failed: %v", err)
		}
		if len(matches) > 0 {
			t.Errorf("expected no timestamped backup under --dry-run, found: %v", matches)
		}
	})
}

func TestErrorPathNonexistentDisk(t *testing.T) {
	cfg := config.DefaultConfig()
	res, err := run(t, cfg, "/nonexistent/path/to/disk.img")
	if err == nil {
		t.Fatal("expected error for nonexistent disk, got nil")
	}
	if !strings.Contains(err.Error(), "disk image not accessible") {
		t.Errorf("expected error to mention 'disk image not accessible', got: %v", err)
	}

	combinedOutput := res.Stdout.String() + res.Stderr.String()
	if strings.Contains(combinedOutput, "Usage:") {
		t.Errorf("expected output not to contain 'Usage:', got:\n%s", combinedOutput)
	}
}

func TestArchitectureDetectionFailure(t *testing.T) {
	tempDisk := filepath.Join(t.TempDir(), "test.img")
	if err := os.WriteFile(tempDisk, []byte("test"), 0644); err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}

	expectedErr := "detection failed"
	origDetector := detector.DetectArchitecture
	detector.DetectArchitecture = func(diskPath string) (string, error) {
		return "", errors.New(expectedErr)
	}
	defer func() { detector.DetectArchitecture = origDetector }()

	origLUKS := detector.HasLUKSPartition
	detector.HasLUKSPartition = func(diskPath string) bool {
		return false
	}
	defer func() { detector.HasLUKSPartition = origLUKS }()

	cfg := config.DefaultConfig()
	cmd := newRootCmd(cfg, configPath(), configStateOK)
	cmd.SetArgs([]string{tempDisk})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error due to failed architecture detection, got nil")
	}
	if !strings.Contains(err.Error(), expectedErr) {
		t.Errorf("expected error to contain %q, got: %v", expectedErr, err)
	}
}
