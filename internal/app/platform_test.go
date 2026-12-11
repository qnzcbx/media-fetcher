package app

import (
	"runtime"
	"testing"
)

func TestPlatformCapabilities(t *testing.T) {
	android := platformCapabilities("android")
	if android.DesktopWindow || android.ExternalFiles || android.RecycleFiles || android.CredentialStorage || !android.ForegroundClipboard {
		t.Fatalf("Android capability mismatch: %+v", android)
	}
	windows := platformCapabilities("windows")
	if !windows.DesktopWindow || !windows.ExternalFiles || !windows.RecycleFiles || !windows.CredentialStorage || windows.ForegroundClipboard {
		t.Fatalf("Windows capability mismatch: %+v", windows)
	}
	if got := (&AppService{}).GetPlatformCapabilities(); got != platformCapabilities(runtime.GOOS) {
		t.Fatalf("service capability mismatch: %+v", got)
	}
}
