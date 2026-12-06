//go:build !windows

package fsutil

import "os"

func isUnsafeLinkOrSpecial(info os.FileInfo) bool {
	if info == nil {
		return true
	}
	return info.Mode()&(os.ModeSymlink|os.ModeDevice|os.ModeNamedPipe|os.ModeSocket|os.ModeCharDevice|os.ModeIrregular) != 0
}
