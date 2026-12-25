package prompt

import "strings"

func indexNativeBlocks(codeBlocks []string) map[string][]string {
	index := make(map[string][]string)
	seen := make(map[string]struct{})
	for _, code := range codeBlocks {
		if _, exists := seen[code]; exists {
			continue
		}
		openingLine, _, _ := strings.Cut(code, "\n")
		opening, _ := readFence(openingLine)
		if strings.HasPrefix(openingLine, "```") && opening != "" && strings.HasSuffix(code, "\n"+opening) {
			index[openingLine] = append(index[openingLine], code)
			seen[code] = struct{}{}
		}
	}
	return index
}

// Native blocks can border prose with an unmatched literal opening fence.
// Match the complete serialized block before looking for literal fences.
func countCodeBlocks(body string, nativeBlocks map[string][]string) map[string]int {
	blocks := make(map[string]int)
	start := -1
	var opening string
	for offset := 0; offset < len(body); {
		remaining := body[offset:]
		line, _, hasNewline := strings.Cut(remaining, "\n")
		lineLength := len(line)
		if hasNewline {
			line = strings.TrimSuffix(line, "\r")
			lineLength++
		}
		if native := matchNativeBlock(remaining, nativeBlocks[line]); native != "" {
			blocks[native]++
			offset += len(native)
			if strings.HasPrefix(body[offset:], "\r\n") {
				offset += 2
			} else if offset < len(body) {
				offset++
			}
			start = -1
			continue
		}
		fence, trailing := readFence(line)
		if start >= 0 && strings.HasPrefix(fence, opening) && strings.TrimSpace(trailing) == "" {
			blocks[body[start:offset+len(line)]]++
			start = -1
		} else if start < 0 && fence != "" && (fence[0] != '`' || !strings.Contains(trailing, "`")) {
			start = offset
			opening = fence
		}
		offset += lineLength
	}
	return blocks
}

func matchNativeBlock(remaining string, candidates []string) string {
	for _, code := range candidates {
		if tail, found := strings.CutPrefix(remaining, code); found && (tail == "" || strings.HasPrefix(tail, "\n") || strings.HasPrefix(tail, "\r\n")) {
			return code
		}
	}
	return ""
}

func readFence(line string) (string, string) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 || trimmed == "" || (trimmed[0] != '`' && trimmed[0] != '~') {
		return "", ""
	}
	end := 1
	for end < len(trimmed) && trimmed[end] == trimmed[0] {
		end++
	}
	if end < 3 {
		return "", ""
	}
	return trimmed[:end], trimmed[end:]
}

func sameCodeBlocks(expected, actual map[string]int) bool {
	if len(expected) != len(actual) {
		return false
	}
	for block, count := range expected {
		if actual[block] != count {
			return false
		}
	}
	return true
}
