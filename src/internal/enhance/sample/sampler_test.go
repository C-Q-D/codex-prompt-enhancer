package sample

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/appserver"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/progress"
)

type rpcStep struct {
	method string
	id     string
	params string
	result string
	run    func(context.Context) error
}

type testConnection struct {
	t               *testing.T
	steps           []rpcStep
	notifications   []appserver.Notification
	closed          bool
	workspace       string
	notificationErr error
}

func (c *testConnection) Call(ctx context.Context, method string, params, result any) error {
	return c.CallWithID(ctx, "", method, params, result)
}

func (c *testConnection) CallWithID(ctx context.Context, id, method string, params, result any) error {
	c.t.Helper()
	if len(c.steps) == 0 {
		c.t.Fatalf("unexpected RPC %s", method)
	}
	step := c.steps[0]
	c.steps = c.steps[1:]
	if step.method != method || step.id != id {
		c.t.Fatalf("RPC = %s (%q), want %s (%q)", method, id, step.method, step.id)
	}
	if step.params != "" {
		if method == "thread/start" {
			startParams := maps.Clone(params.(map[string]any))
			c.workspace = startParams["cwd"].(string)
			if !filepath.IsAbs(c.workspace) {
				c.t.Fatalf("temporary workspace is not absolute: %q", c.workspace)
			}
			entries, err := os.ReadDir(c.workspace)
			if err != nil || len(entries) > 0 {
				c.t.Fatalf("temporary workspace entries = %v, err = %v", entries, err)
			}
			delete(startParams, "cwd")
			params = startParams
		}
		payload, err := json.Marshal(params)
		if err != nil || string(payload) != step.params {
			c.t.Fatalf("%s params = %s (%v), want %s", method, payload, err, step.params)
		}
	}
	if err := ctx.Err(); err != nil {
		c.t.Fatalf("%s started with a canceled context: %v", method, err)
	}
	if step.run != nil {
		if err := step.run(ctx); err != nil {
			return err
		}
	}
	if step.result != "" {
		return json.Unmarshal([]byte(step.result), result)
	}
	return nil
}

func (c *testConnection) NextNotification(ctx context.Context) (appserver.Notification, error) {
	if err := ctx.Err(); err != nil {
		return appserver.Notification{}, err
	}
	if len(c.notifications) == 0 {
		if c.notificationErr != nil {
			return appserver.Notification{}, c.notificationErr
		}
		<-ctx.Done()
		return appserver.Notification{}, ctx.Err()
	}
	next := c.notifications[0]
	c.notifications = c.notifications[1:]
	return next, nil
}

func (c *testConnection) Close() error {
	c.closed = true
	return nil
}

func testSampler(t *testing.T, steps []rpcStep, notifications ...appserver.Notification) *Sampler {
	return testSamplerWithNotificationError(t, steps, nil, notifications...)
}

func testSamplerWithNotificationError(t *testing.T, steps []rpcStep, notificationErr error, notifications ...appserver.Notification) *Sampler {
	t.Helper()
	conn := &testConnection{t: t, steps: steps, notifications: notifications, notificationErr: notificationErr}
	t.Cleanup(func() {
		if len(conn.steps) != 0 || !conn.closed {
			t.Errorf("remaining RPCs %v, connection closed %v", conn.steps, conn.closed)
		}
		if conn.workspace != "" {
			if _, err := os.Stat(conn.workspace); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("temporary workspace still present: %v", err)
			}
		}
	})
	return &Sampler{dial: func(context.Context) (connection, error) { return conn, nil }}
}

