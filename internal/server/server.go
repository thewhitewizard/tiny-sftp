package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"syscall"
	"time"

	"github.com/thewhitewizard/tiny-sftp/internal/config"
	"golang.org/x/crypto/ssh"
)

func Run(ctx context.Context, cfg *config.Config) error {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("listen: %w", err)
	}
	defer listener.Close()

	keys := make(map[string]struct{}, len(cfg.AuthorizedKeys))
	for _, key := range cfg.AuthorizedKeys {
		if _, certificate := key.(*ssh.Certificate); !certificate {
			keys[string(key.Marshal())] = struct{}{}
		}
	}
	sshConfig := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if _, allowed := keys[string(key.Marshal())]; !allowed {
				return nil, fmt.Errorf("unauthorized public key")
			}
			return nil, nil
		},
	}
	sshConfig.AddHostKey(cfg.HostKey)
	return serve(ctx, listener, sshConfig)
}

func serve(ctx context.Context, listener net.Listener, cfg *ssh.ServerConfig) error {
	ctx, cancel := context.WithCancel(ctx)
	stopAccept := context.AfterFunc(ctx, func() { listener.Close() })
	var clients sync.WaitGroup
	defer func() {
		stopAccept()
		cancel()
		clients.Wait()
	}()

	var delay time.Duration
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var netErr net.Error
			if !errors.Is(err, syscall.EMFILE) && !errors.Is(err, syscall.ENFILE) &&
				!(errors.As(err, &netErr) && netErr.Timeout()) {
				return fmt.Errorf("accept: %w", err)
			}
			delay = min(max(5*time.Millisecond, 2*delay), time.Second)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(delay):
			}
			continue
		}
		delay = 0
		clients.Go(func() {
			defer conn.Close()
			stop := context.AfterFunc(ctx, func() { conn.Close() })
			defer stop()
			serveConn(conn, cfg)
		})
	}
}

func serveConn(conn net.Conn, cfg *ssh.ServerConfig) {
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return
	}
	_, channels, requests, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	conn.SetDeadline(time.Time{})
	var global sync.WaitGroup
	global.Go(func() { ssh.DiscardRequests(requests) })
	for channel := range channels {
		channel.Reject(ssh.Prohibited, "channels are disabled")
	}
	global.Wait()
}
