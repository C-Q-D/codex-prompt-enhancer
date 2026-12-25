package launcher

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

var (
	ErrNotInstalled  = errors.New("未找到已安装的官方 Codex 桌面端")
	ErrDesktopExited = errors.New("Codex 在建立增强连接前已退出")
	ErrServiceExited = errors.New("共享 Codex 服务在启动期间退出")
	ErrServiceLost   = errors.New("共享 Codex 服务在运行期间意外退出")
)

const ordinaryInstanceMessage = "Codex 正在运行，请先完全退出 Codex，再重新打开 Codex Prompt Enhancer。"

type Install struct {
	PackageRoot       string
	PackageFamilyName string
	DesktopEXE        string
	CLIExecutable     string
}

type Desktop struct {
	PID          uint32
	BrowserWSURL string
}

type Service interface {
	URL() string
	Done() <-chan struct{}
	Close() error
}

type DesktopConnection interface {
	Close() error
}

type Options struct {
	StartService   func(context.Context, Install) (Service, error)
	ConnectDesktop func(context.Context, Desktop) (DesktopConnection, error)
	Notify         func(string)
}

type activation struct {
	requests <-chan struct{}
	close    func()
}

type desktopProcess interface {
	PID() uint32
	Done() <-chan struct{}
	Close() error
}

type platform struct {
	claim    func() (*activation, error)
	lookup   func(context.Context) (Install, error)
	running  func(Install) (bool, error)
	start    func(Install, string) (desktopProcess, error)
	endpoint func(context.Context, desktopProcess) (string, error)
	activate func(uint32, bool) bool
	notify   func(string)
}

func run(ctx context.Context, opts Options, host platform) (runErr error) {
	notify := opts.Notify
	if notify == nil {
		notify = host.notify
	}
	instance, err := host.claim()
	if err != nil {
		return fmt.Errorf("无法打开增强启动器的单实例入口: %w", err)
	}
	if instance == nil {
		return nil // The existing launcher received the activation event.
	}
	defer instance.close()

	install, err := host.lookup(ctx)
	if err != nil {
		return err
	}
	running, err := host.running(install)
	if err != nil {
		return fmt.Errorf("无法确认 Codex 是否已经运行: %w", err)
	}
	if running {
		notify(ordinaryInstanceMessage)
		return nil
	}
	if opts.StartService == nil || opts.ConnectDesktop == nil {
		return errors.New("增强启动器缺少共享服务或桌面连接")
	}
	service, err := opts.StartService(ctx, install)
	if err != nil {
		return fmt.Errorf("无法启动共享 Codex 服务: %w", err)
	}
	if service == nil {
		return errors.New("共享 Codex 服务未返回运行实例")
	}
	defer func() {
		if service != nil {
			runErr = errors.Join(runErr, service.Close())
		}
	}()
	serviceDone := service.Done()
	serviceURL := service.URL()
	if _, err := parseLoopbackWS(serviceURL); err != nil {
		return fmt.Errorf("无法使用共享 Codex 服务地址: %w", err)
	}
	if err := startupError(ctx, serviceDone, nil); err != nil {
		return err
	}
	// Another application may have started Codex while the service was starting.
	running, err = host.running(install)
	if err != nil {
		return fmt.Errorf("无法确认 Codex 是否已经运行: %w", err)
	}
	if running {
		closeErr := service.Close()
		service = nil
		notify(ordinaryInstanceMessage)
		return closeErr
	}
	if err := startupError(ctx, serviceDone, nil); err != nil {
		return err
	}
	process, err := host.start(install, serviceURL)
	if err != nil {
		return fmt.Errorf("无法启动官方 Codex: %w", err)
	}
	defer func() { runErr = errors.Join(runErr, process.Close()) }()

	processDone := process.Done()
	appCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		select {
		case <-processDone:
			cancel(ErrDesktopExited)
		case <-serviceDone:
			cancel(ErrServiceExited)
		case <-appCtx.Done():
		}
	}()

	endpointCtx, stopEndpoint := context.WithTimeout(appCtx, 20*time.Second)
	endpoint, err := host.endpoint(endpointCtx, process)
	stopEndpoint()
	if cause := startupError(appCtx, serviceDone, processDone); cause != nil {
		return errors.Join(cause, err)
	}
	if err != nil {
		return fmt.Errorf("无法确认本次 Codex 的增强连接。请完全退出 Codex 后重试: %w", err)
	}

	connection, err := opts.ConnectDesktop(appCtx, Desktop{PID: process.PID(), BrowserWSURL: endpoint})
	if connection != nil {
		defer func() { runErr = errors.Join(runErr, connection.Close()) }()
	}
	if cause := startupError(appCtx, serviceDone, processDone); cause != nil {
		return errors.Join(cause, err)
	}
	if err != nil {
		return fmt.Errorf("无法连接本次启动的 Codex。请完全退出 Codex 后重试: %w", err)
	}
	if connection == nil {
		return errors.New("桌面增强模块未返回连接")
	}

	// A background Codex can temporarily have no visible window. Retry an
	// activation request briefly, while continuing to observe process exit.
	var retry <-chan time.Time
	var timer *time.Timer
	var until time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for appCtx.Err() == nil {
		select {
		case <-appCtx.Done():
			continue
		case <-instance.requests:
			until = time.Now().Add(3 * time.Second)
		case <-retry:
			retry = nil
		}
		if appCtx.Err() != nil {
			break
		}
		lastAttempt := !time.Now().Before(until)
		if host.activate(process.PID(), lastAttempt) || lastAttempt {
			if timer != nil {
				timer.Stop()
			}
			retry = nil
			continue
		}
		if timer == nil {
			timer = time.NewTimer(120 * time.Millisecond)
		} else {
			timer.Reset(120 * time.Millisecond)
		}
		retry = timer.C
	}
	if errors.Is(context.Cause(appCtx), ErrServiceExited) {
		select {
		case <-processDone:
		default:
			// Release the instance before the caller shows the failure notice.
			return ErrServiceLost
		}
	}
	return nil
}

func startupError(ctx context.Context, serviceDone, processDone <-chan struct{}) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	select {
	case <-processDone:
		return ErrDesktopExited
	default:
	}
	select {
	case <-serviceDone:
		return ErrServiceExited
	default:
		return nil
	}
}

func parseLoopbackWS(address string) (*url.URL, error) {
	endpoint, err := url.Parse(address)
	if err != nil || endpoint.Scheme != "ws" || endpoint.Hostname() != "127.0.0.1" || endpoint.User != nil ||
		endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
		return nil, errors.New("需要本机 IPv4 回环 WebSocket 地址")
	}
	port, err := strconv.ParseUint(endpoint.Port(), 10, 16)
	if err != nil || port == 0 {
		return nil, errors.New("WebSocket 地址端口无效")
	}
	return endpoint, nil
}
