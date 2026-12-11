package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAndroidPrivateDownloadDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	svc := &DesktopService{}

	dir, err := svc.ValidateDownloadDirectory("")
	if err != nil || dir != filepath.Join(home, "Downloads") {
		t.Fatalf("default download directory = %q, %v", dir, err)
	}

	outside := t.TempDir()
	link := filepath.Join(dir, "outside")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{home, outside, link} {
		if _, err := svc.ValidateDownloadDirectory(path); err == nil {
			t.Errorf("accepted unsafe download directory %q", path)
		}
	}
	if err := safeLocalPath(link); err == nil {
		t.Error("accepted a symlink as an app-private path")
	}
}
