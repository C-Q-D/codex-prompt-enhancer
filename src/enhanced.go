package main

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/appserver"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/codex/cdp"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/jobs"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/progress"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/prompt"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/sample"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/launcher"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func runEnhanced(app *application.App, windows *manager.Windows, backend manager.Backend, script string) error {
	ready := make(chan struct{}, 1)
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		select {
		case ready <- struct{}{}:
		default:
		}
	})
	ctx := app.Context()
	done := make(chan error, 1)
	go func() {
		select {
		case <-ctx.Done():
			done <- nil
			return
		case <-ready:
		}
		if ctx.Err() != nil {
			done <- nil
			return
		}

		enhancedCtx, stopEnhanced := context.WithCancel(ctx)
		openRequests := make(chan struct{}, 1)
		openDone := make(chan struct{})
		go func() {
			defer close(openDone)
			for {
				select {
				case <-enhancedCtx.Done():
					return
				case <-openRequests:
					if enhancedCtx.Err() == nil {
						if ensureWebView2Runtime() == nil {
							windows.Open()
						}
					}
				}
			}
		}()
		management := enhancedManagement{backend: backend, open: func() {
			// Window creation may wait on the Wails thread. Keep it off the
			// CDP event worker, which must remain available during shutdown.
			select {
			case <-enhancedCtx.Done():
			case openRequests <- struct{}{}:
			default:
			}
		}}
		err := superviseEnhanced(enhancedCtx, management, script)
		stopEnhanced()
		select {
		case <-openDone:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			done <- nil
			return
		}
		done <- err
		if err != nil {
			app.Dialog.Error().SetTitle("Codex Prompt Enhancer").SetMessage(enhancedFailureMessage(err)).Show()
		}
		windows.Shutdown()
	}()
	shellErr := app.Run()
	return errors.Join(shellErr, <-done)
}

func enhancedFailureMessage(err error) string {
	switch {
	case errors.Is(err, launcher.ErrNotInstalled):
		return "未找到已安装的 Codex 桌面端。请先安装 Codex，再打开 Codex Prompt Enhancer。"
	case errors.Is(err, launcher.ErrDesktopExited):
		return "Codex 在增强功能启动完成前退出。请重新打开 Codex Prompt Enhancer。"
	case errors.Is(err, launcher.ErrServiceExited):
		return "Codex 的共享后台服务在启动时退出。请重新打开 Codex Prompt Enhancer。"
	case errors.Is(err, launcher.ErrServiceLost):
		return "Codex 增强功能的后台服务意外退出。请完全退出 Codex，再重新打开 Codex Prompt Enhancer。"
	default:
		return "未能启动 Codex 增强功能。请完全退出 Codex 后，再重新打开 Codex Prompt Enhancer。"
	}
}

func superviseEnhanced(ctx context.Context, management enhancedManagement, script string) error {
	if script == "" {
		return errors.New("embedded Codex enhancement script is empty")
	}
	var server *appserver.Server
	return launcher.Run(ctx, launcher.Options{
		StartService: func(ctx context.Context, install launcher.Install) (launcher.Service, error) {
			var err error
			server, err = appserver.Start(ctx, appserver.Options{Executable: install.CLIExecutable})
			if err != nil {
				return nil, err
			}
			return server, nil
		},
		ConnectDesktop: func(ctx context.Context, desktop launcher.Desktop) (launcher.DesktopConnection, error) {
			return connectEnhancedDesktop(ctx, desktop, server, management, script)
		},
	})
}

type enhancedDesktopConnection func() error

func (connection enhancedDesktopConnection) Close() error {
	return connection()
}

func connectEnhancedDesktop(parent context.Context, desktop launcher.Desktop, server *appserver.Server, management enhancedManagement, script string) (launcher.DesktopConnection, error) {
	ctx, cancel := context.WithCancel(parent)
	var transport *cdp.Client
	transportReady := make(chan struct{})
	publish := func(ctx context.Context, event bridge.Envelope) {
		select {
		case <-ctx.Done():
			return
		case <-transportReady:
		}
		raw, err := bridge.EncodeHost(event)
		if err != nil {
			log.Print("could not encode enhancement state update")
			return
		}
		page := cdp.Page{WindowID: event.WindowID, PageID: event.PageID}
		requestCtx, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		if _, err := transport.Send(requestCtx, page, raw); err != nil && ctx.Err() == nil {
			log.Print("could not send enhancement state update")
		}
	}
	controller, err := jobs.New(ctx, jobs.Dependencies{
		Sample:      sample.New(server).Sample,
		BuildPrompt: management.buildPrompt,
		ResolveThread: func(ctx context.Context, threadID string) (string, bool, error) {
			client, err := server.Dial(ctx)
			if err != nil {
				return "", false, err
			}
			defer client.Close()
			progress.Start(ctx, progress.ReadThread)
			return jobs.ThreadResolver(client)(ctx, threadID)
		},
		ValidateResult: func(result string, request bridge.Envelope) error {
			return prompt.ValidateResult(result, request.Body, request.References, request.CodeBlocks)
		},
		Publish:         func(event bridge.Envelope) { publish(ctx, event) },
		PublishProgress: publish,
	})
	if err != nil {
		cancel()
		return nil, err
	}

	client, err := cdp.Connect(ctx, cdp.Options{
		Endpoint: desktop.BrowserWSURL,
		Script:   []byte(script),
		OnMessage: func(page cdp.Page, raw []byte) {
			if ctx.Err() != nil {
				return
			}
			event, err := bridge.DecodePage(raw, bridge.PageIdentity{WindowID: page.WindowID, PageID: page.PageID})
			if err != nil {
				return
			}
			if event.Type == bridge.ManagementOpen {
				management.open()
				return
			}
			if err := controller.Handle(ctx, event); err != nil && ctx.Err() == nil {
				log.Print("could not handle enhancement page event")
			}
		},
		OnWindowClosed: controller.CloseWindow,
		OnError: func(err error) {
			// Do not log CDP payloads or anything from the editor.
			log.Printf("Codex page connection error (%T)", err)
		},
	})
	if err != nil {
		cancel()
		controller.Close()
		return nil, err
	}
	transport = client
	close(transportReady)
	return enhancedDesktopConnection(func() error {
		cancel()
		controller.Close()
		return client.Close()
	}), nil
}
