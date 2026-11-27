package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ilmanzo/q2boot/internal/config"
	"github.com/ilmanzo/q2boot/internal/detector"
	"github.com/ilmanzo/q2boot/internal/downloader"
	"github.com/ilmanzo/q2boot/internal/vm"
)

var (
	// Version information - set by build flags
	version   = "dev"
	commit    = "unknown"
	buildTime = "unknown"
)

type configState int

const (
	configStateOK configState = iota
	configStateMissing
	configStateMigrated
	configStateInvalidFallback
)

func configPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir != "" {
		return filepath.Join(dir, "q2boot", "config.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".config", "q2boot", "config.json")
	}
	return filepath.Join(home, ".config", "q2boot", "config.json")
}

func loadConfig() (*config.VMConfig, string, configState) {
	path := configPath()
	loaded, migrated, err := config.Load(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return config.DefaultConfig(), path, configStateMissing
		}
		fmt.Fprintf(os.Stderr, "Error reading config file (using defaults): %v\n", err)
		return config.DefaultConfig(), path, configStateInvalidFallback
	}
	if migrated {
		return loaded, path, configStateMigrated
	}
	return loaded, path, configStateOK
}

func diskPathThenPassthrough(cmd *cobra.Command, args []string) error {
	n := cmd.ArgsLenAtDash()
	if n < 0 {
		n = len(args)
	}
	if n != 1 {
		return fmt.Errorf("requires exactly one disk image path (got %d). Use `--` to forward extra args to QEMU", n)
	}
	return nil
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("Q2Boot version: %s\n", version)
			fmt.Printf("Git commit:     %s\n", commit)
			fmt.Printf("Build time:     %s\n", buildTime)
			fmt.Printf("Supported architectures: %v\n", vm.SupportedArchitectures())

			fmt.Println("\nQEMU Binary Availability:")
			availability := vm.CheckAvailableQEMUBinaries()
			for _, arch := range vm.SupportedArchitectures() {
				status := "❌ Not Available"
				if availability[arch] {
					status = "✅ Available"
				}
				binary, _ := vm.GetQEMUBinaryForArch(arch)
				fmt.Printf("  %-8s %-22s %s\n", arch, binary, status)
			}

			missing := vm.GetMissingQEMUBinaries()
			if len(missing) > 0 {
				fmt.Println("\nTo install missing QEMU binaries:")
				for _, arch := range missing {
					binary, _ := vm.GetQEMUBinaryForArch(arch)
					fmt.Printf("- %s (%s):\n", arch, binary)
					fmt.Println(vm.GetInstallationInstructions(binary))
				}
			}
		},
	}
}

func backupConfig(path string) (err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	bakPath := path + ".bak"
	if fi, statErr := os.Stat(bakPath); statErr == nil && fi.IsDir() {
		return fmt.Errorf("%s is a directory", bakPath)
	}
	f, err := os.OpenFile(bakPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		bakPath = path + ".bak." + time.Now().Format("20060102T150405")
		f, err = os.OpenFile(bakPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	}
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()
	_, err = f.Write(data)
	return err
}

func persistConfig(path string, state configState, fileCfg *config.VMConfig, dryRun bool) {
	if dryRun {
		return
	}
	switch state {
	case configStateMissing:
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0700); err != nil {
			fmt.Fprintf(os.Stderr, "Error creating config directory %s: %v\n", dir, err)
		} else if err := config.Save(path, fileCfg); err != nil {
			fmt.Fprintf(os.Stderr, "Error creating config file %s: %v\n", path, err)
		} else {
			fmt.Fprintf(os.Stderr, "Created default config at %s\n", path)
		}
	case configStateMigrated:
		if err := backupConfig(path); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: cannot back up %s: %v; leaving config file untouched\n", path, err)
			return
		}
		if err := config.Save(path, fileCfg); err != nil {
			fmt.Fprintf(os.Stderr, "Error saving config file %s: %v\n", path, err)
		}
	}
}

