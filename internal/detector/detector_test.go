package detector

import (
	"encoding/binary"
	"os"
	"runtime"
	"strings"
	"testing"
)

// Filename detection must run first so a recognizably-named image short-circuits
// the slow virt-cat path. We confirm by passing a non-existent disk path whose
// name still encodes the arch — virt-cat would fail, filename match returns.
func TestDetectArchitecturePrefersFilename(t *testing.T) {
	cases := map[string]string{
		"/no/such/path/openSUSE-Tumbleweed-x86_64.qcow2": "x86_64",
		"/no/such/path/ubuntu-24.04-aarch64.img":         "aarch64",
		"/no/such/path/fedora_ppc64le.raw":               "ppc64le",
		"/no/such/path/sles15@s390x.qcow2":               "s390x",
	}
	for path, want := range cases {
		got, err := DetectArchitecture(path)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", path, err)
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

func TestDetectArchitectureEmptyPath(t *testing.T) {
	if _, err := DetectArchitecture(""); err == nil {
		t.Fatal("expected error for empty path")
	}
}

func TestDetectByFilename(t *testing.T) {
	// Matching must apply only to filepath.Base(diskPath)
	if _, err := detectByFilename("/x/aarch64-stuff/img.qcow2"); err == nil {
		t.Error("expected error for arch token in directory path, got nil")
	}

	cases := map[string]string{
		"foo@s390x-kvm.qcow2":           "s390x",
		"a-x86_64.qcow2":                "x86_64",
		"/path/to/my_image-aarch64.raw": "aarch64",
		"fedora_ppc64le.qcow2":          "ppc64le",
	}
	for path, want := range cases {
		got, err := detectByFilename(path)
		if err != nil {
			t.Errorf("%s: unexpected error: %v", path, err)
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

func TestArchFromELF_HostBinary(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("host binary test requires amd64")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatalf("os.ReadFile(%s): %v", exe, err)
	}
	got, err := archFromELF(data)
	if err != nil {
		t.Fatalf("archFromELF host binary: %v", err)
	}
	if got != "x86_64" {
		t.Errorf("host binary: got %q, want %q", got, "x86_64")
	}
}

func makeMinimalELF64(data byte, machine uint16) []byte {
	hdr := make([]byte, 64)
	copy(hdr[0:4], []byte{0x7f, 'E', 'L', 'F'})
	hdr[4] = 2 // ELFCLASS64
	hdr[5] = data
	hdr[6] = 1 // EV_CURRENT

	var order binary.ByteOrder
	if data == 1 {
		order = binary.LittleEndian
	} else {
		order = binary.BigEndian
	}
	order.PutUint16(hdr[16:18], 2)       // ET_EXEC
	order.PutUint16(hdr[18:20], machine) // e_machine
	order.PutUint32(hdr[20:24], 1)       // EV_CURRENT
	order.PutUint16(hdr[52:54], 64)      // e_ehsize
	return hdr
}

func TestArchFromELF_SyntheticHeaders(t *testing.T) {
	tests := []struct {
		name        string
		data        byte
		machine     uint16
		wantArch    string
		wantErr     bool
		errContains string
	}{
		{name: "x86_64", data: 1, machine: 62, wantArch: "x86_64"},
		{name: "aarch64", data: 1, machine: 0xb7, wantArch: "aarch64"},
		{name: "ppc64le", data: 1, machine: 0x15, wantArch: "ppc64le"},
		{name: "s390x", data: 2, machine: 0x16, wantArch: "s390x"},
		{
			name:        "ppc64_be",
			data:        2,
			machine:     0x15,
			wantErr:     true,
			errContains: "big-endian ppc64 is not supported",
		},
		{
			name:        "unsupported_machine",
			data:        1,
			machine:     40, // EM_ARM
			wantErr:     true,
			errContains: "EM_ARM",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hdr := makeMinimalELF64(tc.data, tc.machine)
			got, err := archFromELF(hdr)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (arch: %q)", got)
				}
				if tc.errContains != "" && !strings.Contains(err.Error(), tc.errContains) {
					t.Errorf("error %q does not contain %q", err.Error(), tc.errContains)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.wantArch {
				t.Errorf("got %q, want %q", got, tc.wantArch)
			}
		})
	}

	t.Run("garbage_bytes", func(t *testing.T) {
		if _, err := archFromELF([]byte("not-an-elf-header-just-garbage")); err == nil {
			t.Error("expected error for garbage bytes, got nil")
		}
	})
}
