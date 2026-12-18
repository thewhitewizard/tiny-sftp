package acceptance_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// server is a running tiny-sftp process, killed when the test ends.
type server struct {
	addr   string
	cmd    *exec.Cmd
	out    bytes.Buffer
	exited chan struct{}
}

// start runs the binary on e's config from cwd and waits until its address accepts TCP.
// A "127.0.0.1:0" listen is replaced by a free port; a missing listen means the default.
func start(t *testing.T, e *env, cwd string) *server {
	t.Helper()
	addr, ok := e.cfg["listen"].(string)
	if !ok {
		addr = "127.0.0.1:2022"
	} else if addr == "127.0.0.1:0" {
		ln, err := net.Listen("tcp", addr)
		must(t, err)
		addr = ln.Addr().String()
		ln.Close()
		e.cfg["listen"] = addr
	}
	s := &server{addr: addr, cmd: exec.Command(bin, "-config", e.writeConfig(t)), exited: make(chan struct{})}
	s.cmd.Dir, s.cmd.Stdout, s.cmd.Stderr = cwd, &s.out, &s.out
	must(t, s.cmd.Start())
	go func() { s.cmd.Wait(); close(s.exited) }()
	t.Cleanup(func() { s.cmd.Process.Kill(); <-s.exited })
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			c.Close()
			return s
		}
		select {
		case <-s.exited:
			t.Fatalf("server exited (code %d) before listening on %s, output %q", s.cmd.ProcessState.ExitCode(), addr, s.out.String())
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatalf("server not listening on %s after 5s", addr)
	return nil
}

// stop sends sig and expects a clean exit 0 within 5 seconds (Linux and macOS only).
func (s *server) stop(t *testing.T, sig os.Signal) {
	t.Helper()
	unixOnly(t)
	must(t, s.cmd.Process.Signal(sig))
	select {
	case <-s.exited:
	case <-time.After(5 * time.Second):
		t.Fatalf("server still running 5s after %v", sig)
	}
	if code := s.cmd.ProcessState.ExitCode(); code != 0 {
		t.Fatalf("exit %d after %v, output %q", code, sig, s.out.String())
	}
}

func (e *env) keyAuth() ssh.AuthMethod {
	signer, _ := ssh.NewSignerFromKey(e.client)
	return ssh.PublicKeys(signer)
}

// dial opens an SSH connection that only trusts the public half of e's host key (criterion 19).
func (e *env) dial(addr, user string, auth ...ssh.AuthMethod) (*ssh.Client, error) {
	host, _ := ssh.NewSignerFromKey(e.host)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	cfg := &ssh.ClientConfig{User: user, Auth: auth, HostKeyCallback: ssh.FixedHostKey(host.PublicKey())}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), nil
}

// Criterion 6.
func TestDefaultListenIsLoopback2022(t *testing.T) {
	if c, err := net.DialTimeout("tcp", "127.0.0.1:2022", time.Second); err == nil {
		c.Close()
		t.Skip("127.0.0.1:2022 already in use on this host")
	}
	e := newEnv(t)
	delete(e.cfg, "listen")
	c, err := e.dial(start(t, e, e.dir).addr, "user", e.keyAuth())
	must(t, err)
	c.Close()
}

// Criterion 14.
func TestListenAddressInUseIsAnError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer ln.Close()
	e := newEnv(t)
	e.cfg["listen"] = ln.Addr().String()
	code, out, errOut := run(t, e.dir, "-config", e.writeConfig(t))
	if code == 0 || !strings.Contains(errOut, "listen") {
		t.Fatalf("want non-zero exit and stderr naming listen; got exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// Criteria 16, 17, 18.
func TestOnlyAuthorizedKeysAuthenticate(t *testing.T) {
	e := newEnv(t)
	s := start(t, e, e.dir)
	for _, user := range []string{"user", "root", ""} {
		c, err := e.dial(s.addr, user, e.keyAuth())
		if err != nil {
			t.Fatalf("c16 user %q with authorized key: %v", user, err)
		}
		c.Close()
	}
	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(stranger)
	if _, err := e.dial(s.addr, "user", ssh.PublicKeys(signer)); err == nil {
		t.Fatal("c17 unknown key authenticated")
	}
	asked := false
	password := ssh.PasswordCallback(func() (string, error) { asked = true; return "secret", nil })
	keyboard := ssh.KeyboardInteractive(func(string, string, []string, []bool) ([]string, error) {
		asked = true
		return nil, nil
	})
	if _, err := e.dial(s.addr, "user", password, keyboard); err == nil || asked {
		t.Fatalf("c18 want password and keyboard-interactive not offered; err %v, offered %v", err, asked)
	}
}

// Criterion 19: the presented host key is the file's public half (checked by dial), across restarts.
func TestHostKeyIsStableAcrossRestarts(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 2; i++ {
		s := start(t, e, e.dir)
		c, err := e.dial(s.addr, "user", e.keyAuth())
		if err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
		c.Close()
		s.cmd.Process.Kill()
		<-s.exited
		e.cfg["listen"] = "127.0.0.1:0"
	}
}

// Criterion 20: every channel and global request is refused, sftp included in this version.
func TestChannelRequestsAreRefused(t *testing.T) {
	e := newEnv(t)
	c, err := e.dial(start(t, e, e.dir).addr, "user", e.keyAuth())
	must(t, err)
	defer c.Close()
	session := func(req func(*ssh.Session) error) error {
		s, err := c.NewSession()
		if err != nil {
			return err
		}
		defer s.Close()
		return req(s)
	}
	target, err := net.Listen("tcp", "127.0.0.1:0") // reachable, so only a refusal makes forwarding fail
	must(t, err)
	defer target.Close()
	cases := map[string]func() error{
		"shell":            func() error { return session(func(s *ssh.Session) error { return s.Shell() }) },
		"exec":             func() error { return session(func(s *ssh.Session) error { return s.Start("ls") }) },
		"subsystem sftp":   func() error { return session(func(s *ssh.Session) error { return s.RequestSubsystem("sftp") }) },
		"subsystem other":  func() error { return session(func(s *ssh.Session) error { return s.RequestSubsystem("other") }) },
		"local forwarding": func() error { _, err := c.Dial("tcp", target.Addr().String()); return err },
		"remote forwarding": func() error {
			ln, err := c.Listen("tcp", "127.0.0.1:0")
			if err == nil {
				ln.Close()
			}
			return err
		},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() { done <- req() }()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("request accepted")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no answer within 5s")
			}
		})
	}
}
