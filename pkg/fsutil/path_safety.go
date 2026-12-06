package fsutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
)

var (
	// ErrUnsafePath 表示路径包含越界引用、非法字符、保留名、NTFS ADS 或符号链接/目录联接逃逸。
	ErrUnsafePath = errors.New("fsutil: 文件路径包含不安全字符或越界引用")
	// ErrPathConflict 表示目标路径与已存在的文件或目录类型冲突。
	ErrPathConflict = errors.New("fsutil: 目标路径与已有文件或目录类型冲突")
)

const (
	// MaxArchivePathDepth 限制压缩包内允许的最大目录层级，防止深层嵌套攻击。
	MaxArchivePathDepth = 64
	// MaxArchiveSegmentRunes 限制单段名称长度（rune）。
	MaxArchiveSegmentRunes = 160
	// MaxArchiveRelPathRunes 限制压缩包条目逻辑相对路径总长度（rune）。
	MaxArchiveRelPathRunes = 240
)

var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func isWindowsReservedName(seg string) bool {
	base := seg
	if dot := strings.IndexByte(seg, '.'); dot >= 0 {
		base = seg[:dot]
	}
	base = strings.TrimRight(base, " ")
	return windowsReservedNames[strings.ToUpper(base)]
}

func hasDrivePrefix(p string) bool {
	if len(p) < 2 {
		return false
	}
	return ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) && p[1] == ':'
}

// SanitizeSegment 将单个远程网盘文件或目录名净化为跨平台且 Windows 安全的文件名段。
// 仅用于网盘远程文件名净化，不得用于掩盖恶意压缩包路径穿越条目。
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
	if isWindowsReservedName(cleaned) {
		dot := strings.IndexByte(cleaned, '.')
		if dot >= 0 {
			cleaned = "_" + cleaned[:dot] + cleaned[dot:]
		} else {
			cleaned = "_" + cleaned
		}
	}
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

