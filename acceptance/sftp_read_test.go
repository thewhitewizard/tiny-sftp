package acceptance_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withBigFile adds root/big.bin, 1.5 MiB of random bytes, to the fixture.
func withBigFile(t *testing.T) func(e *env) {
	return func(e *env) {
		big := make([]byte, 3<<19)
		_, err := rand.Read(big)
		must(t, err)
		must(t, os.WriteFile(e.path("root/big.bin"), big, 0o644))
	}
}

// Criteria 23 and 40 (/../a.txt is /a.txt): the bytes read equal the disk, whole files (one over
// 1 MiB) and reads at an offset.
func TestSFTPReadMatchesDisk(t *testing.T) {
	e, c := browse(t, withBigFile(t))
	for p, name := range map[string]string{"/a.txt": "a.txt", "sub/b.txt": "sub/b.txt", "/big.bin": "big.bin", "/../a.txt": "a.txt"} {
		t.Run(p, func(t *testing.T) {
			disk, err := os.ReadFile(filepath.Join(e.path("root"), name))
			must(t, err)
			f, err := c.Open(p)
			if err != nil {
				t.Fatalf("c23 open %q: %v", p, err)
			}
			defer f.Close()
			if got, err := io.ReadAll(f); err != nil || !bytes.Equal(got, disk) {
				t.Errorf("c23 read %q: got %d bytes, %v; want %d bytes equal to disk", p, len(got), err, len(disk))
			}
			for _, off := range []int64{0, 1, int64(len(disk)) / 2, int64(len(disk)) - 1} {
				buf := make([]byte, len(disk)-int(off))
				if n, err := f.ReadAt(buf, off); (err != nil && err != io.EOF) || !bytes.Equal(buf[:n], disk[off:]) {
					t.Errorf("c23 read %q at offset %d: got %d bytes, %v; want %d bytes equal to disk", p, off, n, err, len(buf))
				}
			}
		})
	}
}

// Criteria 24 (open a missing path) and 40 to 42 for reads: escapes resolve inside root, symlinks
// (final or intermediate) are refused, and no error leaks a host path.
func TestSFTPOpenForReadingStaysInsideRoot(t *testing.T) {
	e, c := browse(t, func(*env) {})
	host := filepath.ToSlash(e.path("outside"))
	want := map[string]error{"/in-link": os.ErrPermission, "/out-link": os.ErrPermission, "/dir-link/secret.txt": os.ErrPermission}
	for _, p := range []string{"/nope", "/sub/nope", "nope/deeper", "../outside/secret.txt", "/../../outside/secret.txt", "a.txt/../../outside/secret.txt", host + "/secret.txt", "/etc/passwd"} {
		want[p] = os.ErrNotExist
	}
	for p, wantErr := range want {
		t.Run(p, func(t *testing.T) {
			if strings.Contains(p, "link") {
				unixOnly(t)
			}
			f, err := c.Open(p)
			if err == nil {
				got, _ := io.ReadAll(f)
				f.Close()
				t.Fatalf("open %q: read %q, want %v", p, got, wantErr)
			}
			if !errors.Is(err, wantErr) {
				t.Errorf("open %q: got %v, want %v", p, err, wantErr)
			}
			if strings.Contains(err.Error(), filepath.ToSlash(e.dir)) || strings.Contains(err.Error(), e.dir) {
				t.Errorf("open %q: error leaks a host path: %v", p, err)
			}
		})
	}
}

// Criterion 37, handle-based half (fsetstat on a file open for reading), and a guard that opening
// for writing or creating stays refused until uploads land: permission error, disk unchanged.
func TestSFTPHandleWritesAreRefused(t *testing.T) {
	e, c := browse(t, func(*env) {})
	before := snapshot(t, e.dir)
	f, err := c.Open("/a.txt")
	if err != nil {
		t.Fatalf("open /a.txt for reading: %v", err)
	}
	defer f.Close()
	cases := map[string]func() error{
		"c37 fsetstat mode":     func() error { return f.Chmod(0o777) },
		"c37 fsetstat owner":    func() error { return f.Chown(0, 0) },
		"c37 fsetstat size":     func() error { return f.Truncate(0) },
		"guard open existing":   func() error { _, err := c.OpenFile("/a.txt", os.O_WRONLY); return err },
		"guard open read-write": func() error { _, err := c.OpenFile("/sub/b.txt", os.O_RDWR); return err },
		"guard create new":      func() error { _, err := c.OpenFile("/new.txt", os.O_WRONLY|os.O_CREATE|os.O_EXCL); return err },
	}
	for name, op := range cases {
		t.Run(name, func(t *testing.T) {
			if err := op(); !errors.Is(err, os.ErrPermission) {
				t.Errorf("want permission error, got %v", err)
			}
		})
	}
	if after := snapshot(t, e.dir); !maps.Equal(before, after) {
		t.Errorf("disk changed:\nbefore %v\nafter  %v", before, after)
	}
}
