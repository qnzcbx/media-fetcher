package archive

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	reSplit7zNum  = regexp.MustCompile(`(?i)^(.+)\.7z\.(\d{3,})$`)
	reSplitZipNum = regexp.MustCompile(`(?i)^(.+)\.zip\.(\d{3,})$`)
	reSplitZipZ   = regexp.MustCompile(`(?i)^(.+)\.z(\d{2,})$`)
	reRarPart     = regexp.MustCompile(`(?i)^(.+)\.part(\d+)\.rar$`)
	reRarOldVol   = regexp.MustCompile(`(?i)^(.+)\.r(\d{2,})$`)
)

// VolumeSet 描述单卷或分卷压缩包的入口文件、有序卷列表与缺失分卷诊断。
type VolumeSet struct {
	EntryPath      string
	RequestedPath  string
	BaseStem       string
	Kind           string // "single", "7z-split", "zip-split", "zip-z", "rar-part", "rar-old"
	IsMultiVolume  bool
	Volumes        []string
	MissingVolumes []string
	TotalSize      int64
}

// ResolveVolumeSet 识别给定路径所属的压缩包（支持从任意分卷点开），
// 定位主入口分卷并核验同目录下连续分卷的完整性，严禁混拼不同前缀的压缩包。
func ResolveVolumeSet(rawPath string) (*VolumeSet, error) {
	absPath, err := filepath.Abs(strings.TrimSpace(rawPath))
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%w：目标路径是文件夹而非压缩包", ErrUnsupportedFormat)
	}

	dir := filepath.Dir(absPath)
	base := filepath.Base(absPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	// 1. 7z 数字分卷：foo.7z.001 / foo.7z.002 ...
	if m := reSplit7zNum.FindStringSubmatch(base); m != nil {
		return resolveNumericSplit(dir, absPath, m[1], ".7z.", len(m[2]), "7z-split", entries)
	}
	// 2. ZIP 数字分卷：foo.zip.001 / foo.zip.002 ...
	if m := reSplitZipNum.FindStringSubmatch(base); m != nil {
		return resolveNumericSplit(dir, absPath, m[1], ".zip.", len(m[2]), "zip-split", entries)
	}
	// 3. RAR part 分卷：foo.part1.rar / foo.part01.rar ...
	if m := reRarPart.FindStringSubmatch(base); m != nil {
		return resolveRarPartSplit(dir, absPath, m[1], len(m[2]), entries)
	}
	// 4. 旧式 RAR 分卷：foo.rar + foo.r00 / foo.r01 ...
	if m := reRarOldVol.FindStringSubmatch(base); m != nil {
		return resolveRarOldSplit(dir, absPath, m[1], entries)
	}
	// 5. ZIP .z01 分卷：foo.z01 / foo.z02 ... + foo.zip
	if m := reSplitZipZ.FindStringSubmatch(base); m != nil {
		return resolveZipZSplit(dir, absPath, m[1], entries)
	}

	lowerBase := strings.ToLower(base)
	// 若用户直接点击了 foo.rar，顺便检查同目录是否存在 foo.r00 等旧式分卷。
	if strings.HasSuffix(lowerBase, ".rar") {
		stem := base[:len(base)-4]
		if hasSiblingPattern(entries, stem, reRarOldVol) {
			return resolveRarOldSplit(dir, absPath, stem, entries)
		}
	}
	// 若用户直接点击了 foo.zip，顺便检查同目录是否存在 foo.z01 等分卷。
	if strings.HasSuffix(lowerBase, ".zip") {
		stem := base[:len(base)-4]
		if hasSiblingPattern(entries, stem, reSplitZipZ) {
			return resolveZipZSplit(dir, absPath, stem, entries)
		}
	}

	return &VolumeSet{
		EntryPath:     absPath,
		RequestedPath: absPath,
		BaseStem:      ArchiveDisplayStem(base),
		Kind:          "single",
		IsMultiVolume: false,
		Volumes:       []string{absPath},
		TotalSize:     info.Size(),
	}, nil
}

func hasSiblingPattern(entries []os.DirEntry, prefix string, re *regexp.Regexp) bool {
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := re.FindStringSubmatch(e.Name())
		if m != nil && strings.EqualFold(m[1], prefix) {
			return true
		}
	}
	return false
}

