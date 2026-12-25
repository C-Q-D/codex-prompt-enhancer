package appserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestMain(m *testing.M) {
	switch os.Getenv("CPE_TEST_APPSERVER") {
	case "serve", "reject-init":
		os.Exit(runFakeServer())
	case "crash-owner":
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		executable, err := os.Executable()
		if err != nil {
			os.Exit(8)
		}
		server, err := Start(ctx, Options{Executable: executable, Env: []string{"CPE_TEST_APPSERVER=serve"}})
		cancel()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(9)
		}
		fmt.Println(server.URL())
		os.Exit(0)
	case "silent":
		time.Sleep(time.Minute)
		os.Exit(1)
	case "exit":
		os.Exit(7)
	default:
		os.Exit(m.Run())
	}
}

func runFakeServer() int {
	watchdog := time.AfterFunc(15*time.Second, func() { os.Exit(5) })
	defer watchdog.Stop()
	if strings.Join(os.Args[1:], " ") != "app-server --listen "+listenURL {
		return 2
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 3
	}
	fmt.Fprintf(os.Stderr, "codex app-server (WebSockets)\n  \x1b[2mlistening on:\x1b[0m \x1b[32mws://%s\x1b[0m\n", listener.Addr())
	_ = http.Serve(listener, http.HandlerFunc(serveFakeConnection))
	return 4
}

func serveFakeConnection(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx := r.Context()

	var request message
	if err := wsjson.Read(ctx, conn, &request); err != nil ||
		request.Method != "initialize" ||
		!strings.Contains(string(request.Params), `"experimentalApi":true`) {
		return
	}
	if os.Getenv("CPE_TEST_APPSERVER") == "reject-init" {
		_ = wsjson.Write(ctx, conn, message{ID: request.ID, Error: &RPCError{Code: -32600}})
		return
	}
	if err := wsjson.Write(ctx, conn, message{ID: request.ID, Result: json.RawMessage(`{}`)}); err != nil {
		return
	}
	request = message{}
	if err := wsjson.Read(ctx, conn, &request); err != nil ||
		request.Method != "initialized" || request.ID != nil {
		return
	}

	var sampleID json.RawMessage
	for {
		request = message{}
		if wsjson.Read(ctx, conn, &request) != nil {
			return
		}
		switch request.Method {
		case "drop":
			return
		case "thread/sample":
			sampleID = request.ID
			notice := message{Method: "test/sampleReceived", Params: request.ID}
			if wsjson.Write(ctx, conn, notice) != nil {
				return
			}
			continue
		case "thread/sample/cancel":
			var cancel struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			if json.Unmarshal(request.Params, &cancel) != nil ||
				len(sampleID) == 0 || string(cancel.RequestID) != string(sampleID) {
				_ = wsjson.Write(ctx, conn, message{ID: request.ID, Error: &RPCError{Code: -32602}})
				continue
			}
			late := message{ID: sampleID, Result: json.RawMessage(`"late result"`)}
			if wsjson.Write(ctx, conn, late) != nil {
				return
			}
		case "error":
			if wsjson.Write(ctx, conn, message{ID: request.ID, Error: &RPCError{Code: -32601, Message: "test error"}}) != nil {
				return
			}
			continue
		}
		if wsjson.Write(ctx, conn, message{ID: request.ID, Result: request.Params}) != nil {
			return
		}
	}
}

func fakeOptions(t *testing.T, mode string) Options {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Options{Executable: executable, Env: []string{"CPE_TEST_APPSERVER=" + mode}}
}

func startFake(t *testing.T, ctx context.Context) *Server {
	t.Helper()
	server, err := Start(ctx, fakeOptions(t, "serve"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	})
	return server
}

func TestServerLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	startCtx, stopStartup := context.WithCancel(ctx)
	defer stopStartup()
	server := startFake(t, startCtx)
	stopStartup()
	if !strings.HasPrefix(server.URL(), "ws://127.0.0.1:") || server.URL() == listenURL {
		t.Fatalf("unexpected shared address %q", server.URL())
	}

	client, err := server.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var echoed string
	if err := client.Call(ctx, "echo", "ready", &echoed); err != nil || echoed != "ready" {
		t.Fatalf("echo = %q, %v", echoed, err)
	}

	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-server.Done():
	default:
		t.Fatal("Close returned before child exit")
	}
	if _, err := server.Dial(ctx); !errors.Is(err, ErrServerStopped) {
		t.Fatalf("Dial after close: %v", err)
	}
	if _, err := client.NextNotification(ctx); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("client wait after child exit: %v", err)
	}
}