// ValidateLogicalRelativePath 校验网盘逻辑相对路径不含越界、盘符、UNC 或绝对路径，
// 对合法段执行远程文件名净化后返回规范 POSIX 相对路径。
func ValidateLogicalRelativePath(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", ErrUnsafePath
	}
	if strings.ContainsRune(rel, 0) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", ErrUnsafePath
	}
	if hasDrivePrefix(rel) {
		return "", ErrUnsafePath
	}
	normalized := strings.ReplaceAll(rel, `\`, "/")
	parts := strings.Split(normalized, "/")
	if len(parts) > MaxArchivePathDepth {
		return "", fmt.Errorf("%w：路径层级过深", ErrUnsafePath)
	}
	safeParts := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", ErrUnsafePath
		}
		if strings.ContainsRune(seg, ':') {
			return "", fmt.Errorf("%w：路径包含非法冒号或 ADS 流标识", ErrUnsafePath)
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
	if len([]rune(joined)) > 200 {
		return "", fmt.Errorf("%w：路径总长度超限", ErrUnsafePath)
	}
	return joined, nil
}

// ValidateArchiveEntryPath 严格校验压缩包内部条目路径，绝不通过改名掩盖路径穿越、
// 绝对路径、Windows 盘符、UNC、NTFS ADS、控制字符或 Windows 保留设备名。
// 返回规范化的 POSIX 相对路径（不带前导或尾随斜杠）。
func ValidateArchiveEntryPath(raw string) (string, error) {
	if raw == "" {
		return "", ErrUnsafePath
	}
	if strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("%w：路径包含 NUL 字节", ErrUnsafePath)
	}
	// 拒绝任何绝对路径、UNC 路径（\\server\share 或 //server/share）及 Windows 盘符前缀。
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) {
		return "", fmt.Errorf("%w：禁止绝对路径或 UNC 路径", ErrUnsafePath)
	}
	if hasDrivePrefix(raw) {
		return "", fmt.Errorf("%w：禁止 Windows 盘符路径", ErrUnsafePath)
	}

	normalized := strings.ReplaceAll(raw, `\`, "/")
	// 允许合法 TAR/ZIP 生成的前导 "./"（但随后仍会严格检查所有剩余段，绝不放行 "./../"）。
	for strings.HasPrefix(normalized, "./") {
		normalized = normalized[2:]
	}
	// 允许目录条目携带单个尾随 "/"。
	normalized = strings.TrimRight(normalized, "/")
	if normalized == "" || normalized == "." {
		return "", ErrUnsafePath
	}
	if hasDrivePrefix(normalized) || strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("%w：禁止绝对路径或盘符路径", ErrUnsafePath)
	}

	parts := strings.Split(normalized, "/")
	if len(parts) > MaxArchivePathDepth {
		return "", fmt.Errorf("%w：路径深度超过 %d 层上限", ErrUnsafePath, MaxArchivePathDepth)
	}
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("%w：包含非法或越界路径段", ErrUnsafePath)
		}
		if len([]rune(seg)) > MaxArchiveSegmentRunes {
			return "", fmt.Errorf("%w：单个文件名段过长", ErrUnsafePath)
		}
		// Windows 会静默截断文件名尾部点与空格，直接拒绝以避免路径混淆。
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return "", fmt.Errorf("%w：文件名段不能以点或空格结尾", ErrUnsafePath)
		}
		for _, r := range seg {
			if r < 0x20 || r == 0x7f || unicode.Is(unicode.Cc, r) {
				return "", fmt.Errorf("%w：文件名包含控制字符", ErrUnsafePath)
			}
			switch r {
			case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
				return "", fmt.Errorf("%w：文件名包含非法字符或 NTFS ADS 标识", ErrUnsafePath)
			}
		}
		if isWindowsReservedName(seg) {
			return "", fmt.Errorf("%w：文件名命中 Windows 保留设备名", ErrUnsafePath)
		}
	}

	joined := path.Join(parts...)
	if joined == "" || joined == "." || joined == ".." || strings.HasPrefix(joined, "../") || strings.HasPrefix(joined, "/") {
		return "", ErrUnsafePath
	}
	if len([]rune(joined)) > MaxArchiveRelPathRunes {
		return "", fmt.Errorf("%w：路径总长度超过 %d 字符上限", ErrUnsafePath, MaxArchiveRelPathRunes)
	}
	return joined, nil
}

// SafeTargetPath 将已校验的网盘逻辑相对路径映射到目标根目录，阻止任何相对越界。
func SafeTargetPath(outputRoot, logicalRel string) (string, error) {
	cleanRel, err := ValidateLogicalRelativePath(logicalRel)
	if err != nil {
		return "", err
	}
	return safeJoinRoot(outputRoot, cleanRel)
}

// SafeArchiveTargetPath 将严格校验后的压缩包相对路径映射到目标根目录。
func SafeArchiveTargetPath(outputRoot, entryRel string) (string, error) {
	cleanRel, err := ValidateArchiveEntryPath(entryRel)
	if err != nil {
		return "", err
	}
	return safeJoinRoot(outputRoot, cleanRel)
}

func safeJoinRoot(outputRoot, cleanPOSIXRel string) (string, error) {
	if strings.TrimSpace(outputRoot) == "" {
		return "", ErrUnsafePath
	}
	absRoot, err := filepath.Abs(outputRoot)
	if err != nil {
		return "", err
	}
	target := filepath.Join(absRoot, filepath.FromSlash(cleanPOSIXRel))
	rel, err := filepath.Rel(absRoot, target)
	if err != nil || !filepath.IsLocal(rel) || rel == "." || strings.HasPrefix(rel, "..") {
		return "", ErrUnsafePath
	}
	return target, nil
}

// OpenSafeRoot 打开或创建受内核级边界约束的 os.Root 目录句柄。
// 若目标根目录自身为符号链接或 Windows 重解析点，直接拒绝，防止写入逃逸。
func OpenSafeRoot(rootDir string) (*os.Root, string, error) {
	if strings.TrimSpace(rootDir) == "" {
		return nil, "", ErrUnsafePath
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, "", err
	}
	if info, statErr := os.Lstat(absRoot); statErr == nil {
		if isUnsafeLinkOrSpecial(info) {
			return nil, "", fmt.Errorf("%w：目标根目录不能是符号链接或重解析点", ErrUnsafePath)
		}
		if !info.IsDir() {
			return nil, "", fmt.Errorf("%w：目标根目录已存在且不是文件夹", ErrPathConflict)
		}
	} else if os.IsNotExist(statErr) {
		if err := os.MkdirAll(absRoot, 0755); err != nil {
			return nil, "", err
		}
		if info2, err2 := os.Lstat(absRoot); err2 != nil || isUnsafeLinkOrSpecial(info2) || !info2.IsDir() {
			return nil, "", ErrUnsafePath
		}
	} else {
		return nil, "", statErr
	}
	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return nil, "", err
	}
	return root, absRoot, nil
}

// EnsureSafeDirInRoot 在已打开的 os.Root 内逐段检查并创建相对子目录：
// 先校验每一级父目录不是符号链接、Windows 目录联接、重解析点或同名普通文件，再创建缺失子目录。
// 绝不在确认安全之前越界创建任何目录。
func EnsureSafeDirInRoot(root *os.Root, relDir string) error {
	if root == nil {
		return ErrUnsafePath
	}
	relDir = strings.TrimSpace(strings.ReplaceAll(relDir, `\`, "/"))
	if relDir == "" || relDir == "." {
		return nil
	}
	if strings.HasPrefix(relDir, "/") || hasDrivePrefix(relDir) {
		return ErrUnsafePath
	}
	parts := strings.Split(relDir, "/")
	cur := ""
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return ErrUnsafePath
		}
		if cur == "" {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		info, err := root.Lstat(cur)
		if err == nil {
			if isUnsafeLinkOrSpecial(info) {
				return fmt.Errorf("%w：检测到符号链接或目录联接 %q", ErrUnsafePath, cur)
			}
			if !info.IsDir() {
				return fmt.Errorf("%w：%q 已存在且不是目录", ErrPathConflict, cur)
			}
			continue
		}
		if !os.IsNotExist(err) {
			return fmt.Errorf("%w: %v", ErrUnsafePath, err)
		}
		if mkErr := root.Mkdir(cur, 0755); mkErr != nil {
			if os.IsExist(mkErr) {
				info2, stErr := root.Lstat(cur)
				if stErr != nil || isUnsafeLinkOrSpecial(info2) {
					return fmt.Errorf("%w：并发目录校验失败 %q", ErrUnsafePath, cur)
				}
				if !info2.IsDir() {
					return fmt.Errorf("%w：%q 已存在且不是目录", ErrPathConflict, cur)
				}
				continue
			}
			return mkErr
		}
	}
	return nil
}

// EnsureSafeParentDir 在确认路径边界及逐段无符号链接/目录联接后创建目标文件的父目录。
// 使用 os.Root 在内核层面约束目录创建，彻底修复“先 MkdirAll 后校验”的越界创建风险。
func EnsureSafeParentDir(outputRoot, targetPath string) error {
	absRoot, err := filepath.Abs(outputRoot)
	if err != nil {
		return err
	}
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return err
	}
	relTarget, err := filepath.Rel(absRoot, absTarget)
	if err != nil || !filepath.IsLocal(relTarget) || relTarget == "." || strings.HasPrefix(relTarget, "..") {
		return ErrUnsafePath
	}
	root, _, err := OpenSafeRoot(absRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	parentRel := filepath.ToSlash(filepath.Dir(relTarget))
	if parentRel == "." || parentRel == "" {
		return nil
	}
	return EnsureSafeDirInRoot(root, parentRel)
}

func randomTempName(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// PublishUniqueInRoot 在 os.Root 边界约束内将源文件安全发布为逻辑相对路径对应的目标文件：
// 先校验并创建父目录，再在根目录内写入临时文件并刷盘，最后以绝不覆盖已有文件的方式顺延发布。
// 返回实际发布的宿主机绝对路径（源文件保留）。
func PublishUniqueInRoot(ctx context.Context, rootDir, cleanPOSIXRel, srcPath string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	input, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("fsutil: 发布源必须是常规文件")
	}

	root, absRoot, err := OpenSafeRoot(rootDir)
	if err != nil {
		return "", err
	}
	defer root.Close()

	return publishReaderUniqueInRoot(ctx, root, absRoot, cleanPOSIXRel, input)
}

// WriteUniqueInRoot 在已打开的 os.Root 边界内从流安全写入目标文件（绝不覆盖已有文件，
// 写入失败或取消时不留下半截成品文件）。返回最终相对 POSIX 路径与实际写入字节数。
func WriteUniqueInRoot(ctx context.Context, root *os.Root, cleanPOSIXRel string, r io.Reader) (string, int64, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if root == nil {
		return "", 0, ErrUnsafePath
	}
	parentRel := path.Dir(cleanPOSIXRel)
	if parentRel != "." && parentRel != "" {
		if err := EnsureSafeDirInRoot(root, parentRel); err != nil {
			return "", 0, err
		}
	}
	// 先校验目标位置若已存在且为符号链接/目录，顺延避开而非覆盖。
	tmpRel := randomTempName(".mfetch-tmp-")
	if parentRel != "." && parentRel != "" {
		tmpRel = parentRel + "/" + tmpRel
	}
	tmpFile, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return "", 0, err
	}
	cleanedTmp := false
	cleanupTmp := func() {
		if !cleanedTmp {
			_ = root.Remove(tmpRel)
			cleanedTmp = true
		}
	}
	defer cleanupTmp()

	written, copyErr := io.Copy(tmpFile, publishReader{ctx: ctx, Reader: r})
	if copyErr == nil {
		copyErr = tmpFile.Sync()
	}
	if closeErr := errors.Join(copyErr, tmpFile.Close()); closeErr != nil {
		return "", written, closeErr
	}

	finalRel, err := publishStagedInRoot(ctx, root, tmpRel, cleanPOSIXRel)
	if err != nil {
		return "", written, err
	}
	// publishStagedInRoot 已将 tmpRel 链接并清理，或在硬链接不可用时完成独占写入
	cleanupTmp()
	return finalRel, written, nil
}

func publishReaderUniqueInRoot(ctx context.Context, root *os.Root, absRoot, cleanPOSIXRel string, r io.Reader) (string, error) {
	finalRel, _, err := WriteUniqueInRoot(ctx, root, cleanPOSIXRel, r)
	if err != nil {
		return "", err
	}
	return filepath.Join(absRoot, filepath.FromSlash(finalRel)), nil
}

func publishStagedInRoot(ctx context.Context, root *os.Root, tmpRel, cleanPOSIXRel string) (string, error) {
	dir := path.Dir(cleanPOSIXRel)
	baseName := path.Base(cleanPOSIXRel)
	ext := path.Ext(baseName)
	stem := strings.TrimSuffix(baseName, ext)

	for i := 0; i < 10000; i++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		name := baseName
		if i > 0 {
			name = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		candidate := name
		if dir != "." && dir != "" {
			candidate = dir + "/" + name
		}
		if fi, statErr := root.Lstat(candidate); statErr == nil {
			// 已存在同名文件、目录或符号链接，顺延避开，绝不覆盖。
			_ = fi
			continue
		} else if !os.IsNotExist(statErr) {
			return "", fmt.Errorf("%w: %v", ErrUnsafePath, statErr)
		}

		// 首选内核级 os.Root.Link：原子创建且绝不覆盖已有文件。
		linkErr := root.Link(tmpRel, candidate)
		if linkErr == nil {
			return candidate, nil
		}
		if os.IsExist(linkErr) {
			continue
		}
		// 若底层文件系统不支持硬链接（如 exFAT / FAT32 / 部分 Android FUSE），
		// 退化为 os.Root 内 O_CREATE|O_EXCL 独占创建拷贝，同样严守不覆盖与边界约束。
		copied, exclErr := copyExclusiveInRoot(ctx, root, tmpRel, candidate)
		if copied {
			return candidate, nil
		}
		if os.IsExist(exclErr) {
			continue
		}
		return "", exclErr
	}
	return "", fmt.Errorf("fsutil: 同名文件数量超出限制: %w", ErrFileExists)
}

func copyExclusiveInRoot(ctx context.Context, root *os.Root, srcRel, dstRel string) (bool, error) {
	dst, err := root.OpenFile(dstRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return false, err
	}
	src, err := root.Open(srcRel)
	if err != nil {
		_ = dst.Close()
		_ = root.Remove(dstRel)
		return false, err
	}
	defer src.Close()
	_, copyErr := io.Copy(dst, publishReader{ctx: ctx, Reader: src})
	if copyErr == nil {
		copyErr = dst.Sync()
	}
	if err := errors.Join(copyErr, dst.Close()); err != nil {
		_ = root.Remove(dstRel)
		return false, err
	}
	return true, nil
}
