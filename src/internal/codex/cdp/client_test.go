package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
)

func TestValidateEndpoint(t *testing.T) {
	for _, endpoint := range []string{
		"ws://127.0.0.1:9222/devtools/browser/test",
		"ws://[::1]:9222/devtools/browser/test",
	} {
		if err := validateEndpoint(endpoint); err != nil {
			t.Errorf("rejected %s: %v", endpoint, err)
		}
	}
	for _, endpoint := range []string{
		"ws://127.0.0.1:9222/",
		"ws://127.0.0.1:9222/devtools/page/test",
		"ws://127.0.0.1:9222/devtools/browser/../page/test",
		"ws://localhost:9222/devtools/browser/test",
		"ws://192.0.2.1:9222/devtools/browser/test",
		"http://127.0.0.1:9222/devtools/browser/test",
		"ws://127.0.0.1:65536/devtools/browser/test",
	} {
		if err := validateEndpoint(endpoint); err == nil {
			t.Errorf("accepted %s", endpoint)
		}
	}
}

func TestMatchesOfficialPage(t *testing.T) {
	for _, address := range []string{officialPageURL, officialPageURL + "?foo=bar#route"} {
		if !matchesPage(address, officialPageURL) {
			t.Errorf("rejected %s", address)
		}
	}
	for _, address := range []string{
		"app://other/index.html",
		"app://-/settings.html",
		"app://-/index.html.other",
		"https://-/index.html",
		"about:blank",
	} {
		if matchesPage(address, officialPageURL) {
			t.Errorf("accepted %s", address)
		}
	}
}

