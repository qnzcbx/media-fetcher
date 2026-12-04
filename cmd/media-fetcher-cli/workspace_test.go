//go:build windows || unix

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResumeWorkspaceIsExclusiveAndKeepsInterruptedData(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	args := []string{"-resume", "https://www.youtube.com/watch?v=jNQXAC9IVRw"}
	out := t.TempDir()
	dir, closeWorkspace, err := resumeWorkspace(args, out)
	if err != nil {
		t.Fatal(err)
	}
	if _, closeCollision, err := resumeWorkspace(args, out); err == nil {
		closeCollision(false)
		closeWorkspace(false)
		t.Fatal("同一工作目录出现第二个写入者")
	}
	datum := filepath.Join(dir, "piece")
	if err := os.WriteFile(datum, []byte("断点"), 0600); err != nil {
		closeWorkspace(false)
		t.Fatal(err)
	}
	closeWorkspace(false)
	reopened, finish, err := resumeWorkspace(args, out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(datum); reopened != dir || err != nil {
		finish(false)
		t.Fatalf("续传工作目录未保留: %s, %v", reopened, err)
	}
	finish(true)
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("成功后未清理断点: %v", err)
	}
}
