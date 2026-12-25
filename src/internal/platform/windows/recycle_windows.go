package windows

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fofSilent           = 0x0004
	fofNoConfirmation   = 0x0010
	fofNoConnected      = 0x2000
	fofNoErrorUI        = 0x0400
	fofWantNukeWarning  = 0x4000
	fofxRecycleOnDelete = 0x00080000
	fofxEarlyFailure    = 0x00100000
	tsfRecycle          = 0x80
	clsctxInprocServer  = 1
	eAbort              = 0x80004004
	eFail               = 0x80004005
	eNoInterface        = 0x80004002
)

var (
	recycleOle32       = windows.NewLazySystemDLL("ole32.dll")
	recycleShell32     = windows.NewLazySystemDLL("shell32.dll")
	coInitialize       = recycleOle32.NewProc("CoInitializeEx")
	coCreateInstance   = recycleOle32.NewProc("CoCreateInstance")
	createShellItem    = recycleShell32.NewProc("SHCreateItemFromParsingName")
	fileOperationCLSID = windows.GUID{Data1: 0x3ad05575, Data2: 0x8857, Data3: 0x4850, Data4: [8]byte{0x92, 0x77, 0x11, 0xb8, 0x5b, 0xdb, 0x8e, 0x09}}
	fileOperationIID   = windows.GUID{Data1: 0x947aab5f, Data2: 0x0a5c, Data3: 0x4c13, Data4: [8]byte{0xb4, 0xd6, 0x4b, 0xf7, 0x83, 0x6f, 0xc9, 0xf8}}
	shellItemIID       = windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
	progressSinkIID    = windows.GUID{Data1: 0x04b0f1a7, Data2: 0x9490, Data3: 0x44bc, Data4: [8]byte{0x96, 0xe1, 0x42, 0x96, 0xa3, 0x12, 0x52, 0xe2}}
	unknownIID         = windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

type fileOperation struct {
	vtable *struct {
		queryInterface, addRef, release                                              uintptr
		advise, unadvise, setOperationFlags                                          uintptr
		setProgressMessage, setProgressDialog, setProperties, setOwnerWindow         uintptr
		applyPropertiesToItem, applyPropertiesToItems                                uintptr
		renameItem, renameItems, moveItem, moveItems, copyItem, copyItems            uintptr
		deleteItem, deleteItems, newItem, performOperations, getAnyOperationsAborted uintptr
	}
}

type shellItem struct {
	vtable *struct {
		queryInterface, addRef, release uintptr
	}
}

// Recycle queues exactly one Shell item. The pre-delete callback rejects
// non-recycling operations, and the post-delete callback verifies the result.
func Recycle(path string) error {
	if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) {
		return errors.New("recycling requires a local file-system path")
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var volume [windows.MAX_PATH]uint16
	if err := windows.GetVolumePathName(name, &volume[0], uint32(len(volume))); err != nil {
		return err
	}
	switch windows.GetDriveType(&volume[0]) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE:
	default:
		return errors.New("the volume does not support recycling")
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := coInitialize.Call(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	if err := recycleHRESULT("CoInitializeEx", hr); err != nil {
		return err
	}
	defer windows.CoUninitialize()

	var operation *fileOperation
	hr, _, _ = coCreateInstance.Call(uintptr(unsafe.Pointer(&fileOperationCLSID)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&fileOperationIID)), uintptr(unsafe.Pointer(&operation)))
	if err := recycleHRESULT("CoCreateInstance", hr); err != nil {
		return err
	}
	sink := &recycleProgress{vtable: &recycleProgressVtable, refs: 1}
	var pin runtime.Pinner
	pin.Pin(sink)
	defer pin.Unpin()
	defer syscall.SyscallN(operation.vtable.release, uintptr(unsafe.Pointer(operation)))

	// NO_ERROR_UI with EARLY_FAILURE stops failures. WANTNUKEWARNING
	// preserves the Shell safeguard for permanent deletes.
	flags := fofSilent | fofNoConfirmation | fofNoConnected | fofNoErrorUI |
		fofWantNukeWarning | fofxRecycleOnDelete | fofxEarlyFailure
	hr, _, _ = syscall.SyscallN(operation.vtable.setOperationFlags, uintptr(unsafe.Pointer(operation)), uintptr(flags))
	if err := recycleHRESULT("IFileOperation.SetOperationFlags", hr); err != nil {
		return err
	}

	var item *shellItem
	hr, _, _ = createShellItem.Call(uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&shellItemIID)), uintptr(unsafe.Pointer(&item)))
	if err := recycleHRESULT("SHCreateItemFromParsingName", hr); err != nil {
		return err
	}
	defer syscall.SyscallN(item.vtable.release, uintptr(unsafe.Pointer(item)))
	hr, _, _ = syscall.SyscallN(operation.vtable.deleteItem, uintptr(unsafe.Pointer(operation)),
		uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(sink)))
	if err := recycleHRESULT("IFileOperation.DeleteItem", hr); err != nil {
		return err
	}

	performed, _, _ := syscall.SyscallN(operation.vtable.performOperations, uintptr(unsafe.Pointer(operation)))
	var aborted int32
	hr, _, _ = syscall.SyscallN(operation.vtable.getAnyOperationsAborted, uintptr(unsafe.Pointer(operation)), uintptr(unsafe.Pointer(&aborted)))
	if sink.rejected {
		return errors.New("the Shell did not allow this item to be recycled")
	}
	if sink.finished && int32(sink.result) < 0 {
		return recycleHRESULT("IFileOperationProgressSink.PostDeleteItem", uintptr(sink.result))
	}
	if err := recycleHRESULT("IFileOperation.PerformOperations", performed); err != nil {
		return err
	}
	if err := recycleHRESULT("IFileOperation.GetAnyOperationsAborted", hr); err != nil {
		return err
	}
	if aborted != 0 || !sink.recycled {
		return errors.New("the Shell did not complete recycling")
	}
	return nil
}

