package launcher

import (
	"encoding/binary"
	"errors"
	"os"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	openFileMapping     = kernel32.NewProc("OpenFileMappingW")
	allowSetForeground  = user32.NewProc("AllowSetForegroundWindow")
	getWindowPID        = user32.NewProc("GetWindowThreadProcessId")
	isWindowVisible     = user32.NewProc("IsWindowVisible")
	getWindowTextLength = user32.NewProc("GetWindowTextLengthW")
	isIconic            = user32.NewProc("IsIconic")
	showWindowAsync     = user32.NewProc("ShowWindowAsync")
	setForeground       = user32.NewProc("SetForegroundWindow")
	getForeground       = user32.NewProc("GetForegroundWindow")
	flashWindow         = user32.NewProc("FlashWindow")
)

const activationName = "CodexPromptEnhancer.Activate.v1"

func claimInstance() (*activation, error) {
	return claimNamedInstance(activationName)
}

func claimNamedInstance(name string) (*activation, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sid := user.User.Sid.String()
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;GA;;;" + sid + ")")
	if err != nil {
		return nil, err
	}
	security := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: descriptor,
	}
	prefix := "Local\\" + name + "." + sid
	eventName, err := windows.UTF16PtrFromString(prefix)
	if err != nil {
		return nil, err
	}
	pidName, err := windows.UTF16PtrFromString(prefix + ".pid")
	if err != nil {
		return nil, err
	}
	event, err := windows.CreateEvent(&security, 0, 0, eventName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		defer windows.CloseHandle(event)
		if pid := loadPrimaryPID(pidName); pid != 0 && pid != ^uint32(0) {
			allowSetForeground.Call(uintptr(pid))
		}
		return nil, windows.SetEvent(event)
	}
	if err != nil {
		return nil, err
	}

	pidMap, err := windows.CreateFileMapping(windows.InvalidHandle, &security, windows.PAGE_READWRITE, 0, 4, pidName)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(event)
		return nil, err
	}
	if err := setPrimaryPID(pidMap, uint32(os.Getpid())); err != nil {
		windows.CloseHandle(pidMap)
		windows.CloseHandle(event)
		return nil, err
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(pidMap)
		windows.CloseHandle(event)
		return nil, err
	}
	requests := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			fired, err := windows.WaitForMultipleObjects([]windows.Handle{stop, event}, false, windows.INFINITE)
			if err != nil || fired != windows.WAIT_OBJECT_0+1 {
				return
			}
			select {
			case requests <- struct{}{}:
			default:
			}
		}
	}()
	return &activation{
		requests: requests,
		close: func() {
			_ = windows.SetEvent(stop)
			<-done
			_ = windows.CloseHandle(stop)
			_ = windows.CloseHandle(pidMap)
			_ = windows.CloseHandle(event)
		},
	}, nil
}

func setPrimaryPID(handle windows.Handle, pid uint32) error {
	pointer, err := windows.MapViewOfFile(handle, windows.FILE_MAP_WRITE, 0, 0, 4)
	if err != nil {
		return err
	}
	defer windows.UnmapViewOfFile(pointer)
	var encoded [4]byte
	binary.LittleEndian.PutUint32(encoded[:], pid)
	return windows.WriteProcessMemory(windows.CurrentProcess(), pointer, &encoded[0], 4, nil)
}

func loadPrimaryPID(name *uint16) uint32 {
	handle, _, _ := openFileMapping.Call(windows.FILE_MAP_READ, 0, uintptr(unsafe.Pointer(name)))
	runtime.KeepAlive(name)
	if handle == 0 {
		return 0
	}
	defer windows.CloseHandle(windows.Handle(handle))
	pointer, err := windows.MapViewOfFile(windows.Handle(handle), windows.FILE_MAP_READ, 0, 0, 4)
	if err != nil {
		return 0
	}
	defer windows.UnmapViewOfFile(pointer)
	var encoded [4]byte
	if err := windows.ReadProcessMemory(windows.CurrentProcess(), pointer, &encoded[0], 4, nil); err != nil {
		return 0
	}
	return binary.LittleEndian.Uint32(encoded[:])
}

var windowSearch struct {
	sync.Mutex
	pid    uint32
	handle windows.HWND
}

var findWindowForPID = windows.NewCallback(func(hwnd windows.HWND, _ uintptr) uintptr {
	var pid uint32
	getWindowPID.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&pid)))
	if pid != windowSearch.pid {
		return 1
	}
	visible, _, _ := isWindowVisible.Call(uintptr(hwnd))
	titleLength, _, _ := getWindowTextLength.Call(uintptr(hwnd))
	if visible == 0 || titleLength == 0 {
		return 1
	}
	windowSearch.handle = hwnd
	return 0
})

func activateWindow(pid uint32, lastAttempt bool) bool {
	windowSearch.Lock()
	windowSearch.pid = pid
	windowSearch.handle = 0
	// EnumWindows stops early when the callback returns false for a match.
	_ = windows.EnumWindows(findWindowForPID, nil)
	hwnd := uintptr(windowSearch.handle)
	windowSearch.Unlock()
	if hwnd == 0 {
		return false
	}
	const swRestore = 9
	return tryWindowActivation(windowActivation{
		minimized: func() bool {
			iconic, _, _ := isIconic.Call(hwnd)
			return iconic != 0
		},
		restore: func() { showWindowAsync.Call(hwnd, swRestore) },
		foreground: func() bool {
			active, _, _ := getForeground.Call()
			return active == hwnd
		},
		activate: func() { setForeground.Call(hwnd) },
		flash:    func() { flashWindow.Call(hwnd, 1) },
	}, lastAttempt)
}

type windowActivation struct {
	minimized  func() bool
	restore    func()
	foreground func() bool
	activate   func()
	flash      func()
}

func tryWindowActivation(window windowActivation, lastAttempt bool) bool {
	if window.minimized() {
		// ShowWindowAsync returns before the other process restores its window.
		window.restore()
	} else {
		if window.foreground() {
			return true
		}
		window.activate()
		if window.foreground() {
			return true
		}
	}
	if lastAttempt {
		window.flash()
	}
	return false
}
