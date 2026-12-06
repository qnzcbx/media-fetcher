package fsutil

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSanitizeAndLogicalRelativePath(t *testing.T) {
	if got := SanitizeSegment("CON.txt", "file"); got != "_CON.txt" {
		t.Fatalf("Windows 保留名应加前缀，实际 %q", got)
	}
	if got := SanitizeSegment("NUL", "file"); got != "_NUL" {
		t.Fatalf("Windows 保留名应加前缀，实际 %q", got)
	}
	if got := SanitizeSegment("a<b>:c|d?.zip", "file"); got != "a_b__c_d_.zip" {
		t.Fatalf("非法字符应替换，实际 %q", got)
	}
	for _, bad := range []string{
		"../evil.txt",
		"a/../../b",
		`C:\Windows\win.ini`,
		"/etc/passwd",
		`\\server\share\a.txt`,
		"a/\x00/b",
		"foo.txt:ads",
		"",
	} {
		if _, err := ValidateLogicalRelativePath(bad); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("应拒绝越界或非法逻辑路径 %q，实际 err=%v", bad, err)
		}
	}
	root := t.TempDir()
	target, err := SafeTargetPath(root, "设计素材/图片/cover.png")
	if err != nil || !strings.HasPrefix(target, filepath.Clean(root)) {
		t.Fatalf("合法多级目录路径映射失败: target=%q err=%v", target, err)
	}
}

func TestValidateArchiveEntryPathStrict(t *testing.T) {
	valid := map[string]string{
		"readme.txt":          "readme.txt",
		"./docs/说明 文档 🎉.md":   "docs/说明 文档 🎉.md",
		`dir\sub\file.bin`:    "dir/sub/file.bin",
		"empty-dir/":          "empty-dir",
		"中文目录/子目录/测试 (1).zip": "中文目录/子目录/测试 (1).zip",
	}
	for in, want := range valid {
		got, err := ValidateArchiveEntryPath(in)
		if err != nil || got != want {
			t.Fatalf("ValidateArchiveEntryPath(%q) = (%q, %v)，期望 (%q, nil)", in, got, err, want)
		}
	}

	// 严格模式：任何路径穿越、绝对路径、盘符、UNC、NTFS ADS、Windows 保留名、非法字符、控制字符、尾随点/空格、过深或过长路径均必须直接拒绝，绝不改名掩盖。
	invalid := []string{
		"",
		".",
		"./",
		"..",
		"../escape.txt",
		"a/../../escape.txt",
		"./../escape.txt",
		"/etc/passwd",
		`\Windows\System32\cmd.exe`,
		`\\server\share\evil.txt`,
		"//server/share/evil.txt",
		`C:\evil.txt`,
		"c:evil.txt",
		"foo.txt:evil_stream",
		"dir/CON.txt",
		"dir/nul",
		"dir/COM1.log",
		"dir/LPT9",
		"dir/a<b>c.txt",
		"dir/a|b.txt",
		"dir/a?b.txt",
		"dir/a*b.txt",
		"dir/bad\x01name.txt",
		"dir/bad\x00name.txt",
		"dir/trailing-dot.",
		"dir/trailing-space ",
		strings.Repeat("a/", MaxArchivePathDepth+1) + "leaf.txt",
		strings.Repeat("x", MaxArchiveRelPathRunes+10) + ".txt",
	}
	for _, bad := range invalid {
		if got, err := ValidateArchiveEntryPath(bad); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("压缩包严格校验必须拒绝 %q，实际 got=%q err=%v", bad, got, err)
		}
	}
}

func TestEnsureSafeDirAndJunctionEscapePrevention(t *testing.T) {
	base := t.TempDir()
	rootDir := filepath.Join(base, "root")
	outsideDir := filepath.Join(base, "outside")
	if err := os.MkdirAll(rootDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0755); err != nil {
		t.Fatal(err)
	}

	// 文件与目录类型冲突必须在创建子目录前被拒绝
	conflictFile := filepath.Join(rootDir, "existing-file")
	if err := os.WriteFile(conflictFile, []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	root, _, err := OpenSafeRoot(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := EnsureSafeDirInRoot(root, "existing-file/sub"); !errors.Is(err, ErrPathConflict) {
		t.Fatalf("已存在文件与目录冲突应返回 ErrPathConflict，实际 %v", err)
	}

	// 构造指向根目录外的目录联接（Windows 使用 mklink /J，无需管理员权限；Unix 使用 os.Symlink），
	// 验证在创建任何子目录或写入文件之前就被拒绝，且 outside 目录内绝不产生任何新目录或文件。
	linkPath := filepath.Join(rootDir, "escape-link")
	if runtime.GOOS == "windows" {
		cmd := exec.Command("cmd", "/c", "mklink", "/J", linkPath, outsideDir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("创建 Windows 目录联接失败: %v (%s)", err, string(out))
		}
	} else {
		if err := os.Symlink(outsideDir, linkPath); err != nil {
			t.Fatalf("创建符号链接失败: %v", err)
		}
	}

	if err := EnsureSafeParentDir(rootDir, filepath.Join(linkPath, "created-outside", "payload.txt")); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("目录联接/符号链接逃逸应返回 ErrUnsafePath，实际 %v", err)
	}
	if _, _, err := WriteUniqueInRoot(context.Background(), root, "escape-link/created-outside/payload.txt", bytes.NewReader([]byte("pwn"))); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("WriteUniqueInRoot 必须阻止通过目录联接写到根外，实际 %v", err)
	}
	entries, err := os.ReadDir(outsideDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("越界拒绝后根目录外不得创建任何目录或文件，实际发现: %v", entries)
	}
}

func TestWriteAndPublishUniqueInRootNoOverwrite(t *testing.T) {
	rootDir := t.TempDir()
	srcFile := filepath.Join(t.TempDir(), "src.bin")
	if err := os.WriteFile(srcFile, []byte("new-payload"), 0644); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(rootDir, "sub", "doc.txt")
	if err := os.MkdirAll(filepath.Dir(existing), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("user-original"), 0644); err != nil {
		t.Fatal(err)
	}

	published, err := PublishUniqueInRoot(context.Background(), rootDir, "sub/doc.txt", srcFile)
	if err != nil {
		t.Fatalf("PublishUniqueInRoot 失败: %v", err)
	}
	if published == existing {
		t.Fatalf("同名文件必须顺延发布，不得覆盖原文件: %q", published)
	}
	gotOrig, _ := os.ReadFile(existing)
	if string(gotOrig) != "user-original" {
		t.Fatalf("用户原文件内容被篡改: %q", string(gotOrig))
	}
	gotNew, _ := os.ReadFile(published)
	if string(gotNew) != "new-payload" {
		t.Fatalf("新发布文件内容异常: %q", string(gotNew))
	}
	avail, err := AvailableDiskBytes(rootDir)
	if err != nil || avail == 0 {
		t.Fatalf("AvailableDiskBytes 应返回正可用字节数: avail=%d err=%v", avail, err)
	}
}
