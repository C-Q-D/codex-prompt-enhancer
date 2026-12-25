package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/sample"
)

const (
	original  = `{"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"example"}]}]},"attachmentStamp":""}`
	optimized = `{"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"improved"}]}]},"attachmentStamp":""}`
)

var (
	sessionA = bridge.SessionIdentity{Kind: "thread", ID: "thread-a"}
	sessionB = bridge.SessionIdentity{Kind: "thread", ID: "thread-b"}
	sessionN = bridge.SessionIdentity{Kind: "new", ID: "new-1"}
)

type input struct {
	t      *testing.T
	jobs   *Controller
	events <-chan bridge.Envelope
	page   bridge.PageIdentity
}

func newInput(t *testing.T, customize func(*Dependencies)) input {
	t.Helper()
	events := make(chan bridge.Envelope, 32)
	deps := Dependencies{
		BuildPrompt: func(ctx context.Context, event bridge.Envelope) (string, error) {
			if len(event.Snapshot) != 0 || event.Session != nil || event.WindowID != "" {
				t.Error("prompt builder received unprojected page data")
			}
			return event.Body, nil
		},
		ResolveThread: func(ctx context.Context, id string) (string, bool, error) {
			return "turn-" + id, true, nil
		},
		Sample: func(ctx context.Context, request sample.Request) (string, error) {
			return "improved", nil
		},
		Publish: func(event bridge.Envelope) { events <- event },
	}
	if customize != nil {
		customize(&deps)
	}
	controller, err := New(context.Background(), deps)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(controller.Close)
	h := input{t, controller, events, bridge.PageIdentity{WindowID: "window-1", PageID: "page-1"}}
	h.send(bridge.Envelope{Type: bridge.PageReady})
	return h
}

func (h input) send(event bridge.Envelope) {
	h.t.Helper()
	event.Version, event.WindowID, event.PageID = bridge.Version, h.page.WindowID, h.page.PageID
	raw, err := json.Marshal(event)
	if err != nil {
		h.t.Fatal(err)
	}
	decoded, err := bridge.DecodePage(raw, h.page)
	if err != nil {
		h.t.Fatalf("decode %s: %v", event.Type, err)
	}
	if err := h.jobs.Handle(context.Background(), decoded); err != nil {
		h.t.Fatalf("handle %s: %v", event.Type, err)
	}
}

func (h input) bind(session bridge.SessionIdentity, version uint64) {
	h.send(bridge.Envelope{Type: bridge.SessionChanged, Session: &session, DraftVersion: &version})
}

func (h input) edit(session bridge.SessionIdentity, version uint64) {
	h.send(bridge.Envelope{Type: bridge.DraftChanged, Session: &session, DraftVersion: &version})
}

func (h input) start(session bridge.SessionIdentity, version uint64, request string) {
	h.send(bridge.Envelope{
		Type: bridge.OptimizationStart, Session: &session, DraftVersion: &version, RequestID: request,
		Body: request, Snapshot: json.RawMessage(original),
	})
}

func (h input) request(kind bridge.MessageType, session bridge.SessionIdentity, version uint64, id string) {
	h.send(bridge.Envelope{Type: kind, Session: &session, DraftVersion: &version, RequestID: id})
}

func (h input) ack(session bridge.SessionIdentity, version uint64, id, operation, status string, written uint64) {
	event := bridge.Envelope{
		Type: bridge.DraftWriteAck, Session: &session, DraftVersion: &version, RequestID: id,
		Operation: operation, Status: status,
	}
	if status == "applied" {
		event.WrittenVersion = &written
		if operation == "apply" {
			event.Snapshot = json.RawMessage(optimized)
		}
	}
	h.send(event)
}