func recycleHRESULT(method string, hr uintptr) error {
	switch uint32(hr) {
	case 0x80270000, 0x800704c7: // COPYENGINE_E_USER_CANCELLED, HRESULT_FROM_WIN32(ERROR_CANCELLED)
		return fmt.Errorf("%s: %w", method, ErrRecycleCancelled)
	default:
		if int32(hr) < 0 {
			return fmt.Errorf("%s: HRESULT 0x%08x", method, uint32(hr))
		}
		return nil
	}
}

type recycleProgress struct {
	vtable   *[19]uintptr
	refs     uint32
	result   uint32
	rejected bool
	finished bool
	recycled bool
}

// IFileOperationProgressSink vtable, in the order defined by ShObjIdl_core.h.
// DeleteItem uses one sink for one item, on the operation's COM apartment.
var recycleProgressVtable = [19]uintptr{
	syscall.NewCallback(func(sink *recycleProgress, iid *windows.GUID, object **recycleProgress) uintptr {
		*object = nil
		if *iid != unknownIID && *iid != progressSinkIID {
			return eNoInterface
		}
		*object = sink
		sink.refs++
		return 0
	}),
	syscall.NewCallback(func(sink *recycleProgress) uintptr { sink.refs++; return uintptr(sink.refs) }),
	syscall.NewCallback(func(sink *recycleProgress) uintptr { sink.refs--; return uintptr(sink.refs) }),
	syscall.NewCallback(func(this uintptr) uintptr { return 0 }),                                           // StartOperations
	syscall.NewCallback(func(this, result uintptr) uintptr { return 0 }),                                   // FinishOperations
	syscall.NewCallback(func(this, flags, item, name uintptr) uintptr { return eFail }),                    // PreRenameItem
	syscall.NewCallback(func(this, flags, item, name, hr, created uintptr) uintptr { return eFail }),       // PostRenameItem
	syscall.NewCallback(func(this, flags, item, dest, name uintptr) uintptr { return eFail }),              // PreMoveItem
	syscall.NewCallback(func(this, flags, item, dest, name, hr, created uintptr) uintptr { return eFail }), // PostMoveItem
	syscall.NewCallback(func(this, flags, item, dest, name uintptr) uintptr { return eFail }),              // PreCopyItem
	syscall.NewCallback(func(this, flags, item, dest, name, hr, created uintptr) uintptr { return eFail }), // PostCopyItem
	syscall.NewCallback(func(sink *recycleProgress, flags, item uintptr) uintptr { // PreDeleteItem
		if flags&tsfRecycle == 0 {
			sink.rejected = true
			return eAbort
		}
		return 0
	}),
	syscall.NewCallback(func(sink *recycleProgress, flags, item, hr, created uintptr) uintptr { // PostDeleteItem
		sink.finished = true
		sink.result = uint32(hr)
		sink.recycled = int32(hr) >= 0 && created != 0
		return 0
	}),
	syscall.NewCallback(func(this, flags, dest, name uintptr) uintptr { return eFail }),                               // PreNewItem
	syscall.NewCallback(func(this, flags, dest, name, template, attrs, hr, created uintptr) uintptr { return eFail }), // PostNewItem
	syscall.NewCallback(func(this, total, done uintptr) uintptr { return 0 }),                                         // UpdateProgress
	syscall.NewCallback(func(this uintptr) uintptr { return 0 }),                                                      // ResetTimer
	syscall.NewCallback(func(this uintptr) uintptr { return 0 }),                                                      // PauseTimer
	syscall.NewCallback(func(this uintptr) uintptr { return 0 }),                                                      // ResumeTimer
}