func TestStartFailsWhenChildExitsOrDeadlineExpires(t *testing.T) {
	for _, test := range []struct {
		mode    string
		timeout time.Duration
		want    error
	}{
		{mode: "exit", timeout: 5 * time.Second, want: ErrServerStopped},
		{mode: "silent", timeout: 200 * time.Millisecond, want: context.DeadlineExceeded},
	} {
		t.Run(test.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), test.timeout)
			defer cancel()
			server, err := Start(ctx, fakeOptions(t, test.mode))
			if server != nil {
				server.Close()
				t.Fatal("Start returned a server without successful initialization")
			}
			if !errors.Is(err, test.want) {
				t.Fatalf("Start error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestRequestCancellationAndDisconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := startFake(t, ctx)
	client, err := server.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	requestCtx, cancelRequest := context.WithCancel(ctx)
	defer cancelRequest()
	callDone := make(chan error, 1)
	requestID := "sample-A"
	go func() {
		callDone <- client.CallWithID(requestCtx, requestID, "thread/sample", nil, nil)
	}()
	notification, err := client.NextNotification(ctx)
	if err != nil || notification.Method != "test/sampleReceived" || string(notification.Params) != `"sample-A"` {
		t.Fatalf("sample receipt = %+v, %v", notification, err)
	}

	var echoed string
	if err := client.Call(ctx, "echo", "concurrent", &echoed); err != nil || echoed != "concurrent" {
		t.Fatalf("echo while sample in flight = %q, %v", echoed, err)
	}
	cancelRequest()
	if err := <-callDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled call = %v", err)
	}
	if err := client.Call(ctx, "thread/sample/cancel", map[string]string{"requestId": requestID}, nil); err != nil {
		t.Fatalf("cancel RPC = %v", err)
	}
	if err := client.CallWithID(ctx, requestID, "echo", "duplicate", &echoed); err == nil {
		t.Fatal("reused request ID could receive the abandoned response")
	}
	if err := client.Call(ctx, "echo", "after cancel", &echoed); err != nil || echoed != "after cancel" {
		t.Fatalf("echo after cancellation = %q, %v", echoed, err)
	}

	var rpcErr *RPCError
	if err := client.Call(ctx, "error", nil, nil); !errors.As(err, &rpcErr) || rpcErr.Code != -32601 {
		t.Fatalf("RPC error = %v", err)
	}
	if err := client.Call(ctx, "drop", nil, nil); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("pending call after connection drop = %v", err)
	}
	other, err := server.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.Call(ctx, "echo", "reconnected", &echoed); err != nil || echoed != "reconnected" {
		t.Fatalf("echo after connection drop = %q, %v", echoed, err)
	}
}

func TestStartupBannerOnlyAcceptsAssignedIPv4Loopback(t *testing.T) {
	banner := &startupBanner{ready: make(chan string, 1)}
	input := strings.Repeat("x", 300) + "listening on: ws://127.0.0.1:123\n" +
		"  listening on: ws://0.0.0.0:222\n" +
		"  listening on: ws://127.0.0.1:0\n" +
		"  listening on: ws://127.0.0.1:99999\n" +
		"  listening on: ws://127.0.0.1:333/path\n"
	_, _ = banner.Write([]byte(input))
	select {
	case got := <-banner.ready:
		t.Fatalf("unexpected address %s", got)
	default:
	}
	_, _ = banner.Write([]byte("  listening on: ws://127."))
	_, _ = banner.Write([]byte("0.0.1:456\r\n"))
	select {
	case got := <-banner.ready:
		if got != "ws://127.0.0.1:456" {
			t.Fatalf("address = %s", got)
		}
	default:
		t.Fatal("valid address was not reported")
	}
}

func TestStartRejectsHandshakeFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server, err := Start(ctx, fakeOptions(t, "reject-init"))
	if server != nil {
		server.Close()
		t.Fatal("Start accepted a failed initialization")
	}
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32600 {
		t.Fatalf("failed initialization = %v", err)
	}
}
