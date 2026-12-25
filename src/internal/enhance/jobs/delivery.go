package jobs

import "github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"

func (j *job) event(kind bridge.MessageType) bridge.Envelope {
	session, version := j.target.Session, j.version
	return bridge.Envelope{
		Version: bridge.Version, Type: kind,
		WindowID: j.target.WindowID, PageID: j.pageID, Session: &session,
		RequestID: j.target.RequestID, DraftVersion: &version,
	}
}

func (c *Controller) replay(active *job) {
	switch active.phase {
	case sampling, awaitingApply:
		record, ok := c.history.Get(active.target)
		if !ok {
			return
		}
		event := active.event(bridge.OptimizationState)
		event.Status, event.Snapshot = "running", record.Original
		event.Progress = active.tracker.Snapshot()
		c.queue(event, active)
		if active.phase == awaitingApply {
			c.sendApply(active)
		}
	case restorable:
		c.sendRestorable(active)
	case awaitingRestore:
		c.sendRestore(active)
	}
}

func (c *Controller) sendRestorable(active *job) {
	record, ok := c.history.Get(active.target)
	if !ok {
		return
	}
	event := active.event(bridge.OptimizationState)
	event.Status, event.ExpectedSnapshot = "restorable", record.Expected
	event.Progress = active.tracker.Snapshot()
	c.queue(event, active)
}

func (c *Controller) sendApply(active *job) {
	record, ok := c.history.Get(active.target)
	if !ok {
		return
	}
	event := active.event(bridge.DraftApply)
	event.Body, event.Snapshot, event.References = active.body, record.Original, active.references
	if _, err := bridge.EncodeHost(event); err != nil {
		key := sessionKey{active.target.WindowID, active.target.Session}
		active.tracker.Finish("failed", 0, true)
		c.finish(key, active, "failed", "无法回填 Codex 返回的优化结果", active.version)
		return
	}
	c.queue(event, active)
}

func (c *Controller) sendRestore(active *job) {
	record, ok := c.history.Get(active.target)
	if !ok {
		return
	}
	event := active.event(bridge.DraftRestore)
	event.Snapshot, event.ExpectedSnapshot = record.Original, record.Expected
	if _, err := bridge.EncodeHost(event); err != nil {
		// Both snapshots came from valid page messages. Together they can
		// exceed the bridge limit. Keep the record and send a small notice.
		active.phase = restorable
		notice := active.event(bridge.OptimizationState)
		notice.Status = "restorable"
		notice.Message = "还原消息超过传输大小限制，已保留原稿。"
		c.queue(notice, active)
		return
	}
	c.queue(event, active)
}

func (c *Controller) queue(event bridge.Envelope, active *job) {
	window := c.windows[event.WindowID]
	if window == nil || window.pageID != event.PageID {
		return
	}
	window.outbox = append(window.outbox, delivery{event, active})
	if !window.publishing {
		window.publishing = true
		go c.flush(window)
	}
}

func (c *Controller) flush(window *windowState) {
	for {
		c.mu.Lock()
		if len(window.outbox) == 0 || c.ctx.Err() != nil {
			window.outbox = nil
			window.publishing = false
			c.mu.Unlock()
			return
		}
		item := window.outbox[0]
		window.outbox[0] = delivery{}
		window.outbox = window.outbox[1:]
		current := c.current(item)
		c.mu.Unlock()
		if current {
			c.deps.Publish(item.event)
		}
	}
}

func (c *Controller) current(item delivery) bool {
	event, active := item.event, item.job
	window := c.windows[event.WindowID]
	if window == nil || window.pageID != event.PageID {
		return false
	}
	if active == nil {
		return true
	}
	if c.jobs[sessionKey{event.WindowID, *event.Session}] != active || !matches(active, event) {
		return false
	}
	switch event.Type {
	case bridge.DraftApply:
		return active.phase == awaitingApply
	case bridge.DraftRestore:
		return active.phase == awaitingRestore
	default:
		if event.Status == "running" {
			return active.phase == sampling || active.phase == awaitingApply
		}
		return active.phase == restorable
	}
}