func (h input) expectEvent(kind bridge.MessageType, request, status string, version uint64) bridge.Envelope {
	h.t.Helper()
	event := receive(h.t, h.events)
	if event.Type != kind || event.RequestID != request || event.Status != status ||
		event.PageID != h.page.PageID || event.WindowID != h.page.WindowID ||
		event.DraftVersion == nil || *event.DraftVersion != version {
		h.t.Fatalf("unexpected event %+v, wanted %s %s %s version %d in %s", event, kind, request, status, version, h.page.PageID)
	}
	if _, err := bridge.EncodeHost(event); err != nil {
		h.t.Fatalf("invalid host event %+v: %v", event, err)
	}
	return event
}

func receive[T any](t *testing.T, channel <-chan T) T {
	t.Helper()
	select {
	case item := <-channel:
		return item
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for controller")
		var zero T
		return zero
	}
}

func TestSessionExclusionParallelismAndLateCancellation(t *testing.T) {
	type call struct {
		request sample.Request
		ctx     context.Context
	}
	calls := make(chan call, 4)
	release := make(chan struct{})
	returned := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	h := newInput(t, func(deps *Dependencies) {
		deps.Sample = func(ctx context.Context, request sample.Request) (string, error) {
			calls <- call{request, ctx}
			if request.Prompt == "first" {
				<-release
				close(returned)
				return "late", nil
			}
			return "improved", nil
		}
	})
	h.bind(sessionA, 3)
	h.start(sessionA, 3, "first")
	first := receive(t, calls)
	if first.request.ThreadID != sessionA.ID || first.request.ExpectedTurnID != "turn-"+sessionA.ID || !first.request.AllowInProgressTurn {
		t.Fatalf("failed to pin sampled turn: %+v", first.request)
	}
	h.expectEvent(bridge.OptimizationState, "first", "running", 3)

	otherWindow := h
	otherWindow.page = bridge.PageIdentity{WindowID: "window-2", PageID: "page-2"}
	otherWindow.send(bridge.Envelope{Type: bridge.PageReady})
	otherWindow.bind(sessionA, 0)
	otherWindow.start(sessionA, 0, "duplicate")
	otherWindow.expectEvent(bridge.OptimizationState, "duplicate", "failed", 0)

	h.bind(sessionB, 8)
	h.start(sessionB, 8, "parallel")
	if parallel := receive(t, calls); parallel.request.ThreadID != sessionB.ID {
		t.Fatalf("wrong parallel request %+v", parallel)
	}
	h.expectEvent(bridge.OptimizationState, "parallel", "running", 8)
	apply := h.expectEvent(bridge.DraftApply, "parallel", "", 8)
	if *apply.Session != sessionB {
		t.Fatalf("result crossed sessions: %+v", apply)
	}
	h.request(bridge.OptimizationCancel, sessionA, 3, "first")
	h.expectEvent(bridge.OptimizationState, "first", "idle", 3)
	receive(t, first.ctx.Done())

	otherWindow.start(sessionA, 0, "retry")
	if retry := receive(t, calls); retry.request.Prompt != "retry" {
		t.Fatalf("wrong retry %+v", retry)
	}
	otherWindow.expectEvent(bridge.OptimizationState, "retry", "running", 0)
	otherWindow.expectEvent(bridge.DraftApply, "retry", "", 0)
	close(release)
	receive(t, returned)
	// The previous sampler returned after cancellation. Its completion cannot
	// replace the result owned by the new window's request.
	h.jobs.mu.Lock()
	prev := h.jobs.jobs[sessionKey{h.page.WindowID, sessionA}]
	current := h.jobs.threads[sessionA.ID]
	h.jobs.mu.Unlock()
	if prev != nil || current == nil || current.target.RequestID != "retry" {
		t.Fatal("cancel and retry did not preserve independent state")
	}
}