func TestExistingSamplesExpectedTurn(t *testing.T) {
	for _, test := range []struct {
		name       string
		inProgress bool
		params     string
	}{
		{"completed", false, `{"threadId":"existing","expectedTurnId":"source","prompt":"草稿"}`},
		{"in progress", true, `{"threadId":"existing","expectedTurnId":"source","allowInProgressTurn":true,"prompt":"草稿"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			sampler := testSampler(t, []rpcStep{{
				method: "thread/sample",
				id:     sampleRequestID,
				params: test.params,
				result: `{"sourceTurnId":"source","responseId":"response","text":"优化结果\n"}`,
			}})
			request := Request{ThreadID: "existing", ExpectedTurnID: "source", AllowInProgressTurn: test.inProgress, Prompt: "草稿"}
			text, err := sampler.Sample(t.Context(), request)
			if err != nil || text != "优化结果\n" {
				t.Fatalf("Sample = %q, %v", text, err)
			}
		})
	}
}

func TestExistingCancelTargetsSampleOnly(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sampler := testSampler(t, []rpcStep{
		{method: "thread/sample", id: sampleRequestID, run: func(ctx context.Context) error {
			cancel()
			return ctx.Err()
		}},
		{method: "thread/sample/cancel", params: `{"requestId":"` + sampleRequestID + `"}`},
	})
	text, err := sampler.Sample(ctx, Request{ThreadID: "existing", ExpectedTurnID: "running", AllowInProgressTurn: true, Prompt: "draft"})
	if text != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("Sample = %q, %v", text, err)
	}
}

func TestExistingRejectsUnusableResult(t *testing.T) {
	serviceErr := errors.New("RPC failure")
	for _, test := range []struct {
		name   string
		result string
		rpcErr error
	}{
		{name: "wrong source", result: `{"sourceTurnId":"stale","text":"draft"}`},
		{name: "null text", result: `{"sourceTurnId":"source","text":null}`},
		{name: "whitespace", result: `{"sourceTurnId":"source","text":" \t\n"}`},
		{name: "RPC failure", rpcErr: serviceErr},
	} {
		t.Run(test.name, func(t *testing.T) {
			sampler := testSampler(t, []rpcStep{{
				method: "thread/sample",
				id:     sampleRequestID,
				result: test.result,
				run:    func(context.Context) error { return test.rpcErr },
			}})
			text, err := sampler.Sample(t.Context(), Request{ThreadID: "existing", ExpectedTurnID: "source", Prompt: "draft"})
			if text != "" || err == nil || (test.rpcErr != nil && !errors.Is(err, test.rpcErr)) {
				t.Fatalf("Sample = %q, %v", text, err)
			}
		})
	}
}

func tempThreadStart() rpcStep {
	return rpcStep{
		method: "thread/start",
		params: `{"approvalPolicy":"never","baseInstructions":"` + temporaryBaseInstructions + `","config":{"thread_unload_delay_secs":0},"developerInstructions":"` + temporaryInstructions + `","dynamicTools":[],"environments":[],"ephemeral":true,"experimentalRawEvents":true,"isolatedDynamicTools":true,"runtimeWorkspaceRoots":[]}`,
		result: `{"thread":{"id":"temporary","ephemeral":true,"path":null}}`,
	}
}

func tempTurnStart() rpcStep {
	return rpcStep{
		method: "turn/start",
		params: `{"input":[{"type":"text","text":"草稿","text_elements":[]}],"threadId":"temporary"}`,
		result: `{"turn":{"id":"temp-turn"}}`,
	}
}

func tempThreadUnsubscribe() rpcStep {
	return rpcStep{method: "thread/unsubscribe", params: `{"threadId":"temporary"}`}
}

func tempNotification(method, params string) appserver.Notification {
	return appserver.Notification{Method: method, Params: json.RawMessage(params)}
}

func TestTemporaryUsesFinalTextAndUnsubscribes(t *testing.T) {
	sampler := testSampler(t, []rpcStep{tempThreadStart(), tempTurnStart(), tempThreadUnsubscribe()},
		tempNotification("rawResponseItem/completed", `{"threadId":"temporary","turnId":"temp-turn","item":{"type":"configuration_update","reasoning":{}}}`),
		tempNotification("item/completed", `{"threadId":"other","turnId":"temp-turn","item":{"type":"agentMessage","phase":"final_answer","text":"other thread"}}`),
		tempNotification("item/completed", `{"threadId":"temporary","turnId":"other","item":{"type":"agentMessage","phase":"final_answer","text":"other turn"}}`),
		tempNotification("item/completed", `{"threadId":"temporary","turnId":"temp-turn","item":{"type":"agentMessage","phase":"final_answer","text":"优化结果"}}`),
		tempNotification("item/completed", `{"threadId":"temporary","turnId":"temp-turn","item":{"type":"agentMessage","phase":"commentary","text":"commentary"}}`),
		tempNotification("turn/completed", `{"threadId":"temporary","turn":{"id":"temp-turn","status":"completed","items":[]}}`),
	)
	text, err := sampler.Sample(t.Context(), Request{Prompt: "草稿"})
	if err != nil || text != "优化结果" {
		t.Fatalf("Sample = %q, %v", text, err)
	}
}

func TestMissingTurnForExistingThreadDoesNotDial(t *testing.T) {
	sampler := &Sampler{dial: func(context.Context) (connection, error) {
		t.Fatal("dialed before resolving the existing thread")
		return nil, nil
	}}
	if _, err := sampler.Sample(t.Context(), Request{ThreadID: "existing", Prompt: "草稿"}); err == nil {
		t.Fatal("expected missing turn error")
	}
}

func TestTemporaryRejectsPersistentThreadBeforeSendingPrompt(t *testing.T) {
	start := tempThreadStart()
	start.result = `{"thread":{"id":"temporary","ephemeral":false,"path":"chat.jsonl"}}`
	sampler := testSampler(t, []rpcStep{start, tempThreadUnsubscribe()})
	text, err := sampler.Sample(t.Context(), Request{Prompt: "草稿"})
	if text != "" || err == nil {
		t.Fatalf("Sample = %q, %v", text, err)
	}
}

func TestTemporaryCancelDuringSetup(t *testing.T) {
	for _, stage := range []string{"thread/start", "turn/start"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cancelSetup := func(setupCtx context.Context) error {
				cancel()
				return setupCtx.Err()
			}
			startThread, startTurn := tempThreadStart(), tempTurnStart()
			steps := []rpcStep{startThread}
			if stage == "thread/start" {
				steps[0].run = cancelSetup
			} else {
				startTurn.run = cancelSetup
				steps = append(steps, startTurn, rpcStep{
					method: "turn/interrupt",
					params: `{"threadId":"temporary","turnId":"temp-turn"}`,
				})
			}
			steps = append(steps, tempThreadUnsubscribe())
			sampler := testSampler(t, steps)
			text, err := sampler.Sample(ctx, Request{Prompt: "草稿"})
			if text != "" || !errors.Is(err, context.Canceled) {
				t.Fatalf("Sample = %q, %v", text, err)
			}
		})
	}
}

func TestTemporaryFailureReleasesThread(t *testing.T) {
	cleanupErr := errors.New("release failed")
	unsubscribe := tempThreadUnsubscribe()
	unsubscribe.run = func(context.Context) error { return cleanupErr }
	sampler := testSampler(t, []rpcStep{tempThreadStart(), tempTurnStart(), unsubscribe},
		tempNotification("turn/completed", `{"threadId":"temporary","turn":{"id":"temp-turn","status":"failed","error":{"message":"model unavailable"},"items":[]}}`),
	)
	text, err := sampler.Sample(t.Context(), Request{Prompt: "草稿"})
	if text != "" || !errors.Is(err, cleanupErr) || !strings.Contains(err.Error(), "model unavailable") {
		t.Fatalf("Sample = %q, %v", text, err)
	}
}

func TestTemporaryAmbiguousTurnStartInterruptsOnlyOwnedThread(t *testing.T) {
	for _, test := range []struct {
		name       string
		startReply string
		startErr   error
		announce   bool
	}{
		{name: "deadline", startErr: context.DeadlineExceeded, announce: true},
		{name: "missing turn ID", startReply: `{"turn":{}}`, announce: true},
		{name: "invalid turn ID type", startReply: `{"turn":{"id":0}}`, announce: true},
		{name: "start event delayed", startReply: `{"turn":{}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			startTurn := tempTurnStart()
			startTurn.result = test.startReply
			startTurn.run = func(context.Context) error { return test.startErr }
			notifications := []appserver.Notification{
				tempNotification("turn/started", `{"threadId":"other","turn":{"id":"main-task"}}`),
				tempNotification("turn/started", `{"threadId":"temporary","turn":{}}`),
			}
			turnID := ""
			if test.announce {
				turnID = "temp-turn"
				notifications = append(notifications, tempNotification("turn/started", `{"threadId":"temporary","turn":{"id":"temp-turn"}}`))
			}
			interrupt := rpcStep{method: "turn/interrupt", params: `{"threadId":"temporary","turnId":"` + turnID + `"}`}
			steps := []rpcStep{tempThreadStart(), startTurn, interrupt, tempThreadUnsubscribe()}
			sampler := testSamplerWithNotificationError(t, steps, context.DeadlineExceeded, notifications...)
			text, err := sampler.Sample(t.Context(), Request{Prompt: "草稿"})
			if text != "" || err == nil || (test.startErr != nil && !errors.Is(err, test.startErr)) {
				t.Fatalf("Sample = %q, %v", text, err)
			}
		})
	}
}

