package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ilmanzo/q2boot/internal/config"
)

func TestNewBaseVM(t *testing.T) {
	vm := NewBaseVM()

	if vm.CPU != 2 {
		t.Errorf("Expected CPU to be 2, got %d", vm.CPU)
	}
	if vm.RAMGb != 2 {
		t.Errorf("Expected RAMGb to be 2, got %d", vm.RAMGb)
	}
	if vm.SSHPort != 2222 {
		t.Errorf("Expected SSHPort to be 2222, got %d", vm.SSHPort)
	}
	if vm.LogFile != config.DefaultConfig().LogFile {
		t.Errorf("Expected LogFile to be %s, got %s", config.DefaultConfig().LogFile, vm.LogFile)
	}
	if vm.Graphical {
		t.Errorf("Expected Graphical to be false")
	}
	if vm.WriteMode {
		t.Errorf("Expected WriteMode to be false")
	}
	if vm.Confirm {
		t.Errorf("Expected Confirm to be false")
	}
}

func TestBaseConfigure(t *testing.T) {
	vm := NewBaseVM()
	cfg := &config.VMConfig{
		Arch:      "aarch64",
		CPU:       4,
		RAMGb:     8,
		SSHPort:   2223,
		LogFile:   "test.log",
		WriteMode: true,
		Graphical: true,
		Confirm:   true,
		DiskPath:  "/tmp/test.img",
	}

	vm.Configure(cfg)

	if vm.CPU != cfg.CPU {
		t.Errorf("Expected CPU to be %d, got %d", cfg.CPU, vm.CPU)
	}

	if vm.RAMGb != cfg.RAMGb {
		t.Errorf("Expected RAMGb to be %d, got %d", cfg.RAMGb, vm.RAMGb)
	}

	if vm.SSHPort != cfg.SSHPort {
		t.Errorf("Expected SSHPort to be %d, got %d", cfg.SSHPort, vm.SSHPort)
	}

	if vm.LogFile != cfg.LogFile {
		t.Errorf("Expected LogFile to be %s, got %s", cfg.LogFile, vm.LogFile)
	}

	if vm.Graphical != cfg.Graphical {
		t.Errorf("Expected Graphical to be %t, got %t", vm.Graphical, vm.Graphical)
	}

	if vm.WriteMode != cfg.WriteMode {
		t.Errorf("Expected WriteMode to be %t, got %t", cfg.WriteMode, vm.WriteMode)
	}

	if vm.Confirm != cfg.Confirm {
		t.Errorf("Expected Confirm to be %t, got %t", cfg.Confirm, vm.Confirm)
	}

	if vm.DiskPath != cfg.DiskPath {
		t.Errorf("Expected DiskPath to be %s, got %s", cfg.DiskPath, vm.DiskPath)
	}
}

func TestCreateVM(t *testing.T) {
	tests := []struct {
		name     string
		arch     string
		wantType string
		wantErr  bool
	}{
		{
			name:     "x86_64 VM",
			arch:     "x86_64",
			wantType: "*vm.X86_64VM",
			wantErr:  false,
		},
		{
			name:     "aarch64 VM",
			arch:     "aarch64",
			wantType: "*vm.AARCH64VM",
			wantErr:  false,
		},
		{
			name:     "ppc64le VM",
			arch:     "ppc64le",
			wantType: "*vm.PPC64LEVM",
			wantErr:  false,
		},
		{
			name:     "s390x VM",
			arch:     "s390x",
			wantType: "*vm.S390XVM",
			wantErr:  false,
		},
		{
			name:    "unsupported architecture",
			arch:    "unsupported",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vm, err := CreateVM(tt.arch)
			if (err != nil) != tt.wantErr {
				t.Errorf("CreateVM() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && vm == nil {
				t.Errorf("CreateVM() returned nil VM for supported architecture %s", tt.arch)
			}
		})
	}
}

