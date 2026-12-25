// Package cdp connects the enhancer to the Codex desktop instance it launched.
package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
)

const (
	officialPageURL = "app://-/index.html"
	commandTimeout  = 5 * time.Second
)

var ErrPageUnavailable = errors.New("Codex page is unavailable or has changed")

// Page identifies a specific document in an owned Codex window.
type Page struct {
	WindowID string `json:"windowId"`
	PageID   string `json:"pageId"`
}

type Options struct {
	// Endpoint is the browser WebSocket URL verified by the launcher to belong
	// to the instance it just started. The client never looks for another port.
	Endpoint string
	// Script is the enhancer's built-in JavaScript bundle.
	Script []byte

	// Messages from each window arrive in order. Callbacks may run concurrently
	// for different windows and must not call Close synchronously.
	OnMessage      func(Page, []byte)
	OnWindowClosed func(windowID string)
	OnError        func(error)
}

type Client struct {
	options Options
	pageURL string
	cancel  context.CancelFunc
	done    chan struct{}

	mu    sync.RWMutex
	pages map[string]*document
}

type browserSession struct {
	ctx     context.Context
	close   func()
	changed chan struct{}
}

// Connect establishes CDP discovery. Page attachment and callbacks run
// asynchronously, including for windows opened after Connect returns.
func Connect(ctx context.Context, options Options) (*Client, error) {
	return connect(ctx, options, officialPageURL)
}

func connect(ctx context.Context, options Options, pageURL string) (*Client, error) {
	if err := validateEndpoint(options.Endpoint); err != nil {
		return nil, err
	}
	if len(options.Script) == 0 {
		return nil, errors.New("Codex enhancement script is empty")
	}
	options.Script = append([]byte(nil), options.Script...)
	ctx, cancel := context.WithCancel(ctx)
	session, err := openBrowser(ctx, options.Endpoint)
	if err != nil {
		cancel()
		return nil, err
	}
	client := &Client{
		options: options, pageURL: pageURL, cancel: cancel,
		done: make(chan struct{}), pages: make(map[string]*document),
	}
	go client.run(ctx, session)
	return client, nil
}

func validateEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "ws" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.RawPath != "" {
		return errors.New("expected a browser WebSocket URL from the Codex launcher")
	}
	browserID, found := strings.CutPrefix(u.Path, "/devtools/browser/")
	if !found || browserID == "" || browserID == "." || browserID == ".." || strings.Contains(browserID, "/") {
		return errors.New("expected a browser WebSocket URL from the Codex launcher")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.IsLoopback() || ip.Zone() != "" {
		return errors.New("Codex CDP endpoint must use a loopback IP address")
	}
	if port, err := strconv.ParseUint(u.Port(), 10, 16); err != nil || port == 0 {
		return errors.New("Codex CDP endpoint requires a valid port")
	}
	return nil
}

func openBrowser(ctx context.Context, endpoint string) (*browserSession, error) {
	alloc, free := remote.NewAllocator(ctx, endpoint, remote.WithDialTimeout(commandTimeout))
	browser, detach := chromedp.NewContext(alloc, chromedp.WithDetachOnCancel())
	session := &browserSession{
		ctx: browser, changed: make(chan struct{}, 1),
		close: func() {
			detach()
			free()
		},
	}
	if err := chromedp.ListenBrowser(browser, func(event any) {
		switch event.(type) {
		case *target.EventTargetCreated, *target.EventTargetInfoChanged, *target.EventTargetDestroyed:
			session.refresh()
		}
	}); err != nil {
		session.close()
		return nil, fmt.Errorf("connect to Codex CDP: %w", err)
	}
	callCtx, cancel := context.WithTimeout(browser, commandTimeout)
	defer cancel()
	_, err := chromedp.CallBrowser(callCtx, target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: true})
	if err != nil {
		session.close()
		return nil, fmt.Errorf("discover Codex windows: %w", err)
	}
	return session, nil
}