func TestTemporaryRejectsToolEvents(t *testing.T) {
	for _, test := range []struct {
		method   string
		params   string
		terminal bool
	}{
		{method: "item/started", params: `{"threadId":"temporary","turnId":"temp-turn","item":{"type":"commandExecution"}}`},
		{method: "item/completed", params: `{"threadId":"temporary","turnId":"temp-turn","item":{"type":"mcpToolCall"}}`},
		{method: "rawResponseItem/completed", params: `{"threadId":"temporary","turnId":"temp-turn","item":{"type":"function_call"}}`},
		{method: "turn/completed", params: `{"threadId":"temporary","turn":{"id":"temp-turn","status":"completed","items":[{"type":"agentMessage","text":"text"},{"type":"fileChange"}]}}`, terminal: true},
	} {
		t.Run(test.method, func(t *testing.T) {
			steps := []rpcStep{tempThreadStart(), tempTurnStart()}
			if !test.terminal {
				steps = append(steps, rpcStep{method: "turn/interrupt", params: `{"threadId":"temporary","turnId":"temp-turn"}`})
			}
			steps = append(steps, tempThreadUnsubscribe())
			sampler := testSampler(t, steps,
				tempNotification("item/started", `{"threadId":"other","turnId":"temp-turn","item":{"type":"commandExecution"}}`),
				tempNotification(test.method, test.params),
			)
			text, err := sampler.Sample(t.Context(), Request{Prompt: "草稿"})
			if text != "" || !errors.Is(err, errNonTextItem) {
				t.Fatalf("Sample = %q, %v", text, err)
			}
		})
	}
}

