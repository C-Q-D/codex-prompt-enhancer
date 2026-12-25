package library

import (
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

type migrationEntry struct {
	relative string
	isDir    bool
}

func migrationEntries(root *os.Root, verifyTarget bool) ([]migrationEntry, error) {
	var entries []migrationEntry
	err := fs.WalkDir(root.FS(), ".", func(relative string, entry fs.DirEntry, err error) error {
		if err != nil || relative == "." {
			return err
		}
		if entry.IsDir() && entry.Type()&fs.ModeIrregular == 0 ||
			entry.Type().IsRegular() && strings.EqualFold(path.Ext(relative), ".md") {
			entries = append(entries, migrationEntry{relative: relative, isDir: entry.IsDir()})
			return nil
		}
		if verifyTarget {
			return errMigrationMismatch
		}
		// Match the library browser: skip non-Markdown files and do not
		// traverse symbolic links or irregular Windows directories.
		if entry.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	return entries, err
}

func copyMigrationEntries(source, target *os.Root, entries []migrationEntry) (wrote bool, err error) {
	for _, entry := range entries {
		name, err := filepath.Localize(entry.relative)
		if err != nil {
			return wrote, err
		}
		if entry.isDir {
			if err := target.Mkdir(name, 0777); err != nil {
				return wrote, err
			}
			wrote = true
			continue
		}
		created, err := copyMigrationFile(source, target, name)
		wrote = wrote || created
		if err != nil {
			return wrote, err
		}
	}
	return wrote, nil
}

func copyMigrationFile(source, target *os.Root, name string) (bool, error) {
	input, err := openMigrationFile(source, name)
	if err != nil {
		return false, err
	}
	defer input.Close()
	output, err := target.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
	if err != nil {
		return false, err
	}
	_, err = io.Copy(output, input)
	if err == nil {
		err = output.Sync()
	}
	return true, errors.Join(err, output.Close())
}

func openMigrationFile(root *os.Root, name string) (*os.File, error) {
	if err := readablePrompt(root, name); err != nil {
		return nil, err
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fs.ErrInvalid
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func verifyMigration(source, target *os.Root, expected []migrationEntry) error {
	for _, root := range []*os.Root{source, target} {
		entries, err := migrationEntries(root, root == target)
		if err != nil {
			return err
		}
		if !slices.Equal(entries, expected) {
			return errMigrationMismatch
		}
		// Confirm the path that will be used after switching still names
		// the directory represented by the open handle.
		handleInfo, err := root.Stat(".")
		if err != nil {
			return err
		}
		pathInfo, err := os.Stat(root.Name())
		if err != nil {
			return err
		}
		if !os.SameFile(handleInfo, pathInfo) {
			return errMigrationMismatch
		}
	}
	for _, entry := range expected {
		if entry.isDir {
			continue
		}
		name, err := filepath.Localize(entry.relative)
		if err != nil {
			return err
		}
		sourceDigest, err := migrationDigest(source, name)
		if err != nil {
			return err
		}
		targetDigest, err := migrationDigest(target, name)
		if err != nil {
			return err
		}
		if sourceDigest != targetDigest {
			return &fs.PathError{Op: "verify migration", Path: entry.relative, Err: errMigrationMismatch}
		}
	}
	return nil
}

func migrationDigest(root *os.Root, name string) ([sha256.Size]byte, error) {
	file, err := openMigrationFile(root, name)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return [sha256.Size]byte{}, err
	}
	var digest [sha256.Size]byte
	sum.Sum(digest[:0])
	return digest, nil
}
