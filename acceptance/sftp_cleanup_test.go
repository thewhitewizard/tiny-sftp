package acceptance_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// pendingUpload opens its own SSH connection to s, starts an upload of /sub/up.txt and writes some
// bytes without closing. It returns the function that drops that connection.
func pendingUpload(t *testing.T, e *env, s *server) (drop func()) {
	t.Helper()
	sc, err := e.dial(s.addr, "user", e.keyAuth())
	must(t, err)
	t.Cleanup(func() { sc.Close() })
	c, err := sftp.NewClient(sc)
	must(t, err)
	f, err := c.OpenFile("/sub/up.txt", create)
	must(t, err)
	_, err = f.Write([]byte("partial"))
	must(t, err)
	if tmp, _ := filepath.Glob(e.path("root/sub/" + reserved + "*")); len(tmp) != 1 {
		t.Fatalf("want one temporary file in root/sub during the upload, got %v", tmp)
	}
	return func() { sc.Close() }
}

// noTrace checks that the interrupted upload left no visible trace, then that a new upload to the
// same name succeeds.
func noTrace(t *testing.T, e *env, c *sftp.Client, crit string) {
	t.Helper()
	if _, err := c.Stat("/sub/up.txt"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s stat target: got %v, want no such file", crit, err)
	}
	if got := names(c.ReadDir("/sub")); got != "b.txt" {
		t.Errorf("%s listing of /sub: got %q, want %q", crit, got, "b.txt")
	}
	if err := upload(c, "/sub/up.txt", create, []byte("again")); err != nil {
		t.Errorf("%s later upload to the same name: %v", crit, err)
	}
}

// Criterion 30: the client connection drops mid-upload; the temporary file is gone within 5 seconds.
func TestSFTPDroppedConnectionRemovesUpload(t *testing.T) {
	e, c := browse(t, func(*env) {})
	pendingUpload(t, e, &server{addr: e.cfg["listen"].(string)})()
	deadline := time.Now().Add(5 * time.Second)
	for leftovers(e) != nil && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if got := leftovers(e); got != nil {
		t.Errorf("c30 reserved-name files still on disk 5s after the connection dropped: %v", got)
	}
	noTrace(t, e, c, "c30")
}

// Criterion 31: SIGTERM during an upload; the server exits 0 with no temporary file left.
func TestSFTPSigtermRemovesUpload(t *testing.T) {
	unixOnly(t)
	e := newEnv(t)
	fixture(t, e)
	s := start(t, e, e.dir)
	pendingUpload(t, e, s)
	s.stop(t, syscall.SIGTERM)
	if got := leftovers(e); got != nil {
		t.Errorf("c31 reserved-name files on disk after SIGTERM: %v", got)
	}
	noTrace(t, e, openSFTP(t, e, start(t, e, e.dir).addr), "c31")
}

// Criterion 35: after a hard kill during an upload, startup removes every reserved-name regular file
// in root, at any depth and including one placed by the operator, without following symlinks.
// Process.Kill is SIGKILL on Unix and TerminateProcess on Windows, so this runs everywhere.
func TestSFTPStartupRemovesLeftovers(t *testing.T) {
	e := newEnv(t)
	fixture(t, e)
	placed := []string{"root/" + reserved + "operator", "root/empty/deep/" + reserved + "z"}
	keep := []string{"root/empty/deep/keep.txt", "outside/" + reserved + "keep"} // outside/ is behind dir-link
	for _, p := range append(placed, keep...) {
		must(t, os.MkdirAll(filepath.Dir(e.path(p)), 0o755))
		must(t, os.WriteFile(e.path(p), []byte("x"), 0o644))
	}
	s := start(t, e, e.dir)
	pendingUpload(t, e, s)
	must(t, s.cmd.Process.Kill())
	<-s.exited
	c := openSFTP(t, e, start(t, e, e.dir).addr)
	if got := leftovers(e); got != nil {
		t.Errorf("c35 reserved-name files left after restart: %v", got)
	}
	for _, p := range placed {
		if _, err := os.Lstat(e.path(p)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("c35 %s after restart: got %v, want removed", p, err)
		}
	}
	for _, p := range keep {
		if _, err := os.Lstat(e.path(p)); err != nil {
			t.Errorf("c35 %s must be kept: %v", p, err)
		}
	}
	noTrace(t, e, c, "c35")
}
