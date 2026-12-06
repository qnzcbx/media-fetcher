package extractor

import (
	"context"
	"errors"
	"net/http"
)

// FileKind 区分网盘通用文件与目录节点。
type FileKind string

const (
	FileKindFile      FileKind = "file"
	FileKindDirectory FileKind = "directory"
)

// FileAccessState 描述分享或单文件的访问状态。
const (
	FileAccessReady            = "ready"
	FileAccessPasscodeRequired = "passcode_required"
	FileAccessPasscodeInvalid  = "passcode_invalid"
	FileAccessLoginRequired    = "login_required"
	FileAccessTransferRequired = "transfer_required"
	FileAccessUnavailable      = "unavailable"
)

var (
	// ErrPasscodeRequired 表示分享需要提供提取码。
	ErrPasscodeRequired = errors.New("extractor: 分享需要提取码")
	// ErrPasscodeInvalid 表示提供的提取码错误。
	ErrPasscodeInvalid = errors.New("extractor: 提取码错误")
	// ErrTransferRequired 表示该文件需要先经用户确认转存到个人网盘后再下载。
	ErrTransferRequired = errors.New("extractor: 需要先转存到个人网盘后再下载")
	// ErrCloudCapacityExceeded 表示个人网盘剩余空间不足以转存所选文件。
	ErrCloudCapacityExceeded = errors.New("extractor: 个人网盘剩余空间不足")
)

// FileItem 描述平台无关的通用网盘文件或目录元数据。
// 严禁包含 Windows 专属路径或前端不可见的临时签名凭证。
type FileItem struct {
	ID           string   `json:"id"`
	ParentID     string   `json:"parentId"`
	Name         string   `json:"name"`
	Kind         FileKind `json:"kind"` // "file" | "directory"
	Size         int64    `json:"size"` // -1 表示大小未知；0 表示真实零字节文件或目录
	MIMEType     string   `json:"mimeType,omitempty"`
	Extension    string   `json:"extension,omitempty"`
	ModifiedAt   int64    `json:"modifiedAt,omitempty"`
	RelativePath string   `json:"relativePath,omitempty"` // 平台无关的逻辑相对路径（POSIX 斜杠分隔）
	Hash         string   `json:"hash,omitempty"`
	Downloadable bool     `json:"downloadable"`
	AccessState  string   `json:"accessState,omitempty"`
	ShareToken   string   `json:"-"` // 仅留在 Go 内存中的单文件分享令牌，不暴露给前端
}

// FileShareWork 描述网盘分享根信息及首屏目录快照。
type FileShareWork struct {
	SiteID        string     `json:"siteId"`
	ShareID       string     `json:"shareId"`
	Title         string     `json:"title"`
	RootID        string     `json:"rootId"`
	SourceURL     string     `json:"sourceUrl"`
	NeedsPasscode bool       `json:"needsPasscode,omitempty"`
	PasscodeError string     `json:"passcodeError,omitempty"`
	NeedsLogin    bool       `json:"needsLogin,omitempty"`
	AccessState   string     `json:"accessState,omitempty"`
	Items         []FileItem `json:"items,omitempty"`
	Total         int        `json:"total,omitempty"`
	HasMore       bool       `json:"hasMore,omitempty"`
	NextPage      int        `json:"nextPage,omitempty"`
}

// FileDirectoryPage 描述单个网盘目录的分页列表结果。
type FileDirectoryPage struct {
	ParentID string     `json:"parentId"`
	Items    []FileItem `json:"items"`
	Total    int        `json:"total"`
	Page     int        `json:"page"`
	HasMore  bool       `json:"hasMore"`
}

// FileSelection 表示前端提交的单个文件或目录选择项（后端需重新校验归属与路径）。
type FileSelection struct {
	ID           string   `json:"id"`
	ParentID     string   `json:"parentId"`
	Kind         FileKind `json:"kind"`
	Name         string   `json:"name,omitempty"`
	RelativePath string   `json:"relativePath,omitempty"`
}

// FileDownloadOptions 描述网盘文件批量下载任务选项。
type FileDownloadOptions struct {
	TaskID              string          `json:"-"` // 运行时任务隔离标识，不持久化
	Passcode            string          `json:"passcode,omitempty"`
	Selections          []FileSelection `json:"selections"`
	ConfirmTransfer     bool            `json:"confirmTransfer,omitempty"`
	CleanupTempTransfer bool            `json:"cleanupTempTransfer,omitempty"`
	TransferDirName     string          `json:"transferDirName,omitempty"`
	AutoExtract         bool            `json:"autoExtract,omitempty"`
}

// FileDownloadPlan 描述实际执行下载时的单文件运行时计划（不持久化签名 URL 与凭证）。
type FileDownloadPlan struct {
	File               FileItem
	URL                string
	Headers            map[string]string
	Size               int64
	ETag               string
	SupportsRange      bool
	TransferredFID     string
	TempTransferDirFID string
}

// TransferRequirement 描述需要用户确认转存时的目标目录与空间信息。
type TransferRequirement struct {
	TargetDirName string
	RequiredBytes int64
	FreeBytes     int64
	TotalBytes    int64
}

func (e *TransferRequirement) Error() string {
	return ErrTransferRequired.Error()
}

func (e *TransferRequirement) Unwrap() error {
	return ErrTransferRequired
}

// FileShareExtractor 定义网盘分享浏览、目录展开与文件下载计划解析的公共契约。
type FileShareExtractor interface {
	Extractor
	ListShareDirectory(ctx context.Context, rawURL, passcode, accountID, parentID string, page int) (*FileDirectoryPage, error)
	ExpandFileSelections(ctx context.Context, rawURL, passcode, accountID string, selections []FileSelection) ([]FileItem, error)
	ResolveFileDownload(ctx context.Context, rawURL, accountID string, file FileItem, opts FileDownloadOptions) (*FileDownloadPlan, *http.Client, error)
	CleanupTransfer(ctx context.Context, accountID, tempDirFID string) error
}