// Running the integration test always starts a fresh headless Chrome with a
// temporary profile. The environment variable specifies the binary, never an
// endpoint or an existing browser profile.
func TestIsolatedChrome(t *testing.T) {
	exe := os.Getenv("CPE_CDP_TEST_CHROME")
	if exe == "" {
		t.Skip("provide the Chrome binary with CPE_CDP_TEST_CHROME")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	var browserURL string
	opts := append(append([]chromedp.ExecAllocatorOption(nil), chromedp.DefaultExecAllocatorOptions[:]...),
		chromedp.ExecPath(exe), chromedp.Headless,
		chromedp.Flag("remote-debugging-address", "127.0.0.1"),
		chromedp.WithDialer(func(ctx context.Context, address string) (chromedp.Transport, error) {
			browserURL = address
			return remote.DialContext(ctx, address)
		}),
	)
	alloc, free := chromedp.NewExecAllocator(ctx, opts...)
	defer free()
	browserCtx, shutdown := chromedp.NewContext(alloc)
	defer shutdown()
	if err := chromedp.Do(browserCtx); err != nil {
		t.Fatal(err)
	}
	unrelatedPage, err := chromedp.CallBrowser(browserCtx, target.CreateTarget, target.CreateTargetParams{
		URL: "data:text/html,unrelated",
	})
	if err != nil {
		t.Fatal(err)
	}

	proxyURL, connections := relayConnections(t, browserURL)
	type message struct {
		identity Page
		data     string
	}
	messages := make(chan message, 16)
	closed := make(chan string, 8)
	installFailures := make(chan error, 8)
	client, err := connect(ctx, Options{
		Endpoint: proxyURL,
		Script: []byte(`
			const button = document.createElement("button");
			button.id = "cpe-test-button";
			document.body.append(button);
			globalThis.__cpeDispose = () => button.remove();
			globalThis.installAttempts = (globalThis.installAttempts || 0) + 1;
			if (globalThis.installAttempts === 1)
				throw new Error("temporary initialization failure before receiver registration");
			globalThis.installCount = (globalThis.installCount || 0) + 1;
			globalThis.__cpeReconnect = () => __cpeSend("ready:" + globalThis.installCount);
			globalThis.__cpeReceive = (message) => {
				__cpeSend(message.text);
				return true;
			};
			globalThis.__cpeReconnect();
		`),
		OnMessage: func(p Page, raw []byte) { messages <- message{p, string(raw)} },
		OnWindowClosed: func(id string) {
			closed <- id
		},
		OnError: func(err error) {
			t.Log(err)
			if strings.Contains(err.Error(), "script raised a JavaScript exception") {
				installFailures <- err
			}
		},
	}, "about:blank")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	waitMessage := func(value string) Page {
		t.Helper()
		got := receive(t, messages)
		if got.data != value {
			t.Fatalf("got message %#v, want %q", got, value)
		}
		return got.identity
	}
	send := func(p Page, value string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"text": value})
		if ok, err := client.Send(ctx, p, raw); err != nil || !ok {
			t.Fatalf("send to %v: %v, %v", p, ok, err)
		}
		if identity := waitMessage(value); identity != p {
			t.Fatalf("message from %v, want %v", identity, p)
		}
	}

	initialConn := receive(t, connections)
	receive(t, installFailures)
	// The initial attach must recover on the same document without a reload
	// or a deliberate connection interruption.
	first := waitMessage("ready:1")
	checkRecovered := func() {
		t.Helper()
		ok, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`
			globalThis.installAttempts === 2 &&
			document.querySelectorAll("#cpe-test-button").length === 1
		`))
		if err != nil || !ok {
			t.Fatalf("expected two install attempts and exactly one button: %v, %v", ok, err)
		}
	}
	checkRecovered()
	if first.WindowID == "" || first.PageID == "" {
		t.Fatalf("empty identity: %v", first)
	}
	t.Logf("initial window %s document %s", first.WindowID, first.PageID)
	send(first, "hello `\\ \u2028")

	unrelated, release := chromedp.NewContext(browserCtx, chromedp.WithTargetID(unrelatedPage.TargetID))
	defer release()
	binding, err := chromedp.Run(unrelated, chromedp.Evaluate[string]("typeof globalThis.__cpeSend"))
	if err != nil || binding != "undefined" {
		t.Fatalf("unrelated document binding type %q: %v", binding, err)
	}

	// The binding also exists inside same-origin frames. Those calls must
	// never become host messages.
	_, err = chromedp.Run(browserCtx, chromedp.Evaluate[string](`(() => {
		const iframe = document.createElement('iframe');
		document.body.append(iframe);
		iframe.contentWindow.__cpeSend('iframe');
		return typeof iframe.contentWindow.__cpeReceive;
	})()`))
	if err != nil {
		t.Fatal(err)
	}
	send(first, "after iframe")

	// Interrupt only the enhancer's socket. The owned test browser and its
	// original window stay running.
	if err := initialConn.Close(); err != nil {
		t.Fatal(err)
	}
	reconnected := receive(t, connections)
	if reattached := waitMessage("ready:1"); reattached != first {
		t.Fatalf("reattached %v, want %v", reattached, first)
	}
	send(first, "after reconnect")
	select {
	case id := <-closed:
		t.Fatalf("reconnect incorrectly reported window %s closed", id)
	default:
	}

	if _, err := chromedp.Call(browserCtx, page.Reload, page.ReloadParams{}); err != nil {
		t.Fatal(err)
	}
	receive(t, installFailures)
	// Also recover if the browser transport disconnects immediately after a
	// failed install on a fresh document.
	if err := reconnected.Close(); err != nil {
		t.Fatal(err)
	}
	receive(t, connections)
	reloaded := waitMessage("ready:1")
	checkRecovered()
	if reloaded.WindowID != first.WindowID || reloaded.PageID == first.PageID {
		t.Fatalf("reload: before %v, after %v", first, reloaded)
	}
	if ok, err := client.Send(ctx, first, []byte(`{}`)); ok || !errors.Is(err, ErrPageUnavailable) {
		t.Fatalf("sent to stale document: %v, %v", ok, err)
	}
	send(reloaded, "after reload")

	newWindow := true
	if _, err := chromedp.CallBrowser(browserCtx, target.CreateTarget, target.CreateTargetParams{
		URL: "about:blank", NewWindow: &newWindow,
	}); err != nil {
		t.Fatal(err)
	}
	second := waitMessage("ready:1")
	if second.WindowID == reloaded.WindowID {
		t.Fatal("second window reused the first window's identity")
	}
	send(second, "second window")
	if _, err := chromedp.CallBrowser(browserCtx, target.CloseTarget, target.CloseTargetParams{TargetID: target.ID(second.WindowID)}); err != nil {
		t.Fatal(err)
	}
	if id := receive(t, closed); id != second.WindowID {
		t.Fatalf("closed %s, want %s", id, second.WindowID)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	targets, err := chromedp.CallBrowser(browserCtx, target.GetTargets, target.GetTargetsParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range targets.TargetInfos {
		if string(info.TargetID) == reloaded.WindowID {
			return
		}
	}
	t.Fatal("enhancer Close also closed the original window")
}

func receive[T any](t *testing.T, channel <-chan T) T {
	t.Helper()
	select {
	case value := <-channel:
		return value
	case <-time.After(8 * time.Second):
		t.Fatal("timed out waiting for CDP event")
		var zero T
		return zero
	}
}

// Route the production WebSocket through a local TCP relay so a test can
// disconnect it without touching Chrome's process or its other connections.
func relayConnections(t *testing.T, endpoint string) (string, <-chan net.Conn) {
	t.Helper()
	u, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	upstream := u.Host
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	connections := make(chan net.Conn, 8)
	go func() {
		for {
			down, err := listener.Accept()
			if err != nil {
				return
			}
			up, err := net.DialTimeout("tcp4", upstream, time.Second)
			if err != nil {
				down.Close()
				continue
			}
			connections <- down
			go func() {
				defer down.Close()
				defer up.Close()
				go io.Copy(up, down)
				io.Copy(down, up)
			}()
		}
	}()
	u.Host = listener.Addr().String()
	return u.String(), connections
}
