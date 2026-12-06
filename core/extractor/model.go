package extractor

import "time"

// MediaType 标识解析出的媒体主要类型。
type MediaType string

const (
	MediaTypeVideo    MediaType = "video"
	MediaTypeAudio    MediaType = "audio"
	MediaTypeImage    MediaType = "image"
	MediaTypeAnimated MediaType = "animated"
	MediaTypeDocument MediaType = "document"
	MediaTypeFile     MediaType = "file"
)

// VideoStream 描述单个可下载的视频流轨道信息。
type VideoStream struct {
	HasAudio        bool              `json:"has_audio,omitempty"` // 已确认此下载规格包含音轨
	Animated        bool              `json:"animated,omitempty"`  // 平台提供的无声 MP4 动图
	FrameRate       string            `json:"frame_rate,omitempty"`
	DynamicRange    string            `json:"dynamic_range,omitempty"`
	MIMEType        string            `json:"mime_type,omitempty"`
	Size            int64             `json:"size,omitempty"`
	SizeEstimate    int64             `json:"size_estimate,omitempty"`
	ID              int               `json:"id"`                          // 兼容既有整数画质/格式代码（例如 Bilibili 116/80 或 YouTube itag）
	QualityGroupKey string            `json:"quality_group_key,omitempty"` // 前端画质卡片分组键（如 "1080p-60fps-SDR"）；为空时回退按 ID 分组
	StreamKey       string            `json:"stream_key,omitempty"`        // 平台内唯一轨道键，用于精确选择与下载前重解析匹配
	Container       string            `json:"container,omitempty"`         // 源容器格式（如 "mp4"、"webm"）
	Headers         map[string]string `json:"-"`                           // 下载该轨道所需的经过筛选的请求头
	ChunkSize       int64             `json:"-"`                           // 建议顺序 Range 分块大小（字节）；0 表示整文件下载
	QualityLabel    string            `json:"quality_label"`               // 可读画质标签（例如 "1080P60", "1080P", "720P", "480P"）
	Width           int               `json:"width"`
	Height          int               `json:"height"`
	Codec           string            `json:"codec"` // 编码格式（例如 "avc1.640028", "hev1.1.6.L120.90", "av01.0.08M.10", "vp9"）
	Bandwidth       int64             `json:"bandwidth"`
	URL             string            `json:"-"`
	BackupURLs      []string          `json:"-"`
	NeedAuth        bool              `json:"need_auth"`
}

// AudioStream 描述单个可下载的音频流轨道信息。
type AudioStream struct {
	Kind       string            `json:"kind,omitempty"`
	MIMEType   string            `json:"mime_type,omitempty"`
	Size       int64             `json:"size,omitempty"`
	ID         int               `json:"id"`                   // 兼容既有整数音质/格式代码（例如 30280 (192K), 30232 (132K)）
	StreamKey  string            `json:"stream_key,omitempty"` // 平台内唯一轨道键（如 "140"、"140-drc"、"251"）
	Container  string            `json:"container,omitempty"`  // 源容器格式（如 "m4a"、"webm"）
	Headers    map[string]string `json:"-"`                    // 下载该轨道所需的经过筛选的请求头
	ChunkSize  int64             `json:"-"`                    // 建议顺序 Range 分块大小（字节）；0 表示整文件下载
	Quality    string            `json:"quality"`
	Codec      string            `json:"codec"`
	Bandwidth  int64             `json:"bandwidth"`
	URL        string            `json:"-"`
	BackupURLs []string          `json:"-"`
}

// ImageItem 描述独立静态图片资源（例如 Lofter 图片博文图片项）。
type ImageItem struct {
	Index      int      `json:"index"`
	URL        string   `json:"url"`
	BackupURLs []string `json:"-"`
	Filename   string   `json:"filename,omitempty"`
	Size       int64    `json:"size,omitempty"`
}

// LofterWork 是正文预览与原文导出的共同来源。
type LofterWork struct {
	CollectionCoverURL string   `json:"-"`
	PublishedAt        int64    `json:"publishedAt,omitempty"`
	WordCount          int      `json:"wordCount"`
	Paragraphs         []string `json:"paragraphs"`
	Truncated          bool     `json:"truncated,omitempty"`
	CollectionURL      string   `json:"collectionUrl,omitempty"`
	HTML               string   `json:"-"`
}

