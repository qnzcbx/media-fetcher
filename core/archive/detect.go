package archive

import (
	"archive/tar"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

var (
	magicZipLocal = []byte{0x50, 0x4B, 0x03, 0x04}
	magicZipEmpty = []byte{0x50, 0x4B, 0x05, 0x06}
	magicZipSpan  = []byte{0x50, 0x4B, 0x07, 0x08}
	magicRAR4     = []byte{0x52, 0x61, 0x72, 0x21, 0x1A, 0x07, 0x00}
	magicRAR5     = []byte{0x52, 0x61, 0x72, 0x21, 0x1A, 0x07, 0x01, 0x00}
	magic7Z       = []byte{0x37, 0x7A, 0xBC, 0xAF, 0x27, 0x1C}
	magicGzip     = []byte{0x1F, 0x8B}
	magicBzip2    = []byte{0x42, 0x5A, 0x68}
	magicXZ       = []byte{0xFD, 0x37, 0x7A, 0x58, 0x5A, 0x00}
	magicZstd     = []byte{0x28, 0xB5, 0x2F, 0xFD}
)

// IsDocumentContainerExt 判断文件是否为 ZIP 封装的电子书/办公文档容器（如 EPUB/DOCX），
// 保持项目既有的文档/电子书打开方式，不误将其归类为普通压缩包。
func IsDocumentContainerExt(path string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(path))) {
	case ".epub", ".docx", ".xlsx", ".pptx", ".odt", ".ods", ".odp":
		return true
	default:
		return false
	}
}

// IsKnownArchiveFilename 判断文件名是否符合常见本地压缩包或分卷命名规则（用于 UI 图标与菜单展示）。
// 实际打开浏览与解压始终会再执行魔数探测。
func IsKnownArchiveFilename(name string) bool {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || IsDocumentContainerExt(base) {
		return false
	}
	if reSplit7zNum.MatchString(base) || reSplitZipNum.MatchString(base) ||
		reSplitZipZ.MatchString(base) || reRarPart.MatchString(base) || reRarOldVol.MatchString(base) {
		return true
	}
	lower := strings.ToLower(base)
	for _, suf := range []string{
		".zip", ".rar", ".7z",
		".tar", ".tar.gz", ".tgz", ".gz",
		".tar.bz2", ".tbz2",
		".tar.xz", ".txz",
		".tar.zst", ".tzst",
	} {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}

// DetectFormat 通过读取入口文件头部魔数（并在压缩流中探测 TAR 头部）识别真实压缩包格式。
func DetectFormat(entryPath string) (Format, error) {
	if IsDocumentContainerExt(entryPath) {
		return "", fmt.Errorf("%w：文档容器（%s）保留原有打开方式", ErrUnsupportedFormat, filepath.Ext(entryPath))
	}
	f, err := os.Open(entryPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	var hdr [512]byte
	n, err := io.ReadFull(f, hdr[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}
	buf := hdr[:n]
	if len(buf) < 2 {
		return "", ErrUnsupportedFormat
	}

	switch {
	case len(buf) >= 4 && (bytes.HasPrefix(buf, magicZipLocal) || bytes.HasPrefix(buf, magicZipEmpty) || bytes.HasPrefix(buf, magicZipSpan)):
		return FormatZip, nil
	case bytes.HasPrefix(buf, magicRAR5) || bytes.HasPrefix(buf, magicRAR4):
		return FormatRAR, nil
	case bytes.HasPrefix(buf, magic7Z):
		return Format7Z, nil
	case bytes.HasPrefix(buf, magicGzip):
		if looksLikeTarInsideStream(entryPath, FormatGzip) {
			return FormatTarGz, nil
		}
		return FormatGzip, nil
	case bytes.HasPrefix(buf, magicBzip2):
		if looksLikeTarInsideStream(entryPath, FormatTarBz2) {
			return FormatTarBz2, nil
		}
		return "", ErrUnsupportedFormat
	case bytes.HasPrefix(buf, magicXZ):
		if looksLikeTarInsideStream(entryPath, FormatTarXz) {
			return FormatTarXz, nil
		}
		return "", ErrUnsupportedFormat
	case bytes.HasPrefix(buf, magicZstd):
		if looksLikeTarInsideStream(entryPath, FormatTarZst) {
			return FormatTarZst, nil
		}
		return "", ErrUnsupportedFormat
	}

	// 检查未压缩 TAR（POSIX ustar 魔数位于偏移 257，或有效 TAR 头校验）
	if isValidTarHeader(buf) {
		return FormatTar, nil
	}
	return "", ErrUnsupportedFormat
}

func isValidTarHeader(buf []byte) bool {
	if len(buf) < 512 {
		return false
	}
	if bytes.Equal(buf[257:262], []byte("ustar")) {
		return true
	}
	// 使用标准库 tar.NewReader 验证一个头块是否可被合法解析
	tr := tar.NewReader(bytes.NewReader(buf))
	hdr, err := tr.Next()
	return err == nil && hdr != nil && hdr.Name != ""
}

func looksLikeTarInsideStream(path string, streamKind Format) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	var r io.Reader
	switch streamKind {
	case FormatGzip:
		gr, err := gzip.NewReader(f)
		if err != nil {
			return false
		}
		defer gr.Close()
		r = gr
	case FormatTarBz2:
		r = bzip2.NewReader(f)
	case FormatTarXz:
		xr, err := xz.NewReader(f)
		if err != nil {
			return false
		}
		r = xr
	case FormatTarZst:
		zr, err := zstd.NewReader(f)
		if err != nil {
			return false
		}
		defer zr.Close()
		r = zr
	default:
		return false
	}

	var probe [512]byte
	n, err := io.ReadFull(r, probe[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return false
	}
	return isValidTarHeader(probe[:n])
}
