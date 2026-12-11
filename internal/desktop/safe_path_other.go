//go:build !windows && !android

package desktop

import "errors"

func safeLocalPath(string) error { return errors.New("此平台暂不支持文件回收") }
