package jobs

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/history"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/progress"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/sample"
)

var (
	ErrClosed     = errors.New("optimization controller is closed")
	ErrNeedsSetup = errors.New("prompt library requires setup")
)

type PromptError struct {
	Message string // Safe user-facing detail, without private paths or draft text.
	Err     error
}

func (e PromptError) Error() string       { return e.Message }
func (e PromptError) Unwrap() error       { return e.Err }
func (e PromptError) UserMessage() string { return e.Message }

type Dependencies struct {
	BuildPrompt    func(context.Context, bridge.Envelope) (string, error)
	ResolveThread  func(context.Context, string) (turnID string, inProgress bool, err error)
	Sample         func(context.Context, sample.Request) (string, error)
	ValidateResult func(string, bridge.Envelope) error
	Publish        func(bridge.Envelope) // Ordered per window. Different windows may publish concurrently.
	// PublishProgress may overlap Publish. Its transport must respect ctx.
	PublishProgress func(ctx context.Context, event bridge.Envelope)
	Timeout         time.Duration // If zero, the job has two minutes.
}

type phase uint8

const (
	sampling phase = iota
	awaitingApply
	restorable
	awaitingRestore
)

type sessionKey struct {
	windowID string
	session  bridge.SessionIdentity
}

type draftState struct {
	version     uint64
	lastRequest string
}

type windowState struct {
	pageID     string
	active     bridge.SessionIdentity
	drafts     map[bridge.SessionIdentity]draftState
	outbox     []delivery
	publishing bool
}

type job struct {
	target history.Target
	// The history target stays stable across reloads. The wire version is local
	// to the page that has most recently bound this session.
	pageID       string
	version      uint64
	phase        phase
	cancel       context.CancelFunc
	body         string
	references   []bridge.Reference
	tracker      *progress.Tracker
	stopProgress context.CancelFunc
}

type delivery struct {
	event bridge.Envelope
	job   *job
}

type Controller struct {
	ctx    context.Context
	cancel context.CancelFunc
	deps   Dependencies

	mu      sync.Mutex
	windows map[string]*windowState
	jobs    map[sessionKey]*job
	threads map[string]*job
	history history.Store
}

func New(parent context.Context, deps Dependencies) (*Controller, error) {
	if deps.BuildPrompt == nil || deps.ResolveThread == nil || deps.Sample == nil || deps.Publish == nil {
		return nil, errors.New("optimization controller requires prompt, thread, sampler and delivery functions")
	}
	if deps.Timeout == 0 {
		deps.Timeout = 2 * time.Minute
	}
	if deps.Timeout < 0 {
		return nil, errors.New("optimization timeout must be positive")
	}

	ctx, cancel := context.WithCancel(parent)
	controller := &Controller{
		ctx: ctx, cancel: cancel, deps: deps,
		windows: make(map[string]*windowState),
		jobs:    make(map[sessionKey]*job),
		threads: make(map[string]*job),
	}
	context.AfterFunc(ctx, controller.Close)
	return controller, nil
}

