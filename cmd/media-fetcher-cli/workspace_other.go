//go:build !windows && !unix

package main

import (
	"errors"
	"os"
)

func lockResumeFile(_ *os.File) error { return errors.New("当前平台无可用的续传目录锁") }
