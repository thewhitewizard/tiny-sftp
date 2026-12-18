package acceptance_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/pkg/sftp"
)

const (
	reserved = ".tiny-sftp-upload-"
	create   = os.O_WRONLY | os.O_CREATE | os.O_TRUNC // what OpenSSH's sftp put sends
)

// upload opens p with flags, writes data and closes it, and returns every error on the way.
func upload(c *sftp.Client, p string, flags int, data []byte) error {
	f, err := c.OpenFile(p, flags)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// leftovers lists the reserved-name entries under root on disk.
func leftovers(t *testing.T, e *env) (found []string) {
	t.Helper()
	must(t, filepath.Walk(e.path("root"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && strings.HasPrefix(fi.Name(), reserved) {
			found = append(found, p)
		}
		return err
	}))
	return found
}

// withReserved places reserved-name files in root, at the top, in sub/, and inside a reserved folder.
func withReserved(t *testing.T) func(e *env) {
	return func(e *env) {
		for _, p := range []string{"root/" + reserved + "x", "root/sub/" + reserved + "y", "root/" + reserved + "dir/z.txt"} {
			must(t, os.MkdirAll(filepath.Dir(e.path(p)), 0o755))
			must(t, os.WriteFile(e.path(p), []byte("tmp"), 0o644))
		}
	}
}

// Criteria 26 (exact bytes, one over 1 MiB), 33 (mode 0644 under umask 022, Unix only) and 40
// (escaping paths land inside root), with no reserved-name file left after close.
func TestSFTPUploadCreatesNewFile(t *testing.T) {
	e, c := browse(t, func(*env) {})
	big := make([]byte, 3<<19)
	_, err := rand.Read(big)
	must(t, err)
	must(t, os.WriteFile(e.path("probe"), nil, 0o777)) // the server inherits this process's umask
	probe, err := os.Stat(e.path("probe"))
	must(t, err)
	wantMode := 0o644 &^ (0o777 &^ probe.Mode().Perm())
	cases := []struct {
		path, disk string
		flags      int
		data       []byte
	}{
		{"/new.txt", "new.txt", create, []byte("new")},
		{"sub/big.bin", "sub/big.bin", os.O_WRONLY | os.O_CREATE | os.O_EXCL, big},
		{"/empty/zero", "empty/zero", create, nil},
		{"/../up.txt", "up.txt", create, []byte("c40")},
		{"a.txt/../../../up2.txt", "up2.txt", create, []byte("c40")},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			if err := upload(c, tc.path, tc.flags, tc.data); err != nil {
				t.Fatalf("c26 upload %q: %v", tc.path, err)
			}
			disk := filepath.Join(e.path("root"), tc.disk)
			if got, err := os.ReadFile(disk); err != nil || !bytes.Equal(got, tc.data) {
				t.Errorf("c26 disk %s: got %d bytes, %v; want %d bytes", tc.disk, len(got), err, len(tc.data))
			}
			if fi, err := os.Stat(disk); runtime.GOOS != "windows" && (err != nil || fi.Mode() != wantMode) {
				t.Errorf("c33 mode of %s: got %v, %v; want %v", tc.disk, fi.Mode(), err, wantMode)
			}
			if tmp := leftovers(t, e); len(tmp) != 0 {
				t.Errorf("reserved-name files left after close: %v", tmp)
			}
		})
	}
}

// Criterion 27: while an upload is open, the target and its temporary file are invisible to the same
// and another client; the temporary file sits next to the target and is renamed on close.
func TestSFTPUploadInProgressIsInvisible(t *testing.T) {
	e, c := browse(t, func(*env) {})
	other := openSFTP(t, e, e.cfg["listen"].(string))
	before := names(c.ReadDir("/sub"))
	f, err := c.OpenFile("/sub/up.txt", create)
	if err != nil {
		t.Fatalf("c27 open for upload: %v", err)
	}
	if _, err := f.Write([]byte("partial")); err != nil {
		t.Fatalf("c27 write: %v", err)
	}
	for who, cl := range map[string]*sftp.Client{"same client": c, "other client": other} {
		if _, err := cl.Stat("/sub/up.txt"); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("c27 %s stat during upload: got %v, want no such file", who, err)
		}
		if got := names(cl.ReadDir("/sub")); got != before {
			t.Errorf("c27 %s list during upload: got %q, want %q", who, got, before)
		}
	}
	if tmp := leftovers(t, e); len(tmp) != 1 || filepath.Dir(tmp[0]) != e.path("root/sub") {
		t.Errorf("want one reserved-name temporary file in root/sub during upload, got %v", tmp)
	}
	must(t, f.Close())
	if got, err := os.ReadFile(e.path("root/sub/up.txt")); err != nil || string(got) != "partial" {
		t.Errorf("after close: got %q, %v", got, err)
	}
	if tmp := leftovers(t, e); len(tmp) != 0 {
		t.Errorf("reserved-name files left after close: %v", tmp)
	}
}