// Handle accepts events already validated by bridge.DecodePage against the
// current transport identity. The transport calls it in order for each window.
// The event context does not own the job or its result.
func (c *Controller) Handle(eventCtx context.Context, event bridge.Envelope) error {
	if err := eventCtx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil {
		return ErrClosed
	}
	window := c.windows[event.WindowID]
	if event.Type == bridge.PageReady {
		if window == nil {
			window = &windowState{}
			c.windows[event.WindowID] = window
		}
		if window.pageID != event.PageID {
			window.pageID = event.PageID
			window.active = bridge.SessionIdentity{}
			window.drafts = make(map[bridge.SessionIdentity]draftState)
			window.outbox = nil
		}
		return nil
	}
	if window == nil || window.pageID != event.PageID {
		return nil
	}
	if event.Session == nil {
		if event.Type == bridge.SessionChanged {
			window.active = bridge.SessionIdentity{}
		}
		return nil
	}
	if event.DraftVersion == nil {
		return bridge.ErrInvalidMessage
	}

	key := sessionKey{event.WindowID, *event.Session}
	active := c.jobs[key]
	switch event.Type {
	case bridge.SessionChanged:
		c.bind(window, key, active, *event.DraftVersion)
	case bridge.DraftChanged:
		c.edit(window, key, active, *event.DraftVersion)
	case bridge.OptimizationStart:
		c.start(window, key, active, event)
	case bridge.OptimizationCancel:
		if matches(active, event) && (active.phase == sampling || active.phase == awaitingApply) {
			c.finish(key, active, "idle", "", active.version)
		}
	case bridge.RestoreRequest:
		if matches(active, event) && active.phase == restorable && window.active == key.session {
			active.phase = awaitingRestore
			c.sendRestore(active)
		}
	case bridge.DraftWriteAck:
		if matches(active, event) {
			c.ack(window, key, active, event)
		}
	}
	return nil
}

func (c *Controller) bind(window *windowState, key sessionKey, active *job, version uint64) {
	draft := window.drafts[key.session]
	window.active = key.session
	if version < draft.version {
		return
	}
	draft.version = version
	window.drafts[key.session] = draft
	if active == nil {
		return
	}
	if active.pageID == window.pageID && version != active.version {
		c.finish(key, active, "idle", "", version)
		return
	}
	if active.pageID != window.pageID && active.phase == awaitingRestore {
		active.phase = restorable
	}
	active.pageID, active.version = window.pageID, version
	c.replay(active)
}

func (c *Controller) edit(window *windowState, key sessionKey, active *job, version uint64) {
	draft, observed := window.drafts[key.session]
	if observed && version <= draft.version {
		return
	}
	draft.version = version
	window.drafts[key.session] = draft
	if active == nil {
		return
	}
	// A real edit on a replacement page also invalidates the old request.
	active.pageID = window.pageID
	c.finish(key, active, "idle", "", version)
}

func (c *Controller) start(window *windowState, key sessionKey, active *job, event bridge.Envelope) {
	started := time.Now()
	version := *event.DraftVersion
	draft := window.drafts[key.session]
	if window.active != key.session || version < draft.version {
		c.reject(event, "草稿已变化，请重新点击优化")
		return
	}
	if draft.lastRequest == event.RequestID {
		if matches(active, event) {
			c.replay(active)
		}
		return
	}
	draft.version, draft.lastRequest = version, event.RequestID
	window.drafts[key.session] = draft
	if active != nil && active.pageID == window.pageID && version > active.version {
		c.finish(key, active, "idle", "", version)
		active = nil
	}
	if active != nil {
		c.reject(event, "当前会话还有正在优化的草稿或可还原的结果")
		return
	}
	if key.session.Kind == "thread" && c.threads[key.session.ID] != nil {
		c.reject(event, "此会话正在另一个窗口优化")
		return
	}

	target := history.Target{
		WindowID: key.windowID, Session: key.session, RequestID: event.RequestID, DraftVersion: version,
	}
	if !c.history.Begin(target, event.Snapshot) {
		c.reject(event, "无法保存原始草稿")
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, c.deps.Timeout)
	active = &job{
		target: target, pageID: event.PageID, version: version, cancel: cancel,
		references: slices.Clone(event.References),
	}
	if c.deps.PublishProgress != nil {
		active.tracker = progress.New(event.ReadUs, started)
		ctx = progress.WithTracker(ctx, active.tracker)
		sendCtx, stop := context.WithCancel(c.ctx)
		active.stopProgress = stop
		go c.dispatchProgress(sendCtx, key, active)
	}
	c.jobs[key] = active
	if key.session.Kind == "thread" {
		c.threads[key.session.ID] = active
	}
	c.replay(active)
	// The composition root only receives the projection allowed in the model
	// request. The original document and attachment identity stay in history.
	input := bridge.Envelope{
		Body: event.Body, References: slices.Clone(event.References), CodeBlocks: slices.Clone(event.CodeBlocks),
	}
	go c.run(ctx, key, active, input)
}