func TestDeferredWriteAndRestoreAcrossReloads(t *testing.T) {
	h := newInput(t, nil)
	h.bind(sessionA, 7)
	h.start(sessionA, 7, "pending")
	h.expectEvent(bridge.OptimizationState, "pending", "running", 7)
	h.expectEvent(bridge.DraftApply, "pending", "", 7)
	h.ack(sessionA, 7, "pending", "apply", "deferred", 0)

	old := h
	h.page.PageID = "page-2"
	h.send(bridge.Envelope{Type: bridge.PageReady})
	h.bind(sessionA, 0)
	running := h.expectEvent(bridge.OptimizationState, "pending", "running", 0)
	if string(running.Snapshot) != original {
		t.Fatal("original snapshot lost after page reload")
	}
	h.expectEvent(bridge.DraftApply, "pending", "", 0)
	old.ack(sessionA, 7, "pending", "apply", "failed", 0)
	h.ack(sessionA, 0, "pending", "apply", "applied", 1)
	state := h.expectEvent(bridge.OptimizationState, "pending", "restorable", 1)
	if string(state.ExpectedSnapshot) != optimized {
		t.Fatal("restore guard is missing the optimized snapshot")
	}

	h.page.PageID = "page-3"
	h.send(bridge.Envelope{Type: bridge.PageReady})
	h.bind(sessionA, 0)
	h.expectEvent(bridge.OptimizationState, "pending", "restorable", 0)
	h.request(bridge.RestoreRequest, sessionA, 0, "pending")
	restore := h.expectEvent(bridge.DraftRestore, "pending", "", 0)
	if string(restore.Snapshot) != original || string(restore.ExpectedSnapshot) != optimized {
		t.Fatal("restore did not contain the original and optimized snapshot")
	}
	// A reconnect to the same page can resume a restore whose delivery was lost.
	h.send(bridge.Envelope{Type: bridge.PageReady})
	h.bind(sessionA, 0)
	h.expectEvent(bridge.DraftRestore, "pending", "", 0)
	h.ack(sessionA, 0, "pending", "restore", "applied", 1)
	h.expectEvent(bridge.OptimizationState, "pending", "idle", 1)

	h.jobs.mu.Lock()
	count := len(h.jobs.jobs)
	h.jobs.mu.Unlock()
	if count != 0 {
		t.Fatalf("restore left %d retained jobs", count)
	}
}

func TestFailedRestoreRetainsSnapshotsUntilRetryOrEdit(t *testing.T) {
	for _, edit := range []bool{false, true} {
		name := "retry"
		if edit {
			name = "edit"
		}
		t.Run(name, func(t *testing.T) {
			h := newInput(t, nil)
			h.bind(sessionA, 0)
			h.start(sessionA, 0, "restoration")
			h.expectEvent(bridge.OptimizationState, "restoration", "running", 0)
			h.expectEvent(bridge.DraftApply, "restoration", "", 0)
			h.ack(sessionA, 0, "restoration", "apply", "applied", 1)
			h.expectEvent(bridge.OptimizationState, "restoration", "restorable", 1)
			h.request(bridge.RestoreRequest, sessionA, 1, "restoration")
			first := h.expectEvent(bridge.DraftRestore, "restoration", "", 1)
			h.ack(sessionA, 1, "restoration", "restore", "failed", 0)

			if edit {
				h.edit(sessionA, 2)
			} else {
				h.request(bridge.RestoreRequest, sessionA, 1, "restoration")
				retry := h.expectEvent(bridge.DraftRestore, "restoration", "", 1)
				if string(retry.Snapshot) != string(first.Snapshot) ||
					string(retry.ExpectedSnapshot) != string(first.ExpectedSnapshot) {
					t.Fatal("restore retry changed the original or optimized snapshot")
				}
				h.ack(sessionA, 1, "restoration", "restore", "applied", 2)
			}
			h.expectEvent(bridge.OptimizationState, "restoration", "idle", 2)
			h.jobs.mu.Lock()
			count := len(h.jobs.jobs)
			h.jobs.mu.Unlock()
			if count != 0 {
				t.Fatalf("completed restore or edit retained %d jobs", count)
			}
			h.start(sessionA, 2, "fresh")
			h.expectEvent(bridge.OptimizationState, "fresh", "running", 2)
			h.expectEvent(bridge.DraftApply, "fresh", "", 2)
		})
	}
}

