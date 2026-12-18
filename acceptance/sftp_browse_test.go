package acceptance_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// fixture fills root with a.txt, sub/b.txt, empty/ and, except on Windows, symlinks in-link (to
// a.txt), out-link (to outside/secret.txt) and dir-link (to the outside folder, next to root).
func fixture(t *testing.T, e *env) {
	t.Helper()
	files := map[string]string{"root/a.txt": "abc", "root/sub/b.txt": "hello", "outside/secret.txt": "secret"}
	for name, content := range files {
		must(t, os.MkdirAll(filepath.Dir(e.path(name)), 0o755))
		must(t, os.WriteFile(e.path(name), []byte(content), 0o644))
	}
	must(t, os.Mkdir(e.path("root/empty"), 0o755))
	if runtime.GOOS != "windows" {
		for link, target := range map[string]string{"in-link": "root/a.txt", "out-link": "outside/secret.txt", "dir-link": "outside"} {
			must(t, os.Symlink(e.path(target), e.path("root/"+link)))
		}
	}
}

// openSFTP opens an SFTP session, closed after 30s so a silent server cannot hang the test.
func openSFTP(t *testing.T, e *env, addr string) *sftp.Client {
	t.Helper()
	sc, err := e.dial(addr, "user", e.keyAuth())
	must(t, err)
	watchdog := time.AfterFunc(30*time.Second, func() { sc.Close() })
	t.Cleanup(func() { watchdog.Stop(); sc.Close() })
	c, err := sftp.NewClient(sc)
	if err != nil {
		t.Fatalf("sftp subsystem refused: %v", err)
	}
	return c
}

// browse starts a server on the fixture, after an optional extra setup, and opens an SFTP client.
func browse(t *testing.T, setup func(e *env)) (*env, *sftp.Client) {
	t.Helper()
	e := newEnv(t)
	fixture(t, e)
	setup(e)
	return e, openSFTP(t, e, start(t, e, e.dir).addr)
}

// sameAsDisk compares a client entry with os.Lstat of its disk path: size, type, mtime to the second.
func sameAsDisk(t *testing.T, what string, got os.FileInfo, disk string) {
	t.Helper()
	want, err := os.Lstat(disk)
	if err != nil || got.Size() != want.Size() || got.Mode().Type() != want.Mode().Type() || got.ModTime().Unix() != want.ModTime().Unix() {
		t.Errorf("%s: got %v %d %v, disk %v %v", what, got.Mode(), got.Size(), got.ModTime(), want, err)
	}
}

// names renders a listing as sorted comma-separated names, or as its error.
func names(fis []os.FileInfo, err error) string {
	if err != nil {
		return "error: " + err.Error()
	}
	var n []string
	for _, fi := range fis {
		n = append(n, fi.Name())
	}
	sort.Strings(n)
	return strings.Join(n, ",")
}

// Criteria 21, 22, and 9 for the client view (a symlinked root shows its target at /, resolved once).
func TestSFTPListAndStatMatchDisk(t *testing.T) {
	for _, linked := range []bool{false, true} {
		t.Run(fmt.Sprint("c9 root is a symlink: ", linked), func(t *testing.T) {
			e, c := browse(t, func(e *env) {
				if linked {
					unixOnly(t)
					must(t, os.Symlink(e.path("root"), e.path("link")))
					e.cfg["root"] = e.path("link")
				}
			})
			if linked { // repointing the link while running changes nothing
				must(t, os.Remove(e.path("link")))
				must(t, os.Symlink(e.path("outside"), e.path("link")))
			}
			for _, dir := range []string{"/", "/sub", "sub", "/empty"} {
				entries, err := os.ReadDir(filepath.Join(e.path("root"), dir))
				must(t, err)
				fis, err := c.ReadDir(dir)
				if err != nil || len(fis) != len(entries) {
					t.Errorf("c21 list %q: got %s, want %d entries", dir, names(fis, err), len(entries))
				}
				for _, fi := range fis {
					sameAsDisk(t, "c21 list "+dir+" entry "+fi.Name(), fi, filepath.Join(e.path("root"), dir, fi.Name()))
				}
			}
			for _, p := range []string{"/", "/a.txt", "/sub", "sub/b.txt", "/empty"} {
				for op, stat := range map[string]func(string) (os.FileInfo, error){"stat": c.Stat, "lstat": c.Lstat} {
					if fi, err := stat(p); err != nil {
						t.Errorf("c22 %s %q: %v", op, p, err)
					} else {
						sameAsDisk(t, "c22 "+op+" "+p, fi, filepath.Join(e.path("root"), p))
					}
				}
			}
		})
	}
}

