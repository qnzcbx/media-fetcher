//go:build windows

package fsutil

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

func isUnsafeLinkOrSpecial(info os.FileInfo) bool {
	if info == nil {
		return true
	}
	mode := info.Mode()
	if mode&(os.ModeSymlink|os.ModeDevice|os.ModeNamedPipe|os.ModeSocket|os.ModeCharDevice|os.ModeIrregular) != 0 {
		return true
	}
	switch sys := info.Sys().(type) {
	case *syscall.Win32FileAttributeData:
		if sys != nil && sys.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return true
		}
	case *windows.Win32FileAttributeData:
		if sys != nil && sys.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return true
		}
	}
	return false
}
