package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"media-fetcher/pkg/fsutil"
)

// Inspect 识别本地压缩包的真实格式、分卷完整性、加密状态与基本统计（无需提前全量解压）。
func Inspect(ctx context.Context, archivePath, password string) (*ArchiveInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	vol, err := ResolveVolumeSet(archivePath)
	if err != nil {
		return nil, err
	}
	info := &ArchiveInfo{
		Path:           vol.EntryPath,
		RequestedPath:  vol.RequestedPath,
		Name:           filepath.Base(vol.EntryPath),
		FileSize:       vol.TotalSize,
		IsMultiVolume:  vol.IsMultiVolume,
		VolumeCount:    len(vol.Volumes),
		Volumes:        basenames(vol.Volumes),
		MissingVolumes: append([]string(nil), vol.MissingVolumes...),
	}
	if len(vol.MissingVolumes) > 0 {
		info.Format = guessFormatFromVolumeKind(vol.Kind)
		info.EntryCount = -1
		info.TotalUncompressedSize = -1
		return info, nil
	}
	format, err := DetectFormat(vol.EntryPath)
	if err != nil {
		return nil, err
	}
	info.Format = format

	entries, encrypted, needsPwdToList, solid, totalSize, err := scanAllEntries(ctx, vol, format, password, Limits{}.normalized())
	if err != nil {
		return nil, err
	}
	info.Encrypted = encrypted
	info.NeedsPasswordToList = needsPwdToList
	info.Solid = solid
	if needsPwdToList {
		info.EntryCount = -1
		info.TotalUncompressedSize = -1
	} else {
		info.EntryCount = len(entries)
		info.TotalUncompressedSize = totalSize
	}
	return info, nil
}

// ListDirectory 返回压缩包指定逻辑目录的直接子条目分页视图（按目录优先、名称排序，并自动补齐隐式中间目录）。
func ListDirectory(ctx context.Context, archivePath, password, dirPath string, page, pageSize int) (*ListPage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 200
	}
	if pageSize > 1000 {
		pageSize = 1000
	}

	vol, err := ResolveVolumeSet(archivePath)
	if err != nil {
		return nil, err
	}
	if len(vol.MissingVolumes) > 0 {
		return nil, fmt.Errorf("%w：缺少分卷 %s", ErrMissingVolume, strings.Join(vol.MissingVolumes, "、"))
	}
	format, err := DetectFormat(vol.EntryPath)
	if err != nil {
		return nil, err
	}

	entries, _, needsPwdToList, _, _, err := scanAllEntries(ctx, vol, format, password, Limits{}.normalized())
	if err != nil {
		return nil, err
	}
	if needsPwdToList {
		return nil, ErrPasswordRequired
	}

	cleanDir := normalizeBrowseDir(dirPath)
	children := directChildrenForDir(entries, cleanDir)
	total := len(children)
	start := (page - 1) * pageSize
	if start >= total {
		return &ListPage{
			DirPath:  cleanDir,
			Items:    []Entry{},
			Total:    total,
			Page:     page,
			PageSize: pageSize,
			HasMore:  false,
		}, nil
	}
	end := min(total, start+pageSize)
	return &ListPage{
		DirPath:  cleanDir,
		Items:    children[start:end],
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		HasMore:  end < total,
	}, nil
}