func TestSupportedArchitectures(t *testing.T) {
	archs := SupportedArchitectures()
	expected := []string{"x86_64", "aarch64", "ppc64le", "s390x"}

	if len(archs) != len(expected) {
		t.Errorf("Expected %d architectures, got %d", len(expected), len(archs))
	}

	for i, arch := range expected {
		if i >= len(archs) || archs[i] != arch {
			t.Errorf("Expected architecture %s at position %d, got %s", arch, i, archs[i])
		}
	}
}

// TestArchSpecs verifies each registered arch produces the expected static
// machine args. The dynamic bits (disk/net args with embedded DiskPath/CPU)
// are exercised by TestBuildArgs via the mock.
func TestArchSpecs(t *testing.T) {
	cases := map[string]struct {
		binary string
		// expectedMachine is len-checked, not value-compared, because aarch64
		// may append pflash drives when firmware is present on the host.
		minMachineArgs int
	}{
		"x86_64":  {"qemu-system-x86_64", 5},
		"aarch64": {"qemu-system-aarch64", 4},
		"ppc64le": {"qemu-system-ppc64", 4},
		"s390x":   {"qemu-system-s390x", 4},
	}
	for arch, want := range cases {
		t.Run(arch, func(t *testing.T) {
			v, err := CreateVM(arch)
			if err != nil {
				t.Fatalf("CreateVM(%q): %v", arch, err)
			}
			if got := v.QEMUBinary(); got != want.binary {
				t.Errorf("QEMUBinary() = %s, want %s", got, want.binary)
			}
			if got := len(v.GetArchArgs()); got < want.minMachineArgs {
				t.Errorf("GetArchArgs() length = %d, want >= %d", got, want.minMachineArgs)
			}
		})
	}
}