func (s *browserSession) refresh() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (c *Client) run(ctx context.Context, session *browserSession) {
	defer close(c.done)
	known := make(map[target.ID]bool)
	for {
		err := c.watchWindows(session, known)
		session.close()
		if ctx.Err() != nil {
			return
		}
		c.report(fmt.Errorf("Codex CDP disconnected: %w", err))
		for delay := 250 * time.Millisecond; ; delay = min(2*delay, 5*time.Second) {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			session, err = openBrowser(ctx, c.options.Endpoint)
			if err == nil {
				break
			}
		}
	}
}

type windowWorker struct {
	stop context.CancelFunc
	done chan struct{}
}

func (c *Client) watchWindows(session *browserSession, known map[target.ID]bool) error {
	workers := make(map[target.ID]windowWorker)
	stop := func(id target.ID, worker windowWorker) {
		worker.stop()
		<-worker.done
		delete(workers, id)
	}
	defer func() {
		for id, worker := range workers {
			stop(id, worker)
		}
	}()
	for {
		callCtx, cancel := context.WithTimeout(session.ctx, commandTimeout)
		list, err := chromedp.CallBrowser(callCtx, target.GetTargets, target.GetTargetsParams{})
		cancel()
		if err != nil {
			return err
		}
		present := make(map[target.ID]bool, len(list.TargetInfos))
		eligible := make(map[target.ID]bool)
		for _, info := range list.TargetInfos {
			present[info.TargetID] = true
			if info.Type == "page" && matchesPage(info.URL, c.pageURL) {
				eligible[info.TargetID] = true
			}
		}
		for id, worker := range workers {
			if !eligible[id] {
				stop(id, worker)
				continue
			}
			select {
			case <-worker.done:
				stop(id, worker)
			default:
			}
		}
		for id := range known {
			if !present[id] {
				delete(known, id)
				if c.options.OnWindowClosed != nil {
					c.options.OnWindowClosed(string(id))
				}
			}
		}
		for id := range eligible {
			known[id] = true
			if _, attached := workers[id]; attached {
				continue
			}
			ctx, cancel := context.WithCancel(session.ctx)
			worker := windowWorker{stop: cancel, done: make(chan struct{})}
			workers[id] = worker
			go c.runWindow(ctx, session, id, worker.done)
		}
		select {
		case <-session.ctx.Done():
			return session.ctx.Err()
		case <-session.changed:
		}
	}
}

func (c *Client) report(err error) {
	if c.options.OnError != nil {
		c.options.OnError(err)
	}
}

// Send delivers an encoded host envelope to one live document. The bool
// reports whether the page's receiver accepted the envelope.
func (c *Client) Send(ctx context.Context, page Page, raw []byte) (bool, error) {
	if !json.Valid(raw) {
		return false, errors.New("invalid Codex bridge envelope")
	}
	c.mu.RLock()
	doc := c.pages[page.WindowID]
	c.mu.RUnlock()
	if doc == nil || doc.PageID != page.PageID {
		return false, ErrPageUnavailable
	}
	wire, _ := json.Marshal(string(raw))
	identity, _ := json.Marshal(page)
	wantedURL, _ := json.Marshal(c.pageURL)
	expression := fmt.Sprintf(`(() => {
		if (globalThis.location.href.split(/[?#]/, 1)[0] !== %s)
			return false;
		const expected = %s;
		const identity = globalThis.__cpeIdentity;
		if (identity?.windowId !== expected.windowId || identity.pageId !== expected.pageId)
			return false;
		return globalThis.__cpeReceive?.(JSON.parse(%s)) === true;
	})()`, wantedURL, identity, wire)

	callCtx, cancel := context.WithTimeout(doc.ctx, commandTimeout)
	if err := ctx.Err(); err != nil {
		cancel()
		return false, err
	}
	stop := context.AfterFunc(ctx, cancel)
	defer func() {
		stop()
		cancel()
	}()
	return evaluate(callCtx, doc.PageID, expression)
}

// Close releases CDP sessions without closing any desktop window.
func (c *Client) Close() error {
	c.cancel()
	<-c.done
	return nil
}

func matchesPage(raw, expected string) bool {
	base, _, _ := strings.Cut(raw, "#")
	base, _, _ = strings.Cut(base, "?")
	return base == expected
}