// Criteria 24 (stat, lstat, list of a missing path), 25, and 40 to 42 for list, stat, lstat, realpath.
func TestSFTPPathsStayInsideRoot(t *testing.T) {
	e, c := browse(t, func(*env) {})
	host := filepath.ToSlash(e.path("outside"))
	ops := map[string]func(string) error{
		"stat":  func(p string) error { _, err := c.Stat(p); return err },
		"lstat": func(p string) error { _, err := c.Lstat(p); return err },
		"list":  func(p string) error { _, err := c.ReadDir(p); return err },
	}
	refused := map[string]string{"/in-link": "stat", "/out-link": "stat", "/dir-link": "stat list", "/dir-link/secret.txt": "stat lstat list"}
	for _, p := range []string{"/nope", "/sub/nope", "nope/deeper", "../outside", "/../outside/secret.txt", "a.txt/../../../outside", host, host + "/secret.txt", "/etc/passwd"} {
		refused[p] = "stat lstat list"
	}
	for p, which := range refused {
		t.Run(p, func(t *testing.T) {
			want := os.ErrNotExist
			if strings.Contains(p, "link") {
				unixOnly(t)
				want = os.ErrPermission
			}
			for _, op := range strings.Fields(which) {
				if err := ops[op](p); !errors.Is(err, want) {
					t.Errorf("%s %q: got %v, want %v", op, p, err, want)
				}
			}
		})
	}
	root := names(c.ReadDir("/"))
	for _, p := range []string{"/..", "..", "/../..", "sub/../../.."} {
		if got := names(c.ReadDir(p)); got != root {
			t.Errorf("c40 list %q: got %q, want the root listing %q", p, got, root)
		}
	}
	for _, l := range []string{"/in-link", "/out-link", "/dir-link"} {
		if fi, err := c.Lstat(l); runtime.GOOS != "windows" && (err != nil || fi.Mode().Type() != os.ModeSymlink) {
			t.Errorf("c41 lstat %s: want a symlink, got %v, %v", l, fi, err)
		}
	}
	realpaths := map[string]string{".": "/", "/": "/", "a/../b": "/b", "sub": "/sub", "/sub/../a.txt": "/a.txt", "/..": "/", "../../x": "/x"}
	for in, want := range realpaths {
		if got, err := c.RealPath(in); err != nil || got != want || strings.Contains(got, filepath.ToSlash(e.dir)) {
			t.Errorf("c25 realpath %q: got %q, %v; want %q", in, got, err, want)
		}
	}
}

// snapshot records every entry under dir (root and outside) without following symlinks.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	m := map[string]string{}
	must(t, filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil {
			m[p] = fmt.Sprint(fi.Mode(), fi.Size(), fi.ModTime().UnixNano())
		}
		return err
	}))
	return m
}

// Criteria 36, 37 (setstat), 38, 39, and 40 to 42 for refused writes: permission error, disk unchanged.
func TestSFTPWriteRequestsAreRefused(t *testing.T) {
	e, c := browse(t, func(*env) {})
	before := snapshot(t, e.dir)
	cases := map[string]func() error{
		"c36 remove file":            func() error { return c.Remove("/a.txt") },
		"c36 remove folder":          func() error { return c.RemoveDirectory("/empty") },
		"c36 rename":                 func() error { return c.Rename("/a.txt", "/c.txt") },
		"c36 posix rename":           func() error { return c.PosixRename("/a.txt", "/sub/b.txt") },
		"c36 symlink":                func() error { return c.Symlink("/a.txt", "/l") },
		"c36 hard link":              func() error { return c.Link("/a.txt", "/h") },
		"c37 chmod":                  func() error { return c.Chmod("/a.txt", 0o777) },
		"c37 chown":                  func() error { return c.Chown("/a.txt", 0, 0) },
		"c37 chtimes":                func() error { return c.Chtimes("/sub", time.Unix(0, 0), time.Unix(0, 0)) },
		"c37 truncate":               func() error { return c.Truncate("/a.txt", 0) },
		"c38 mkdir":                  func() error { return c.Mkdir("/new") },
		"c39 readlink file":          func() error { _, err := c.ReadLink("/a.txt"); return err },
		"c39 readlink symlink":       func() error { _, err := c.ReadLink("/out-link"); return err },
		"c40 remove escaping root":   func() error { return c.Remove("../outside/secret.txt") },
		"c41 remove symlink":         func() error { return c.Remove("/out-link") },
		"c41 chmod through symlink":  func() error { return c.Chmod("/dir-link/secret.txt", 0o777) },
		"c41 rename through symlink": func() error { return c.Rename("/dir-link/secret.txt", "/stolen") },
	}
	for name, op := range cases {
		t.Run(name, func(t *testing.T) {
			if err := op(); !errors.Is(err, os.ErrPermission) {
				t.Fatalf("want permission error, got %v", err)
			}
		})
	}
	if after := snapshot(t, e.dir); !maps.Equal(before, after) {
		t.Errorf("disk changed:\nbefore %v\nafter  %v", before, after)
	}
}
