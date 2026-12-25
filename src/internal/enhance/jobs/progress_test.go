package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/progress"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/sample"
)

func checkProgress(t *testing.T, e bridge.Envelope, phase string, n int) *bridge.Progress {
	t.Helper()
	if _, err := bridge.EncodeHost(e); err != nil {
		t.Fatalf("unencodable %s event: %v", e.Type, err)
	}
	p := e.Progress
	if p == nil || p.Phase != phase || len(p.DurationsUs) != n {
		t.Fatalf("expected %s at %d, got %+v", phase, n, p)
	}
	return p
}

func TestSlowProgressCannotBlockSampleOrWrite(t *testing.T) {
	blocked := make(chan bridge.Envelope, 1)
	release := make(chan struct{})
	stopped := make(chan struct{})
	h := newInput(t, func(d *Dependencies) {
		d.PublishProgress = func(ctx context.Context, e bridge.Envelope) {
			blocked <- e
			<-ctx.Done()
			close(stopped)
		}
		d.BuildPrompt = func(ctx context.Context, e bridge.Envelope) (string, error) {
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			progress.Start(ctx, progress.AssemblePrompt)
			return e.Body, nil
		}
	})
	h.bind(sessionA, 2)
	v := uint64(2)
	h.send(bridge.Envelope{Type: bridge.OptimizationStart, Session: &sessionA, DraftVersion: &v, RequestID: "slow", Body: "draft", Snapshot: json.RawMessage(original), ReadUs: 147})
	first := checkProgress(t, h.expectEvent(bridge.OptimizationState, "slow", "running", 2), "running", 2)
	pending := receive(t, blocked)
	if pending.Type != bridge.OptimizationProgress || pending.Body != "" || pending.Snapshot != nil {
		t.Fatal("progress carried editor data or unexpected type")
	}
	p := checkProgress(t, pending, "running", 3)
	if p.Sequence <= first.Sequence || p.DurationsUs[0] != 147 {
		t.Fatalf("incomplete snapshot %+v", p)
	}
	close(release)
	h.expectEvent(bridge.DraftApply, "slow", "", 2)
	written := uint64(3)
	h.send(bridge.Envelope{Type: bridge.DraftWriteAck, Session: &sessionA, DraftVersion: &v, RequestID: "slow", Operation: "apply", Status: "applied", WrittenVersion: &written, Snapshot: json.RawMessage(optimized), WriteUs: 63})
	end := checkProgress(t, h.expectEvent(bridge.OptimizationState, "slow", "restorable", 3), "completed", 10)
	if end.Sequence <= p.Sequence || end.DurationsUs[0] != 147 || end.DurationsUs[9] != 63 {
		t.Fatalf("incomplete result %+v", end)
	}
	receive(t, stopped)
}

func TestDeferredProgressRebindAndWriteFailure(t *testing.T) {
	updates := make(chan bridge.Envelope, 8)
	h := newInput(t, func(d *Dependencies) {
		d.PublishProgress = func(ctx context.Context, e bridge.Envelope) { updates <- e }
	})
	h.bind(sessionN, 1)
	h.start(sessionN, 1, "temporary")
	h.expectEvent(bridge.OptimizationState, "temporary", "running", 1)
	h.expectEvent(bridge.DraftApply, "temporary", "", 1)
	h.ack(sessionN, 1, "temporary", "apply", "deferred", 0)
	var waiting *bridge.Progress
	for waiting == nil {
		msg := receive(t, updates)
		if msg.Progress.Phase == "waiting" {
			waiting = checkProgress(t, msg, "waiting", 12)
		}
	}
	h.page.PageID = "page-reloaded"
	h.send(bridge.Envelope{Type: bridge.PageReady})
	h.bind(sessionN, 0)
	replay := checkProgress(t, h.expectEvent(bridge.OptimizationState, "temporary", "running", 0), "waiting", 12)
	if replay.Sequence <= waiting.Sequence || replay.DurationsUs[11] != 0 {
		t.Fatalf("bad replay %+v", replay)
	}
	h.expectEvent(bridge.DraftApply, "temporary", "", 0)
	v := uint64(0)
	h.send(bridge.Envelope{Type: bridge.DraftWriteAck, Session: &sessionN, DraftVersion: &v, RequestID: "temporary", Operation: "apply", Status: "failed", WriteUs: 83})
	failed := checkProgress(t, h.expectEvent(bridge.OptimizationState, "temporary", "failed", 0), "failed", 12)
	if failed.DurationsUs[11] != 83 || failed.Sequence <= replay.Sequence {
		t.Fatalf("failed write: %+v", failed)
	}
}