func TestSampleReportsRouteBoundaries(t *testing.T) {
	t.Run("existing", func(t *testing.T) {
		tracker := progress.New(0, time.Now())
		tracker.Start(progress.ConnectSampler)
		sampler := testSampler(t, []rpcStep{{
			method: "thread/sample", id: sampleRequestID,
			run: func(ctx context.Context) error {
				if n := len(tracker.Snapshot().DurationsUs); n != 8 {
					t.Fatalf("thread/sample ran in step %d", n)
				}
				return nil
			},
			result: `{"sourceTurnId":"source","text":"result"}`,
		}})
		_, err := sampler.Sample(progress.WithTracker(t.Context(), tracker), Request{ThreadID: "existing", ExpectedTurnID: "source", Prompt: "input"})
		if err != nil {
			t.Fatal(err)
		}
	})
	t.Run("temporary", func(t *testing.T) {
		tracker := progress.New(0, time.Now())
		tracker.Start(progress.ConnectTemporary)
		steps := []rpcStep{tempThreadStart(), tempTurnStart(), tempThreadUnsubscribe()}
		for i, want := range []int{7, 8, 10} {
			steps[i].run = func(ctx context.Context) error {
				if n := len(tracker.Snapshot().DurationsUs); n != want {
					t.Fatalf("%s ran in step %d, want %d", steps[i].method, n, want)
				}
				return nil
			}
		}
		sampler := testSampler(t, steps,
			tempNotification("item/completed", `{"threadId":"temporary","turnId":"temp-turn","item":{"type":"agentMessage","phase":"final_answer","text":"result"}}`),
			tempNotification("turn/completed", `{"threadId":"temporary","turn":{"id":"temp-turn","status":"completed","items":[]}}`),
		)
		_, err := sampler.Sample(progress.WithTracker(t.Context(), tracker), Request{Prompt: "草稿"})
		if err != nil {
			t.Fatal(err)
		}
	})
}
