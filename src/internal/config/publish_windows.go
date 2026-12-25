package config

import (
	"errors"
	"fmt"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// MoveFile publishes within the same directory and refuses to overwrite a
// selection that another process has saved while the picker was open.
func publishInitial(source, destination string) error {
	from, err := syscall.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	return syscall.MoveFile(from, to)
}

// CREATE_NEW reserves the lock name in the same directory as config.json.
// The handle denies sharing, and Windows removes the file when it is closed,
// including on process exit. An existing file is never opened or removed.
func acquireCommitLock(configPath string) (func(), error) {
	lockPath, err := windows.UTF16PtrFromString(configPath + ".lock")
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(commitLockWait)
	for {
		handle, err := windows.CreateFile(lockPath, windows.GENERIC_WRITE|windows.DELETE, 0, nil,
			windows.CREATE_NEW, windows.FILE_ATTRIBUTE_TEMPORARY|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
		if err == nil {
			return func() { _ = windows.CloseHandle(handle) }, nil
		}
		// A lock marked for deletion may report access denied until its last
		// handle closes. Retry it too, within the same deadline.
		if time.Now().After(deadline) || (!errors.Is(err, windows.ERROR_FILE_EXISTS) &&
			!errors.Is(err, windows.ERROR_ALREADY_EXISTS) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) &&
			!errors.Is(err, windows.ERROR_ACCESS_DENIED)) {
			return nil, fmt.Errorf("acquire configuration commit lock: %w", err)
		}
		time.Sleep(commitLockPoll)
	}
}