func TestValidateQEMUBinary(t *testing.T) {
	tests := []struct {
		name    string
		binary  string
		wantErr bool
	}{
		{
			name:    "non-existent binary",
			binary:  "qemu-system-nonexistent",
			wantErr: true,
		},
		{
			name:    "empty binary name",
			binary:  "",
			wantErr: true,
		},
		{
			name:    "common system binary that should exist",
			binary:  "ls", // This should exist on most Unix-like systems
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateQEMUBinary(tt.binary)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateQEMUBinary() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestGetQEMUBinaryForArch(t *testing.T) {
	tests := []struct {
		name        string
		arch        string
		expectedBin string
		wantErr     bool
	}{
		{
			name:        "x86_64 binary",
			arch:        "x86_64",
			expectedBin: "qemu-system-x86_64",
			wantErr:     false,
		},
		{
			name:        "aarch64 binary",
			arch:        "aarch64",
			expectedBin: "qemu-system-aarch64",
			wantErr:     false,
		},
		{
			name:        "ppc64le binary",
			arch:        "ppc64le",
			expectedBin: "qemu-system-ppc64",
			wantErr:     false,
		},
		{
			name:        "s390x binary",
			arch:        "s390x",
			expectedBin: "qemu-system-s390x",
			wantErr:     false,
		},
		{
			name:    "unsupported architecture",
			arch:    "unsupported",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			binary, err := GetQEMUBinaryForArch(tt.arch)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetQEMUBinaryForArch() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && binary != tt.expectedBin {
				t.Errorf("GetQEMUBinaryForArch() = %v, want %v", binary, tt.expectedBin)
			}
		})
	}
}

func TestCheckAvailableQEMUBinaries(t *testing.T) {
	availability := CheckAvailableQEMUBinaries()

	// Check that we get results for all supported architectures
	supportedArchs := SupportedArchitectures()
	if len(availability) != len(supportedArchs) {
		t.Errorf("Expected availability check for %d architectures, got %d", len(supportedArchs), len(availability))
	}

	for _, arch := range supportedArchs {
		if _, exists := availability[arch]; !exists {
			t.Errorf("No availability check result for architecture %s", arch)
		}
	}
}

func TestGetMissingQEMUBinaries(t *testing.T) {
	missing := GetMissingQEMUBinaries()

	// We can't guarantee what will be missing on the test system,
	// but we can verify it returns a valid list
	supportedArchs := SupportedArchitectures()

	// All missing architectures should be valid/supported architectures
	for _, arch := range missing {
		found := slices.Contains(supportedArchs, arch)
		if !found {
			t.Errorf("GetMissingQEMUBinaries() returned unsupported architecture: %s", arch)
		}
	}
}

func TestGetInstallationInstructions(t *testing.T) {
	tests := []struct {
		name     string
		binary   string
		contains []string
	}{
		{
			name:   "x86_64 instructions",
			binary: "qemu-system-x86_64",
			contains: []string{
				"qemu-system-x86",
				"qemu-x86",
				"qemu-system-x86",
			},
		},
		{
			name:   "aarch64 instructions",
			binary: "qemu-system-aarch64",
			contains: []string{
				"qemu-system-arm",
				"qemu-arm",
				"qemu-system-aarch64",
			},
		},
		{
			name:   "ppc64le instructions",
			binary: "qemu-system-ppc64",
			contains: []string{
				"qemu-system-ppc",
				"qemu-ppc",
				"qemu-system-ppc64",
			},
		},
		{
			name:   "s390x instructions",
			binary: "qemu-system-s390x",
			contains: []string{
				"qemu-system-s390x",
				"qemu-s390x",
				"qemu-system-s390x",
			},
		},
		{
			name:   "unknown binary",
			binary: "qemu-system-unknown",
			contains: []string{
				"qemu-system",
				"qemu-unknown",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			instructions := GetInstallationInstructions(tt.binary)

			// Check that instructions contain expected package names
			for _, expected := range tt.contains {
				if !strings.Contains(instructions, expected) {
					t.Errorf("GetInstallationInstructions() = %v, should contain %v", instructions, expected)
				}
			}

			// Check that all major distros are mentioned
			distros := []string{"Ubuntu/Debian", "RHEL/CentOS/Fedora", "SUSE/openSUSE", "Arch Linux", "macOS"}
			for _, distro := range distros {
				if !strings.Contains(instructions, distro) {
					t.Errorf("GetInstallationInstructions() should contain %s instructions", distro)
				}
			}
		})
	}
}

func TestIsPortAvailable(t *testing.T) {
	// Test with port 0 (should be available)
	if !isPortAvailable(localhostAddress, 0) {
		t.Error("Port 0 should be available")
	}

	// Test with a high port number that's unlikely to be in use
	if !isPortAvailable(localhostAddress, 65432) {
		t.Error("Port 65432 should be available")
	}
}

func TestValidatePortsAvailable(t *testing.T) {
	tests := []struct {
		name        string
		sshBind     string
		sshPort     uint16
		monitorPort uint16
		shouldError bool
	}{
		{
			name:        "valid available ports",
			sshBind:     "127.0.0.1",
			sshPort:     9999,
			monitorPort: 9998,
			shouldError: false,
		},
		{
			name:        "monitor port disabled",
			sshBind:     "127.0.0.1",
			sshPort:     9997,
			monitorPort: 0,
			shouldError: false,
		},
		{
			name:        "empty sshBind falls back to localhost",
			sshBind:     "",
			sshPort:     9996,
			monitorPort: 0,
			shouldError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validatePortsAvailable(tt.sshBind, tt.sshPort, tt.monitorPort)
			if (err != nil) != tt.shouldError {
				t.Errorf("validatePortsAvailable() error = %v, shouldError %v", err, tt.shouldError)
			}
		})
	}
}

func TestBuildArgs(t *testing.T) {
	type buildArgsTest struct {
		name        string
		setupVM     func(vm *MockVM)
		wantArgs    []string
		notWantArgs []string
	}

	tests := []buildArgsTest{
		{
			name: "default non-graphical",
			setupVM: func(vm *MockVM) {
				vm.Graphical = false
				vm.WriteMode = false
			},
			wantArgs:    []string{"-snapshot", "-display", "mock-headless", "-monitor", "none"},
			notWantArgs: []string{},
		},
		{
			name: "non-graphical with write mode",
			setupVM: func(vm *MockVM) {
				vm.Graphical = false
				vm.WriteMode = true
			},
			wantArgs:    []string{"-display", "mock-headless", "-monitor", "none"},
			notWantArgs: []string{"-snapshot"},
		},
		{
			name: "graphical mode",
			setupVM: func(vm *MockVM) {
				vm.Graphical = true
			},
			wantArgs:    []string{"-display", "mock"},
			notWantArgs: []string{"-snapshot", "-monitor", "none"},
		},
		{
			name: "graphical mode with nographic fallback",
			setupVM: func(vm *MockVM) {
				vm.Graphical = true
				// Simulate an arch like s390x where graphical is a serial console
				vm.GetGraphicalArgsFunc = func() []string {
					return []string{"-nographic", "-serial", "stdio"}
				}
			},
			wantArgs:    []string{"-nographic", "-serial", "stdio", "-monitor", "none"},
			notWantArgs: []string{"-snapshot"},
		},
		{
			name: "graphical mode with nographic fallback and monitor port",
			setupVM: func(vm *MockVM) {
				vm.Graphical = true
				vm.MonitorPort = 9999
				vm.GetGraphicalArgsFunc = func() []string {
					return []string{"-nographic", "-serial", "stdio"}
				}
			},
			wantArgs:    []string{"-nographic", "-serial", "stdio", "-monitor", "telnet:127.0.0.1:9999,server,nowait"},
			notWantArgs: []string{"-monitor none"},
		},
		{
			name: "with monitor port",
			setupVM: func(vm *MockVM) {
				vm.MonitorPort = 9999
			},
			wantArgs:    []string{"-monitor", "telnet:127.0.0.1:9999,server,nowait"},
			notWantArgs: []string{},
		},
		{
			name: "console with mon:stdio and monitor port",
			setupVM: func(vm *MockVM) {
				vm.MonitorPort = 9999
				vm.GetNonGraphicalDisplayArgsFunc = func() []string {
					return []string{"-nographic", "-serial", "mon:stdio"}
				}
			},
			wantArgs:    []string{"mon:stdio", "-monitor", "telnet:127.0.0.1:9999,server,nowait"},
			notWantArgs: []string{"-monitor none"},
		},
		{
			name: "common args present",
			setupVM: func(vm *MockVM) {
				vm.CPU = 4
				vm.RAMGb = 8
				vm.DiskPath = "/tmp/disk.qcow2"
			},
			wantArgs: []string{
				"-smp", "4",
				"-m", "8G",
				"-drive", "file=mock.img", // From MockVM
				"-netdev", "user,id=net0", // From MockVM
				"-audiodev", "none,id=snd0",
			},
			notWantArgs: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create a fresh mock for each test
			vm := NewMockVM()

			// Apply test-specific setup
			if tt.setupVM != nil {
				tt.setupVM(vm)
			}

			// Build the args
			args := vm.buildArgs()
			argsStr := " " + strings.Join(args, " ") + " "

			// Check for wanted arguments
			for _, want := range tt.wantArgs {
				// Use spaces to ensure we match whole arguments
				if !strings.Contains(argsStr, " "+want+" ") {
					t.Errorf("buildArgs() output missing expected argument: %s\nGot: %s", want, argsStr)
				}
			}

			// Check for unwanted arguments
			for _, notWant := range tt.notWantArgs {
				if strings.Contains(argsStr, " "+notWant+" ") {
					t.Errorf("buildArgs() output contains unexpected argument: %s\nGot: %s", notWant, argsStr)
				}
			}
		})
	}
}

