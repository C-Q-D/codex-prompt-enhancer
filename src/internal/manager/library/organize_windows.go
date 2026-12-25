package library

import (
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

type organizeMove struct {
	file *os.File
}

func openOrganizeMove(source *os.Root, name string, expected fs.FileInfo) (*organizeMove, error) {
	parent, err := source.Open(".")
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	nativeName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	attributes := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(parent.Fd()),
		ObjectName:    nativeName,
		Attributes:    windows.OBJ_CASE_INSENSITIVE,
	}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var handle windows.Handle
	err = windows.NtCreateFile(
		&handle, windows.SYNCHRONIZE|windows.DELETE|windows.FILE_READ_ATTRIBUTES,
		&attributes, &windows.IO_STATUS_BLOCK{}, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		windows.FILE_OPEN, windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT,
		0, 0,
	)
	if err != nil {
		return nil, organizeWindowsError(err)
	}

	file := os.NewFile(uintptr(handle), name)
	actual, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !os.SameFile(expected, actual) {
		file.Close()
		return nil, fs.ErrInvalid
	}
	return &organizeMove{file: file}, nil
}

func (m *organizeMove) Close() {
	_ = m.file.Close()
}

// Keep both ends relative to open handles, and leave ReplaceIfExists false.
// This also keeps rollback tied to the source object even after a rename.
func (m *organizeMove) Rename(destination *os.Root, name string) error {
	folder, err := destination.Open(".")
	if err != nil {
		return err
	}
	defer folder.Close()
	nativeName, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	information := struct {
		ReplaceIfExists uint32
		RootDirectory   windows.Handle
		FileNameLength  uint32
		FileName        [256]uint16
	}{
		RootDirectory:  windows.Handle(folder.Fd()),
		FileNameLength: uint32((len(nativeName) - 1) * 2),
	}
	if len(nativeName) > len(information.FileName) {
		return fs.ErrInvalid
	}
	copy(information.FileName[:], nativeName)
	err = windows.NtSetInformationFile(
		windows.Handle(m.file.Fd()), &windows.IO_STATUS_BLOCK{},
		(*byte)(unsafe.Pointer(&information)), uint32(unsafe.Sizeof(information)), windows.FileRenameInformation,
	)
	return organizeWindowsError(err)
}

func organizeWindowsError(err error) error {
	if status, ok := err.(windows.NTStatus); ok {
		err = status.Errno()
	}
	switch err {
	case windows.ERROR_SHARING_VIOLATION:
		return fs.ErrPermission
	case windows.ERROR_INVALID_NAME:
		return fs.ErrInvalid
	default:
		return err
	}
}
