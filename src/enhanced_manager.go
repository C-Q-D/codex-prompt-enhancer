package main

import (
	"context"
	"errors"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/jobs"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/progress"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/enhance/prompt"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

type enhancedManagement struct {
	backend manager.Backend
	open    func()
}

func (m enhancedManagement) buildPrompt(ctx context.Context, request bridge.Envelope) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	active := m.backend.ReadActivePrompt()
	if active.Error != nil {
		if active.Error.Code == manager.ErrorNoLibrary {
			// A configured library can also have no active file. In that case
			// keep the selection error and leave the manager closed.
			status := m.backend.LibraryStatus()
			if status.Error != nil {
				return "", jobs.PromptError{Message: status.Error.Message}
			}
			if status.Value == nil {
				if err := ctx.Err(); err != nil {
					return "", err
				}
				m.open()
				return "", jobs.ErrNeedsSetup
			}
		}
		return "", jobs.PromptError{Message: active.Error.Message}
	}
	if active.Value == nil {
		return "", errors.New("active prompt reader returned no document")
	}
	progress.Start(ctx, progress.AssemblePrompt)
	return prompt.Build(active.Value.Markdown, request.Body, request.References, request.CodeBlocks)
}
