package desktop

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var errChangedBundle = errors.New("归档资源已变化或目录中存在其他文件")

// recyclePath 仅在归档目录仍准确包含本次发布的文件时允许整体回收。
func recyclePath(record DownloadRecord) (string, error) {
	if len(record.BundleResources) == 0 {
		return record.FinalPath, nil
	}
	root := filepath.Dir(record.FinalPath)
	if err := safeLocalPath(root); err != nil {
		return "", err
	}
	expected := map[string]string{filepath.Base(record.FinalPath): record.FileIdentity}
	dirs := map[string]bool{".": true}
	for rel, identity := range record.BundleResources {
		if !fs.ValidPath(rel) || rel == "." {
			return "", errChangedBundle
		}
		local := filepath.FromSlash(rel)
		if !filepath.IsLocal(local) || expected[local] != "" || strings.Contains(rel, "\\") || identity == "" {
			return "", errChangedBundle
		}
		expected[local] = identity
		for dir := filepath.Dir(local); dir != "."; dir = filepath.Dir(dir) {
			dirs[dir] = true
		}
	}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() && dirs[rel] {
			delete(dirs, rel)
			return safeLocalPath(path)
		}
		if expected[rel] == "" || safeLocalPath(path) != nil {
			return errChangedBundle
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || fileIdentity(info) != expected[rel] {
			return errChangedBundle
		}
		delete(expected, rel)
		return nil
	})
	if err != nil || len(expected) != 0 || len(dirs) != 0 {
		return "", errChangedBundle
	}
	return root, nil
}
