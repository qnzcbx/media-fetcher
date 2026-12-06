package quark

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"unicode"
)

var (
	ErrUnsafePath = errors.New("quark: 文件路径包含不安全字符或越界引用")
)

var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// SanitizeSegment 将单个远程文件或目录名净化为跨平台且 Windows 安全的文件名段。
func SanitizeSegment(raw string, fallback string) string {
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." {
		name = fallback
	}
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f || unicode.Is(unicode.Cc, r):
			continue
		case r == '<' || r == '>' || r == ':' || r == '"' || r == '/' || r == '\\' || r == '|' || r == '?' || r == '*':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	cleaned := strings.TrimRight(strings.TrimSpace(b.String()), ". ")
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		cleaned = fallback
	}
	// Windows 设备保留名防护（如 CON.txt、NUL）。
	base := cleaned
	ext := ""
	if dot := strings.IndexByte(cleaned, '.'); dot >= 0 {
		base = cleaned[:dot]
		ext = cleaned[dot:]
	}
	if windowsReservedNames[strings.ToUpper(base)] {
		cleaned = "_" + base + ext
	}
	// 限制单段长度，避免触发 Windows MAX_PATH 问题。
	runes := []rune(cleaned)
	if len(runes) > 120 {
		extRunes := []rune(filepath.Ext(cleaned))
		if len(extRunes) > 0 && len(extRunes) <= 16 {
			keep := 120 - len(extRunes)
			cleaned = strings.TrimRight(string(runes[:keep]), ". ") + string(extRunes)
		} else {
			cleaned = strings.TrimRight(string(runes[:120]), ". ")
		}
	}
	return cleaned
}

// ValidateLogicalRelativePath 校验逻辑相对路径不含越界、盘符或绝对路径，并返回规范 POSIX 路径。
func ValidateLogicalRelativePath(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", ErrUnsafePath
	}
	if strings.ContainsRune(rel, 0) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", ErrUnsafePath
	}
	// 拒绝 Windows 盘符前缀（例如 C:...）。
	if len(rel) >= 2 && ((rel[0] >= 'a' && rel[0] <= 'z') || (rel[0] >= 'A' && rel[0] <= 'Z')) && rel[1] == ':' {
		return "", ErrUnsafePath
	}
	normalized := strings.ReplaceAll(rel, `\`, "/")
	parts := strings.Split(normalized, "/")
	safeParts := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", ErrUnsafePath
		}
		safe := SanitizeSegment(seg, "item")
		if safe == "" || safe == "." || safe == ".." {
			return "", ErrUnsafePath
		}
		safeParts = append(safeParts, safe)
	}
	joined := path.Join(safeParts...)
	if joined == "" || joined == "." || strings.HasPrefix(joined, "../") || joined == ".." || strings.HasPrefix(joined, "/") {
		return "", ErrUnsafePath
	}
	// 限制逻辑路径总长度（预留根目录空间）。
	if len([]rune(joined)) > 200 {
		return "", fmt.Errorf("%w：路径层级过长", ErrUnsafePath)
	}
	return joined, nil
}

// SafeTargetPath 将逻辑相对路径安全映射到目标下载根目录，严格阻止路径穿越。
func SafeTargetPath(outputRoot, logicalRel string) (string, error) {
	cleanRel, err := ValidateLogicalRelativePath(logicalRel)
	if err != nil {
		return "", err
	}
	absRoot, err := filepath.Abs(outputRoot)
	if err != nil {
		return "", err
	}
	target := filepath.Join(absRoot, filepath.FromSlash(cleanRel))
	rel, err := filepath.Rel(absRoot, target)
	if err != nil || !filepath.IsLocal(rel) || rel == "." || strings.HasPrefix(rel, "..") {
		return "", ErrUnsafePath
	}
	return target, nil
}
