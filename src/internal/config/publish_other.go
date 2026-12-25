//go:build !windows

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func publishInitial(source, destination string) error {
	if err := os.Link(source, destination); err != nil {
		return err
	}
	_ = os.Remove(source)
	return nil
}

// The open program directory is a shared lock target on Unix. Closing its
// descriptor releases the lock even when the process terminates unexpectedly.
func acquireCommitLock(configPath string) (func(), error) {
	directory, err := os.Open(filepath.Dir(configPath))
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(commitLockWait)
	for {
		err = syscall.Flock(int(directory.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = directory.Close() }, nil
		}
		if time.Now().After(deadline) || (!errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR)) {
			_ = directory.Close()
			return nil, fmt.Errorf("acquire configuration commit lock: %w", err)
		}
		time.Sleep(commitLockPoll)
	}
}
