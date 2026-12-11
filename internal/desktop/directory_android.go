package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func systemDownloadDirectory() (string, error) {
	path, err := fallbackDownloadDirectory(os.UserHomeDir)
	if err != nil {
		return "", err
	}
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if err := safeLocalPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("应用私有下载位置不是文件夹")
	}
	return path, nil
}

// MyGo sets HOME to the application's filesDir. Only the system-provided
// prefix may contain aliases such as /data/data; descendants must be local.
func safeLocalPath(path string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(home, path)
	if err != nil || !filepath.IsAbs(path) || path != filepath.Clean(path) || !filepath.IsLocal(rel) || rel == "." {
		return errors.New("文件必须位于应用私有目录")
	}
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		home = filepath.Join(home, name)
		info, err := os.Lstat(home)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("应用私有目录内不可使用符号链接")
		}
	}
	return nil
}
