//go:build !windows

package windows

import "errors"

func Recycle(string) error {
	return errors.New("Windows Recycle Bin is unavailable")
}
