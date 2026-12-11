package fsutil

import (
	"os"

	"golang.org/x/sys/unix"
)

func publishNoOverwrite(tempPath, finalPath string) error {
	// Android can deny hard links. Rename within the destination directory
	// to publish the complete file without replacing a concurrent download.
	err := unix.Renameat2(unix.AT_FDCWD, tempPath, unix.AT_FDCWD, finalPath, unix.RENAME_NOREPLACE)
	if err == unix.EEXIST {
		return ErrFileExists
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: tempPath, New: finalPath, Err: err}
	}
	return nil
}

func publishReplace(tempPath, finalPath string) error {
	return os.Rename(tempPath, finalPath)
}
