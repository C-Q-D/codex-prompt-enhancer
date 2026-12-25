//go:build !windows

package library

import (
	"errors"
	"io/fs"
	"os"
)

type organizeMove struct{}

func openOrganizeMove(*os.Root, string, fs.FileInfo) (*organizeMove, error) {
	return nil, errors.ErrUnsupported
}

func (*organizeMove) Close() {}

func (*organizeMove) Rename(*os.Root, string) error {
	return errors.ErrUnsupported
}