func TestBuildArgsWithExtraArgs(t *testing.T) {
	vm := NewMockVM()
	extraArgs := []string{"-foo", "bar", "-baz"}
	vm.ExtraQemuArgs = extraArgs

	args := vm.buildArgs()
	argsStr := " " + strings.Join(args, " ") + " "

	for _, extraArg := range extraArgs {
		if !strings.Contains(argsStr, " "+extraArg+" ") {
			t.Errorf("buildArgs() output missing expected extra argument: %s\nGot: %s", extraArg, argsStr)
		}
	}
}

func TestFormatCommand(t *testing.T) {
	got := FormatCommand("qemu-system-x86_64", []string{"-m", "4G", "-cpu", "host", "-drive", "file=/x.img"})
	want := "qemu-system-x86_64 \\\n  -m 4G \\\n  -cpu host \\\n  -drive file=/x.img"
	if got != want {
		t.Errorf("FormatCommand mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestRunVMDryRun(t *testing.T) {
	if err := RunVM(context.Background(), "/bin/false", []string{"--ignored"}, RunOptions{DryRun: true}); err != nil {
		t.Errorf("dry-run RunVM should not error, got: %v", err)
	}
}

func TestX86ConsoleMonitorPort(t *testing.T) {
	v, err := CreateVM("x86_64")
	if err != nil {
		t.Fatalf("CreateVM(x86_64): %v", err)
	}
	arch := v.(*archVM)
	arch.MonitorPort = 4444
	args := arch.buildArgs()

	var hasMonitorTelnet, hasMonStdio bool
	for i, a := range args {
		if a == "-monitor" && i+1 < len(args) && args[i+1] == "telnet:127.0.0.1:4444,server,nowait" {
			hasMonitorTelnet = true
		}
		if a == "mon:stdio" {
			hasMonStdio = true
		}
	}
	if !hasMonitorTelnet {
		t.Errorf("expected args to contain -monitor telnet:127.0.0.1:4444,server,nowait, got: %v", args)
	}
	if !hasMonStdio {
		t.Errorf("expected args to still contain mon:stdio, got: %v", args)
	}
}

func TestSSHBindHostfwd(t *testing.T) {
	tests := []struct {
		name     string
		sshBind  string
		expected string
	}{
		{
			name:     "explicit 127.0.0.1",
			sshBind:  "127.0.0.1",
			expected: "hostfwd=tcp:127.0.0.1:2222-:22",
		},
		{
			name:     "explicit 0.0.0.0",
			sshBind:  "0.0.0.0",
			expected: "hostfwd=tcp:0.0.0.0:2222-:22",
		},
		{
			name:     "empty fallback to 127.0.0.1",
			sshBind:  "",
			expected: "hostfwd=tcp:127.0.0.1:2222-:22",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := CreateVM("x86_64")
			if err != nil {
				t.Fatalf("CreateVM(x86_64): %v", err)
			}
			arch := v.(*archVM)
			arch.SSHBind = tt.sshBind
			netArgs := arch.GetNetworkArgs()
			joined := strings.Join(netArgs, " ")
			if !strings.Contains(joined, tt.expected) {
				t.Errorf("GetNetworkArgs() = %v, want to contain %q", netArgs, tt.expected)
			}
		})
	}
}

func TestUEFIVarsFormatDetection(t *testing.T) {
	v, err := CreateVM("aarch64")
	if err != nil {
		t.Fatalf("CreateVM(aarch64): %v", err)
	}
	arch := v.(*archVM)
	tmpDir := t.TempDir()

	fwPath := filepath.Join(tmpDir, "fw.bin")
	if err := os.WriteFile(fwPath, []byte("fake_fw"), 0644); err != nil {
		t.Fatal(err)
	}
	arch.FirmwarePath = fwPath
	arch.DiskPath = filepath.Join(tmpDir, "disk.qcow2")
	diskVarsPath := arch.DiskPath + ".vars"

	// Subtest 1: qcow2 magic temp file
	qcow2VarsPath := filepath.Join(tmpDir, "custom_qcow2.vars")
	if err := os.WriteFile(qcow2VarsPath, []byte("QFI\xfb\x00\x00\x00\x03"), 0644); err != nil {
		t.Fatal(err)
	}
	arch.UEFIVars = qcow2VarsPath

	args := arch.GetArchArgs()
	argsStr := strings.Join(args, " ")
	expectedQcow2Drive := fmt.Sprintf("if=pflash,format=qcow2,file=%s", qcow2VarsPath)
	if !strings.Contains(argsStr, expectedQcow2Drive) {
		t.Errorf("GetArchArgs() missing %q, got: %v", expectedQcow2Drive, args)
	}
	if _, err := os.Stat(diskVarsPath); !os.IsNotExist(err) {
		t.Errorf("expected %s not to be created, but it exists", diskVarsPath)
	}

	// Subtest 2: raw file
	rawVarsPath := filepath.Join(tmpDir, "custom_raw.vars")
	if err := os.WriteFile(rawVarsPath, []byte("RAW_FORMAT_MAGIC"), 0644); err != nil {
		t.Fatal(err)
	}
	arch.UEFIVars = rawVarsPath

	args = arch.GetArchArgs()
	argsStr = strings.Join(args, " ")
	expectedRawDrive := fmt.Sprintf("if=pflash,format=raw,file=%s", rawVarsPath)
	if !strings.Contains(argsStr, expectedRawDrive) {
		t.Errorf("GetArchArgs() missing %q, got: %v", expectedRawDrive, args)
	}
	if _, err := os.Stat(diskVarsPath); !os.IsNotExist(err) {
		t.Errorf("expected %s not to be created, but it exists", diskVarsPath)
	}
}

func TestAARCH64DryRunUEFI(t *testing.T) {
	v, err := CreateVM("aarch64")
	if err != nil {
		t.Fatalf("CreateVM(aarch64): %v", err)
	}
	arch := v.(*archVM)
	tmpDir := t.TempDir()

	fwPath := filepath.Join(tmpDir, "fw.bin")
	if err := os.WriteFile(fwPath, []byte("fake_fw"), 0644); err != nil {
		t.Fatal(err)
	}
	tplPath := filepath.Join(tmpDir, "vars_template.bin")
	if err := os.WriteFile(tplPath, []byte("template_bytes"), 0644); err != nil {
		t.Fatal(err)
	}

	arch.FirmwarePath = fwPath
	arch.VarsTemplatePath = tplPath
	arch.DiskPath = filepath.Join(tmpDir, "dryrun_disk.qcow2")
	arch.DryRun = true

	varsPath := arch.DiskPath + ".vars"

	args := arch.GetArchArgs()
	argsStr := strings.Join(args, " ")
	expectedDrive := fmt.Sprintf("if=pflash,format=raw,file=%s", varsPath)
	if !strings.Contains(argsStr, expectedDrive) {
		t.Errorf("GetArchArgs() missing expected vars drive %q, got: %v", expectedDrive, args)
	}

	if _, err := os.Stat(varsPath); !os.IsNotExist(err) {
		t.Errorf("expected varsPath %s not to be created when DryRun=true", varsPath)
	}
}

func TestRunVMExitErrors(t *testing.T) {
	ctx := context.Background()

	// 1. RunVM with binary "false" => errors.As *ExitError Code==1
	err := RunVM(ctx, "false", nil, RunOptions{})
	if err == nil {
		t.Fatalf("expected error from RunVM('false'), got nil")
	}
	var exitErr *ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected *ExitError, got %T: %v", err, err)
	}
	if exitErr.Code != 1 {
		t.Errorf("expected Code==1, got %d", exitErr.Code)
	}
	if exitErr.Signal != "" {
		t.Errorf("expected empty Signal, got %q", exitErr.Signal)
	}
	if exitErr.Error() != "QEMU exited with status 1" {
		t.Errorf("expected 'QEMU exited with status 1', got %q", exitErr.Error())
	}

	// 2. "sh -c 'kill -TERM $$'" => Signal=="terminated"
	err = RunVM(ctx, "sh", []string{"-c", "kill -TERM $$"}, RunOptions{})
	if err == nil {
		t.Fatalf("expected error from kill -TERM, got nil")
	}
	exitErr = nil
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected *ExitError, got %T: %v", err, err)
	}
	if exitErr.Signal != "terminated" {
		t.Errorf("expected Signal=='terminated', got %q", exitErr.Signal)
	}
	if exitErr.Error() != "QEMU terminated by signal terminated" {
		t.Errorf("expected 'QEMU terminated by signal terminated', got %q", exitErr.Error())
	}

	// 3. Ctx cancel on "sleep 30" returns within 15s
	cancelCtx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	err = RunVM(cancelCtx, "sleep", []string{"30"}, RunOptions{})
	elapsed := time.Since(start)
	if elapsed > 15*time.Second {
		t.Errorf("expected RunVM with canceled context to return within 15s, took %v", elapsed)
	}
	if err == nil {
		t.Errorf("expected error from canceled RunVM, got nil")
	}
}

