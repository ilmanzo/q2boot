package downloader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIsRemote(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"http://example.com/image.qcow2", true},
		{"https://example.com/image.qcow2", true},
		{"ftp://example.com/image.qcow2", true},
		{"smb://example.com/image.qcow2", true},
		{"file:///home/user/image.qcow2", false}, // file scheme treated as local/unsupported for download
		{"/home/user/image.qcow2", false},
		{"relative/path/image.qcow2", false},
		{"image.qcow2", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsRemote(tt.path); got != tt.want {
				t.Errorf("IsRemote(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestVerifySHA256(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "blob")
	if err := os.WriteFile(tmp, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	const helloHash = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"

	if err := VerifySHA256(tmp, helloHash); err != nil {
		t.Errorf("correct hash rejected: %v", err)
	}
	if err := VerifySHA256(tmp, "ABCDEF"+helloHash[6:]); err == nil {
		t.Error("wrong hash accepted")
	}
	if err := VerifySHA256(tmp, "tooShort"); err == nil {
		t.Error("short hash accepted")
	}
	if err := VerifySHA256(tmp, "zzzz"+helloHash[4:]); err == nil {
		t.Error("non-hex hash accepted")
	}
	if err := VerifySHA256("/no/such/file", helloHash); err == nil {
		t.Error("missing file accepted")
	}
}

func TestDownloadHTTPHeaderTimeout(t *testing.T) {
	// Server accepts the connection then stalls before writing any headers.
	orig := httpClient
	httpClient = &http.Client{
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 100 * time.Millisecond, // very short for the test
		},
	}
	defer func() { httpClient = orig }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second) // outlasts ResponseHeaderTimeout
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "out")
	err := downloadHTTP(context.Background(), srv.URL, dest, "")
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
}

func TestProgressReaderNonTTY(t *testing.T) {
	// Force non-TTY mode; should not crash and should still consume the stream.
	origTTY := IsTTY
	IsTTY = func() bool { return false }
	defer func() { IsTTY = origTTY }()

	data := bytes.Repeat([]byte{0xAB}, 1024)
	pr := newProgressReader(bytes.NewReader(data), int64(len(data)))
	n, err := io.Copy(io.Discard, pr)
	if err != nil {
		t.Fatal(err)
	}
	if n != int64(len(data)) {
		t.Errorf("read %d bytes, want %d", n, len(data))
	}
}

func TestDownloadSuccessWithSHA(t *testing.T) {
	cacheRoot := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cacheRoot)

	content := []byte("hello world image data")
	sum := sha256.Sum256(content)
	correctSHA := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(content)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	path, cleanup, err := Download(context.Background(), srv.URL, correctSHA)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cleanup == nil {
		t.Fatal("expected non-nil cleanup function")
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("content mismatch: got %q, want %q", got, content)
	}

	cleanup()

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("expected file to be deleted after cleanup, stat err: %v", err)
	}
}

func TestDownloadWrongSHA(t *testing.T) {
	cacheRoot := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cacheRoot)

	content := []byte("some payload content for download")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(content)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	wrongSHA := strings.Repeat("0", 64)
	path, cleanup, err := Download(context.Background(), srv.URL, wrongSHA)
	if err == nil {
		if cleanup != nil {
			cleanup()
		}
		t.Fatal("expected SHA mismatch error, got nil")
	}
	if !strings.Contains(err.Error(), "mismatch") {
		t.Errorf("expected error to contain %q, got %q", "mismatch", err.Error())
	}
	if path != "" {
		t.Errorf("expected empty path on error, got %q", path)
	}

	cacheDir := filepath.Join(cacheRoot, "q2boot")
	entries, err := os.ReadDir(cacheDir)
	if err == nil && len(entries) > 0 {
		t.Errorf("expected cache dir to be empty after SHA mismatch, found %d entries: %v", len(entries), entries)
	}
}

func TestDownloadContextCanceledMidBody(t *testing.T) {
	cacheRoot := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cacheRoot)

	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			_, _ = w.Write([]byte("initial chunk of data"))
			f.Flush()
		}
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()

	go func() {
		<-started
		cancel()
	}()

	path, cleanup, err := Download(ctx, srv.URL, "")
	if err == nil {
		if cleanup != nil {
			cleanup()
		}
		t.Fatal("expected error on cancelled context, got nil")
	}
	if path != "" {
		t.Errorf("expected empty path on error, got %q", path)
	}

	cacheDir := filepath.Join(cacheRoot, "q2boot")
	entries, err := os.ReadDir(cacheDir)
	if err == nil && len(entries) > 0 {
		t.Errorf("expected cache dir to be empty after context cancellation, found %d entries: %v", len(entries), entries)
	}
}
