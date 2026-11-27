package downloader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// httpClient sets connection-phase timeouts only. The body read is unbounded
// so multi-GB image downloads are not killed mid-transfer.
var httpClient = &http.Client{
	Transport: &http.Transport{
		DialContext: (&net.Dialer{
			Timeout: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	},
}

func normalizeSHA(expectedHex string) (string, error) {
	expectedHex = strings.ToLower(strings.TrimSpace(expectedHex))
	if len(expectedHex) != 64 {
		return "", fmt.Errorf("invalid SHA-256: expected 64 hex chars, got %d", len(expectedHex))
	}
	if _, err := hex.DecodeString(expectedHex); err != nil {
		return "", fmt.Errorf("invalid SHA-256: %w", err)
	}
	return expectedHex, nil
}

// VerifySHA256 returns nil iff the file at path hashes to expectedHex
// (case-insensitive). Use this for downloaded images: a fast Content-Length
// check catches truncation, but only a hash catches a tampered/wrong-file
// upstream.
func VerifySHA256(path, expectedHex string) error {
	norm, err := normalizeSHA(expectedHex)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("hash %s: %w", path, err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != norm {
		return fmt.Errorf("SHA-256 mismatch for %s:\n  got      %s\n  expected %s", path, got, norm)
	}
	return nil
}

func IsRemote(path string) bool {
	u, err := url.Parse(path)
	if err != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "ftp" || u.Scheme == "smb"
}

// Download returns (path, cleanup, err). cleanup deletes the temp file
// and must be called by the caller even on success. On any error, the temp
// file is removed before returning.
func Download(ctx context.Context, remoteURL, wantSHA string) (path string, cleanup func(), err error) {
	var normSHA string
	if wantSHA != "" {
		normSHA, err = normalizeSHA(wantSHA)
		if err != nil {
			return "", nil, err
		}
	}

	u, err := url.Parse(remoteURL)
	if err != nil {
		return "", nil, fmt.Errorf("invalid URL: %w", err)
	}

	userCacheDir, err := os.UserCacheDir()
	if err != nil {
		userCacheDir = os.TempDir()
	}
	dir := filepath.Join(userCacheDir, "q2boot")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", nil, fmt.Errorf("failed to create cache dir: %w", err)
	}

	ext := filepath.Ext(u.Path)
	if ext == "" {
		ext = ".qcow2"
	}

	tmpFile, err := os.CreateTemp(dir, "q2boot-download-*"+ext)
	if err != nil {
		return "", nil, fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()

	defer func() {
		if err != nil {
			_ = os.Remove(tmpPath)
		}
	}()

	fmt.Printf("Downloading %s to %s...\n", remoteURL, tmpPath)

	switch u.Scheme {
	case "http", "https":
		if err = downloadHTTP(ctx, remoteURL, tmpPath, normSHA); err != nil {
			return "", nil, err
		}
	case "ftp", "smb":
		if err = downloadCurl(ctx, remoteURL, tmpPath); err != nil {
			return "", nil, err
		}
		if normSHA != "" {
			if err = VerifySHA256(tmpPath, normSHA); err != nil {
				return "", nil, err
			}
		}
	default:
		return "", nil, fmt.Errorf("unsupported protocol: %s", u.Scheme)
	}

	fmt.Println("Download complete.")
	return tmpPath, func() { _ = os.Remove(tmpPath) }, nil
}

func downloadHTTP(ctx context.Context, url, dest, wantSHA string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bad status: %s", resp.Status)
	}

	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()

	pr := newProgressReader(resp.Body, resp.ContentLength)

	var dst io.Writer = out
	var h hash.Hash
	if wantSHA != "" {
		h = sha256.New()
		dst = io.MultiWriter(out, h)
	}

	// io.Copy surfaces partial-read errors (incl. unexpected EOF on a dropped
	// TCP stream) as a non-nil err, so a silent truncation is not possible
	// here. The post-copy length cross-check guards against a server that
	// advertises Content-Length but closes the stream cleanly mid-body.
	_, err = io.Copy(dst, pr)
	if pr.tty {
		fmt.Println()
	}
	if err != nil {
		return err
	}
	if pr.total > 0 && pr.current != pr.total {
		return fmt.Errorf("incomplete download: got %d bytes, expected %d", pr.current, pr.total)
	}
	if wantSHA != "" {
		got := hex.EncodeToString(h.Sum(nil))
		if got != wantSHA {
			return fmt.Errorf("SHA-256 mismatch for %s:\n  got      %s\n  expected %s", dest, got, wantSHA)
		}
	}
	return nil
}

// IsTTY reports whether stdout is a character device (terminal). When false
// the carriage-return progress bar would just spam log files, so callers
// switch to a quieter newline-per-step mode.
//
// stdout.Stat() may fail in odd environments (closed fd, runtime bugs); we
// conservatively assume non-TTY in that case.
var IsTTY = func() bool {
	st, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}

type progressReader struct {
	reader      io.Reader
	total       int64
	current     int64
	lastPercent int
	tty         bool
}

func newProgressReader(r io.Reader, total int64) *progressReader {
	return &progressReader{
		reader: r,
		total:  total,
		tty:    IsTTY(),
	}
}

func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.reader.Read(p)
	pr.current += int64(n)

	if pr.total > 0 {
		percent := int(float64(pr.current) / float64(pr.total) * 100)
		if percent > pr.lastPercent {
			// On TTY: overwrite with \r every percent. On a pipe/file: only
			// emit at 10% boundaries with a newline so logs stay scannable.
			if pr.tty {
				pr.lastPercent = percent
				fmt.Printf("\rDownloading... %d%%", percent)
			} else if percent/10 > pr.lastPercent/10 {
				pr.lastPercent = percent
				fmt.Printf("Downloading... %d%%\n", percent)
			}
		}
	} else if pr.tty {
		const mb = 1024 * 1024
		if pr.current/mb > (pr.current-int64(n))/mb {
			fmt.Printf("\rDownloading... %d MB", pr.current/mb)
		}
	}

	return n, err
}

func downloadCurl(ctx context.Context, url, dest string) error {
	if _, err := exec.LookPath("curl"); err != nil {
		return fmt.Errorf("curl is required for %s downloads but was not found in PATH", url)
	}
	cmd := exec.CommandContext(ctx, "curl", "-L", "-f", "-o", dest, url)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
