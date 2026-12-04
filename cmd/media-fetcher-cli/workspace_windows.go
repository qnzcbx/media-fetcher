package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func lockResumeFile(file *os.File) error {
	var overlap windows.Overlapped
	err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &overlap)
	if err != nil {
		return fmt.Errorf("同一续传命令已在执行: %w", err)
	}
	return nil
}
