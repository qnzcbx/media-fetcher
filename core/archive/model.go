package archive

import "errors"

// Format 表示已识别的本地压缩包格式（基于魔数与格式结构判定，而非仅凭扩展名）。
type Format string

const (
	FormatZip    Format = "zip"
	FormatRAR    Format = "rar"
	Format7Z     Format = "7z"
	FormatTar    Format = "tar"
	FormatTarGz  Format = "tar.gz"
	FormatGzip   Format = "gzip"
	FormatTarBz2 Format = "tar.bz2"
	FormatTarXz  Format = "tar.xz"
	FormatTarZst Format = "tar.zst"
)

// EntryKind 区分压缩包内普通文件、目录以及被严格拒绝的危险特殊条目。
type EntryKind string

const (
	EntryKindFile      EntryKind = "file"
	EntryKindDirectory EntryKind = "directory"
	EntryKindSymlink   EntryKind = "symlink"
	EntryKindHardlink  EntryKind = "hardlink"
	EntryKindSpecial   EntryKind = "special"
)

// DestinationMode 定义解压目标目录策略。
type DestinationMode string

const (
	// DestinationSibling 默认模式：在压缩包同级创建独立同名文件夹（已存在时自动顺延后缀，避免污染原目录）。
	DestinationSibling DestinationMode = "sibling"
	// DestinationCustom 解压到用户显式指定的目录（已有同名文件绝不覆盖，自动顺延）。
	DestinationCustom DestinationMode = "custom"
	// DestinationCurrent 解压到压缩包当前所在目录（已有同名文件绝不覆盖，自动顺延）。
	DestinationCurrent DestinationMode = "current"
)

var (
	// ErrPasswordRequired 表示压缩包或其条目已加密且未提供密码。
	ErrPasswordRequired = errors.New("archive: 压缩包已加密，需要输入密码")
	// ErrPasswordInvalid 表示提供的解压密码不正确。
	ErrPasswordInvalid = errors.New("archive: 解压密码错误")
	// ErrMissingVolume 表示分卷压缩包缺少必要分卷文件。
	ErrMissingVolume = errors.New("archive: 分卷压缩包缺少分卷文件")
	// ErrCorruptArchive 表示压缩包头部或数据块损坏、截断或校验失败。
	ErrCorruptArchive = errors.New("archive: 压缩包文件损坏或不完整")
	// ErrUnsupportedFormat 表示文件不是受支持的压缩包格式（或属于文档容器如 EPUB/DOCX）。
	ErrUnsupportedFormat = errors.New("archive: 不支持的压缩包格式")
	// ErrUnsupportedCrypto 表示压缩包使用了当前纯 Go 解码器不支持的加密或压缩算法。
	ErrUnsupportedCrypto = errors.New("archive: 不支持的压缩或加密算法")
	// ErrUnsafeArchivePath 表示压缩包包含路径穿越、绝对路径、符号链接、硬链接、ADS 或保留设备名等危险条目。
	ErrUnsafeArchivePath = errors.New("archive: 压缩包包含不安全路径或链接条目，已拒绝解压")
	// ErrDiskSpaceInsufficient 表示目标磁盘剩余空间不足以容纳解压内容。
	ErrDiskSpaceInsufficient = errors.New("archive: 目标磁盘剩余空间不足")
	// ErrResourceLimitExceeded 表示压缩包条目数、单文件体积、总解压体积或异常膨胀率超出安全上限。
	ErrResourceLimitExceeded = errors.New("archive: 压缩包规模超出安全解压上限")
	// ErrEmptySelection 表示用户未选择任何可解压的有效条目。
	ErrEmptySelection = errors.New("archive: 未选择任何可解压的文件")
)

const (
	DefaultMaxEntries     = 50000
	DefaultMaxFileBytes   = int64(64) << 30  // 64 GiB 单文件上限，兼容常见大体积网盘压缩包
	DefaultMaxTotalBytes  = int64(256) << 30 // 256 GiB 总解压体积上限
	DefaultMinFreeMargin  = int64(32) << 20  // 预留 32 MiB 磁盘安全余量
	DefaultBombThreshold  = int64(256) << 20 // 超过 256 MiB 才检查异常压缩比，避免小文本/稀疏文件误判
	DefaultMaxExpandRatio = int64(200)
)

