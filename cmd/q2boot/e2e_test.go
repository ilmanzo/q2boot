//go:build e2e

package main_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type logReader struct {
	mu   sync.Mutex
	path string
}

func newLogReader(path string) *logReader {
	return &logReader{path: path}
}

func (r *logReader) contains(needle []byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := os.ReadFile(r.path)
	if err != nil {
		return false
	}
	return bytes.Contains(data, needle)
}

func (r *logReader) tail(lines int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := os.ReadFile(r.path)
	if err != nil {
		return fmt.Sprintf("<error reading log: %v>", err)
	}
	allLines := strings.Split(string(data), "\n")
	if len(allLines) > 0 && allLines[len(allLines)-1] == "" {
		allLines = allLines[:len(allLines)-1]
	}
	if len(allLines) > lines {
		allLines = allLines[len(allLines)-lines:]
	}
	return strings.Join(allLines, "\n")
}

type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestE2E(t *testing.T) {
	if _, err := exec.LookPath("sshpass"); err != nil {
		t.Skip("sshpass not found")
	}

	q2bootBin := filepath.Join(t.TempDir(), "q2boot")
	buildCmd := exec.Command("go", "build", "-o", q2bootBin, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build q2boot: %v\nOutput: %s", err, string(out))
	}

	arches := []string{"x86_64", "aarch64", "ppc64le", "s390x"}
	for _, arch := range arches {
		t.Run(arch, func(t *testing.T) {
			t.Parallel()
			image, uefiVars, err := findImage(arch)
			if err != nil || image == "" {
				t.Skipf("disk image for %s not found", arch)
			}
			runQ2Boot(t, q2bootBin, arch, image, uefiVars)
		})
	}

	if os.Getenv("Q2BOOT_E2E_BOTH") == "1" {
		t.Run("aarch64-no-uefi", func(t *testing.T) {
			t.Parallel()
			image, _, err := findImage("aarch64")
			if err != nil || image == "" {
				t.Skip("disk image for aarch64 not found")
			}
			runQ2Boot(t, q2bootBin, "aarch64", image, "")
		})
	}
}

func getArchTimeout(arch string) time.Duration {
	envKey := "Q2BOOT_E2E_TIMEOUT_" + strings.ToUpper(arch)
	if val := os.Getenv(envKey); val != "" {
		if sec, err := strconv.Atoi(val); err == nil && sec > 0 {
			return time.Duration(sec) * time.Second
		}
	}
	switch arch {
	case "x86_64":
		return 4 * time.Minute
	case "aarch64":
		return 10 * time.Minute
	case "s390x":
		return 10 * time.Minute
	case "ppc64le":
		return 25 * time.Minute
	default:
		return 10 * time.Minute
	}
}

func assertSSHPortBinding(t *testing.T, port int) {
	t.Helper()

	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 5*time.Second)
	if err != nil {
		t.Fatalf("expected SSH port %d to listen on 127.0.0.1: %v", port, err)
	}
	conn.Close()

	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return
	}
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
			target := net.JoinHostPort(ip.String(), strconv.Itoa(port))
			conn, err := net.DialTimeout("tcp", target, 500*time.Millisecond)
			if err == nil {
				conn.Close()
				t.Fatalf("security violation: SSH port %d is reachable on non-loopback IP %s", port, ip.String())
			}
		}
	}
}

func findImage(arch string) (imagePath, uefiVarsPath string, err error) {
	dir := os.Getenv("Q2BOOT_E2E_IMAGES")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", fmt.Errorf("user home dir: %w", err)
		}
		dir = filepath.Join(home, "Downloads")
	}

	pattern := filepath.Join(dir, "*sle-*-"+arch+"-*.qcow2")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return "", "", fmt.Errorf("glob %s: %w", pattern, err)
	}

	for _, m := range matches {
		if !strings.Contains(filepath.Base(m), "uefi-vars") {
			imagePath = m
			break
		}
	}

	if arch == "aarch64" {
		varsPattern := filepath.Join(dir, "*aarch64-uefi-vars.qcow2")
		varsMatches, _ := filepath.Glob(varsPattern)
		if len(varsMatches) > 0 {
			uefiVarsPath = varsMatches[0]
		}
	}

	return imagePath, uefiVarsPath, nil
}