// ArticleWork 描述单篇可预览、可归档的公共图文文章或帖子正文。
type ArticleWork struct {
	ID            string      `json:"id,omitempty"`
	Kind          string      `json:"kind,omitempty"` // "post" | "long_post" | "article"
	Title         string      `json:"title,omitempty"`
	Author        string      `json:"author,omitempty"`
	AuthorHandle  string      `json:"authorHandle,omitempty"`
	SourceURL     string      `json:"sourceUrl,omitempty"`
	CoverURL      string      `json:"coverUrl,omitempty"`
	PublishedAt   int64       `json:"publishedAt,omitempty"`
	UpdatedAt     int64       `json:"updatedAt,omitempty"`
	WordCount     int         `json:"wordCount"`
	Paragraphs    []string    `json:"paragraphs"`
	Truncated     bool        `json:"truncated,omitempty"`
	Complete      bool        `json:"complete"`
	DefaultFormat string      `json:"defaultFormat,omitempty"` // "md" | "epub"
	HTML          string      `json:"-"`
	Images        []ImageItem `json:"-"`
}

type LofterCollection struct {
	CoverURL    string                 `json:"-"`
	Description string                 `json:"description,omitempty"`
	Total       int                    `json:"total"`
	Works       []LofterCollectionItem `json:"works"`
}

type LofterCollectionItem struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	SourceURL   string `json:"sourceUrl,omitempty"`
	Kind        string `json:"kind,omitempty"`
	WordCount   int    `json:"wordCount,omitempty"`
	ImageCount  *int   `json:"imageCount"` // nil 表示未知，0 表示确认无图。
	Unavailable bool   `json:"unavailable,omitempty"`
}

// Episode 是可以选择的单集，下载时按 URL 重新解析。
type Episode struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// MediaItem 表示同一帖子中具有独立资源身份和画质的媒体。
type MediaItem struct {
	ID                 string                       `json:"id"`
	PostID             string                       `json:"postId"`
	Index              int                          `json:"index"` // 上游媒体顺序；显式链接使用平台指定序号
	Type               MediaType                    `json:"type"`
	Title              string                       `json:"title"`
	CoverURL           string                       `json:"coverUrl"`
	DurationSeconds    float64                      `json:"durationSeconds"`
	SourceURL          string                       `json:"sourceUrl"`
	ProgressiveStreams []VideoStream                `json:"progressiveStreams"` // 独立下载规格，包含图片原文件
	DownloadPlans      map[string]MediaDownloadPlan `json:"-"`                  // 按规格键查找，仅保存在 Go 内存中。
}

type MediaDownloadKind string

const (
	DownloadImage       MediaDownloadKind = "image"
	DownloadProgressive MediaDownloadKind = "progressive"
	DownloadSilent      MediaDownloadKind = "silent"
	DownloadMux         MediaDownloadKind = "mux"
)

// MediaDownloadPlan 描述同一个规格的实际轨道，独立于解析来源。
type MediaDownloadPlan struct {
	Kind  MediaDownloadKind
	Main  MediaDownloadTrack
	Audio MediaDownloadTrack
}

type MediaDownloadTrack struct {
	URL, Codec    string
	Size          int64
	Width, Height int
	Range         bool
	PrefixBytes   int
	PrefixHash    string
}

