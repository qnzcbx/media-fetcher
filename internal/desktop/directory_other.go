//go:build !windows && !android

package desktop

import "os"

func systemDownloadDirectory() (string, error) {
	return fallbackDownloadDirectory(os.UserHomeDir)
}
