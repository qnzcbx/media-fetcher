package fsutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestPublishUniqueNames(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(t.TempDir(), "source")
	payload := []byte("new media")
	if err := os.WriteFile(source, payload, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"example.mp4", "example (1).mp4", "example (2).mp4"} {
		want := filepath.Join(dir, name)
		got, err := PublishUnique(context.Background(), source, filepath.Join(dir, "example.mp4"))
		if err != nil || got != want {
			t.Fatalf("发布位置 = %q, %v，期望 %q", got, err, want)
		}
		checkPublishedBytes(t, got, payload)
		payload = append(payload, '!')
		if err := os.WriteFile(source, payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkPublishedBytes(t, filepath.Join(dir, "example.mp4"), []byte("new media"))
	checkPublishedBytes(t, filepath.Join(dir, "example (1).mp4"), []byte("new media!"))
	checkPublishTemps(t, dir)
}

func TestPublishUniqueConcurrent(t *testing.T) {
	dir := t.TempDir()
	inputs := t.TempDir()
	dest := filepath.Join(dir, "example.mp4")
	start := make(chan struct{})
	type result struct {
		path string
		data []byte
		err  error
	}
	results := make(chan result, 6)
	var ready sync.WaitGroup
	for i := range cap(results) {
		data := fmt.Appendf(nil, "source %d", i)
		input := filepath.Join(inputs, fmt.Sprint(i))
		if err := os.WriteFile(input, data, 0600); err != nil {
			t.Fatal(err)
		}
		ready.Add(1)
		go func() {
			ready.Done()
			<-start
			path, err := PublishUnique(context.Background(), input, dest)
			results <- result{path, data, err}
		}()
	}
	ready.Wait()
	close(start)
	for range cap(results) {
		res := <-results
		if res.err != nil {
			t.Fatal(res.err)
		}
		checkPublishedBytes(t, res.path, res.data)
	}
	for i := 1; i < cap(results); i++ {
		if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("example (%d).mp4", i))); err != nil {
			t.Fatal(err)
		}
	}
	checkPublishTemps(t, dir)
}

func TestPublishUniquePreservesFailure(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	if err := os.WriteFile(source, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "output.mp4")
	if _, err := PublishUnique(context.Background(), source, filepath.Join(source, "output.mp4")); err == nil || errors.Is(err, ErrFileExists) {
		t.Fatalf("无效目标目录的错误 = %v", err)
	}
	if _, err := PublishUnique(context.Background(), source, filepath.Join(dir, "invalid\x00.mp4")); err == nil || errors.Is(err, ErrFileExists) {
		t.Fatalf("无效发布名称的错误 = %v", err)
	}
	if _, err := PublishUnique(context.Background(), filepath.Join(dir, "missing"), dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("缺少源文件的错误 = %v", err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("失败时产生最终文件：%v", err)
	}
	checkPublishTemps(t, dir)
}

type cancelWhenStaged struct {
	context.Context
	dir    string
	cancel context.CancelFunc
}

func (c cancelWhenStaged) Err() error {
	matches, _ := filepath.Glob(filepath.Join(c.dir, ".publish-*"))
	if len(matches) != 0 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestPublishUniqueCancelRemovesStage(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	if err := os.WriteFile(source, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dest := filepath.Join(dir, "output.mp4")
	if _, err := PublishUnique(cancelWhenStaged{ctx, dir, cancel}, source, dest); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消错误 = %v", err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("取消时产生最终文件：%v", err)
	}
	checkPublishTemps(t, dir)
}

func checkPublishTemps(t *testing.T, dir string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, ".publish-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("暂存文件 = %v，错误 = %v", matches, err)
	}
}

func checkPublishedBytes(t *testing.T, name string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s 内容 = %q, %v，期望 %q", name, got, err, want)
	}
}
