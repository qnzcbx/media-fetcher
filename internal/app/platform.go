package app

import "runtime"

// PlatformCapabilities 表示当前安装包对应用层功能的支持情况。
type PlatformCapabilities struct {
	DesktopWindow       bool `json:"desktopWindow"`
	ExternalFiles       bool `json:"externalFiles"`
	RecycleFiles        bool `json:"recycleFiles"`
	CredentialStorage   bool `json:"credentialStorage"`
	ForegroundClipboard bool `json:"foregroundClipboard"`
}

func platformCapabilities(goos string) PlatformCapabilities {
	return PlatformCapabilities{
		DesktopWindow:       goos != "android",
		ExternalFiles:       goos != "android",
		RecycleFiles:        goos == "windows",
		CredentialStorage:   goos == "windows",
		ForegroundClipboard: goos == "android",
	}
}

func (s *AppService) GetPlatformCapabilities() PlatformCapabilities {
	return platformCapabilities(runtime.GOOS)
}
