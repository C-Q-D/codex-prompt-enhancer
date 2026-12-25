package jobs

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/progress"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/sample"
)

func (c *Controller) run(ctx context.Context, key sessionKey, active *job, input bridge.Envelope) {
	defer active.cancel()
	if ctx.Err() != nil {
		c.complete(ctx, key, active, "", ctx.Err(), "")
		return
	}

	active.tracker.Start(progress.ReadPrompt)
	prompt, err := c.deps.BuildPrompt(ctx, input)
	if err != nil {
		message := userMessage(err, "无法读取当前元提示词或准备优化请求")
		c.complete(ctx, key, active, "", err, message)
		return
	}
	request := sample.Request{Prompt: prompt}
	if key.session.Kind == "thread" && ctx.Err() == nil {
		active.tracker.Start(progress.ConnectThread)
		request.ThreadID = key.session.ID
		request.ExpectedTurnID, request.AllowInProgressTurn, err = c.deps.ResolveThread(ctx, request.ThreadID)
		if err != nil {
			c.complete(ctx, key, active, "", err, "无法读取当前 Codex 会话")
			return
		}
		if request.ExpectedTurnID == "" {
			c.complete(ctx, key, active, "", errors.New("existing thread has no turn to sample"), "当前 Codex 会话没有可用轮次，已保留草稿")
			return
		}
	}
	if ctx.Err() != nil {
		c.complete(ctx, key, active, "", ctx.Err(), "")
		return
	}
	if request.ThreadID != "" {
		active.tracker.Start(progress.ConnectSampler)
	} else {
		active.tracker.Start(progress.ConnectTemporary)
	}
	result, err := c.deps.Sample(ctx, request)
	if err != nil {
		c.complete(ctx, key, active, "", err, "Codex 优化请求失败")
		return
	}
	if request.ThreadID != "" {
		active.tracker.Start(progress.ValidateThread)
	} else {
		active.tracker.Start(progress.ValidateTemporary)
	}
	if strings.TrimSpace(result) == "" {
		c.complete(ctx, key, active, "", errors.New("empty result"), "Codex 返回了空结果")
		return
	}
	if c.deps.ValidateResult != nil && ctx.Err() == nil {
		if err := c.deps.ValidateResult(result, input); err != nil {
			message := userMessage(err, "优化结果未完整保留引用或代码，已保留原稿")
			c.complete(ctx, key, active, "", err, message)
			return
		}
	}
	c.complete(ctx, key, active, result, nil, "")
}

func userMessage(err error, fallback string) string {
	var detail interface{ UserMessage() string }
	if errors.As(err, &detail) {
		text := strings.TrimSpace(detail.UserMessage())
		if text != "" && utf8.RuneCountInString(text) <= 1024 {
			return text
		}
	}
	return fallback
}

func (c *Controller) complete(ctx context.Context, key sessionKey, active *job, result string, err error, message string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.jobs[key] != active || c.ctx.Err() != nil {
		return
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		c.finish(key, active, "failed", "优化请求超时", active.version)
	case errors.Is(err, ErrNeedsSetup):
		c.finish(key, active, "idle", "", active.version)
	case err != nil:
		c.finish(key, active, "failed", message, active.version)
	default:
		if key.session.Kind == "thread" {
			active.tracker.Start(progress.WriteThread)
		} else {
			active.tracker.Start(progress.WriteTemporary)
		}
		active.phase, active.body = awaitingApply, result
		if window := c.windows[key.windowID]; window != nil && window.pageID == active.pageID {
			c.sendApply(active)
		} else {
			active.tracker.Wait()
		}
	}
}

// RPC is implemented by the initialized Codex App Server client. This
// read-only resolver can share a connection independently of sample cancellation.
type RPC interface {
	Call(context.Context, string, any, any) error
}

func ThreadResolver(rpc RPC) func(context.Context, string) (string, bool, error) {
	return func(ctx context.Context, id string) (string, bool, error) {
		params := struct {
			ThreadID     string `json:"threadId"`
			IncludeTurns bool   `json:"includeTurns"`
		}{id, true}
		var response struct {
			Thread struct {
				ID    string `json:"id"`
				Turns []struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"turns"`
			} `json:"thread"`
		}
		if err := rpc.Call(ctx, "thread/read", params, &response); err != nil {
			return "", false, err
		}
		if id == "" || response.Thread.ID != id {
			return "", false, errors.New("thread/read returned an unexpected thread")
		}
		turns := response.Thread.Turns
		if turns == nil {
			return "", false, errors.New("thread/read did not return a turns array")
		}
		if len(turns) == 0 {
			return "", false, nil
		}
		latest := turns[len(turns)-1]
		if latest.ID == "" {
			return "", false, errors.New("thread/read did not return a turn ID")
		}
		switch latest.Status {
		case "inProgress":
			return latest.ID, true, nil
		case "completed", "interrupted", "failed":
			return latest.ID, false, nil
		default:
			return "", false, errors.New("thread/read returned an unknown turn status")
		}
	}
}
