package acceptance_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tiny-sftp-bin")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "tiny-sftp")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/tiny-sftp").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// env is a temporary setup: a root folder, an authorized_keys file holding the client key,
// a 0600 host key and a config.
type env struct {
	dir          string
	cfg          map[string]any
	client, host ed25519.PrivateKey
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	pub, client, _ := ed25519.GenerateKey(rand.Reader)
	_, host, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(host)
	must(t, os.Mkdir(filepath.Join(dir, "root"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "authorized_keys"), []byte(authLine("", pub)), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "host_ed25519"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600))
	return &env{dir: dir, client: client, host: host, cfg: map[string]any{
		"listen":          "127.0.0.1:0",
		"root":            filepath.Join(dir, "root"),
		"authorized_keys": filepath.Join(dir, "authorized_keys"),
		"host_key":        filepath.Join(dir, "host_ed25519"),
	}}
}

// authLine renders one authorized_keys line for an ed25519 key, with optional options prefix.
func authLine(opts string, pub ed25519.PublicKey) string {
	var b []byte
	for _, s := range [][]byte{[]byte("ssh-ed25519"), pub} {
		b = binary.BigEndian.AppendUint32(b, uint32(len(s)))
		b = append(b, s...)
	}
	return strings.TrimSpace(opts+" ssh-ed25519 "+base64.StdEncoding.EncodeToString(b)) + " test\n"
}

func (e *env) path(name string) string { return filepath.Join(e.dir, name) }

func (e *env) writeConfig(t *testing.T) string {
	t.Helper()
	data, err := json.Marshal(e.cfg)
	must(t, err)
	must(t, os.WriteFile(e.path("config.json"), data, 0o644))
	return e.path("config.json")
}

func run(t *testing.T, cwd string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = cwd
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("run %v: %v", args, err)
	}
	return cmd.ProcessState.ExitCode(), o.String(), e.String()
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func unixOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes and symlinks: Linux and macOS only")
	}
}

// chmod sets a file mode (Linux and macOS only); mode 0 makes the file unreadable.
func chmod(t *testing.T, path string, mode os.FileMode) {
	unixOnly(t)
	if mode == 0 && os.Geteuid() == 0 {
		t.Skip("root can read any file")
	}
	must(t, os.Chmod(path, mode))
}

// Criterion 1.
func TestVersionFlagPrintsVersion(t *testing.T) {
	code, out, _ := run(t, t.TempDir(), "-version")
	if code != 0 || strings.TrimSpace(out) == "" {
		t.Fatalf("exit %d, stdout %q", code, out)
	}
}

// Criterion 3.
func TestNoConfigFlagIsAnError(t *testing.T) {
	code, out, errOut := run(t, t.TempDir())
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "config") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// Criterion 2: a valid configuration serves on `listen` until SIGINT or SIGTERM, then exits 0.
// Also run on the valid setups of criteria 7, 9 (startup part), 11 and 13.
func TestValidConfigurationServesUntilSignal(t *testing.T) {
	cases := map[string]func(t *testing.T, e *env) (cwd string){
		"c2 absolute paths, SIGTERM": func(t *testing.T, e *env) string { return e.dir },
		"c2 absolute paths, SIGINT":  func(t *testing.T, e *env) string { return e.dir },
		"c7 relative paths resolved against config dir": func(t *testing.T, e *env) string {
			e.cfg["root"], e.cfg["authorized_keys"], e.cfg["host_key"] = "root", "authorized_keys", "host_ed25519"
			return t.TempDir()
		},
		"c9 root is a symlink": func(t *testing.T, e *env) string {
			unixOnly(t)
			must(t, os.Symlink(e.path("root"), e.path("link")))
			e.cfg["root"] = e.path("link")
			return e.dir
		},
		"c9 root path contains a symlink": func(t *testing.T, e *env) string {
			must(t, os.MkdirAll(e.path("real/sftp"), 0o755))
			unixOnly(t)
			must(t, os.Symlink(e.path("real"), e.path("alias")))
			e.cfg["root"] = e.path("alias/sftp")
			return e.dir
		},
		"c11 blank lines and comments accepted": func(t *testing.T, e *env) string {
			keys, _ := os.ReadFile(e.path("authorized_keys"))
			must(t, os.WriteFile(e.path("authorized_keys"), append([]byte("# operator keys\n\n"), keys...), 0o644))
			return e.dir
		},
		"c13 host key mode 0400": func(t *testing.T, e *env) string {
			chmod(t, e.path("host_ed25519"), 0o400)
			return e.dir
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			s := start(t, e, setup(t, e))
			c, err := e.dial(s.addr, "user", e.keyAuth())
			must(t, err)
			c.Close()
			var sig os.Signal = syscall.SIGTERM
			if strings.HasSuffix(name, "SIGINT") {
				sig = os.Interrupt
			}
			s.stop(t, sig)
		})
	}
}

