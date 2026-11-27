package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ilmanzo/q2boot/internal/config"
)

// FormatCommand renders binary + args one token per line, splitting at each
// QEMU flag (`-foo`) so the structure is reviewable. Used by --confirm,
// --dry-run, and the regular launch banner.
func FormatCommand(binary string, args []string) string {
	var b strings.Builder
	b.WriteString(binary)
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			b.WriteString(" \\\n  ")
		} else {
			b.WriteByte(' ')
		}
		b.WriteString(a)
	}
	return b.String()
}

const (
	localhostAddress   = "127.0.0.1"
	tcpNetworkProtocol = "tcp"
	monitorProtocol    = "telnet"
	audioDeviceID      = "snd0"
	audioDeviceType    = "none"
	snapshotArgument   = "-snapshot"
)

type VM interface {
	QEMUBinary() string
	GetArchArgs() []string
	GetDiskArgs() []string
	GetNetworkArgs() []string
	GetGraphicalArgs() []string
	GetNonGraphicalDisplayArgs() []string
	Configure(cfg *config.VMConfig)
	Validate() error
	Run(ctx context.Context) error
}

// BaseVM embeds VMConfig so concrete arch types read v.CPU/v.RAMGb/etc.
// directly. `self` holds the embedding concrete type so the promoted
// Validate/Run can dispatch into the arch-specific methods; constructors
// MUST set it or BaseVM.Validate/Run nil-derefs.
type BaseVM struct {
	*config.VMConfig
	self         VM
	FirmwarePath string
}

func NewBaseVM() *BaseVM {
	return &BaseVM{VMConfig: config.DefaultConfig()}
}

func (v *BaseVM) Configure(cfg *config.VMConfig) {
	v.VMConfig = cfg
}

func ValidateQEMUBinary(binary string) error {
	_, err := exec.LookPath(binary)
	if err != nil {
		instructions := GetInstallationInstructions(binary)
		return fmt.Errorf("QEMU binary '%s' not found in PATH. %s\nError: %v", binary, instructions, err)
	}
	return nil
}

func isPortAvailable(host string, port uint16) bool {
	listener, err := net.Listen(tcpNetworkProtocol, net.JoinHostPort(host, fmt.Sprintf("%d", port)))
	if err != nil {
		return false
	}
	listener.Close()
	return true
}

func validatePortsAvailable(sshBind string, sshPort, monitorPort uint16) error {
	if sshBind == "" {
		sshBind = localhostAddress
	}
	if !isPortAvailable(sshBind, sshPort) {
		return fmt.Errorf("SSH port %d is already in use. Please choose a different port using --ssh-port", sshPort)
	}

	if monitorPort > 0 && !isPortAvailable(localhostAddress, monitorPort) {
		return fmt.Errorf("monitor port %d is already in use. Please choose a different port using --monitor-port", monitorPort)
	}

	return nil
}

func (v *BaseVM) Validate() error {
	if err := ValidateQEMUBinary(v.self.QEMUBinary()); err != nil {
		return err
	}
	if err := validatePortsAvailable(v.SSHBind, v.SSHPort, v.MonitorPort); err != nil {
		return err
	}
	return nil
}

func (v *BaseVM) buildArgs() []string {
	var args []string
	args = append(args, v.self.GetArchArgs()...)
	args = append(args, "-smp", fmt.Sprintf("%d", v.CPU))
	args = append(args, "-m", fmt.Sprintf("%dG", v.RAMGb))
	args = append(args, v.self.GetDiskArgs()...)
	args = append(args, v.self.GetNetworkArgs()...)
	if len(v.ExtraQemuArgs) > 0 {
		args = append(args, v.ExtraQemuArgs...)
	}
	args = append(args, "-audiodev", fmt.Sprintf("%s,id=%s", audioDeviceType, audioDeviceID))

	if v.Graphical {
		graphicalArgs := v.self.GetGraphicalArgs()
		args = append(args, graphicalArgs...)
		// Graphical-via-`-nographic` (s390x) takes over stdio; suppress the
		// default monitor to avoid a conflict.
		if slices.Contains(graphicalArgs, "-nographic") && v.MonitorPort == 0 {
			args = append(args, "-monitor", "none")
		}
	} else {
		args = append(args, v.self.GetNonGraphicalDisplayArgs()...)
		if !v.WriteMode {
			args = append(args, snapshotArgument)
		}
	}

	if v.MonitorPort > 0 {
		args = append(args, "-monitor", fmt.Sprintf("%s:%s:%d,server,nowait", monitorProtocol, localhostAddress, v.MonitorPort))
	} else if !v.Graphical {
		// Console mode without an explicit monitor would otherwise grab stdio.
		if !slices.Contains(args, "-monitor") && !slices.Contains(args, "mon:stdio") {
			args = append(args, "-monitor", "none")
		}
	}

	return args
}

type RunOptions struct {
	Confirm bool
	DryRun  bool
	LogFile string
}

type ExitError struct {
	Code   int
	Signal string
}

func (e *ExitError) Error() string {
	if e.Signal != "" {
		return fmt.Sprintf("QEMU terminated by signal %s", e.Signal)
	}
	return fmt.Sprintf("QEMU exited with status %d", e.Code)
}

func (v *BaseVM) Run(ctx context.Context) error {
	args := v.buildArgs()
	return RunVM(ctx, v.self.QEMUBinary(), args, RunOptions{
		Confirm: v.Confirm,
		DryRun:  v.DryRun,
		LogFile: v.LogFile,
	})
}

func RunVM(ctx context.Context, binary string, args []string, opt RunOptions) error {
	fmt.Println("Starting QEMU with the following command:")
	fmt.Println(FormatCommand(binary, args))

	if opt.DryRun {
		fmt.Println("\n--dry-run: not executing QEMU.")
		return nil
	}

	if opt.Confirm {
		fmt.Print("\nPress Enter to continue...")
		var input string
		fmt.Scanln(&input)
	}

	var stdout io.Writer = os.Stdout
	if opt.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(opt.LogFile), 0700); err != nil {
			return fmt.Errorf("failed to create log directory: %w", err)
		}
		f, err := os.OpenFile(opt.LogFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
		if err != nil {
			return fmt.Errorf("failed to open log file %s: %w", opt.LogFile, err)
		}
		defer f.Close()
		stdout = io.MultiWriter(os.Stdout, f)
	}

	// exec.Command takes an explicit argv (no shell), so user-supplied
	// --qemu-extra strings cannot inject extra commands via metacharacters
	// — each element becomes one argv slot verbatim. They CAN still pass
	// arbitrary QEMU flags, which is the point of the feature; the boundary
	// here is "no shell injection", not "no QEMU misuse".
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	cmd.Stdin = os.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr

	err := cmd.Run()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				return &ExitError{Signal: ws.Signal().String()}
			}
			return &ExitError{Code: exitErr.ExitCode()}
		}
		return fmt.Errorf("failed to start QEMU: %w", err)
	}
	return nil
}