func (c *Controller) ack(window *windowState, key sessionKey, active *job, event bridge.Envelope) {
	apply := event.Operation == "apply" && active.phase == awaitingApply
	restore := event.Operation == "restore" && active.phase == awaitingRestore
	if !apply && !restore {
		return
	}
	switch event.Status {
	case "applied":
		if event.WrittenVersion == nil || *event.WrittenVersion < active.version {
			return
		}
		written := *event.WrittenVersion
		draft := window.drafts[key.session]
		draft.version = written
		window.drafts[key.session] = draft
		active.version = written
		if restore {
			c.finish(key, active, "idle", "", written)
			return
		}
		storedVersion := max(written, active.target.DraftVersion)
		if !c.history.Applied(active.target, storedVersion, event.Snapshot) {
			active.tracker.Finish("failed", event.WriteUs, true)
			c.finish(key, active, "failed", "未能保存还原所需的草稿状态", written)
			return
		}
		active.tracker.Finish("completed", event.WriteUs, true)
		active.stopUpdates()
		active.target.DraftVersion = storedVersion
		active.body, active.references = "", nil
		active.phase = restorable
		c.releaseThread(active)
		c.sendRestorable(active)
	case "deferred":
		if apply {
			active.tracker.Wait()
		}
		if restore {
			active.phase = restorable
			c.sendRestorable(active)
		}
	case "stale":
		c.finish(key, active, "idle", "", active.version)
	case "failed":
		if restore {
			// The editor reports the write error and still holds the optimized
			// draft. Keep both snapshots available for another explicit attempt.
			active.phase = restorable
			return
		}
		active.tracker.Finish("failed", event.WriteUs, true)
		c.finish(key, active, "failed", "无法回填优化结果，已保留当前草稿", active.version)
	}
}

func matches(active *job, event bridge.Envelope) bool {
	return active != nil && active.pageID == event.PageID &&
		active.target.RequestID == event.RequestID && event.DraftVersion != nil && active.version == *event.DraftVersion
}

func (c *Controller) reject(event bridge.Envelope, message string) {
	c.queue(bridge.Envelope{
		Version: bridge.Version, Type: bridge.OptimizationState,
		WindowID: event.WindowID, PageID: event.PageID, Session: event.Session,
		RequestID: event.RequestID, DraftVersion: event.DraftVersion, Status: "failed", Message: message,
	}, nil)
}

func (c *Controller) finish(key sessionKey, active *job, status, message string, version uint64) {
	c.remove(key, active)
	event := active.event(bridge.OptimizationState)
	event.DraftVersion = &version
	event.Status, event.Message = status, message
	if status == "failed" {
		if active.phase == sampling {
			active.tracker.Finish("failed", 0, false)
		}
		event.Progress = active.tracker.Snapshot()
	}
	c.queue(event, nil)
}

func (c *Controller) remove(key sessionKey, active *job) {
	active.cancel()
	active.stopUpdates()
	c.releaseThread(active)
	c.history.Drop(active.target)
	delete(c.jobs, key)
}

func (c *Controller) releaseThread(active *job) {
	id := active.target.Session.ID
	if c.threads[id] == active {
		delete(c.threads, id)
	}
}

// CloseWindow is reserved for actual window destruction. A renderer reload or
// temporary CDP disconnection uses PageReady instead.
func (c *Controller) CloseWindow(windowID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if window := c.windows[windowID]; window != nil {
		window.outbox = nil
	}
	delete(c.windows, windowID)
	for key, active := range c.jobs {
		if key.windowID == windowID {
			c.remove(key, active)
		}
	}
}

func (c *Controller) Close() {
	c.cancel()
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, active := range c.jobs {
		c.remove(key, active)
	}
	for _, window := range c.windows {
		window.outbox = nil
	}
	clear(c.windows)
}
