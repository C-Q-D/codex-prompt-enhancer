package progress

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestTransitionsCoalesceWithoutLosingTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tracker := New(17, time.Now())
		ctx := WithTracker(t.Context(), tracker)
		time.Sleep(8 * time.Microsecond)
		Start(ctx, ReadPrompt)
		p := tracker.Snapshot()
		time.Sleep(5 * time.Microsecond)
		Start(ctx, AssemblePrompt)
		time.Sleep(3 * time.Microsecond)
		Start(ctx, ConnectThread)
		if len(tracker.Changed()) != 1 {
			t.Fatal("expected one pending notification")
		}
		<-tracker.Changed()
		q := tracker.Snapshot()
		if p.Sequence != 1 || p.DurationsUs[2] != 0 || q.Sequence <= p.Sequence || len(q.DurationsUs) != 5 || q.DurationsUs[0] != 17 || q.DurationsUs[1] != 8 || q.DurationsUs[2] != 5 || q.DurationsUs[3] != 3 {
			t.Fatalf("unexpected snapshots %+v %+v", p, q)
		}
		tracker.Start(WriteThread)
		tracker.Wait()
		time.Sleep(time.Hour)
		if us := tracker.Snapshot().DurationsUs[9]; us != 0 {
			t.Fatalf("wait time leaked into write: %d", us)
		}
		tracker.Finish("completed", 81, true)
		if us := tracker.Snapshot().DurationsUs[9]; us != 81 {
			t.Fatalf("write duration %d", us)
		}
	})
}

// Measures the hot path while a slow receiver leaves the channel full.
// Snapshot cloning and CDP delivery happen independently on the worker.
func BenchmarkProgressBurst(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		tracker := New(100, time.Now())
		for n := ReadPrompt; n <= WriteTemporary; n++ {
			tracker.Start(n)
		}
		tracker.Finish("completed", 25, true)
	}
}
