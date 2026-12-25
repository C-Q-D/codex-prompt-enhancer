package jobs

import (
	"context"
	"time"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
)

func (j *job) stopUpdates() {
	if j.stopProgress != nil {
		j.stopProgress()
		j.stopProgress = nil
	}
}

// The worker is separate from the ordered business outbox. A slow progress
// send can neither delay sampling nor queue work ahead of draft.apply.
// The job's sampling context ends before an editor can acknowledge a write,
// so the worker lives until final acknowledgement, cancellation or disposal.
func (c *Controller) dispatchProgress(ctx context.Context, key sessionKey, active *job) {
	const batchWindow = 10 * time.Millisecond
	changes := active.tracker.Changed()
	for {
		select {
		case <-ctx.Done():
			return
		case <-changes:
		}
		// Batch short transitions before crossing CDP. Even a single notification
		// carries the full prefix, including steps that fit between two frames.
		select {
		case <-ctx.Done():
			return
		case <-time.After(batchWindow):
		}
		select {
		case <-changes:
		default:
		}
		c.mu.Lock()
		window := c.windows[key.windowID]
		if ctx.Err() != nil || c.jobs[key] != active {
			c.mu.Unlock()
			return
		}
		if window == nil || window.active != key.session || window.pageID != active.pageID {
			c.mu.Unlock()
			continue // bind() replays a complete snapshot on return.
		}
		event := active.event(bridge.OptimizationProgress)
		event.Progress = active.tracker.Snapshot()
		c.mu.Unlock()
		c.deps.PublishProgress(ctx, event)
	}
}
