package fsutil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type publishReader struct {
	ctx context.Context
	io.Reader
}

func (r publishReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// PublishUnique 将已验证的源文件复制到目标目录所在卷，刷盘后以不覆盖的方式发布。
// dst 的父目录必须已存在。遇到同名文件时顺延，返回实际发布的路径，保留源文件。
func PublishUnique(ctx context.Context, src, dst string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	input, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("发布源必须是常规文件")
	}

	staged, err := os.CreateTemp(filepath.Dir(dst), ".publish-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(staged.Name())
	_, err = io.Copy(staged, publishReader{ctx, input})
	if err == nil {
		err = staged.Sync()
	}
	if err = errors.Join(err, staged.Close()); err != nil {
		return "", err
	}

	ext := filepath.Ext(dst)
	base := strings.TrimSuffix(dst, ext)
	for i := 0; i < 10000; i++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		candidate := dst
		if i > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		err := PublishFile(staged.Name(), candidate, StrategyCreateNew)
		if err == nil {
			return candidate, nil
		}
		if !errors.Is(err, ErrFileExists) {
			return "", err
		}
	}
	return "", fmt.Errorf("同名文件数量超出限制: %w", ErrFileExists)
}
