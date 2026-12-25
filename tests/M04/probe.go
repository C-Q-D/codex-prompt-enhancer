package main

import (
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager/editor"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const fixture = "# 提示词样例\r\n\r\n替换这一段。\r\n\r\n" +
	"## 要求\r\n\r\n1. 先确认需求。\r\n   - 保留【文件1】和 @Skill/测试。\r\n" +
	"   - 保留转义 \\* 与行内 `a_b <> &`。\r\n2. 保留嵌套结构。\r\n\r\n" +
	"```go\r\nfunc main() {\r\n\tfmt.Println(\"<&>\")\r\n}\r\n```\r\n\r\n" +
	"结尾保留 **强调**、$a+b$ 和 [链接](https://example.com/path)。\r\n"

type probeBackend struct {
	manager.ExampleBackend
	store *editor.Store
	state manager.LibraryState
}

func (b probeBackend) LibraryStatus() manager.Result[manager.LibraryState] {
	return manager.Result[manager.LibraryState]{Value: &b.state}
}

func (b probeBackend) ReadPrompt(file manager.EntryRef) manager.Result[manager.PromptDocument] {
	return b.store.ReadPrompt(file)
}

func (b probeBackend) CreatePrompt(request manager.CreatePromptRequest) manager.Result[manager.PromptDocument] {
	return b.store.CreatePrompt(request)
}

func (b probeBackend) SavePrompt(request manager.SavePromptRequest) manager.Result[manager.PromptDocument] {
	return b.store.SavePrompt(request)
}

func main() {
	application.RegisterEvent[string]("m04:verified")
	application.RegisterEvent[string]("m04:fixture-change")
	application.RegisterEvent[string]("m04:fixture-changed")
	if len(os.Args) != 2 {
		log.Fatal("usage: probe <isolated probe directory>")
	}
	directory := os.Args[1]
	library := filepath.Join(directory, "library")
	if err := os.Mkdir(library, 0700); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(library, "样例.md"), []byte(fixture), 0600); err != nil {
		log.Fatal(err)
	}

	child := filepath.Join(library, "子目录")
	if err := os.Mkdir(child, 0700); err != nil {
		log.Fatal(err)
	}
	for _, name := range []string{"第二份.md", "已被删除.md"} {
		if err := os.WriteFile(filepath.Join(child, name), []byte(fixture), 0600); err != nil {
			log.Fatal(err)
		}
	}

	state := manager.LibraryState{
		Root: library, LibraryID: "m04-probe",
		Active: manager.ActiveSelection{Status: manager.ActiveReady, Path: "样例.md"},
	}
	backend := probeBackend{state: state}
	backend.store = editor.New(backend.LibraryStatus)
	app := application.New(application.Options{
		Name: "M04 WebView2 Markdown 自检",
		Services: []application.Service{
			application.NewService(&manager.Service{Backend: backend}),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(os.DirFS(filepath.Join(directory, "dist"))),
		},
		Windows: application.WindowsOptions{WebviewUserDataPath: filepath.Join(directory, "webview2")},
	})
	app.Event.On("m04:fixture-change", func(event *application.CustomEvent) {
		target := filepath.Join(library, "样例.md")
		relocated := filepath.Join(library, "已移动子目录", "已改名.md")
		var err error
		switch event.Data {
		case "delete-navigation-target":
			err = os.Remove(filepath.Join(child, "已被删除.md"))
		case "rename-file":
			err = os.Rename(filepath.Join(child, "第二份.md"), filepath.Join(child, "已改名.md"))
		case "rename-directory":
			err = os.Rename(child, filepath.Join(library, "已移动子目录"))
		case "touch-relocated":
			now := time.Now().Add(-time.Hour)
			err = os.Chtimes(relocated, now, now)
		case "update-relocated":
			err = os.WriteFile(relocated, []byte("# 外部更新\n"), 0600)
		case "invalidate-relocated":
			err = os.WriteFile(relocated, []byte{0xFF, 0xFE}, 0600)
		case "remove-relocated":
			err = os.Remove(relocated)
		case "lock":
			err = os.Chmod(target, 0444)
		case "external-edit":
			err = os.Chmod(target, 0666)
			if err == nil {
				err = os.WriteFile(target, []byte("外部内容\n"), 0600)
			}
		default:
			app.Event.Emit("m04:fixture-changed", "unexpected fixture command")
			return
		}
		if err != nil {
			app.Event.Emit("m04:fixture-changed", err.Error())
			return
		}
		app.Event.Emit("m04:fixture-changed", "ok")
	})
	result := make(chan any, 1)
	app.Event.On("m04:verified", func(event *application.CustomEvent) {
		result <- event.Data
		app.Quit()
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "M04 编辑器自检", Width: 1100, Height: 720, Hidden: true,
	})
	timeout := time.AfterFunc(30*time.Second, app.Quit)
	defer timeout.Stop()
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
	select {
	case received := <-result:
		if received != "ok" {
			log.Fatalf("WebView2 round trip failed: %v", received)
		}
		log.Print("WebView2 self-test passed: toolbar B, byte-exact round trip, root and nested create, switching and leave choices, failed navigation and creation cancel, path updates, refresh checks, conflict, save failure")
	default:
		log.Fatal("WebView2 did not report the round trip")
	}
}