func runQ2Boot(t *testing.T, q2bootBin, arch, image, uefiVars string) {
	t.Helper()

	timeout := getArchTimeout(arch)
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()

	sshPort, err := getFreePort()
	if err != nil {
		t.Fatalf("failed to allocate SSH port: %v", err)
	}
	var monitorPort int
	for {
		monitorPort, err = getFreePort()
		if err != nil {
			t.Fatalf("failed to allocate monitor port: %v", err)
		}
		if monitorPort != sshPort {
			break
		}
	}

	logFile := filepath.Join(t.TempDir(), "serial.log")
	args := []string{
		image,
		"-a", arch,
		"--ssh-port", strconv.Itoa(sshPort),
		"--monitor-port", strconv.Itoa(monitorPort),
		"--log-file", logFile,
	}
	if uefiVars != "" {
		args = append(args, "--uefi-vars", uefiVars)
	}

	cmd := exec.CommandContext(ctx, q2bootBin, args...)

	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "XDG_CONFIG_HOME=") && !strings.HasPrefix(e, "HOME=") {
			env = append(env, e)
		}
	}
	cmd.Env = append(env, "XDG_CONFIG_HOME="+t.TempDir(), "HOME="+t.TempDir())

	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("failed to open stdin pipe: %v", err)
	}

	var stderr safeBuffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start q2boot: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})

	cmdDone := make(chan error, 1)
	go func() {
		cmdDone <- cmd.Wait()
	}()

	// GRUB waits forever on x86_64 and ppc64le serial consoles; press Enter periodically.
	stdinCtx, cancelStdin := context.WithCancel(ctx)
	defer cancelStdin()

	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stdinCtx.Done():
				_ = stdin.Close()
				return
			case <-ticker.C:
				if _, err := stdin.Write([]byte("\n")); err != nil {
					_ = stdin.Close()
					return
				}
			}
		}
	}()

	reader := newLogReader(logFile)
	if err := waitForLogin(ctx, reader, cmdDone); err != nil {
		t.Fatalf("failed waiting for login: %v\nLast 40 lines of serial log:\n%s\nStderr:\n%s",
			err, reader.tail(40), stderr.String())
	}
	cancelStdin()

	assertSSHPortBinding(t, sshPort)

	if err := sshUname(ctx, sshPort, arch); err != nil {
		t.Fatalf("SSH verification failed: %v", err)
	}

	// Regression test for monitor bug in console mode.
	if err := quitViaMonitor(monitorPort); err != nil {
		t.Fatalf("failed to quit via monitor on port %d: %v", monitorPort, err)
	}

	select {
	case <-cmdDone:
	case <-time.After(30 * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		t.Fatal("q2boot did not exit within 30s after quit command")
	}
}

func waitForLogin(ctx context.Context, reader *logReader, cmdDone <-chan error) error {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	loginBytes := []byte("login:")
	for {
		if reader.contains(loginBytes) {
			return nil
		}
		select {
		case <-ctx.Done():
			if reader.contains(loginBytes) {
				return nil
			}
			return fmt.Errorf("timeout waiting for login: %w", ctx.Err())
		case err := <-cmdDone:
			if reader.contains(loginBytes) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("q2boot exited prematurely: %w", err)
			}
			return errors.New("q2boot exited prematurely with exit status 0")
		case <-ticker.C:
		}
	}
}

func sshUname(ctx context.Context, port int, arch string) error {
	pw := os.Getenv("Q2BOOT_E2E_PASSWORD")
	if pw == "" {
		pw = "nots3cr3t"
	}

	var lastErr error
	var lastStderr string
	for attempt := 1; attempt <= 24; attempt++ {
		cmd := exec.CommandContext(ctx, "sshpass",
			"-p", pw,
			"ssh",
			"-p", strconv.Itoa(port),
			"-o", "StrictHostKeyChecking=no",
			"-o", "UserKnownHostsFile=/dev/null",
			"-o", "ConnectTimeout=10",
			"-o", "PreferredAuthentications=password",
			"root@127.0.0.1",
			"uname", "-m",
		)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err == nil {
			got := strings.TrimSpace(string(out))
			if got != arch {
				return fmt.Errorf("unexpected uname -m output: got %q, want %q", got, arch)
			}
			return nil
		}
		lastErr = err
		lastStderr = strings.TrimSpace(stderr.String())
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	return fmt.Errorf("ssh failed after 24 attempts: %w (stderr: %s)", lastErr, lastStderr)
}

func quitViaMonitor(port int) error {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 5*time.Second)
	if err != nil {
		return fmt.Errorf("monitor connection refused: %w", err)
	}
	defer conn.Close()

	if _, err := conn.Write([]byte("quit\n")); err != nil {
		return fmt.Errorf("failed to send quit command: %w", err)
	}
	return nil
}

func getFreePort() (int, error) {
	addr, err := net.ResolveTCPAddr("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	l, err := net.ListenTCP("tcp", addr)
	if err != nil {
		return 0, err
	}
	port := l.Addr().(*net.TCPAddr).Port
	return port, l.Close()
}
