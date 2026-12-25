package sample

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/appserver"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/progress"
)

const (
	sampleRequestID = "prompt-enhancer-sample"
	sampleTimeout   = 2 * time.Minute
	setupTimeout    = 10 * time.Second
	cleanupTimeout  = 3 * time.Second
)

// Request carries the source thread and turn captured when optimization starts.
// A new conversation has neither a thread ID nor a turn ID.
type Request struct {
	ThreadID            string `json:"threadId"`
	ExpectedTurnID      string `json:"expectedTurnId"`
	AllowInProgressTurn bool   `json:"allowInProgressTurn,omitempty"`
	Prompt              string `json:"prompt"`
}

type connection interface {
	Call(ctx context.Context, method string, params, result any) error
	CallWithID(ctx context.Context, id string, method string, params, result any) error
	NextNotification(ctx context.Context) (appserver.Notification, error)
	Close() error
}

type Sampler struct {
	dial func(context.Context) (connection, error)
}

func New(server *appserver.Server) *Sampler {
	return &Sampler{dial: func(ctx context.Context) (connection, error) {
		return server.Dial(ctx)
	}}
}

func (s *Sampler) Sample(ctx context.Context, request Request) (string, error) {
	if strings.TrimSpace(request.Prompt) == "" {
		return "", errors.New("优化提示词为空")
	}
	if request.ExpectedTurnID == "" && request.AllowInProgressTurn {
		return "", errors.New("执行中采样需要当前轮次 ID")
	}
	if request.ExpectedTurnID != "" && request.ThreadID == "" {
		return "", errors.New("已有会话采样需要会话 ID")
	}
	if request.ThreadID != "" && request.ExpectedTurnID == "" {
		return "", errors.New("已有会话缺少可用轮次，无法优化草稿")
	}

	ctx, cancel := context.WithTimeout(ctx, sampleTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	conn, err := s.dial(ctx)
	if err != nil {
		return "", fmt.Errorf("连接 Codex App Server: %w", err)
	}
	defer conn.Close()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if request.ExpectedTurnID == "" {
		progress.Start(ctx, progress.MakeDirectory)
		return sampleTemporary(ctx, conn, request.Prompt)
	}
	progress.Start(ctx, progress.SampleThread)
	return sampleExisting(ctx, conn, request)
}

func sampleExisting(ctx context.Context, conn connection, request Request) (string, error) {
	// Shared server events may arrive while the sample RPC is waiting. Drain them
	// through cleanup so their queue cannot close the dedicated sample connection.
	drainCtx, stopDrain := context.WithCancel(context.WithoutCancel(ctx))
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for {
			if _, err := conn.NextNotification(drainCtx); err != nil {
				return
			}
		}
	}()
	defer func() {
		stopDrain()
		<-drained
	}()

	var response struct {
		SourceTurnID string `json:"sourceTurnId"`
		Text         string `json:"text"`
	}
	// Each optimization has its own connection. The server scopes request IDs to it.
	err := conn.CallWithID(ctx, sampleRequestID, "thread/sample", request, &response)
	if cause := ctx.Err(); cause != nil {
		params := sampleCancelParams{RequestID: sampleRequestID}
		return "", errors.Join(cause, cleanupCall(ctx, conn, "thread/sample/cancel", params))
	}
	if err != nil {
		return "", existingSampleError(err)
	}
	if response.SourceTurnID != request.ExpectedTurnID {
		return "", errors.New("采样返回的轮次与请求不一致")
	}
	return outputText(response.Text)
}

func existingSampleError(err error) error {
	var rpcErr *appserver.RPCError
	if errors.As(err, &rpcErr) {
		switch rpcErr.Message {
		case "thread/sample requires a loaded source":
			return fmt.Errorf("当前 Codex 会话已卸载: %w", err)
		case "sample source turn must be the latest turn", "sample source turn must be the latest finished turn":
			return fmt.Errorf("当前 Codex 会话轮次已变化: %w", err)
		case "sample timed out":
			return fmt.Errorf("会话采样超时: %w", err)
		}
	}
	return fmt.Errorf("会话采样失败: %w", err)
}

type sampleCancelParams struct {
	RequestID string `json:"requestId"`
}

func cleanupCall(ctx context.Context, conn connection, method string, params any) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	if err := conn.Call(cleanupCtx, method, params, nil); err != nil {
		return fmt.Errorf("%s 清理失败: %w", method, err)
	}
	return nil
}

func outputText(text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", errors.New("Codex 未返回可用的优化文本")
	}
	return text, nil
}