func resolveNumericSplit(dir, requestedPath, prefix, midExt string, width int, kind string, entries []os.DirEntry) (*VolumeSet, error) {
	if width < 3 {
		width = 3
	}
	var re *regexp.Regexp
	if kind == "7z-split" {
		re = reSplit7zNum
	} else {
		re = reSplitZipNum
	}
	byIdx := make(map[int]string)
	maxIdx := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := re.FindStringSubmatch(e.Name())
		if m == nil || !strings.EqualFold(m[1], prefix) {
			continue
		}
		idx, err := strconv.Atoi(m[2])
		if err != nil || idx <= 0 {
			continue
		}
		byIdx[idx] = filepath.Join(dir, e.Name())
		if idx > maxIdx {
			maxIdx = idx
		}
	}

	var volumes []string
	var missing []string
	var totalSize int64
	for i := 1; i <= maxIdx; i++ {
		if p, ok := byIdx[i]; ok {
			volumes = append(volumes, p)
			if fi, err := os.Stat(p); err == nil {
				totalSize += fi.Size()
			}
		} else {
			missing = append(missing, fmt.Sprintf("%s%s%0*d", prefix, midExt, width, i))
		}
	}
	entryPath := byIdx[1]
	if entryPath == "" {
		entryPath = requestedPath
	}
	return &VolumeSet{
		EntryPath:      entryPath,
		RequestedPath:  requestedPath,
		BaseStem:       prefix,
		Kind:           kind,
		IsMultiVolume:  true,
		Volumes:        volumes,
		MissingVolumes: missing,
		TotalSize:      totalSize,
	}, nil
}

func resolveRarPartSplit(dir, requestedPath, prefix string, width int, entries []os.DirEntry) (*VolumeSet, error) {
	byIdx := make(map[int]string)
	maxIdx := 0
	minWidth := width
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := reRarPart.FindStringSubmatch(e.Name())
		if m == nil || !strings.EqualFold(m[1], prefix) {
			continue
		}
		idx, err := strconv.Atoi(m[2])
		if err != nil || idx <= 0 {
			continue
		}
		if len(m[2]) > minWidth {
			minWidth = len(m[2])
		}
		byIdx[idx] = filepath.Join(dir, e.Name())
		if idx > maxIdx {
			maxIdx = idx
		}
	}

	var volumes []string
	var missing []string
	var totalSize int64
	for i := 1; i <= maxIdx; i++ {
		if p, ok := byIdx[i]; ok {
			volumes = append(volumes, p)
			if fi, err := os.Stat(p); err == nil {
				totalSize += fi.Size()
			}
		} else {
			missing = append(missing, fmt.Sprintf("%s.part%0*d.rar", prefix, minWidth, i))
		}
	}
	entryPath := byIdx[1]
	if entryPath == "" {
		entryPath = requestedPath
	}
	return &VolumeSet{
		EntryPath:      entryPath,
		RequestedPath:  requestedPath,
		BaseStem:       prefix,
		Kind:           "rar-part",
		IsMultiVolume:  true,
		Volumes:        volumes,
		MissingVolumes: missing,
		TotalSize:      totalSize,
	}, nil
}

func resolveRarOldSplit(dir, requestedPath, prefix string, entries []os.DirEntry) (*VolumeSet, error) {
	var mainRar string
	byIdx := make(map[int]string)
	maxIdx := -1
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.EqualFold(name, prefix+".rar") {
			mainRar = filepath.Join(dir, name)
			continue
		}
		m := reRarOldVol.FindStringSubmatch(name)
		if m == nil || !strings.EqualFold(m[1], prefix) {
			continue
		}
		idx, err := strconv.Atoi(m[2])
		if err != nil || idx < 0 {
			continue
		}
		byIdx[idx] = filepath.Join(dir, name)
		if idx > maxIdx {
			maxIdx = idx
		}
	}
	var volumes []string
	var missing []string
	var totalSize int64
	if mainRar != "" {
		volumes = append(volumes, mainRar)
		if fi, err := os.Stat(mainRar); err == nil {
			totalSize += fi.Size()
		}
	} else {
		missing = append(missing, prefix+".rar")
	}
	for i := 0; i <= maxIdx; i++ {
		if p, ok := byIdx[i]; ok {
			volumes = append(volumes, p)
			if fi, err := os.Stat(p); err == nil {
				totalSize += fi.Size()
			}
		} else {
			missing = append(missing, fmt.Sprintf("%s.r%02d", prefix, i))
		}
	}
	entryPath := mainRar
	if entryPath == "" {
		entryPath = requestedPath
	}
	return &VolumeSet{
		EntryPath:      entryPath,
		RequestedPath:  requestedPath,
		BaseStem:       prefix,
		Kind:           "rar-old",
		IsMultiVolume:  true,
		Volumes:        volumes,
		MissingVolumes: missing,
		TotalSize:      totalSize,
	}, nil
}