// Extract 按指定目标模式（默认同级独立文件夹）、条目筛选、安全边界与限额执行本地流式解压。
// 绝不覆盖已有用户文件、绝不自动删除原压缩包或分卷、绝不自动执行解压产物、绝不递归展开嵌套压缩包。
func Extract(ctx context.Context, archivePath string, opts ExtractOptions) (*ExtractResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	vol, err := ResolveVolumeSet(archivePath)
	if err != nil {
		return nil, err
	}
	if len(vol.MissingVolumes) > 0 {
		return nil, fmt.Errorf("%w：缺少分卷 %s", ErrMissingVolume, strings.Join(vol.MissingVolumes, "、"))
	}
	format, err := DetectFormat(vol.EntryPath)
	if err != nil {
		return nil, err
	}

	limits := opts.Limits.normalized()
	destDir, err := resolveExtractDestination(vol, opts)
	if err != nil {
		return nil, err
	}
	opts.DestinationDir = destDir

	root, absDest, err := fsutil.OpenSafeRoot(destDir)
	if err != nil {
		return nil, mapFSUtilError(err)
	}
	defer root.Close()
	opts.DestinationDir = absDest

	selector := newEntrySelector(opts.SelectedPaths)

	switch format {
	case FormatZip:
		return extractZip(ctx, vol, root, opts, limits, selector)
	case Format7Z:
		return extractSevenZip(ctx, vol, root, opts, limits, selector)
	case FormatRAR:
		return extractRar(ctx, vol, root, opts, limits, selector)
	case FormatTar, FormatTarGz, FormatTarBz2, FormatTarXz, FormatTarZst:
		return extractTar(ctx, vol, format, root, opts, limits, selector)
	case FormatGzip:
		return extractGzip(ctx, vol, root, opts, limits, selector)
	default:
		return nil, ErrUnsupportedFormat
	}
}

func scanAllEntries(ctx context.Context, vol *VolumeSet, format Format, password string, limits Limits) (entries []Entry, encrypted bool, needsPwdToList bool, solid bool, totalSize int64, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, false, false, 0, err
	}
	switch format {
	case FormatZip:
		entries, encrypted, totalSize, err = scanZipEntries(ctx, vol, limits)
		return entries, encrypted, false, false, totalSize, err
	case Format7Z:
		return scanSevenZipEntries(ctx, vol, password, limits)
	case FormatRAR:
		return scanRarEntries(ctx, vol, password, limits)
	case FormatTar, FormatTarGz, FormatTarBz2, FormatTarXz, FormatTarZst:
		entries, totalSize, err = scanTarEntries(ctx, vol.EntryPath, format, limits)
		return entries, false, false, format != FormatTar, totalSize, err
	case FormatGzip:
		entries, err = scanGzipEntry(vol)
		return entries, false, false, true, -1, err
	default:
		return nil, false, false, false, 0, ErrUnsupportedFormat
	}
}

func resolveExtractDestination(vol *VolumeSet, opts ExtractOptions) (string, error) {
	mode := opts.Mode
	if mode == "" {
		if strings.TrimSpace(opts.DestinationDir) != "" {
			mode = DestinationCustom
		} else {
			mode = DestinationSibling
		}
	}
	archiveDir := filepath.Dir(vol.EntryPath)
	switch mode {
	case DestinationCurrent:
		return archiveDir, nil
	case DestinationCustom:
		custom := strings.TrimSpace(opts.DestinationDir)
		if custom == "" {
			return "", fmt.Errorf("%w：未指定目标解压目录", fsutil.ErrUnsafePath)
		}
		return filepath.Abs(custom)
	case DestinationSibling:
		baseParent := archiveDir
		if strings.TrimSpace(opts.DestinationDir) != "" {
			baseParent = strings.TrimSpace(opts.DestinationDir)
		}
		stem := fsutil.SanitizeSegment(vol.BaseStem, "extracted")
		return allocateUniqueDir(baseParent, stem)
	default:
		return "", fmt.Errorf("%w：未知解压目标模式 %q", ErrUnsupportedFormat, mode)
	}
}

func allocateUniqueDir(parentDir, stem string) (string, error) {
	absParent, err := filepath.Abs(parentDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absParent, 0755); err != nil {
		return "", err
	}
	for i := 0; i < 10000; i++ {
		name := stem
		if i > 0 {
			name = fmt.Sprintf("%s (%d)", stem, i)
		}
		candidate := filepath.Join(absParent, name)
		// 使用原子独占的 os.Mkdir，避免两个并发解压任务因 Lstat+MkdirAll 竞态落入同一目标目录。
		if err := os.Mkdir(candidate, 0755); err != nil {
			if os.IsExist(err) {
				continue
			}
			return "", err
		}
		return candidate, nil
	}
	return "", fmt.Errorf("archive: 同名目标文件夹数量超出上限")
}

