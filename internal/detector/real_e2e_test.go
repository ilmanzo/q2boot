//go:build e2e

package detector

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectByVirtCatReal(t *testing.T) {
	dir := os.Getenv("Q2BOOT_E2E_IMAGES")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatalf("could not determine home dir: %v", err)
		}
		dir = filepath.Join(home, "Downloads")
	}

	arches := []string{"x86_64", "aarch64", "ppc64le", "s390x"}
	for _, arch := range arches {
		t.Run(arch, func(t *testing.T) {
			if _, err := exec.LookPath("virt-cat"); err != nil {
				t.Skip("virt-cat not found")
			}
			matches, err := filepath.Glob(filepath.Join(dir, "*"+arch+"*.qcow2"))
			if err != nil {
				t.Fatalf("glob failed: %v", err)
			}
			var candidate string
			for _, m := range matches {
				if !strings.Contains(filepath.Base(m), "uefi-vars") {
					candidate = m
					break
				}
			}
			if candidate == "" {
				t.Skipf("no %s image found in %s", arch, dir)
			}
			got, err := detectByVirtCat(candidate)
			if err != nil {
				if strings.Contains(err.Error(), "ccw") {
					t.Skipf("%s: libguestfs inspection cannot resolve s390x ccw device paths: %v", candidate, err)
				}
				t.Fatalf("%s: detectByVirtCat error: %v", candidate, err)
			}
			if got != arch {
				t.Errorf("%s: got %q, want %q", candidate, got, arch)
			}
		})
	}
}