func resolveZipZSplit(dir, requestedPath, prefix string, entries []os.DirEntry) (*VolumeSet, error) {
	var mainZip string
	byIdx := make(map[int]string)
	maxIdx := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.EqualFold(name, prefix+".zip") {
			mainZip = filepath.Join(dir, name)
			continue
		}
		m := reSplitZipZ.FindStringSubmatch(name)
		if m == nil || !strings.EqualFold(m[1], prefix) {
			continue
		}
		idx, err := strconv.Atoi(m[2])
		if err != nil || idx <= 0 {
			continue
		}
		byIdx[idx] = filepath.Join(dir, name)
		if idx > maxIdx {
			maxIdx = idx
		}
	}
	var volumes []string
	var missing []string
	var totalSize int64
	for i := 1; i <= maxIdx; i++ {
		if p, ok := byIdx[i]; ok {
			volumes = append(volumes, p)
			if fi, err := os.Stat(p); err == nil {
				totalSize += fi.Size()
			}
		} else {
			missing = append(missing, fmt.Sprintf("%s.z%02d", prefix, i))
		}
	}
	if mainZip != "" {
		volumes = append(volumes, mainZip)
		if fi, err := os.Stat(mainZip); err == nil {
			totalSize += fi.Size()
		}
	} else {
		missing = append(missing, prefix+".zip")
	}
	entryPath := mainZip
	if entryPath == "" {
		entryPath = requestedPath
	}
	return &VolumeSet{
		EntryPath:      entryPath,
		RequestedPath:  requestedPath,
		BaseStem:       prefix,
		Kind:           "zip-z",
		IsMultiVolume:  true,
		Volumes:        volumes,
		MissingVolumes: missing,
		TotalSize:      totalSize,
	}, nil
}

// ArchiveDisplayStem 提取适合作为默认解压目录名的压缩包主干名。
func ArchiveDisplayStem(filename string) string {
	base := filepath.Base(strings.TrimSpace(filename))
	if m := reSplit7zNum.FindStringSubmatch(base); m != nil {
		return m[1]
	}
	if m := reSplitZipNum.FindStringSubmatch(base); m != nil {
		return m[1]
	}
	if m := reSplitZipZ.FindStringSubmatch(base); m != nil {
		return m[1]
	}
	if m := reRarPart.FindStringSubmatch(base); m != nil {
		return m[1]
	}
	if m := reRarOldVol.FindStringSubmatch(base); m != nil {
		return m[1]
	}
	lower := strings.ToLower(base)
	for _, compound := range []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst"} {
		if strings.HasSuffix(lower, compound) {
			return base[:len(base)-len(compound)]
		}
	}
	ext := filepath.Ext(base)
	if ext != "" && len(ext) < len(base) {
		return base[:len(base)-len(ext)]
	}
	return base
}

type volumeSlice struct {
	file   *os.File
	start  int64
	end    int64 // exclusive
	length int64
}

// multiVolumeReaderAt 以零拷贝方式把连续分卷拼装为单一 io.ReaderAt，
// 避免先把几 GB 的分卷文件复制拼成一个巨大临时文件。
type multiVolumeReaderAt struct {
	parts     []volumeSlice
	totalSize int64
}

func openMultiVolumeReaderAt(paths []string) (*multiVolumeReaderAt, error) {
	if len(paths) == 0 {
		return nil, ErrMissingVolume
	}
	mv := &multiVolumeReaderAt{
		parts: make([]volumeSlice, 0, len(paths)),
	}
	var offset int64
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			_ = mv.Close()
			return nil, err
		}
		fi, err := f.Stat()
		if err != nil {
			_ = f.Close()
			_ = mv.Close()
			return nil, err
		}
		sz := fi.Size()
		mv.parts = append(mv.parts, volumeSlice{
			file:   f,
			start:  offset,
			end:    offset + sz,
			length: sz,
		})
		offset += sz
	}
	mv.totalSize = offset
	return mv, nil
}

func (m *multiVolumeReaderAt) Size() int64 { return m.totalSize }

func (m *multiVolumeReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("archive: invalid negative offset %d", off)
	}
	if off >= m.totalSize {
		return 0, io.EOF
	}
	idx := sort.Search(len(m.parts), func(i int) bool {
		return m.parts[i].end > off
	})
	totalRead := 0
	for totalRead < len(p) && idx < len(m.parts) {
		part := m.parts[idx]
		localOff := off - part.start
		if localOff < 0 {
			localOff = 0
		}
		avail := part.length - localOff
		if avail <= 0 {
			idx++
			continue
		}
		want := len(p) - totalRead
		if int64(want) > avail {
			want = int(avail)
		}
		n, err := part.file.ReadAt(p[totalRead:totalRead+want], localOff)
		totalRead += n
		off += int64(n)
		if err != nil && err != io.EOF {
			return totalRead, err
		}
		if n < want {
			break
		}
		idx++
	}
	if totalRead < len(p) {
		return totalRead, io.EOF
	}
	return totalRead, nil
}

func (m *multiVolumeReaderAt) Close() error {
	var firstErr error
	for _, part := range m.parts {
		if part.file != nil {
			if err := part.file.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	m.parts = nil
	return firstErr
}