func buildScannedEntry(rawPath string, isDir bool, mode os.FileMode, size, compSize, modUnix int64, encrypted bool) Entry {
	e := Entry{
		RawPath:        rawPath,
		Size:           size,
		CompressedSize: compSize,
		ModifiedAt:     modUnix,
		Encrypted:      encrypted,
	}
	switch {
	case mode&os.ModeSymlink != 0:
		e.Kind = EntryKindSymlink
		e.Extractable = false
		e.UnsafeReason = "包含符号链接条目"
		e.Name = fallbackDisplayName(rawPath)
		e.ID = "unsafe:" + rawPath
		return e
	case mode&(os.ModeDevice|os.ModeNamedPipe|os.ModeSocket|os.ModeCharDevice|os.ModeIrregular) != 0:
		e.Kind = EntryKindSpecial
		e.Extractable = false
		e.UnsafeReason = "包含设备或特殊文件条目"
		e.Name = fallbackDisplayName(rawPath)
		e.ID = "unsafe:" + rawPath
		return e
	}

	if isDir {
		e.Kind = EntryKindDirectory
		e.Size = 0
	} else {
		e.Kind = EntryKindFile
	}

	clean, err := fsutil.ValidateArchiveEntryPath(rawPath)
	if err != nil {
		e.Extractable = false
		e.UnsafeReason = strings.TrimPrefix(err.Error(), fsutil.ErrUnsafePath.Error()+"：")
		if e.UnsafeReason == "" || e.UnsafeReason == err.Error() {
			e.UnsafeReason = "不安全路径或越界引用"
		}
		e.Name = fallbackDisplayName(rawPath)
		e.ID = "unsafe:" + rawPath
		return e
	}

	e.Path = clean
	e.ID = clean
	e.Name = path.Base(clean)
	parent := path.Dir(clean)
	if parent == "." {
		parent = ""
	}
	e.ParentPath = parent
	e.Extractable = true
	return e
}

func fallbackDisplayName(raw string) string {
	trimmed := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"), "/")
	if trimmed == "" {
		return "(无效路径)"
	}
	return path.Base(trimmed)
}

