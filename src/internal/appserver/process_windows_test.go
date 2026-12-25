package appserver

import (
	"context"
	"net"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestWindowsJobReleasesServerWhenOwnerExits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opts := fakeOptions(t, "crash-owner")
	cmd := exec.CommandContext(ctx, opts.Executable)
	cmd.Env = opts.Env
	result, err := cmd.Output()
	if err != nil {
		t.Fatalf("test owner failed to start server: %v", err)
	}

	port, ok := strings.CutPrefix(strings.TrimSpace(string(result)), "ws://127.0.0.1:")
	if !ok || port == "" {
		t.Fatalf("no startup address from test owner: %q", result)
	}
	for ctx.Err() == nil {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), 100*time.Millisecond)
		if err != nil {
			return
		}
		conn.Close()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the fake App Server stayed reachable after its owner exited")
}