func newRootCmd(cfg *config.VMConfig, path string, state configState) *cobra.Command {
	fileCfg := *cfg
	if cfg.ExtraQemuArgs != nil {
		fileCfg.ExtraQemuArgs = slices.Clone(cfg.ExtraQemuArgs)
	}

	var sha256Val string

	rootCmd := &cobra.Command{
		Use:     "q2boot [flags] <disk_image_path>",
		Version: version,
		Short:   "A handy QEMU VM launcher",
		Long: `Q2Boot is a command-line tool that wraps QEMU to provide a streamlined
experience for launching virtual machines. It automatically configures common
settings like KVM acceleration, virtio drivers, and networking while allowing
customization through both configuration files and command-line options.

For advanced use cases, you can pass custom arguments directly to QEMU using the -qemu-extra flag.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          diskPathThenPassthrough,
		RunE: func(cmd *cobra.Command, args []string) error {
			persistConfig(path, state, &fileCfg, cfg.DryRun)

			return runQ2Boot(cmd, args, cfg, sha256Val)
		},
	}

	rootCmd.AddCommand(newVersionCmd())
	rootCmd.AddCommand(NewCheckCmd())

	pf := rootCmd.PersistentFlags()
	pf.IntVarP(&cfg.CPU, "cpu", "c", cfg.CPU, "Number of CPU cores")
	pf.IntVarP(&cfg.RAMGb, "ram", "r", cfg.RAMGb, "Amount of RAM in GB")
	pf.StringVarP(&cfg.Arch, "arch", "a", cfg.Arch, "CPU architecture (x86_64, aarch64, ppc64le, s390x). Auto-detected from disk image if not specified")
	pf.StringVar(&cfg.SSHBind, "ssh-bind", cfg.SSHBind, "Host address for SSH forwarding")
	pf.Uint16VarP(&cfg.SSHPort, "ssh-port", "p", cfg.SSHPort, "Host port for SSH forwarding")
	pf.StringVarP(&cfg.LogFile, "log-file", "l", cfg.LogFile, "Path to the log file")
	pf.BoolVarP(&cfg.Graphical, "graphical", "g", cfg.Graphical, "Enable graphical console")
	pf.BoolVarP(&cfg.WriteMode, "write-mode", "w", cfg.WriteMode, "Enable write mode (changes are saved to disk)")
	pf.BoolVar(&cfg.Confirm, "confirm", cfg.Confirm, "Show command and wait for keypress before starting")
	pf.Uint16VarP(&cfg.MonitorPort, "monitor-port", "m", cfg.MonitorPort, "Port for the QEMU monitor (telnet)")
	pf.StringArrayVarP(&cfg.ExtraQemuArgs, "qemu-extra", "e", cfg.ExtraQemuArgs, "Extra arguments to pass to QEMU (can be specified multiple times)")
	pf.StringVar(&sha256Val, "sha256", "", "Expected SHA-256 hex digest of the disk image; aborts if it does not match")
	pf.BoolVar(&cfg.DryRun, "dry-run", cfg.DryRun, "Print the QEMU command that would be executed and exit")
	pf.StringVar(&cfg.UEFIVars, "uefi-vars", cfg.UEFIVars, "Existing UEFI NVRAM vars file (qcow2 or raw) for aarch64")

	return rootCmd
}

func detectArchitecture(diskPath string) (string, error) {
	fmt.Printf("Attempting to detect architecture from disk image: %s\n", diskPath)
	arch, err := detector.DetectArchitecture(diskPath)
	if err != nil {
		return "", err
	}
	fmt.Printf("Successfully detected architecture: %s\n", arch)
	return arch, nil
}

func runQ2Boot(cmd *cobra.Command, args []string, cfg *config.VMConfig, sha256Val string) error {
	cfg.DiskPath = args[0]
	if n := cmd.ArgsLenAtDash(); n >= 0 {
		cfg.ExtraQemuArgs = append(slices.Clone(cfg.ExtraQemuArgs), args[n:]...)
	}
	remote := downloader.IsRemote(cfg.DiskPath)

	if remote && cfg.WriteMode {
		return fmt.Errorf("--write-mode cannot be used with a remote image (%s): changes would be discarded with the downloaded temp file. Download the image first, then pass the local path", cfg.DiskPath)
	}

	if remote {
		localPath, cleanup, err := downloader.Download(cmd.Context(), cfg.DiskPath, sha256Val)
		if err != nil {
			return fmt.Errorf("failed to download image: %w", err)
		}
		defer cleanup()
		cfg.DiskPath = localPath
	} else {
		if _, err := os.Stat(cfg.DiskPath); err != nil {
			return fmt.Errorf("disk image not accessible: %w", err)
		}
		if sha256Val != "" {
			fmt.Printf("Verifying SHA-256 of %s...\n", cfg.DiskPath)
			if err := downloader.VerifySHA256(cfg.DiskPath, sha256Val); err != nil {
				return err
			}
			fmt.Println("SHA-256 OK.")
		}
	}

	if !cfg.Graphical && detector.HasLUKSPartition(cfg.DiskPath) {
		return fmt.Errorf("disk contains LUKS-encrypted partitions: use --graphical (-g) to enter the passphrase (serial console cannot relay keyboard input before the OS boots)")
	}

	if cfg.Arch == "" {
		detectedArch, err := detectArchitecture(cfg.DiskPath)
		if err != nil {
			return fmt.Errorf("architecture not specified and automatic detection failed: %w", err)
		}
		cfg.Arch = detectedArch
	}

	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("configuration validation failed: %w", err)
	}

	virtualMachine, err := vm.CreateVM(cfg.Arch)
	if err != nil {
		return err
	}
	virtualMachine.Configure(cfg)

	if err := virtualMachine.Validate(); err != nil {
		return fmt.Errorf("VM validation failed: %w", err)
	}

	fmt.Printf("Starting VM (arch=%s)\n", cfg.Arch)
	return virtualMachine.Run(cmd.Context())
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-ctx.Done(); stop() }()

	cfg, path, state := loadConfig()
	root := newRootCmd(cfg, path, state)
	if err := root.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "q2boot: %v\n", err)
		if exitErr, ok := errors.AsType[*vm.ExitError](err); ok {
			if exitErr.Signal == "" && exitErr.Code != 0 {
				os.Exit(exitErr.Code)
			}
		}
		os.Exit(1)
	}
}
