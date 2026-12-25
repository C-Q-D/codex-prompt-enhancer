package editor

import (
	"os"
	"runtime"

	"golang.org/x/sys/windows"
)

const fileSupportsPosixUnlinkRename = 0x00000400

var reopenFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReOpenFile")

// Reopen the rooted handle instead of resolving its name again. Delete sharing
// lets the editor replace the directory entry without blocking existing readers.
func lockPromptWrites(file *os.File) (func(), error) {
	if !supportsOpenReplacement(file) {
		return func() {}, nil
	}
	handle, _, callErr := reopenFile.Call(
		file.Fd(),
		uintptr(windows.GENERIC_READ),
		uintptr(windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE),
		0,
	)
	runtime.KeepAlive(file)
	if windows.Handle(handle) == windows.InvalidHandle {
		if callErr == windows.ERROR_SHARING_VIOLATION {
			return nil, errConflict
		}
		return nil, callErr
	}
	return func() { _ = windows.CloseHandle(windows.Handle(handle)) }, nil
}

func supportsOpenReplacement(file *os.File) bool {
	var flags uint32
	err := windows.GetVolumeInformationByHandle(windows.Handle(file.Fd()), nil, 0, nil, nil, &flags, nil, 0)
	runtime.KeepAlive(file)
	return err == nil && flags&fileSupportsPosixUnlinkRename != 0
}
