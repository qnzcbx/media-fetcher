//go:build !windows

package fsutil

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

// AvailableDiskBytes 返回目标路径所在文件系统对当前用户可用的磁盘字节数。
func AvailableDiskBytes(dir string) (uint64, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return 0, err
	}
	var st unix.Statfs_t
	if err := unix.Statfs(abs, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}