func normalizeBrowseDir(dirPath string) string {
	d := strings.TrimSpace(strings.ReplaceAll(dirPath, `\`, "/"))
	d = strings.Trim(d, "/")
	if d == "." {
		return ""
	}
	return d
}

func directChildrenForDir(entries []Entry, dirPath string) []Entry {
	byKey := make(map[string]Entry)
	ensureVirtualDir := func(fullDir string) {
		p := path.Dir(fullDir)
		if p == "." {
			p = ""
		}
		if p != dirPath {
			return
		}
		key := "d:" + strings.ToLower(fullDir)
		if _, exists := byKey[key]; !exists {
			byKey[key] = Entry{
				ID:             fullDir,
				Name:           path.Base(fullDir),
				Path:           fullDir,
				ParentPath:     dirPath,
				Kind:           EntryKindDirectory,
				Size:           0,
				CompressedSize: -1,
				Extractable:    true,
			}
		}
	}

	for _, e := range entries {
		if !e.Extractable && e.Path == "" {
			if dirPath == "" {
				byKey["u:"+e.ID] = e
			}
			continue
		}
		// 补齐隐式中间目录，确保仅有 "a/b/c.txt" 的压缩包也能逐级浏览。
		parts := strings.Split(e.Path, "/")
		for i := 1; i < len(parts); i++ {
			ensureVirtualDir(strings.Join(parts[:i], "/"))
		}
		if e.ParentPath != dirPath {
			continue
		}
		prefix := "f:"
		if e.Kind == EntryKindDirectory {
			prefix = "d:"
		}
		key := prefix + strings.ToLower(e.Path)
		if existing, exists := byKey[key]; !exists || (!existing.Extractable && e.Extractable) || (existing.ModifiedAt == 0 && e.ModifiedAt != 0) {
			byKey[key] = e
		}
	}

	out := make([]Entry, 0, len(byKey))
	for _, e := range byKey {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		iDir := out[i].Kind == EntryKindDirectory
		jDir := out[j].Kind == EntryKindDirectory
		if iDir != jDir {
			return iDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

type entrySelector struct {
	all   bool
	exact map[string]bool
	dirs  []string
}

func newEntrySelector(selected []string) *entrySelector {
	if len(selected) == 0 {
		return &entrySelector{all: true}
	}
	s := &entrySelector{exact: make(map[string]bool, len(selected))}
	for _, raw := range selected {
		clean := normalizeBrowseDir(raw)
		if clean == "" {
			continue
		}
		s.exact[clean] = true
		s.dirs = append(s.dirs, clean+"/")
	}
	return s
}

func (s *entrySelector) Matches(e Entry) bool {
	if s.all {
		return true
	}
	if e.Path == "" {
		// 非法路径仅在全量解压或被显式点名时触发阻断。
		return s.exact[e.RawPath] || s.exact[e.ID]
	}
	if s.exact[e.Path] {
		return true
	}
	for _, prefix := range s.dirs {
		if strings.HasPrefix(e.Path, prefix) {
			return true
		}
	}
	return false
}

type guardedReader struct {
	ctx           context.Context
	r             io.Reader
	maxFileBytes  int64
	maxTotalBytes int64
	archiveBytes  int64
	maxRatio      int64
	fileWritten   int64
	totalWritten  *int64
	onChunk       func(int64)
}

func (g *guardedReader) Read(p []byte) (int, error) {
	if err := g.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := g.r.Read(p)
	if n > 0 {
		g.fileWritten += int64(n)
		*g.totalWritten += int64(n)
		if g.fileWritten > g.maxFileBytes {
			return n, fmt.Errorf("%w：单文件解压体积超过上限", ErrResourceLimitExceeded)
		}
		if *g.totalWritten > g.maxTotalBytes {
			return n, fmt.Errorf("%w：总解压体积超过上限", ErrResourceLimitExceeded)
		}
		if *g.totalWritten > DefaultBombThreshold && g.archiveBytes > 0 && g.maxRatio > 0 {
			if *g.totalWritten/g.archiveBytes > g.maxRatio {
				return n, fmt.Errorf("%w：检测到异常高压缩膨胀比，疑似压缩炸弹", ErrResourceLimitExceeded)
			}
		}
		if g.onChunk != nil {
			g.onChunk(int64(n))
		}
	}
	return n, err
}

func checkDiskSpace(destDir string, requiredBytes int64, limits Limits) error {
	if requiredBytes <= 0 {
		return nil
	}
	avail, err := fsutil.AvailableDiskBytes(destDir)
	if err != nil {
		return nil
	}
	need := uint64(requiredBytes) + uint64(limits.MinFreeMargin)
	if avail < need {
		return fmt.Errorf("%w：需要约 %d 字节，目标磁盘仅剩 %d 字节", ErrDiskSpaceInsufficient, need, avail)
	}
	return nil
}

func mapFSUtilError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, fsutil.ErrUnsafePath) {
		return fmt.Errorf("%w: %v", ErrUnsafeArchivePath, err)
	}
	return err
}

func joinOutputPath(destDir, cleanRel string) string {
	return filepath.Join(destDir, filepath.FromSlash(cleanRel))
}

func basenames(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = filepath.Base(p)
	}
	return out
}

func guessFormatFromVolumeKind(kind string) Format {
	switch kind {
	case "7z-split":
		return Format7Z
	case "zip-split", "zip-z":
		return FormatZip
	case "rar-part", "rar-old":
		return FormatRAR
	default:
		return ""
	}
}

func reportProgress(cb func(ExtractProgress), p ExtractProgress) {
	if cb != nil {
		cb(p)
	}
}