// Criteria 4, 5, 8, 10, 11, 12, 13: non-zero exit and a stderr message naming the faulty setting.
func TestInvalidConfigurationIsAnError(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	keys := func(content string) func(*testing.T, *env) {
		return func(t *testing.T, e *env) { must(t, os.WriteFile(e.path("authorized_keys"), []byte(content), 0o644)) }
	}
	optionLine := func(opts string) func(*testing.T, *env) { return keys("# comment\n\n" + authLine(opts, pub)) }
	hostKey := func(mode os.FileMode) func(*testing.T, *env) {
		return func(t *testing.T, e *env) { chmod(t, e.path("host_ed25519"), mode) }
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, e *env)
		want  string
	}{
		{"c4 config file missing", func(t *testing.T, e *env) { e.cfg = nil }, "bad.json"},
		{"c4 config not JSON", func(t *testing.T, e *env) {
			e.cfg = nil
			must(t, os.WriteFile(e.path("bad.json"), []byte("{"), 0o644))
		}, "bad.json"},
		{"c5 root missing", func(t *testing.T, e *env) { delete(e.cfg, "root") }, "root"},
		{"c5 authorized_keys missing", func(t *testing.T, e *env) { delete(e.cfg, "authorized_keys") }, "authorized_keys"},
		{"c5 host_key missing", func(t *testing.T, e *env) { delete(e.cfg, "host_key") }, "host_key"},
		{"c5 unknown key", func(t *testing.T, e *env) { e.cfg["lisen"] = "127.0.0.1:2022" }, "lisen"},
		{"c5 listen wrong type", func(t *testing.T, e *env) { e.cfg["listen"] = 2022 }, "listen"},
		{"c5 listen empty", func(t *testing.T, e *env) { e.cfg["listen"] = "" }, "listen"},
		{"c8 root does not exist", func(t *testing.T, e *env) { e.cfg["root"] = e.path("nope") }, "root"},
		{"c8 root is a file", func(t *testing.T, e *env) { e.cfg["root"] = e.path("authorized_keys") }, "root"},
		{"c10 authorized_keys file missing", func(t *testing.T, e *env) { e.cfg["authorized_keys"] = e.path("nope") }, "authorized_keys"},
		{"c10 authorized_keys unreadable", func(t *testing.T, e *env) { chmod(t, e.path("authorized_keys"), 0) }, "authorized_keys"},
		{"c10 authorized_keys has no valid key", keys("# only a comment\n\nnot a key\n"), "authorized_keys"},
		{"c11 option from=", optionLine(`from="10.0.0.1"`), "line 3"},
		{"c11 option command=", optionLine(`command="ls"`), "line 3"},
		{"c11 option restrict", optionLine("restrict"), "line 3"},
		{"c11 option no-pty", optionLine("no-pty"), "line 3"},
		{"c12 host_key file missing", func(t *testing.T, e *env) { e.cfg["host_key"] = e.path("nope") }, "host_key"},
		{"c12 host_key unreadable", func(t *testing.T, e *env) { chmod(t, e.path("host_ed25519"), 0) }, "host_key"},
		{"c12 host_key not a private key", func(t *testing.T, e *env) {
			must(t, os.WriteFile(e.path("host_ed25519"), []byte("not a key\n"), 0o600))
		}, "host_key"},
		{"c13 host_key mode 0640", hostKey(0o640), "host_ed25519"},
		{"c13 host_key mode 0604", hostKey(0o604), "host_ed25519"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			c.setup(t, e)
			cfg := e.path("bad.json")
			if e.cfg != nil {
				cfg = e.writeConfig(t)
			}
			code, out, errOut := run(t, e.dir, "-config", cfg)
			if code == 0 || strings.Contains(out, "configuration OK") || !strings.Contains(errOut, c.want) {
				t.Fatalf("want non-zero exit and stderr naming %q; got exit %d, stdout %q, stderr %q", c.want, code, out, errOut)
			}
			if c.name == "c12 host_key file missing" {
				if _, err := os.Stat(e.path("nope")); !os.IsNotExist(err) {
					t.Fatalf("a host key file was created")
				}
			}
		})
	}
}
