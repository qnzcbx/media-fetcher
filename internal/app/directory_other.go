//go:build !windows && !android

package app

import "os"

func systemDownloadDirectory() (string, error) {
	return fallbackDownloadDirectory(os.UserHomeDir)
}
