package main

import (
	"log"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func verifyFoundation(app *application.App) {
	result := make(chan any, 1)
	app.Event.On("manager-example:verified", func(event *application.CustomEvent) {
		select {
		case result <- event.Data:
		default:
		}
		app.Quit()
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Codex Prompt Enhancer · 工程示例", Width: 900, Height: 560,
		URL: "/?verify-example", Hidden: true,
	})

	timeout := time.AfterFunc(30*time.Second, app.Quit)
	defer timeout.Stop()
	run(app)

	select {
	case value := <-result:
		if value != "ok" {
			log.Fatalf("WebView2 sample failed: %v", value)
		}
		log.Print("WebView2 sample passed: Go bindings, Vue rendering, missing-file error")
	default:
		log.Fatal("WebView2 closed before the sample reported its result")
	}
}
