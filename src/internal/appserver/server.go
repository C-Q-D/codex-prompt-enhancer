package appserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
)

const (
	startupTimeout = 20 * time.Second
	dialTimeout    = 5 * time.Second
	listenURL      = "ws://127.0.0.1:0"
)

var ErrServerStopped = errors.New("shared App Server has stopped")

// Options selects the App Server binary and its launch environment.
// A nil Env inherits the current environment. A non-nil Env is passed as-is.
type Options struct {
	Executable string
	Dir        string
	Env        []string
}

// Server owns the shared App Server process. Its lifetime ends at Close or
// when the child exits. Each Dial creates a separate initialized connection.
type Server struct {
	cmd  *exec.Cmd
	url  string
	done chan struct{}

	waitErr   error // Read only after done closes.
	closeOnce sync.Once
	closeErr  error
}

// Start waits for the spawned process to announce its assigned loopback port
// and for an App Server initialization handshake. ctx only limits startup.
func Start(ctx context.Context, opts Options) (*Server, error) {
	if !filepath.IsAbs(opts.Executable) {
		return nil, errors.New("App Server requires an absolute executable path")
	}
	ctx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	banner := &startupBanner{ready: make(chan string, 1)}
	cmd := exec.Command(opts.Executable, "app-server", "--listen", listenURL)
	cmd.Dir = opts.Dir
	cmd.Env = opts.Env
	cmd.Stderr = banner
	// Bound pipe cleanup if another process inherited the stderr handle.
	cmd.WaitDelay = time.Second
	release, err := startProcess(cmd)
	if err != nil {
		return nil, fmt.Errorf("start shared App Server: %w", err)
	}

	server := &Server{cmd: cmd, done: make(chan struct{})}
	go func() {
		server.waitErr = errors.Join(cmd.Wait(), release())
		close(server.done)
	}()

	if err := server.awaitReady(ctx, banner.ready); err != nil {
		return nil, errors.Join(err, server.Close())
	}
	return server, nil
}

func (s *Server) awaitReady(ctx context.Context, ready <-chan string) error {
	select {
	case <-ctx.Done():
		return fmt.Errorf("wait for shared App Server address: %w", ctx.Err())
	case <-s.done:
		return s.exitError()
	case s.url = <-ready:
	}

	client, err := s.Dial(ctx)
	if err != nil {
		return fmt.Errorf("wait for shared App Server handshake: %w", err)
	}
	probeErr := client.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	return probeErr
}

func (s *Server) URL() string           { return s.url }
func (s *Server) Done() <-chan struct{} { return s.done }

func (s *Server) exitError() error {
	if s.waitErr != nil {
		return fmt.Errorf("%w: %w", ErrServerStopped, s.waitErr)
	}
	return ErrServerStopped
}

func (s *Server) Dial(ctx context.Context) (*Client, error) {
	select {
	case <-s.done:
		return nil, s.exitError()
	default:
	}

	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	client, err := dial(ctx, s.url)
	// The only permitted endpoint comes from the owned child. Refuse to
	// return a client if that child exited while we were establishing it.
	select {
	case <-s.done:
		if client != nil {
			client.Close()
		}
		return nil, s.exitError()
	default:
		return client, err
	}
}

// Close terminates and reaps the process started by Start. Safe to call
// repeatedly, including after the process has already exited.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		if err := s.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			s.closeErr = fmt.Errorf("stop shared App Server: %w", err)
			return
		}
		<-s.done
	})
	return s.closeErr
}

// The child chooses a free port when it binds. Parse the banner from that
// child's stderr without retaining or logging its output.
var (
	sgrSequence = regexp.MustCompile("\x1b\\[[0-9;]*m")
	addressLine = regexp.MustCompile(`^[ \t]*listening on: (ws://127\.0\.0\.1:([0-9]{1,5}))[ \t\r]*$`)
)

type startupBanner struct {
	ready     chan string
	line      []byte
	discard   bool
	published bool
}

func (b *startupBanner) Write(p []byte) (int, error) {
	for _, ch := range p {
		if b.published {
			break
		}
		if ch == '\n' {
			if !b.discard {
				b.publishAddress()
			}
			b.line = b.line[:0]
			b.discard = false
		} else if len(b.line) == 256 {
			b.discard = true
		} else if !b.discard {
			b.line = append(b.line, ch)
		}
	}
	return len(p), nil
}

func (b *startupBanner) publishAddress() {
	line := sgrSequence.ReplaceAll(b.line, nil)
	match := addressLine.FindSubmatch(line)
	if match == nil {
		return
	}
	port, err := strconv.ParseUint(string(match[2]), 10, 16)
	if err == nil && port != 0 {
		b.published = true
		b.ready <- string(match[1])
	}
}