func TestGetMissingQEMUBinariesDeterministic(t *testing.T) {
	call1 := GetMissingQEMUBinaries()
	call2 := GetMissingQEMUBinaries()

	if !slices.Equal(call1, call2) {
		t.Fatalf("GetMissingQEMUBinaries() non-deterministic: %v != %v", call1, call2)
	}

	var expected []string
	for _, s := range archSpecs {
		if slices.Contains(call1, s.Arch) {
			expected = append(expected, s.Arch)
		}
	}
	if !slices.Equal(call1, expected) {
		t.Errorf("GetMissingQEMUBinaries() order mismatch: got %v, want %v", call1, expected)
	}
}

func TestValidateDiskPathAndUEFIVars(t *testing.T) {
	// BaseVM.Validate does not error on empty DiskPath
	mock := NewMockVM()
	base := NewBaseVM()
	base.self = &mockWithBinary{MockVM: mock, bin: "ls"}
	base.DiskPath = ""
	if err := base.Validate(); err != nil {
		t.Errorf("BaseVM.Validate() should not fail on empty DiskPath, got: %v", err)
	}

	// archVM.Validate with UEFIVars on unsupported arch (x86_64)
	x86, err := CreateVM("x86_64")
	if err != nil {
		t.Fatal(err)
	}
	x86Arch := x86.(*archVM)
	x86Arch.spec.Binary = "ls"
	x86Arch.UEFIVars = "/some/vars/file"
	err = x86Arch.Validate()
	if err == nil || !strings.Contains(err.Error(), "--uefi-vars is only supported on architectures with UEFI firmware (aarch64)") {
		t.Errorf("expected --uefi-vars unsupported error, got: %v", err)
	}

	// archVM.Validate with UEFIVars missing file on aarch64
	arm, err := CreateVM("aarch64")
	if err != nil {
		t.Fatal(err)
	}
	armArch := arm.(*archVM)
	armArch.spec.Binary = "ls"
	armArch.UEFIVars = "/nonexistent/vars/file/123456"
	err = armArch.Validate()
	if err == nil || !strings.Contains(err.Error(), "UEFI vars file not found") {
		t.Errorf("expected UEFI vars file not found error, got: %v", err)
	}

	// archVM.Validate with UEFIVars valid file on aarch64
	validVars := filepath.Join(t.TempDir(), "vars.fd")
	if err := os.WriteFile(validVars, []byte("vars"), 0644); err != nil {
		t.Fatal(err)
	}
	armArch.UEFIVars = validVars
	if err := armArch.Validate(); err != nil {
		t.Errorf("expected valid UEFIVars to succeed, got: %v", err)
	}
}

type mockWithBinary struct {
	*MockVM
	bin string
}

func (m *mockWithBinary) QEMUBinary() string { return m.bin }