// MediaInfo 统一且结构化地承载自各站点解析出的媒体资源元数据与流描述符。
type MediaInfo struct {
	BookSource       *BookSourceWork   `json:"book_source,omitempty"`
	Episodes         []Episode         `json:"episodes,omitempty"`
	SeasonTitle      string            `json:"season_title,omitempty"`
	EpisodeTitle     string            `json:"episode_title,omitempty"`
	SiteID           string            `json:"site_id"`
	ID               string            `json:"id"`
	Title            string            `json:"title"`
	Author           string            `json:"author,omitempty"`
	CoverURL         string            `json:"cover_url,omitempty"`
	Duration         time.Duration     `json:"duration,omitempty"`
	Type             MediaType         `json:"type"`
	IsAnonymous      bool              `json:"is_anonymous"`
	UsedAccountID    string            `json:"used_account_id,omitempty"`
	MediaItems       []MediaItem       `json:"media_items,omitempty"`
	UnavailableMedia int               `json:"unavailable_media,omitempty"`
	VideoStreams     []VideoStream     `json:"video_streams,omitempty"`
	AudioStreams     []AudioStream     `json:"audio_streams,omitempty"`
	Images           []ImageItem       `json:"images,omitempty"`
	Article          *ArticleWork      `json:"article,omitempty"`
	FileShare        *FileShareWork    `json:"file_share,omitempty"`
	LofterWork       *LofterWork       `json:"lofter_work,omitempty"`
	LofterCollection *LofterCollection `json:"lofter_collection,omitempty"`
	SourceURL        string            `json:"source_url"`
}

// ExtractOptions 配置解析调用的参数与认证要求。
type ExtractOptions struct {
	AccountID   string // 可选：指定要使用的站点账号 ID。若为空则使用匿名模式。
	RequireAuth bool   // 若为 true，凭据不可用时报错 ErrCredentialExpired，严禁静默回退至匿名低画质。
	Passcode    string // 可选：网盘分享提取码。
}

// BookChapterAccess 描述章节的访问权限状态。
const (
	ChapterAccessAvailable   = "available"
	ChapterAccessLocked      = "locked"
	ChapterAccessAuthorized  = "authorized"
	ChapterAccessUnknown     = "unknown"
	ChapterAccessUnavailable = "unavailable"
)

type BookSourceChapter struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Volume       string `json:"volume"`
	Order        int    `json:"order,omitempty"`
	URL          string `json:"-"`
	Locked       bool   `json:"locked"`
	AccessStatus string `json:"accessStatus,omitempty"`
}

// BookWorkOrigin 记录作品原始平台的规范身份，独立于当前选中的正文来源。
type BookWorkOrigin struct {
	SiteID       string `json:"siteId"`
	WorkID       string `json:"workId"`
	Title        string `json:"title"`
	Author       string `json:"author,omitempty"`
	SourceURL    string `json:"sourceUrl"`
	SourceName   string `json:"sourceName"`
	ChapterCount int    `json:"chapterCount,omitempty"`
}

// BookTextSource 描述同一作品实际可用的正文来源选项。
type BookTextSource struct {
	Kind            string `json:"kind"` // "original" | "alternative"
	SourceID        string `json:"sourceId"`
	SourceName      string `json:"sourceName"`
	SourceURL       string `json:"sourceUrl"`
	Title           string `json:"title,omitempty"`
	Author          string `json:"author,omitempty"`
	ChapterCount    int    `json:"chapterCount,omitempty"`
	Edition         string `json:"edition,omitempty"`
	Revision        string `json:"revision"`
	Active          bool   `json:"active"`
	MatchConfidence string `json:"matchConfidence,omitempty"` // "high" | "insufficient" | "mismatch"
	MatchNote       string `json:"matchNote,omitempty"`
}

type BookSourceWork struct {
	CoverPreview         string              `json:"coverPreview,omitempty"`
	ID                   string              `json:"id"`
	Title                string              `json:"title"`
	Author               string              `json:"author"`
	Description          string              `json:"description"`
	Cover                string              `json:"cover"`
	Language             string              `json:"language"`
	Status               string              `json:"status,omitempty"`
	Edition              string              `json:"edition,omitempty"`
	ChapterCount         int                 `json:"chapterCount,omitempty"`
	SourceID             string              `json:"sourceId"`
	SourceName           string              `json:"sourceName"`
	SourceURL            string              `json:"sourceUrl"`
	Revision             string              `json:"revision"`
	ActiveSourceKind     string              `json:"activeSourceKind,omitempty"`
	HasSearchableSources bool                `json:"hasSearchableSources,omitempty"`
	Origin               *BookWorkOrigin     `json:"origin,omitempty"`
	Sources              []BookTextSource    `json:"sources,omitempty"`
	MatchWarning         string              `json:"matchWarning,omitempty"`
	Chapters             []BookSourceChapter `json:"chapters"`
}
