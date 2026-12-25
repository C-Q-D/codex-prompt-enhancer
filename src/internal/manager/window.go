package manager

import (
	"fmt"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const (
	windowReadyEvent    = "manager:mounted"
	closeRequestEvent   = "manager:close-request"
	closeAllowedEvent   = "manager:close-allowed"
	closeCancelledEvent = "manager:close-cancelled"
)

type windowSession struct {
	window   *application.WebviewWindow
	ready    bool
	closing  bool
	approved bool
	quit     bool
	request  uint
}

// Windows owns the management WebView independently of the backend service.
type Windows struct {
	app     *application.App
	backend Backend
	url     string
	hidden  bool

	openMu   sync.Mutex
	mu       sync.Mutex
	serial   uint
	active   *windowSession
	shutdown bool
}

func NewWindows(app *application.App, backend Backend, url string, hidden bool) *Windows {
	windows := &Windows{app: app, backend: backend, url: url, hidden: hidden}

	// Window creation callbacks run before the WebView starts loading.
	app.Window.OnCreate(func(window application.Window) {
		manager, ok := window.(*application.WebviewWindow)
		if ok && strings.HasPrefix(manager.Name(), "manager-") {
			windows.attach(manager)
		}
	})
	app.Event.On(windowReadyEvent, windows.ready)
	app.Event.On(closeAllowedEvent, func(event *application.CustomEvent) {
		windows.finishClose(event, true)
	})
	app.Event.On(closeCancelledEvent, func(event *application.CustomEvent) {
		windows.finishClose(event, false)
	})
	return windows
}

func (w *Windows) Open() *application.WebviewWindow {
	w.openMu.Lock()
	defer w.openMu.Unlock()

	if session := w.current(); session != nil {
		window := session.window
		if !w.hidden {
			if window.IsMinimised() {
				window.UnMinimise()
			}
			window.Show()
			window.Focus()
		}
		return window
	}

	w.serial++

	// Windows DWM uses COLORREF values in 0x00BBGGRR order.
	caption := uint32(0x00F6F1EE) // #eef1f6
	text := uint32(0x00312520)    // #202531
	theme := &application.WindowTheme{
		TitleBarColour:  &caption,
		BorderColour:    &caption,
		TitleTextColour: &text,
	}
	return w.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             fmt.Sprintf("manager-%d", w.serial),
		Title:            "Codex Prompt Enhancer",
		Width:            1160,
		Height:           760,
		MinWidth:         870,
		MinHeight:        580,
		URL:              w.url,
		Hidden:           w.hidden,
		BackgroundColour: application.NewRGB(238, 241, 246),
		Windows: application.WindowsWindow{
			Theme: application.Light,
			CustomTheme: application.ThemeSettings{
				LightModeActive:   theme,
				LightModeInactive: theme,
			},
		},
	})
}

func (w *Windows) Active() *application.WebviewWindow {
	if session := w.current(); session != nil {
		return session.window
	}
	return nil
}

func (w *Windows) current() *windowSession {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.active == nil {
		return nil
	}
	if _, exists := w.app.Window.GetByID(w.active.window.ID()); !exists {
		w.active = nil
	}
	return w.active
}

func (w *Windows) attach(window *application.WebviewWindow) {
	session := &windowSession{window: window}
	w.mu.Lock()
	w.active = session
	w.mu.Unlock()

	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		w.mu.Lock()
		if !session.ready || session.approved {
			w.mu.Unlock()
			return
		}
		if !session.closing {
			session.request++
			session.closing = true
		}
		request := fmt.Sprint(session.request)
		w.mu.Unlock()

		event.Cancel()
		window.EmitEvent(closeRequestEvent, request)
	})
	window.OnWindowEvent(events.Common.WindowFocus, func(*application.WindowEvent) {
		w.mu.Lock()
		ready := session.ready && !session.approved
		w.mu.Unlock()
		if ready {
			w.emitRefresh(window, RefreshOnFocus)
		}
	})
}

func (w *Windows) ready(event *application.CustomEvent) {
	w.mu.Lock()
	session := w.active
	if session == nil || event.Sender != session.window.Name() {
		w.mu.Unlock()
		return
	}
	session.ready = true
	w.mu.Unlock()
	w.emitRefresh(session.window, RefreshOnOpen)
}

func (w *Windows) emitRefresh(window *application.WebviewWindow, reason RefreshReason) {
	libraryID := ""
	if result := w.backend.LibraryStatus(); result.Value != nil {
		libraryID = result.Value.LibraryID
	}
	window.EmitEvent(RefreshEvent, RefreshNotice{LibraryID: libraryID, Reason: reason})
}

func (w *Windows) finishClose(event *application.CustomEvent, allow bool) {
	w.mu.Lock()
	session := w.active
	token, ok := event.Data.(string)
	if session == nil || event.Sender != session.window.Name() ||
		!session.closing || session.approved || !ok || token != fmt.Sprint(session.request) {
		w.mu.Unlock()
		return
	}
	session.closing = false
	session.approved = allow
	quit := session.quit || w.shutdown
	session.quit = false
	w.mu.Unlock()

	if !allow {
		return
	}
	if quit {
		w.app.Quit()
		return
	}
	session.window.Close()
}

// Quit checks for an unsaved draft if the management page is ready.
func (w *Windows) Quit() {
	session := w.current()
	w.mu.Lock()
	if session == nil || !session.ready || session.approved {
		w.mu.Unlock()
		w.app.Quit()
		return
	}
	session.quit = true
	w.mu.Unlock()
	session.window.Close()
}

// Shutdown quits the host after the editor's leave check. On cancellation,
// the host stays alive until the management window is successfully closed.
func (w *Windows) Shutdown() {
	w.mu.Lock()
	w.shutdown = true
	w.mu.Unlock()
	w.Quit()
}
