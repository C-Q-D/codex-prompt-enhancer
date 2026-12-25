package prompt

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
)

const (
	namespacePattern = `【优化[1-9][0-9]*-`
	markerPattern    = `(` + namespacePattern + `)(文件|技能)[1-9][0-9]*】`
)

var (
	referenceMarkerPattern = regexp.MustCompile(`^` + markerPattern + `$`)
	referenceMarkerTokens  = regexp.MustCompile(markerPattern)
	markerNamespace        = regexp.MustCompile(namespacePattern)
)

type referenceMarkers struct {
	prefix   string
	expected map[string]struct{}
}

// Only an occurrence already present in the draft may appear as a literal
// marker outside the current namespace. Literals remain editable prose.
func (markers referenceMarkers) hasNoNewLiteralMarkers(body, result string) bool {
	literals := make(map[string]int)
	for _, marker := range referenceMarkerTokens.FindAllString(body, -1) {
		if !strings.HasPrefix(marker, markers.prefix) {
			literals[marker]++
		}
	}
	for _, marker := range referenceMarkerTokens.FindAllString(result, -1) {
		if strings.HasPrefix(marker, markers.prefix) {
			continue
		}
		if literals[marker] == 0 {
			return false
		}
		literals[marker]--
	}
	return true
}

func draftMarkers(text string, references []bridge.Reference) (referenceMarkers, bool) {
	markers := referenceMarkers{expected: make(map[string]struct{}, len(references))}
	for _, reference := range references {
		parts := referenceMarkerPattern.FindStringSubmatch(reference.Marker)
		if parts == nil || strings.TrimSpace(reference.Path) == "" || strings.ContainsAny(reference.Path, "\r\n\x00") {
			return referenceMarkers{}, false
		}
		if !((reference.Kind == "file" && parts[2] == "文件") || (reference.Kind == "skill" && parts[2] == "技能")) {
			return referenceMarkers{}, false
		}
		prefix := parts[1]
		if markers.prefix != "" && markers.prefix != prefix {
			return referenceMarkers{}, false
		}
		if _, duplicate := markers.expected[reference.Marker]; duplicate {
			return referenceMarkers{}, false
		}
		markers.prefix = prefix
		markers.expected[reference.Marker] = struct{}{}
	}
	if markers.prefix == "" {
		used := make(map[string]struct{})
		for _, prefix := range markerNamespace.FindAllString(text, -1) {
			used[prefix] = struct{}{}
		}
		for ordinal := 1; ; ordinal++ {
			prefix := "【优化" + strconv.Itoa(ordinal) + "-"
			if _, exists := used[prefix]; !exists {
				markers.prefix = prefix
				break
			}
		}
	}
	return markers, true
}

func (markers referenceMarkers) presentExactlyOnce(text string) bool {
	seen := make(map[string]struct{}, len(markers.expected))
	for {
		_, afterPrefix, found := strings.Cut(text, markers.prefix)
		if !found {
			return len(seen) == len(markers.expected)
		}
		suffix, remaining, closed := strings.Cut(afterPrefix, "】")
		if !closed {
			return false
		}
		marker := markers.prefix + suffix + "】"
		if _, expected := markers.expected[marker]; !expected {
			return false
		}
		if _, duplicate := seen[marker]; duplicate {
			return false
		}
		seen[marker] = struct{}{}
		text = remaining
	}
}
