package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func init() {
	application.RegisterEvent[manager.RefreshNotice](manager.RefreshEvent)
}

func main() {
	if handleLicenses() {
		return
	}
	verifyExample := flag.Bool("verify-example", false, "verify the foundation sample in a hidden WebView2 window and exit")
	verifyManager := flag.Bool("verify-manager", false, "verify management window lifecycle in hidden WebView2 windows and exit")
	openManager := flag.Bool("open-manager", false, "open the management window at startup")
	hiddenManager := flag.Bool("hidden-manager", false, "open a hidden management window for development testing")
	debugPort := flag.Int("webview-debug-port", 0, "enable local WebView2 debugging with --hidden-manager and a separate --webview-data-dir")
	statusFailure := flag.Bool("manager-status-error-once", false, "simulate one failure when loading the library")
	webviewData := flag.String("webview-data-dir", "", "path to the isolated WebView2 profile directory")
	flag.Parse()
	if *openManager || *hiddenManager || *verifyExample || *verifyManager || *statusFailure {
		if err := ensureWebView2Runtime(); err != nil {
			log.Fatal(err)
		}
	}

	var browserArgs []string
	if *debugPort != 0 {
		if !*hiddenManager || *webviewData == "" || *debugPort < 1 || *debugPort > 65535 || *verifyExample || *verifyManager {
			log.Fatal("--webview-debug-port requires --hidden-manager, an explicit --webview-data-dir, and a port from 1 to 65535")
		}
		browserArgs = []string{"--remote-debugging-address=127.0.0.1", fmt.Sprintf("--remote-debugging-port=%d", *debugPort)}
	}

	dataPath := *webviewData
	if dataPath == "" {
		executable, err := os.Executable()
		if err != nil {
			log.Fatal(err)
		}
		dataPath = filepath.Join(filepath.Dir(executable), "webview2")
	} else {
		var err error
		dataPath, err = filepath.Abs(dataPath)
		if err != nil {
			log.Fatal(err)
		}
	}

	var app *application.App
	var windows *manager.Windows
	var backend manager.Backend
	switch {
	case *verifyExample:
		backend = manager.ExampleBackend{}
	case *verifyManager:
		backend = newWorkspaceExample(true)
	default:
		backend = newManagerBackend(
			func(title string) (string, error) { return chooseManagerFolder(app, windows, title) },
			func(notice manager.RefreshNotice) { app.Event.Emit(manager.RefreshEvent, notice) },
			*statusFailure,
		)
	}
	app = application.New(application.Options{
		Name: "Codex Prompt Enhancer",
		Services: []application.Service{
			application.NewService(&manager.Service{Backend: backend}),
		},
		Assets: application.AssetOptions{Handler: application.AssetFileServerFS(managerAssets)},
		Windows: application.WindowsOptions{
			WebviewUserDataPath:           dataPath,
			DisableQuitOnLastWindowClosed: !*verifyExample,
			AdditionalBrowserArgs:         browserArgs,
		},
	})

	switch {
	case *verifyExample:
		verifyFoundation(app)
	case *verifyManager:
		verifyWorkspace(app, backend)
	default:
		windows = manager.NewWindows(app, backend, "/", *hiddenManager)
		if !*openManager && !*hiddenManager && !*statusFailure {
			if err := runEnhanced(app, windows, backend, injectionScript); err != nil {
				log.Fatal(err)
			}
			return
		}
		addDevelopmentTray(app, windows)
		if *openManager || *hiddenManager {
			windows.Open()
		}
		run(app)
	}
}

func addDevelopmentTray(app *application.App, windows *manager.Windows) {
	menu := app.Menu.New()
	menu.Add("打开元提示词管理").OnClick(func(*application.Context) { go windows.Open() })
	menu.AddSeparator()
	menu.Add("退出").OnClick(func(*application.Context) { go windows.Quit() })
	tray := app.SystemTray.New()
	tray.SetTooltip("Codex Prompt Enhancer")
	tray.SetMenu(menu).OnClick(func() { go windows.Open() })
}

func run(app *application.App) {
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