// Limits 定义本地解压的资源边界限制。零值字段自动回落到安全默认值。
type Limits struct {
	MaxEntries     int
	MaxFileBytes   int64
	MaxTotalBytes  int64
	MinFreeMargin  int64
	MaxExpandRatio int64
}

func (l Limits) normalized() Limits {
	if l.MaxEntries <= 0 {
		l.MaxEntries = DefaultMaxEntries
	}
	if l.MaxFileBytes <= 0 {
		l.MaxFileBytes = DefaultMaxFileBytes
	}
	if l.MaxTotalBytes <= 0 {
		l.MaxTotalBytes = DefaultMaxTotalBytes
	}
	if l.MinFreeMargin <= 0 {
		l.MinFreeMargin = DefaultMinFreeMargin
	}
	if l.MaxExpandRatio <= 0 {
		l.MaxExpandRatio = DefaultMaxExpandRatio
	}
	return l
}

// Entry 描述压缩包内的单个逻辑条目元数据（平台无关 POSIX 路径）。
type Entry struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Path           string    `json:"path"`
	RawPath        string    `json:"rawPath,omitempty"`
	ParentPath     string    `json:"parentPath"`
	Kind           EntryKind `json:"kind"`
	Size           int64     `json:"size"`           // -1 表示大小未知；0 表示真实零字节文件或目录
	CompressedSize int64     `json:"compressedSize"` // -1 表示未知
	ModifiedAt     int64     `json:"modifiedAt,omitempty"`
	Encrypted      bool      `json:"encrypted,omitempty"`
	Extractable    bool      `json:"extractable"`
	UnsafeReason   string    `json:"unsafeReason,omitempty"`
}

// ArchiveInfo 描述压缩包的整体识别结果、加密状态与分卷完整性。
type ArchiveInfo struct {
	Path                  string   `json:"path"`
	RequestedPath         string   `json:"requestedPath,omitempty"`
	Name                  string   `json:"name"`
	Format                Format   `json:"format"`
	FileSize              int64    `json:"fileSize"`
	EntryCount            int      `json:"entryCount"` // -1 表示目录头加密，需先输入密码后统计
	TotalUncompressedSize int64    `json:"totalUncompressedSize"`
	Encrypted             bool     `json:"encrypted"`
	NeedsPasswordToList   bool     `json:"needsPasswordToList"`
	IsMultiVolume         bool     `json:"isMultiVolume"`
	VolumeCount           int      `json:"volumeCount"`
	Volumes               []string `json:"volumes,omitempty"`
	MissingVolumes        []string `json:"missingVolumes,omitempty"`
	Solid                 bool     `json:"solid"`
}

// ListPage 描述压缩包某逻辑目录的分页视图。
type ListPage struct {
	DirPath  string  `json:"dirPath"`
	Items    []Entry `json:"items"`
	Total    int     `json:"total"`
	Page     int     `json:"page"`
	PageSize int     `json:"pageSize"`
	HasMore  bool    `json:"hasMore"`
}

// ExtractProgress 汇报流式解压的真实进度。
type ExtractProgress struct {
	CurrentEntry     string `json:"currentEntry"`
	CompletedEntries int    `json:"completedEntries"`
	TotalEntries     int    `json:"totalEntries"`
	ExtractedBytes   int64  `json:"extractedBytes"`
	TotalBytes       int64  `json:"totalBytes"` // -1 表示总解压大小未知
	Indeterminate    bool   `json:"indeterminate"`
}

// ExtractOptions 配置压缩包解压目标、条目筛选、内存密码与限额。
type ExtractOptions struct {
	Mode           DestinationMode       `json:"mode,omitempty"`
	DestinationDir string                `json:"destinationDir,omitempty"`
	SelectedPaths  []string              `json:"selectedPaths,omitempty"`
	Password       string                `json:"-"` // 严禁序列化或持久化解压密码
	Limits         Limits                `json:"-"`
	OnProgress     func(ExtractProgress) `json:"-"`
}

// ExtractResult 返回安全落盘的解压摘要。
type ExtractResult struct {
	OutputDir          string   `json:"outputDir"`
	ExtractedFiles     []string `json:"extractedFiles,omitempty"`
	ExtractedCount     int      `json:"extractedCount"`
	SkippedUnsafeCount int      `json:"skippedUnsafeCount,omitempty"`
	TotalBytes         int64    `json:"totalBytes"`
}
