//go:build !windows && !android

package app

import "errors"

func safeLocalPath(string) error { return errors.New("此平台暂不支持文件回收") }
