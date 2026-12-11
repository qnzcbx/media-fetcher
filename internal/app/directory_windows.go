//go:build windows

package app

import "golang.org/x/sys/windows"

func systemDownloadDirectory() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Downloads, 0)
}
