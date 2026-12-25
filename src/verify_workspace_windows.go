package main

import (
	"fmt"
	"log"
	"syscall"
	"time"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func verifyWorkspace(app *application.App, backend manager.Backend) {
	windows := manager.NewWindows(app, backend, "/?verify-manager", true)
	messages := make(chan string, 8)
	failures := make(chan string, 1)
	closed := make(chan string, 2)
	app.Event.On("manager-test:ready", func(event *application.CustomEvent) {
		messages <- event.Sender
	})
	app.Event.On("manager-test:failure", func(event *application.CustomEvent) {
		failures <- fmt.Sprint(event.Data)
	})
	app.Event.On("manager:close-cancelled", func(event *application.CustomEvent) {
		closed <- event.Sender
	})

	first := windows.Open()
	result := make(chan error, 1)
	go func() {
		result <- checkWorkspace(app, windows, backend, first, messages, failures, closed)
		app.Quit()
	}()

	run(app)
	select {
	case err := <-result:
		if err != nil {
			log.Fatal(err)
		}
		log.Print("Management window self-test passed")
	default:
		log.Fatal("The management window exited before the self-test finished")
	}
}

func checkWorkspace(
	app *application.App,
	windows *manager.Windows,
	backend manager.Backend,
	first *application.WebviewWindow,
	messages, failures, cancelled <-chan string,
) error {
	deadline := time.After(35 * time.Second)
	waitFor := func(channel <-chan string, name string) error {
		select {
		case sender := <-channel:
			if sender != name {
				return fmt.Errorf("unexpected window %s, expected %s", sender, name)
			}
			return nil
		case reason := <-failures:
			return fmt.Errorf("WebView2 verification: %s", reason)
		case <-deadline:
			return fmt.Errorf("timed out waiting for %s", name)
		}
	}

	if err := waitFor(messages, first.Name()); err != nil {
		return err
	}
	if first != windows.Open() || len(app.Window.GetAll()) != 1 {
		return fmt.Errorf("repeat open created an extra window")
	}
	log.Print("M00-AC01 and M00-AC06: two-column workspace opened, binding failure displayed and retry completed")
	log.Print("M00-AC03 partial: shared menu duration, Escape and top notification checked in WebView2")

	user32 := syscall.NewLazyDLL("user32.dll")
	postMessage := user32.NewProc("PostMessageW")
	isWindow := user32.NewProc("IsWindow")
	requestClose := func(window *application.WebviewWindow) (uintptr, error) {
		handle := uintptr(window.NativeWindow())
		if handle == 0 {
			return 0, fmt.Errorf("%s has no native window", window.Name())
		}
		const wmClose = 0x0010
		if ok, _, err := postMessage.Call(handle, wmClose, 0, 0); ok == 0 {
			return 0, fmt.Errorf("post WM_CLOSE: %w", err)
		}
		return handle, nil
	}

	if _, err := requestClose(first); err != nil {
		return err
	}
	if err := waitFor(cancelled, first.Name()); err != nil {
		return err
	}
	if windows.Active() != first {
		return fmt.Errorf("cancelling the draft prompt closed the window")
	}
	log.Print("Close protection fixture: the native request reached the draft prompt, cancel preserved the draft and window")

	// Give the page time to receive the cancellation reply before simulating
	// a new, separate close action.
	time.Sleep(150 * time.Millisecond)
	for cycle := 1; cycle <= 3; cycle++ {
		window := windows.Active()
		handle, err := requestClose(window)
		if err != nil {
			return err
		}
		timer := time.NewTicker(20 * time.Millisecond)
		for windows.Active() != nil {
			select {
			case <-timer.C:
			case reason := <-failures:
				timer.Stop()
				return fmt.Errorf("WebView2 verification: %s", reason)
			case <-deadline:
				timer.Stop()
				return fmt.Errorf("timed out closing %s", window.Name())
			}
		}
		timer.Stop()
		if exists, _, _ := isWindow.Call(handle); exists != 0 {
			return fmt.Errorf("%s native handle survived closure", window.Name())
		}
		if count := len(app.Window.GetAll()); count != 0 {
			return fmt.Errorf("window registry contains %d windows after closure", count)
		}
		if status := backend.LibraryStatus(); status.Value == nil || status.Value.LibraryID != demoLibraryID {
			return fmt.Errorf("backend stopped responding while the window was closed")
		}
		log.Printf("M00-AC02 cycle %d: native handle destroyed and backend alive", cycle)

		if cycle < 3 {
			reopened := windows.Open()
			if reopened == window || reopened != windows.Open() {
				return fmt.Errorf("reopen did not create exactly one fresh window")
			}
			if err := waitFor(messages, reopened.Name()); err != nil {
				return err
			}
		}
	}
	return nil
}