func TestOversizedRestoreKeepsSnapshotsAndReportsFailure(t *testing.T) {
	largeSnapshot := func(value string) json.RawMessage {
		// These editor attributes remain local to the document snapshot.
		return json.RawMessage(`{"doc":{"type":"doc","attrs":{"local":"` +
			strings.Repeat(value, bridge.MaxMessageBytes/2) + `"}},"attachmentStamp":""}`)
	}
	original := largeSnapshot("a")
	optimized := largeSnapshot("b")
	originalVersion, optimizedVersion := uint64(0), uint64(1)
	h := newInput(t, nil)
	h.bind(sessionA, 0)
	h.send(bridge.Envelope{
		Type: bridge.OptimizationStart, Session: &sessionA, DraftVersion: &originalVersion,
		RequestID: "large-snapshot", Body: "example", Snapshot: original,
	})
	h.expectEvent(bridge.OptimizationState, "large-snapshot", "running", 0)
	h.expectEvent(bridge.DraftApply, "large-snapshot", "", 0)
	h.send(bridge.Envelope{
		Type: bridge.DraftWriteAck, Session: &sessionA, DraftVersion: &originalVersion, WrittenVersion: &optimizedVersion,
		RequestID: "large-snapshot", Operation: "apply", Status: "applied", Snapshot: optimized,
	})
	h.expectEvent(bridge.OptimizationState, "large-snapshot", "restorable", 1)
	for range 2 {
		h.request(bridge.RestoreRequest, sessionA, 1, "large-snapshot")
		notice := h.expectEvent(bridge.OptimizationState, "large-snapshot", "restorable", 1)
		if notice.Message != "还原消息超过传输大小限制，已保留原稿。" ||
			len(notice.Snapshot) != 0 || len(notice.ExpectedSnapshot) != 0 {
			t.Fatalf("unexpected restore notice, message %q, snapshot sizes %d and %d",
				notice.Message, len(notice.Snapshot), len(notice.ExpectedSnapshot))
		}
	}
	key := sessionKey{h.page.WindowID, sessionA}
	h.jobs.mu.Lock()
	active := h.jobs.jobs[key]
	if active == nil {
		h.jobs.mu.Unlock()
		t.Fatal("oversized restore lost the job")
	}
	target := active.target
	h.jobs.mu.Unlock()
	record, retained := h.jobs.history.Get(target)
	if !retained || !bytes.Equal(record.Original, original) || !bytes.Equal(record.Expected, optimized) {
		t.Fatal("oversized restore lost or changed the snapshots")
	}
	h.edit(sessionA, 2)
	h.expectEvent(bridge.OptimizationState, "large-snapshot", "idle", 2)
	if _, exists := h.jobs.history.Get(target); exists {
		t.Fatal("editing did not clear the obsolete restore record")
	}
}

func TestEditInvalidatesDeferredResultAndRestore(t *testing.T) {
	h := newInput(t, nil)
	h.bind(sessionA, 0)
	h.start(sessionA, 0, "old")
	h.expectEvent(bridge.OptimizationState, "old", "running", 0)
	h.expectEvent(bridge.DraftApply, "old", "", 0)
	h.ack(sessionA, 0, "old", "apply", "deferred", 0)
	// Two revisions model a user change followed by restoring the same text.
	h.bind(sessionB, 0)
	h.edit(sessionA, 1)
	h.edit(sessionA, 2)
	h.expectEvent(bridge.OptimizationState, "old", "idle", 1)
	h.ack(sessionA, 0, "old", "apply", "applied", 1)
	h.bind(sessionA, 2)
	h.start(sessionA, 2, "new")
	h.expectEvent(bridge.OptimizationState, "new", "running", 2)
	h.expectEvent(bridge.DraftApply, "new", "", 2)
	h.ack(sessionA, 2, "new", "apply", "applied", 3)
	h.expectEvent(bridge.OptimizationState, "new", "restorable", 3)
	h.edit(sessionA, 4)
	h.expectEvent(bridge.OptimizationState, "new", "idle", 4)
	h.request(bridge.RestoreRequest, sessionA, 3, "new")
	h.start(sessionA, 4, "fresh")
	h.expectEvent(bridge.OptimizationState, "fresh", "running", 4)
	h.expectEvent(bridge.DraftApply, "fresh", "", 4)
}