func TestSampleFailureFreezesCurrentStep(t *testing.T) {
	h := newInput(t, func(d *Dependencies) {
		d.PublishProgress = func(context.Context, bridge.Envelope) {}
		d.Sample = func(ctx context.Context, r sample.Request) (string, error) {
			progress.Start(ctx, progress.SampleThread)
			return "", errors.New("failure")
		}
	})
	h.bind(sessionA, 1)
	h.start(sessionA, 1, "fail")
	// The initial running event may be superseded before its delivery.
	e := receive(t, h.events)
	if e.Status == "running" {
		e = receive(t, h.events)
	}
	checkProgress(t, e, "failed", 8)
}

func TestCancelStopsProgressSender(t *testing.T) {
	sending := make(chan struct{})
	stopped := make(chan struct{})
	h := newInput(t, func(d *Dependencies) {
		d.PublishProgress = func(ctx context.Context, e bridge.Envelope) {
			close(sending)
			<-ctx.Done()
			close(stopped)
		}
		d.Sample = func(ctx context.Context, r sample.Request) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		}
	})
	h.bind(sessionA, 1)
	h.start(sessionA, 1, "cancel")
	h.expectEvent(bridge.OptimizationState, "cancel", "running", 1)
	receive(t, sending)
	h.request(bridge.OptimizationCancel, sessionA, 1, "cancel")
	h.expectEvent(bridge.OptimizationState, "cancel", "idle", 1)
	receive(t, stopped)
}

// In-memory business cycle. CDP and model network latency are excluded.
// Changing version on each start retires the previous restorable draft.
func BenchmarkOptimizationCycle(b *testing.B) {
	for _, enabled := range []bool{false, true} {
		b.Run("progress="+strconv.FormatBool(enabled), func(b *testing.B) {
			output := make(chan bridge.Envelope, 4)
			deps := Dependencies{
				BuildPrompt: func(ctx context.Context, e bridge.Envelope) (string, error) {
					progress.Start(ctx, progress.AssemblePrompt)
					return e.Body, nil
				},
				ResolveThread: func(ctx context.Context, id string) (string, bool, error) {
					progress.Start(ctx, progress.ReadThread)
					return "turn", false, nil
				},
				Sample: func(ctx context.Context, request sample.Request) (string, error) {
					progress.Start(ctx, progress.SampleThread)
					return "result", nil
				},
				ValidateResult: func(string, bridge.Envelope) error { return nil },
				Publish:        func(event bridge.Envelope) { output <- event },
			}
			if enabled {
				deps.PublishProgress = func(context.Context, bridge.Envelope) {}
			}
			ctrl, err := New(b.Context(), deps)
			if err != nil {
				b.Fatal(err)
			}
			defer ctrl.Close()
			version := uint64(0)
			base := bridge.Envelope{WindowID: "win", PageID: "page", Session: &sessionA}
			send := func(e bridge.Envelope) {
				if err := ctrl.Handle(b.Context(), e); err != nil {
					b.Fatal(err)
				}
			}
			base.Type = bridge.PageReady
			send(base)
			base.DraftVersion = &version
			base.Type = bridge.SessionChanged
			send(base)
			start := base
			start.Type, start.Body, start.Snapshot = bridge.OptimizationStart, "input", json.RawMessage(original)
			ack := base
			ack.Type, ack.Operation, ack.Status, ack.Snapshot = bridge.DraftWriteAck, "apply", "applied", json.RawMessage(optimized)
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				version += 2
				if version > 2 {
					edit := base
					edit.Type = bridge.DraftChanged
					send(edit)
					if e := <-output; e.Status != "idle" || e.RequestID != start.RequestID {
						b.Fatal("cannot retire prior result")
					}
				}
				start.RequestID = strconv.FormatUint(version, 10)
				ack.RequestID = start.RequestID
				written := version + 1
				ack.WrittenVersion = &written
				b.StartTimer()
				send(start)
				for {
					select {
					case e := <-output:
						if e.RequestID != start.RequestID {
							b.Fatal("crossed request boundary")
						}
						switch {
						case e.Type == bridge.DraftApply:
							send(ack)
						case e.Status == "running":
						case e.Status == "restorable":
							if enabled && (e.Progress == nil || e.Progress.Phase != "completed" || len(e.Progress.DurationsUs) != 10) {
								b.Fatal("missing progress")
							}
							goto finished
						default:
							b.Fatalf("unexpected event %+v", e)
						}
					case <-b.Context().Done():
						b.Fatal("timeout")
					}
				}
			finished:
			}
		})
	}
}
