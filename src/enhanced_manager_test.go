package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/jobs"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

type enhancementTestLibrary struct {
	manager.Backend
	status manager.Result[manager.LibraryState]
	active manager.Result[manager.PromptDocument]
}

func (m *enhancementTestLibrary) LibraryStatus() manager.Result[manager.LibraryState] {
	return m.status
}

func (m *enhancementTestLibrary) ReadActivePrompt() manager.Result[manager.PromptDocument] {
	return m.active
}

func TestEnhancementReadsCurrentPromptAndOpensOnlyForFirstUse(t *testing.T) {
	backend := &enhancementTestLibrary{
		active: manager.Result[manager.PromptDocument]{Error: &manager.Failure{
			Code: manager.ErrorNoLibrary, Message: "请先选择提示词库。",
		}},
	}
	opened := 0
	management := enhancedManagement{backend: backend, open: func() { opened++ }}
	ctx := context.Background()
	request := bridge.Envelope{Body: "整理现有任务说明"}
	if _, err := management.buildPrompt(ctx, request); !errors.Is(err, jobs.ErrNeedsSetup) || opened != 1 {
		t.Fatalf("uninitialized library returned %v and opened manager %d times", err, opened)
	}

	backend.status.Value = &manager.LibraryState{LibraryID: "test-library"}
	for _, failure := range []manager.Failure{
		{Code: manager.ErrorNoLibrary, Message: "尚未启用元提示词。"},
		{Code: manager.ErrorNotFound, Message: "当前元提示词已失效，请重新选择。"},
	} {
		backend.active.Error = &failure
		var promptErr jobs.PromptError
		if _, err := management.buildPrompt(ctx, request); !errors.As(err, &promptErr) || promptErr.Message != failure.Message || opened != 1 {
			t.Fatalf("configured library returned %v and opened manager %d times", err, opened)
		}
	}

	backend.active.Error = nil
	backend.active.Value = &manager.PromptDocument{Markdown: "第一个规则"}
	first, err := management.buildPrompt(ctx, request)
	if err != nil || !strings.Contains(first, "第一个规则") {
		t.Fatalf("first request did not use the active prompt: %v", err)
	}
	backend.active.Value = &manager.PromptDocument{Markdown: "更新后的规则"}
	second, err := management.buildPrompt(ctx, request)
	if err != nil || !strings.Contains(second, "更新后的规则") || strings.Contains(second, "第一个规则") || opened != 1 {
		t.Fatalf("next request did not use the updated active prompt: %v", err)
	}
}
