package main

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCLIArchiveListAndExtract(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "cli-demo.zip")
	func() {
		f, err := os.Create(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		zw := zip.NewWriter(f)
		w, _ := zw.Create("folder/note.txt")
		_, _ = w.Write([]byte("cli-archive-ok"))
		_ = zw.Close()
	}()

	if code := run(context.Background(), []string{"archive", "list", zipPath}, nil); code != 0 {
		t.Fatalf("archive list returned exit code %d", code)
	}
	outDir := filepath.Join(dir, "out")
	if code := run(context.Background(), []string{"archive", "extract", "-output", outDir, zipPath}, nil); code != 0 {
		t.Fatalf("archive extract returned exit code %d", code)
	}
	got, err := os.ReadFile(filepath.Join(outDir, "folder", "note.txt"))
	if err != nil || string(got) != "cli-archive-ok" {
		t.Fatalf("CLI extracted file mismatch: got=%q err=%v", string(got), err)
	}
}