// Criterion 32: two clients upload to the same new name at once; exactly one wins, the file holds
// its bytes, and the loser's temporary file is removed.
func TestSFTPConcurrentUploadsOneWins(t *testing.T) {
	e, c := browse(t, func(*env) {})
	clients := []*sftp.Client{c, openSFTP(t, e, e.cfg["listen"].(string))}
	data := [][]byte{bytes.Repeat([]byte("A"), 1<<16), bytes.Repeat([]byte("B"), 1<<16)}
	files, errs := make([]*sftp.File, 2), make([]error, 2)
	for i, cl := range clients {
		files[i], errs[i] = cl.OpenFile("/race.txt", create)
	}
	var wg sync.WaitGroup
	for i, f := range files {
		if f != nil {
			wg.Go(func() { _, err := f.Write(data[i]); errs[i] = errors.Join(err, f.Close()) })
		}
	}
	wg.Wait()
	var winners [][]byte
	for i, err := range errs {
		if err == nil {
			winners = append(winners, data[i])
		}
	}
	if len(winners) != 1 {
		t.Fatalf("c32 want exactly one successful upload, got errors %v", errs)
	}
	if got, err := os.ReadFile(e.path("root/race.txt")); err != nil || !bytes.Equal(got, winners[0]) {
		t.Errorf("c32 final file: got %d bytes, %v; want the winner's %d bytes", len(got), err, len(winners[0]))
	}
	if tmp := leftovers(t, e); len(tmp) != 0 {
		t.Errorf("reserved-name files left after the failed upload: %v", tmp)
	}
}

// Criterion 34 for reads: reserved names, on disk or not, are never listed and cannot be reached.
func TestSFTPReservedNamesAreHidden(t *testing.T) {
	_, c := browse(t, withReserved(t))
	for _, dir := range []string{"/", "/sub"} {
		if got := names(c.ReadDir(dir)); strings.Contains(got, reserved) {
			t.Errorf("c34 list %q shows a reserved name: %s", dir, got)
		}
	}
	ops := map[string]func(string) error{
		"stat":  func(p string) error { _, err := c.Stat(p); return err },
		"lstat": func(p string) error { _, err := c.Lstat(p); return err },
		"list":  func(p string) error { _, err := c.ReadDir(p); return err },
		"open": func(p string) error {
			f, err := c.Open(p)
			if err == nil {
				f.Close()
			}
			return err
		},
	}
	for _, p := range []string{"/" + reserved + "x", "/sub/" + reserved + "y", "/" + reserved + "dir", "/" + reserved + "dir/z.txt", "/" + reserved + "none"} {
		for op, do := range ops {
			if err := do(p); !errors.Is(err, os.ErrNotExist) && !errors.Is(err, os.ErrPermission) {
				t.Errorf("c34 %s %q: got %v, want no such file or permission error", op, p, err)
			}
		}
	}
}

// Criteria 28, 29, 34 and 40 to 42 for uploads: missing folders, existing entries (any write flags),
// reserved names, escapes and symlinks are refused, the disk is unchanged and no host path leaks.
func TestSFTPUploadRefusals(t *testing.T) {
	e, c := browse(t, withReserved(t))
	host := filepath.ToSlash(e.path("outside"))
	before := snapshot(t, e.dir)
	type tc struct {
		path  string
		flags int
		want  error // nil: any error
	}
	cases := []tc{{"/missing/x.txt", create, nil}, {"../outside/x.txt", create, nil}, {host + "/x.txt", create, nil},
		{"/etc/x.txt", create, nil}, {"/dir-link/x.txt", create, os.ErrPermission}, {"/" + reserved + "new", create, nil},
		{"/" + reserved + "x", create, nil}, {"/sub/" + reserved + "y", create, nil}, {"/" + reserved + "dir/new.txt", create, nil}}
	for _, p := range []string{"/a.txt", "/sub/b.txt", "/sub", "/in-link", "/out-link", "/dir-link"} {
		for _, fl := range []int{os.O_WRONLY, os.O_RDWR, os.O_WRONLY | os.O_TRUNC, os.O_WRONLY | os.O_APPEND, create, os.O_WRONLY | os.O_CREATE | os.O_EXCL} {
			cases = append(cases, tc{p, fl, os.ErrPermission}) // c29
		}
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s flags %#x", tc.path, tc.flags), func(t *testing.T) {
			if strings.Contains(tc.path, "link") {
				unixOnly(t)
			}
			err := upload(c, tc.path, tc.flags, []byte("x"))
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("got %v, want an error (%v)", err, tc.want)
			}
			if strings.Contains(err.Error(), filepath.ToSlash(e.dir)) || strings.Contains(err.Error(), e.dir) {
				t.Errorf("error leaks a host path: %v", err)
			}
		})
	}
	if after := snapshot(t, e.dir); !maps.Equal(before, after) {
		t.Errorf("disk changed:\nbefore %v\nafter  %v", before, after)
	}
}
