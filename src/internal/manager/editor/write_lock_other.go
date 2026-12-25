//go:build !windows

package editor

import "os"

// Windows is the desktop target. Other builds retain the revision recheck.
func lockPromptWrites(_ *os.File) (func(), error) {
	return func() {}, nil
}
