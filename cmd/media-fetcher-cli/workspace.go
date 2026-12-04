package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"

	"media-fetcher/core/downloader"
)

func resumeWorkspace(args []string, out string) (string, func(bool), error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", nil, err
	}
	root := filepath.Join(cache, "media-fetcher", "cli-transfers")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", nil, err
	}
	spec, err := json.Marshal(append([]string{out}, args...))
	if err != nil {
		return "", nil, err
	}
	digest := sha256.Sum256(spec)
	id := hex.EncodeToString(digest[:])
	dir, err := downloader.WorkSubdirectory(root, id)
	if err != nil {
		return "", nil, err
	}
	parent, err := os.OpenRoot(root)
	if err != nil {
		return "", nil, err
	}
	file, err := parent.OpenFile(id+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		parent.Close()
		return "", nil, err
	}
	if err := lockResumeFile(file); err != nil {
		file.Close()
		parent.Close()
		return "", nil, err
	}
	return dir, func(success bool) {
		if success {
			// 锁文件留在任务目录之外，直到结果发布完毕都禁止同一命令并发执行。
			_ = parent.RemoveAll(id)
		}
		_ = file.Close()
		_ = parent.Close()
	}, nil
}