func TestSetupFailureAndResultValidation(t *testing.T) {
	for _, tt := range []struct {
		name          string
		build         error
		validation    error
		status        string
		expectMessage string
	}{
		{name: "setup", build: ErrNeedsSetup, status: "idle"},
		{name: "invalid-prompt", build: PromptError{Message: "生效文件已删除"}, status: "failed", expectMessage: "生效文件已删除"},
		{name: "invalid-result", validation: errors.New("missing reference"), status: "failed", expectMessage: "优化结果未完整保留引用或代码，已保留原稿"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newInput(t, func(deps *Dependencies) {
				deps.BuildPrompt = func(context.Context, bridge.Envelope) (string, error) { return "prompt", tt.build }
				deps.ValidateResult = func(string, bridge.Envelope) error { return tt.validation }
				deps.ResolveThread = func(context.Context, string) (string, bool, error) {
					t.Error("new session resolved a thread")
					return "", false, errors.New("unexpected resolver")
				}
				deps.Sample = func(ctx context.Context, req sample.Request) (string, error) {
					if req.ThreadID != "" || req.ExpectedTurnID != "" {
						t.Errorf("new session had existing thread input: %+v", req)
					}
					if tt.build != nil {
						t.Error("failed preflight still started sampler")
					}
					return "improved", nil
				}
			})
			h.bind(sessionN, 0)
			h.start(sessionN, 0, "request")
			// An immediate failure may obsolete an as-yet-undelivered running state.
			event := receive(t, h.events)
			if event.Status == "running" {
				event = receive(t, h.events)
			}
			if event.Type != bridge.OptimizationState || event.Status != tt.status || event.Message != tt.expectMessage {
				t.Fatalf("unexpected terminal event %+v", event)
			}
			h.jobs.mu.Lock()
			count := len(h.jobs.jobs)
			h.jobs.mu.Unlock()
			if count != 0 {
				t.Fatal("failed preflight/result retained a job")
			}
		})
	}
}

func TestTimeoutAndWindowCleanup(t *testing.T) {
	cancelled := make(chan struct{})
	h := newInput(t, func(deps *Dependencies) {
		deps.Timeout = 50 * time.Millisecond
		deps.Sample = func(ctx context.Context, request sample.Request) (string, error) {
			<-ctx.Done()
			close(cancelled)
			return "", ctx.Err()
		}
	})
	h.bind(sessionA, 0)
	h.start(sessionA, 0, "timeout")
	event := receive(t, h.events)
	if event.Status == "running" {
		event = receive(t, h.events)
	}
	receive(t, cancelled)
	if event.Status != "failed" || event.Message != "优化请求超时" {
		t.Fatalf("unexpected timeout event %+v", event)
	}
	h.jobs.CloseWindow(h.page.WindowID)
	h.jobs.mu.Lock()
	defer h.jobs.mu.Unlock()
	if len(h.jobs.windows) != 0 || len(h.jobs.jobs) != 0 || len(h.jobs.threads) != 0 {
		t.Fatal("window deletion left controller state")
	}
}

