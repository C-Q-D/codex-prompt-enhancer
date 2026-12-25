package launcher

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

type testService struct {
	address string
	done    chan struct{}
	close   func()
}

func (s *testService) URL() string           { return s.address }
func (s *testService) Done() <-chan struct{} { return s.done }
func (s *testService) Close() error          { s.close(); return nil }

type testDesktop struct {
	done  chan struct{}
	close func()
}

func (p *testDesktop) PID() uint32           { return 42 }
func (p *testDesktop) Done() <-chan struct{} { return p.done }
func (p *testDesktop) Close() error          { p.close(); return nil }

type testConnection func()

func (c testConnection) Close() error { c(); return nil }

func TestExistingLauncherOnlyRequestsActivation(t *testing.T) {
	err := run(t.Context(), Options{}, platform{claim: func() (*activation, error) {
		return nil, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOrdinaryCodexStopsBeforeStartingService(t *testing.T) {
	var message string
	var released bool
	host := platform{
		claim: func() (*activation, error) {
			return &activation{close: func() { released = true }}, nil
		},
		lookup:  func(context.Context) (Install, error) { return Install{}, nil },
		running: func(Install) (bool, error) { return true, nil },
	}
	err := run(t.Context(), Options{Notify: func(text string) { message = text }}, host)
	if err != nil || message != ordinaryInstanceMessage || !released {
		t.Fatalf("run() = %v, notice = %q, released = %v", err, message, released)
	}
}

func TestColdStartupAndCleanupOrder(t *testing.T) {
	var events []string
	mark := func(event string) { events = append(events, event) }
	requests := make(chan struct{}, 1)
	requests <- struct{}{}
	process := &testDesktop{done: make(chan struct{}), close: func() { mark("release process observation") }}
	service := &testService{
		address: "ws://127.0.0.1:8765",
		done:    make(chan struct{}),
		close:   func() { mark("close service") },
	}
	install := Install{DesktopEXE: "desktop", CLIExecutable: "cli"}
	const endpoint = "ws://127.0.0.1:51234/devtools/browser/test"
	host := platform{
		claim: func() (*activation, error) {
			mark("claim")
			return &activation{requests: requests, close: func() { mark("release instance") }}, nil
		},
		lookup:  func(context.Context) (Install, error) { mark("resolve install"); return install, nil },
		running: func(Install) (bool, error) { mark("inspect existing"); return false, nil },
		start: func(found Install, address string) (desktopProcess, error) {
			if found != install || address != service.address {
				t.Fatalf("start got %v, %q", found, address)
			}
			mark("start desktop")
			return process, nil
		},
		endpoint: func(_ context.Context, proc desktopProcess) (string, error) {
			if proc != process {
				t.Fatalf("unexpected process %v", proc)
			}
			mark("verify endpoint")
			return endpoint, nil
		},
		activate: func(pid uint32, lastAttempt bool) bool {
			if pid != process.PID() {
				t.Fatalf("activate got PID %d", pid)
			}
			if lastAttempt {
				t.Fatal("activation should still have time to retry")
			}
			if events[len(events)-1] == "connect desktop" {
				mark("activation pending")
				return false
			}
			mark("activate desktop")
			close(process.done)
			return true
		},
	}
	opts := Options{
		StartService: func(_ context.Context, found Install) (Service, error) {
			if found != install {
				t.Fatalf("service got %v", found)
			}
			mark("start ready service")
			return service, nil
		},
		ConnectDesktop: func(ctx context.Context, desktop Desktop) (DesktopConnection, error) {
			if ctx.Err() != nil || desktop.PID != process.PID() || desktop.BrowserWSURL != endpoint {
				t.Fatalf("connect got %v, %v", ctx.Err(), desktop)
			}
			mark("connect desktop")
			return testConnection(func() {
				mark("close connection")
			}), nil
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := run(ctx, opts, host); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"claim", "resolve install", "inspect existing", "start ready service",
		"inspect existing", "start desktop", "verify endpoint", "connect desktop",
		"activation pending", "activate desktop", "close connection", "release process observation", "close service", "release instance",
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

func TestStartupAbortsWhenServiceExitsBeforeCDPIsReady(t *testing.T) {
	closedService, releasedObservation := false, false
	service := &testService{
		address: "ws://127.0.0.1:8765", done: make(chan struct{}),
		close: func() { closedService = true },
	}
	process := &testDesktop{done: make(chan struct{}), close: func() { releasedObservation = true }}
	host := platform{
		claim:   func() (*activation, error) { return &activation{close: func() {}}, nil },
		lookup:  func(context.Context) (Install, error) { return Install{}, nil },
		running: func(Install) (bool, error) { return false, nil },
		start:   func(Install, string) (desktopProcess, error) { return process, nil },
		endpoint: func(ctx context.Context, _ desktopProcess) (string, error) {
			close(service.done)
			<-ctx.Done()
			return "", context.Cause(ctx)
		},
	}
	opts := Options{
		StartService: func(context.Context, Install) (Service, error) { return service, nil },
		ConnectDesktop: func(context.Context, Desktop) (DesktopConnection, error) {
			t.Fatal("called C03 after losing App Server")
			return nil, nil
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	err := run(ctx, opts, host)
	if !errors.Is(err, ErrServiceExited) || !closedService || !releasedObservation {
		t.Fatalf("run() = %v, closed service = %v, released observation = %v", err, closedService, releasedObservation)
	}
	select {
	case <-process.done:
		t.Fatal("official process should remain open after startup failure")
	default:
	}
}

func TestCodexOpenedWhileServiceWasStarting(t *testing.T) {
	var checks int
	serviceClosed := false
	service := &testService{
		address: "ws://127.0.0.1:8765", done: make(chan struct{}),
		close: func() { serviceClosed = true },
	}
	notified := false
	host := platform{
		claim:  func() (*activation, error) { return &activation{close: func() {}}, nil },
		lookup: func(context.Context) (Install, error) { return Install{}, nil },
		running: func(Install) (bool, error) {
			checks++
			return checks == 2, nil
		},
	}
	opts := Options{
		StartService:   func(context.Context, Install) (Service, error) { return service, nil },
		ConnectDesktop: func(context.Context, Desktop) (DesktopConnection, error) { panic("called C03") },
		Notify: func(message string) {
			notified = message == ordinaryInstanceMessage
			if !serviceClosed {
				t.Fatal("modal notice shown before releasing the just-started shared App Server")
			}
		},
	}
	if err := run(t.Context(), opts, host); err != nil || !notified {
		t.Fatalf("run() = %v, notified = %v", err, notified)
	}
}

func TestRunningServiceExitReleasesLauncherWhileDesktopStaysOpen(t *testing.T) {
	claimed, desktopRunning := false, false
	var cleanup []string
	requests := make(chan struct{}, 1)
	requests <- struct{}{}
	service := &testService{
		address: "ws://127.0.0.1:8765",
		done:    make(chan struct{}),
		close:   func() { cleanup = append(cleanup, "service") },
	}
	process := &testDesktop{
		done:  make(chan struct{}),
		close: func() { cleanup = append(cleanup, "observe") },
	}
	host := platform{
		claim: func() (*activation, error) {
			if claimed {
				return nil, nil
			}
			claimed = true
			return &activation{requests: requests, close: func() {
				claimed = false
				cleanup = append(cleanup, "instance")
			}}, nil
		},
		lookup:  func(context.Context) (Install, error) { return Install{}, nil },
		running: func(Install) (bool, error) { return desktopRunning, nil },
		start: func(Install, string) (desktopProcess, error) {
			desktopRunning = true
			return process, nil
		},
		endpoint: func(context.Context, desktopProcess) (string, error) {
			return "ws://127.0.0.1:51234/devtools/browser/test", nil
		},
		activate: func(uint32, bool) bool {
			close(service.done)
			return true
		},
	}
	opts := Options{
		StartService: func(context.Context, Install) (Service, error) { return service, nil },
		ConnectDesktop: func(ctx context.Context, _ Desktop) (DesktopConnection, error) {
			return testConnection(func() {
				if ctx.Err() == nil {
					t.Error("desktop connection context was still active during cleanup")
				}
				cleanup = append(cleanup, "connection")
			}), nil
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := run(ctx, opts, host); !errors.Is(err, ErrServiceLost) {
		t.Fatalf("run() = %v, want ErrServiceLost", err)
	}
	want := []string{"connection", "observe", "service", "instance"}
	if !reflect.DeepEqual(cleanup, want) {
		t.Fatalf("cleanup = %v, want %v", cleanup, want)
	}
	select {
	case <-process.done:
		t.Fatal("official desktop exited during launcher cleanup")
	default:
	}
	var notice string
	if err := run(ctx, Options{Notify: func(message string) { notice = message }}, host); err != nil || notice != ordinaryInstanceMessage {
		t.Fatalf("restart returned %v and notice %q", err, notice)
	}
}

func TestDesktopExitDuringConnectPreservesCause(t *testing.T) {
	service := &testService{address: "ws://127.0.0.1:8765", done: make(chan struct{}), close: func() {}}
	process := &testDesktop{done: make(chan struct{}), close: func() {}}
	host := platform{
		claim:   func() (*activation, error) { return &activation{close: func() {}}, nil },
		lookup:  func(context.Context) (Install, error) { return Install{}, nil },
		running: func(Install) (bool, error) { return false, nil },
		start:   func(Install, string) (desktopProcess, error) { return process, nil },
		endpoint: func(context.Context, desktopProcess) (string, error) {
			return "ws://127.0.0.1:51234/devtools/browser/test", nil
		},
	}
	opts := Options{
		StartService: func(context.Context, Install) (Service, error) { return service, nil },
		ConnectDesktop: func(ctx context.Context, _ Desktop) (DesktopConnection, error) {
			close(process.done)
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := run(ctx, opts, host); !errors.Is(err, ErrDesktopExited) {
		t.Fatalf("run() = %v, want ErrDesktopExited", err)
	}
}
