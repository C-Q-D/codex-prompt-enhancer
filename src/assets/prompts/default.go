package prompts

import (
	_ "embed"
	"time"
)

// DefaultVersionTime is the template revision, independent of checkout and build times.
// Advance it when publishing a new default template.
func DefaultVersionTime() time.Time { return time.Date(2026, 12, 22, 10, 14, 54, 0, time.UTC) }

const DefaultName = "默认元提示词.md"

//go:embed 默认元提示词.md
var DefaultMarkdown string
