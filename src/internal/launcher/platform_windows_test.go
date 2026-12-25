package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestDecodeManifestAndMatchPackageImage(t *testing.T) {
	install, err := decodeInstall([]byte(`{"PackageRoot":"C:\\Apps\\OpenAI.Codex_1.0.0.0_x64__2p2nqsd0c76g0","PackageFamilyName":"OpenAI.Codex_2p2nqsd0c76g0","Entry":"app/聊天.exe"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(install.CLIExecutable, `app\resources\codex.exe`) {
		t.Fatal(install.CLIExecutable)
	}
	for _, image := range []string{
		install.DesktopEXE, `c:\apps\openai.codex_0.9.0.0_x64__2p2nqsd0c76g0\app\聊天.exe`,
	} {
		if !matchesDesktopImage(image, install) {
			t.Errorf("did not match %q", image)
		}
	}
	for _, image := range []string{
		`C:\Unrelated\OpenAI.Codex_1.0.0.0_x64__2p2nqsd0c76g0\app\聊天.exe`,
		`C:\Apps\OpenAI.Codex_0.9.0.0_x64__other\app\聊天.exe`,
		`C:\Apps\New\app\聊天.exe`,
	} {
		if matchesDesktopImage(image, install) {
			t.Errorf("unexpectedly matched %q", image)
		}
	}
	if _, err := decodeInstall([]byte(`{"PackageRoot":"C:\\Apps\\OpenAI.Codex_1.0.0.0_x64__2p2nqsd0c76g0","PackageFamilyName":"OpenAI.Codex_2p2nqsd0c76g0","Entry":"../../other.exe"}`)); err == nil {
		t.Fatal("accepted manifest entry outside package")
	}
}

func TestReadOwnImageFromProcessSnapshot(t *testing.T) {
	filename, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	running, err := codexRunning(Install{DesktopEXE: filename, PackageRoot: filepath.Dir(filename), PackageFamilyName: "test_family"})
	if err != nil || !running {
		t.Fatalf("codexRunning() = %v, %v", running, err)
	}
}

func TestRepeatLaunchSignalsPrimaryAcrossWindowsProcesses(t *testing.T) {
	name := fmt.Sprintf("CodexPromptEnhancer.Test.%d.%d", os.Getpid(), time.Now().UnixNano())
	instance, err := claimNamedInstance(name)
	if err != nil || instance == nil {
		t.Fatalf("primary = %v, %v", instance, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLauncherHelperProcess$")
	command.Env = withEnvironment(os.Environ(), "CPE_TEST_LAUNCHER_HELPER", name)
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if output, err := command.CombinedOutput(); err != nil {
		instance.close()
		t.Fatalf("secondary process: %v, %s", err, output)
	}
	select {
	case <-instance.requests:
	case <-ctx.Done():
		instance.close()
		t.Fatal("primary did not receive activation signal")
	}
	instance.close()

	next, err := claimNamedInstance(name)
	if err != nil || next == nil {
		t.Fatalf("IPC resources were not released: %v, %v", next, err)
	}
	next.close()
}

func TestDesktopEndpointAndProcessExitOnWindows(t *testing.T) {
	process, address := startTestDesktop(t)
	defer func() {
		if err := process.Close(); err != nil {
			t.Error(err)
		}
	}()
	finishTestDesktop(t, address)
	select {
	case <-process.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("desktop process exited without notifying its observer")
	}
}

func TestReleaseObservationLeavesDesktopAlive(t *testing.T) {
	process, address := startTestDesktop(t)
	if err := process.Close(); err != nil {
		t.Fatal(err)
	}
	finishTestDesktop(t, address)
}

func startTestDesktop(t *testing.T) (*observedProcess, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cdp-fixture-home")
	env := withEnvironment(os.Environ(), "CPE_TEST_LAUNCHER_HELPER", "serve")
	env = withEnvironment(env, "CPE_TEST_LAUNCHER_HOME", path)
	env = withEnvironment(env, "CPE_TEST_LAUNCHER_EXPECTED_HOME", path)
	process, err := observeCommand(os.Args[0], "", env, "-test.run=^TestLauncherHelperProcess$")
	if err != nil {
		t.Fatal(err)
	}
	// This fixture is our own test executable and only its process may be terminated.
	testProcess, err := os.FindProcess(int(process.PID()))
	if err != nil {
		_ = process.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = testProcess.Kill()
		_ = testProcess.Release()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	address, err := findEndpoint(ctx, process)
	if err != nil {
		_ = process.Close()
		t.Fatal(err)
	}
	return process, strings.TrimSuffix(strings.Replace(address, "ws:", "http:", 1), "/devtools/browser/fixture")
}

func finishTestDesktop(t *testing.T, address string) {
	t.Helper()
	client := http.Client{Timeout: 2 * time.Second}
	response, err := client.Get(address + "/finish")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatal(response.Status)
	}
}

func TestLauncherHelperProcess(t *testing.T) {
	switch mode := os.Getenv("CPE_TEST_LAUNCHER_HELPER"); mode {
	case "":
		return
	case "serve":
		if actual, expected := os.Getenv("CPE_TEST_LAUNCHER_HOME"), os.Getenv("CPE_TEST_LAUNCHER_EXPECTED_HOME"); actual == "" || actual != expected {
			t.Fatal("child did not receive fixture environment")
		}
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
		defer cancel()
		mux := http.NewServeMux()
		mux.HandleFunc("/json/version", func(writer http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(writer).Encode(map[string]string{"webSocketDebuggerUrl": "ws://" + listener.Addr().String() + "/devtools/browser/fixture"})
		})
		mux.HandleFunc("/finish", func(writer http.ResponseWriter, _ *http.Request) {
			writer.WriteHeader(http.StatusNoContent)
			cancel()
		})
		server := &http.Server{Handler: mux}
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			<-ctx.Done()
			stopCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
			defer stop()
			_ = server.Shutdown(stopCtx)
		}()
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			t.Fatal(err)
		}
		<-stopped
	default:
		instance, err := claimNamedInstance(mode)
		if instance != nil {
			instance.close()
			t.Fatal("repeat launcher incorrectly claimed the primary slot")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestActivationRequiresRestoredForegroundWindow(t *testing.T) {
	minimized, foreground, permitActivation := true, false, false
	restores, activations, flashes := 0, 0, 0
	window := windowActivation{
		minimized:  func() bool { return minimized },
		restore:    func() { restores++ },
		foreground: func() bool { return foreground },
		activate: func() {
			activations++
			foreground = permitActivation
		},
		flash: func() { flashes++ },
	}
	if tryWindowActivation(window, false) || restores != 1 || activations != 0 || flashes != 0 {
		t.Fatal("queued restore should return pending and should not flash")
	}
	minimized = false
	if tryWindowActivation(window, false) || activations != 1 || flashes != 0 {
		t.Fatal("rejected foreground request should leave room to retry")
	}
	if tryWindowActivation(window, true) || activations != 2 || flashes != 1 {
		t.Fatal("flash is a fallback and does not confirm foreground activation")
	}
	permitActivation = true
	if !tryWindowActivation(window, false) || activations != 3 || flashes != 1 {
		t.Fatal("restored foreground window should be confirmed")
	}
}