func TestCancelDiscardsQueuedApplyBeforeDelivery(t *testing.T) {
	sampled := make(chan context.Context, 1)
	started := make(chan struct{})
	allowDelivery := make(chan struct{})
	defer func() {
		select {
		case <-allowDelivery:
		default:
			close(allowDelivery)
		}
	}()
	h := newInput(t, func(deps *Dependencies) {
		originalPublish := deps.Publish
		deps.Publish = func(event bridge.Envelope) {
			if event.Status == "running" && event.RequestID == "cancel-queued" {
				close(started)
				<-allowDelivery
			}
			originalPublish(event)
		}
		deps.Sample = func(ctx context.Context, request sample.Request) (string, error) {
			sampled <- ctx
			return "improved", nil
		}
	})
	h.bind(sessionN, 0)
	h.start(sessionN, 0, "cancel-queued")
	ctx := receive(t, sampled)
	receive(t, started)
	receive(t, ctx.Done()) // The successful worker has queued draft.apply.
	second := h
	second.page = bridge.PageIdentity{WindowID: "other-window", PageID: "other-page"}
	second.send(bridge.Envelope{Type: bridge.PageReady})
	second.bind(sessionB, 0)
	second.start(sessionB, 0, "independent")
	second.expectEvent(bridge.OptimizationState, "independent", "running", 0)
	second.expectEvent(bridge.DraftApply, "independent", "", 0)
	h.request(bridge.OptimizationCancel, sessionN, 0, "cancel-queued")
	close(allowDelivery)
	h.expectEvent(bridge.OptimizationState, "cancel-queued", "running", 0)
	h.expectEvent(bridge.OptimizationState, "cancel-queued", "idle", 0)
}

type rpcFunc func(context.Context, string, any, any) error

func (f rpcFunc) Call(ctx context.Context, method string, params, result any) error {
	return f(ctx, method, params, result)
}

func TestThreadResolverPinsLastTurn(t *testing.T) {
	cases := []struct {
		name, response, id string
		inProgress, failed bool
	}{
		{
			name:     "latest",
			response: `{"thread":{"id":"thread-a","turns":[{"id":"done","status":"completed"},{"id":"current","status":"inProgress"}]}}`,
			id:       "current", inProgress: true,
		},
		{name: "empty", response: `{"thread":{"id":"thread-a","turns":[]}}`},
		{name: "missing turns", response: `{"thread":{"id":"thread-a"}}`, failed: true},
		{name: "null turns", response: `{"thread":{"id":"thread-a","turns":null}}`, failed: true},
		{name: "mis-shaped turns", response: `{"thread":{"id":"thread-a","turns":{}}}`, failed: true},
		{name: "wrong thread", response: `{"thread":{"id":"unrelated","turns":[]}}`, failed: true},
		{name: "unknown status", response: `{"thread":{"id":"thread-a","turns":[{"id":"current","status":"unknown"}]}}`, failed: true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			resolve := ThreadResolver(rpcFunc(func(ctx context.Context, method string, params, result any) error {
				raw, err := json.Marshal(params)
				if err != nil {
					return err
				}
				if method != "thread/read" || string(raw) != `{"threadId":"thread-a","includeTurns":true}` {
					t.Fatalf("unexpected RPC %s %s", method, raw)
				}
				return json.Unmarshal([]byte(tt.response), result)
			}))
			id, inProgress, err := resolve(context.Background(), "thread-a")
			if id != tt.id || inProgress != tt.inProgress || (err != nil) != tt.failed {
				t.Fatalf("unexpected turn %q %v %v", id, inProgress, err)
			}
		})
	}
}

func TestExistingThreadWithoutTurnsDoesNotSample(t *testing.T) {
	h := newInput(t, func(deps *Dependencies) {
		deps.ResolveThread = ThreadResolver(rpcFunc(func(_ context.Context, _ string, _ any, result any) error {
			return json.Unmarshal([]byte(`{"thread":{"id":"thread-a","turns":[]}}`), result)
		}))
		deps.Sample = func(context.Context, sample.Request) (string, error) {
			t.Error("existing thread without turns reached sampler")
			return "", errors.New("unexpected sample call")
		}
	})
	h.bind(sessionA, 0)
	h.start(sessionA, 0, "empty-thread")
	event := receive(t, h.events)
	if event.Status == "running" {
		event = receive(t, h.events)
	}
	if event.Type != bridge.OptimizationState || event.Status != "failed" ||
		event.Message != "当前 Codex 会话没有可用轮次，已保留草稿" {
		t.Fatalf("unexpected terminal event %+v", event)
	}
}
