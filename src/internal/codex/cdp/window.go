package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	protocol "github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

const bindingName = "__cpeSend"

type document struct {
	Page
	ctx         context.Context
	cancel      context.CancelFunc
	executionID runtime.ExecutionContextID
}

func newDocument(ctx context.Context, identity Page, id runtime.ExecutionContextID) *document {
	ctx, cancel := context.WithCancel(ctx)
	return &document{Page: identity, ctx: ctx, cancel: cancel, executionID: id}
}

func (c *Client) runWindow(ctx context.Context, session *browserSession, id target.ID, done chan struct{}) {
	err := c.watchDocument(ctx, id)
	if err != nil && ctx.Err() == nil {
		if !errors.Is(err, chromedp.ErrTargetDetached) {
			c.report(fmt.Errorf("attach Codex window %s: %w", id, err))
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	close(done)
	if ctx.Err() == nil {
		session.refresh()
	}
}

func (c *Client) watchDocument(parent context.Context, id target.ID) error {
	events := make(chan any, 256)
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	ctx, detach := chromedp.NewContext(ctx,
		chromedp.WithTargetID(id),
		chromedp.WithDetachOnCancel(),
		chromedp.WithListener(func(event any) {
			switch event.(type) {
			case *runtime.EventExecutionContextCreated, *runtime.EventExecutionContextDestroyed,
				*runtime.EventExecutionContextsCleared, *runtime.EventBindingCalled:
				select {
				case events <- event:
				default:
					// Recover by attaching again and requesting the live
					// state. Blocking here would stall the CDP reader.
					cancel()
				}
			}
		}),
	)
	defer detach()
	timer := time.AfterFunc(commandTimeout, cancel)
	err := chromedp.Do(ctx)
	timer.Stop()
	if err != nil {
		return err
	}
	disconnected, err := chromedp.Detached(ctx)
	if err != nil {
		return err
	}
	callCtx, cancelCall := context.WithTimeout(ctx, commandTimeout)
	_, err = chromedp.Call(callCtx, runtime.AddBinding, runtime.AddBindingParams{Name: bindingName})
	cancelCall()
	if err != nil {
		return err
	}

	var current *document
	clear := func() {
		if current == nil {
			return
		}
		c.mu.Lock()
		delete(c.pages, string(id))
		c.mu.Unlock()
		current.cancel()
		current = nil
	}
	defer clear()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-disconnected:
			return chromedp.ErrTargetDetached
		case event := <-events:
			switch ev := event.(type) {
			case *runtime.EventExecutionContextCreated:
				if !c.isMainDocument(ctx, ev.Context) {
					continue
				}
				if current != nil && current.PageID == ev.Context.UniqueID {
					continue
				}
				clear()
				identity := Page{WindowID: string(id), PageID: ev.Context.UniqueID}
				callCtx, cancelCall := context.WithTimeout(ctx, commandTimeout)
				err := c.install(callCtx, identity)
				cancelCall()
				if err != nil {
					// Reattach through the window worker's retry path.
					// Runtime.enable reports the live context again.
					return fmt.Errorf("load enhancement: %w", err)
				}
				current = newDocument(ctx, identity, ev.Context.ID)
				c.mu.Lock()
				c.pages[string(id)] = current
				c.mu.Unlock()
			case *runtime.EventExecutionContextDestroyed:
				if current != nil && current.PageID == ev.ExecutionContextUniqueID {
					clear()
				}
			case *runtime.EventExecutionContextsCleared:
				clear()
			case *runtime.EventBindingCalled:
				if ctx.Err() == nil && current != nil && ev.Name == bindingName &&
					ev.ExecutionContextID == current.executionID && c.options.OnMessage != nil {
					c.options.OnMessage(current.Page, []byte(ev.Payload))
				}
			}
		}
	}
}

func (c *Client) isMainDocument(ctx context.Context, info *runtime.ExecutionContextDescription) bool {
	if info == nil || info.UniqueID == "" {
		return false
	}
	var aux struct {
		IsDefault bool             `json:"isDefault"`
		FrameID   protocol.FrameID `json:"frameId"`
	}
	if json.Unmarshal(info.AuxData, &aux) != nil || !aux.IsDefault || aux.FrameID == "" {
		return false
	}
	callCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	tree, err := chromedp.Call(callCtx, page.GetFrameTree, protocol.Empty{})
	return err == nil && tree.FrameTree != nil && tree.FrameTree.Frame != nil &&
		tree.FrameTree.Frame.ID == aux.FrameID && matchesPage(tree.FrameTree.Frame.URL, c.pageURL)
}

func (c *Client) install(ctx context.Context, identity Page) error {
	wireIdentity, _ := json.Marshal(identity)
	wantedURL, _ := json.Marshal(c.pageURL)
	expression := fmt.Sprintf(`(() => {
		if (globalThis !== globalThis.top ||
			globalThis.location.href.split(/[?#]/, 1)[0] !== %s)
			return false;
		const identity = %s;
		const sameDocument = globalThis.__cpeIdentity?.windowId === identity.windowId &&
			globalThis.__cpeIdentity.pageId === identity.pageId;
		if (sameDocument && typeof globalThis.__cpeReceive === 'function') {
			globalThis.__cpeReconnect?.();
			return true;
		}

		function disposeIncompleteInstall() {
			try {
				globalThis.__cpeDispose?.();
			} finally {
				delete globalThis.__cpeIdentity;
				delete globalThis.__cpeReceive;
				delete globalThis.__cpeReconnect;
				delete globalThis.__cpeDispose;
			}
		}
		if (sameDocument)
			disposeIncompleteInstall();

		globalThis.__cpeIdentity = Object.freeze(identity);
		let installed = false;
		try {
			(() => {
			%s
			})();
			installed = typeof globalThis.__cpeReceive === 'function';
			return installed;
		} finally {
			if (!installed)
				disposeIncompleteInstall();
		}
	})()`, wantedURL, wireIdentity, c.options.Script)
	ok, err := evaluate(ctx, identity.PageID, expression)
	if err == nil && !ok {
		return errors.New("document changed or the enhancement receiver was not installed")
	}
	return err
}

func evaluate(ctx context.Context, id, expression string) (bool, error) {
	yes, no := true, false
	result, err := chromedp.Call(ctx, runtime.Evaluate, runtime.EvaluateParams{
		Expression: expression, UniqueContextID: id, ReturnByValue: &yes,
		AllowUnsafeEvalBlockedByCSP: &no,
	})
	if err != nil {
		return false, err
	}
	if result.ExceptionDetails != nil {
		return false, errors.New("Codex enhancement script raised a JavaScript exception")
	}
	var ok bool
	if result.Result == nil || json.Unmarshal(result.Result.Value, &ok) != nil {
		return false, errors.New("invalid result from the Codex enhancement script")
	}
	return ok, nil
}
