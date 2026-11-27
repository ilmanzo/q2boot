# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```sh
make build              # fmt + vet + build -> build/q2boot
make test               # go test -v ./...
make test-coverage      # writes coverage.html
make e2e-test           # go test -v -tags=e2e ./cmd/q2boot
make lint               # golangci-lint (if installed)

# Single test / package
go test -v -run TestName ./internal/vm
go test -v ./internal/config
```

Release builds bake `version`/`commit`/`buildTime` via `-ldflags` (see Makefile).

## Architecture

Entry: `cmd/q2boot/main.go` (cobra). Subcommands: root `runQ2Boot`, `version`, `check` (`check.go`).

Flow in `runQ2BootE`:
1. `loadConfig()` (no side effects) loads the file; `newRootCmd(cfg, path, state)` registers flags bound DIRECTLY to `cfg` fields with file values as defaults, so precedence **CLI flag > config file > defaults** falls out of pflag. No package-level flag globals. The file is created/migrated (`.bak`) only in `RunE` via `persistConfig`, never on `--dry-run`; it stores the pre-flag snapshot `fileCfg`. `--qemu-extra` is a `StringArray` (a `StringSlice` splits on commas).
2. If disk path is a remote URL (`http/https/ftp/smb`), `downloader.Download` fetches to a temp file with a `cleanup` func (deferred). Local paths are stat-checked for existence.
3. `--write-mode` is rejected when the disk is remote (changes would vanish with the temp file).
4. If `cfg.Arch == ""`, `detector.DetectArchitecture` runs: tries the filename regex first (`-arch`, `_arch`, `@arch` — instant, matches conventional distro image names), then falls back to `virt-cat <disk> /bin/sh | file -` (libguestfs ELF sniff, slow but reliable).
5. `cfg.Validate()` (pure value ranges) → `vm.CreateVM(arch)` → `Configure(cfg)` → `Validate()` (binary + port + disk-set check) → `Run(ctx)`. `main` uses `signal.NotifyContext`; QEMU exit is a `*vm.ExitError`.

### VM package (`internal/vm`)

Data-table architecture. **All four QEMU architectures share one implementation** (`archVM` in `specs.go`); the only per-arch surface is an `ArchSpec` entry in `archSpecs` describing:
- binary name + machine/cpu args
- disk/net bus device + IDs + extra device options
- whether `--graphical` should fall back to a serial console (ppc64le, s390x)
- optional UEFI firmware search paths (aarch64)
- per-distro package names (Ubuntu/SUSE/Arch) for install hints

`BaseVM` holds the shared runtime state (CPU/RAM/ports/etc.) plus a `self VM` pointer set in each constructor so the promoted `Validate()` / `Run()` methods can dispatch into the concrete type's arch-specific methods. **Forgetting `self = v` in a new constructor will nil-deref at Validate/Run time.**

`BaseVM.buildArgs` is the single place QEMU args are assembled; arch-specific code only returns its slice. Display/monitor handling has subtle interactions: graphical implemented via `-nographic` (s390x) suppresses default monitor; non-graphical adds `-snapshot` unless `WriteMode`; logfile mode rewires `-chardev`/`-mon`/`-serial` to mux stdio into the file.

`CreateVM` and `detector.DetectArchitecture` are declared as `var = func(...)` (not `func`) so tests can swap them. `internal/vm/mock_vm.go` provides a test double.

### Config (`internal/config`)

`VMConfig` is a plain struct with `json` tags. `config.Load(path)` / `config.Save(path, cfg)` use stdlib `encoding/json` — viper was removed. `Validate()` enforces only pure value ranges (CPU, RAM, port bounds, DiskPath non-empty); disk-existence is checked at the call site in `main.go`.

### Adding a new architecture

1. Append an `ArchSpec` entry to `archSpecs` in `internal/vm/specs.go`.
2. Add the arch token to the regex in `internal/detector/detector.go` (`archFilenameRe`) and add a virt-cat ELF-match branch in `detectByVirtCat`.

That's it. `factory.go` and the version/check commands derive everything they need from the spec table.

## Notes

- `cmd/q2boot/check.go` aliases `os.ReadFile`/`os.Stat`/`os.OpenFile` as package vars for test injection — preserve this when editing.
- Defaults live in one place: `config.DefaultConfig()` in `internal/config`. Flags take their defaults from the loaded cfg.
- e2e: `go test -tags=e2e -timeout 40m ./cmd/q2boot` boots real images from `$Q2BOOT_E2E_IMAGES` (default `~/Downloads`; `*<arch>*.qcow2`, root password `$Q2BOOT_E2E_PASSWORD`, default `nots3cr3t`); sends Enter on stdin for GRUB menus with no timeout. Needs `sshpass`.
- Run tests with `rtk proxy go test` (the rtk filter can hide failures).
