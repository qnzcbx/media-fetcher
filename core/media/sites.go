// Package media 组织站点装配和两个入口共享的媒体业务。
package media

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"media-fetcher/core/auth"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/baidu"
	"media-fetcher/core/extractor/bilibili"
	"media-fetcher/core/extractor/bluesky"
	"media-fetcher/core/extractor/fanqie"
	"media-fetcher/core/extractor/instagram"
	"media-fetcher/core/extractor/jjwxc"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/extractor/pinterest"
	"media-fetcher/core/extractor/qidian"
	"media-fetcher/core/extractor/qqreader"
	"media-fetcher/core/extractor/quark"
	"media-fetcher/core/extractor/threads"
	"media-fetcher/core/extractor/tiktok"
	"media-fetcher/core/extractor/twitter"
	"media-fetcher/core/extractor/xiaohongshu"
	"media-fetcher/core/extractor/xunlei"
	"media-fetcher/core/extractor/youtube"
)

func NewRegistry(credService *auth.CredentialService) *extractor.Registry {
	reg := extractor.NewRegistry()
	reg.Register(bilibili.New(credService))
	reg.Register(youtube.New())
	reg.Register(twitter.New(credService))
	reg.Register(bluesky.New())
	reg.Register(instagram.New())
	reg.Register(threads.New())
	reg.Register(tiktok.New())
	reg.Register(pinterest.New())
	reg.Register(xiaohongshu.New())
	reg.Register(lofter.New(credService))
	reg.Register(fanqie.New())
	reg.Register(jjwxc.New())
	reg.Register(qidian.New())
	reg.Register(qqreader.New())
	reg.Register(quark.New(credService))
	reg.Register(baidu.New(credService))
	reg.Register(xunlei.New(credService))
	return reg
}

// IsFileShareSite 判断站点是否为网盘文件分享平台。
func IsFileShareSite(site string) bool {
	return site == quark.SiteID || site == baidu.SiteID || site == xunlei.SiteID
}

func IsCollectionSite(site string) bool {
	switch site {
	case "twitter", bluesky.SiteID, instagram.SiteID, threads.SiteID, tiktok.SiteID, pinterest.SiteID, xiaohongshu.SiteID:
		return true
	default:
		return false
	}
}

// IsNativeBookSite 判断站点是否为采用统一 NativeBookExtractor 契约的原生文学平台。
func IsNativeBookSite(site string) bool {
	switch site {
	case fanqie.SiteID, jjwxc.SiteID, qidian.SiteID, qqreader.SiteID:
		return true
	default:
		return false
	}
}

// OpenBatch 为同一任务共享解析及下载会话。
func OpenBatch(ext extractor.Extractor, raw string) (func(context.Context, extractor.ExtractOptions) (*extractor.MediaInfo, error), downloader.MediaPlanDownload, func()) {
	switch e := ext.(type) {
	case *instagram.Extractor:
		batch := instagram.NewDownloadBatch(e, raw)
		return batch.Extract, batch.Download, func() {}
	case *threads.Extractor:
		batch := threads.NewDownloadBatch(e, raw)
		return batch.Extract, batch.Download, func() {}
	case *tiktok.Extractor:
		batch := tiktok.NewDownloadBatch(raw)
		return batch.Extract, batch.Download, batch.Close
	case *xiaohongshu.Extractor:
		batch := xiaohongshu.NewDownloadBatch(e, raw)
		return batch.Extract, batch.Download, func() {}
	default:
		return func(ctx context.Context, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
			return ext.Extract(ctx, raw, opt)
		}, nil, func() {}
	}
}

var youtubeVideoIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

func CleanSource(raw string) string {
	if cleaned := lofter.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := fanqie.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := jjwxc.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := qidian.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := qqreader.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := twitter.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := bluesky.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := instagram.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := threads.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := tiktok.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := pinterest.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := xiaohongshu.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := quark.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := baidu.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	if cleaned := xunlei.CleanSource(raw); cleaned != "" {
		return cleaned
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	q := u.Query()
	kept := url.Values{}

	switch host {
	case "bilibili.com", "www.bilibili.com", "m.bilibili.com", "b23.tv":
		if n, err := strconv.Atoi(q.Get("p")); err == nil && n > 0 {
			kept.Set("p", strconv.Itoa(n))
		}
	case "youtube.com", "www.youtube.com", "m.youtube.com":
		if strings.TrimRight(u.Path, "/") == "/watch" {
			if vid := q.Get("v"); youtubeVideoIDPattern.MatchString(vid) {
				kept.Set("v", vid)
			}
		}
	}

	u.RawQuery = kept.Encode()
	u.ForceQuery = false
	u.Fragment = ""
	u.User = nil
	return u.String()
}

type MediaSelection struct {
	PostID    string
	MediaID   string
	StreamKey string
}

func ValidateSelections(selections []MediaSelection, site string) error {
	if len(selections) == 0 || len(selections) > 32 {
		return errors.New("无效的媒体数量")
	}
	seen := make(map[string]bool)
	postID := selections[0].PostID
	for _, selected := range selections {
		valid := false
		if site == bluesky.SiteID {
			valid = bluesky.ValidSelection(selected.PostID, selected.MediaID, selected.StreamKey)
		}
		if site == "twitter" {
			valid = twitter.ValidSelection(selected.PostID, selected.MediaID, selected.StreamKey)
		}
		if site == instagram.SiteID {
			valid = instagram.ValidSelection(selected.PostID, selected.MediaID, selected.StreamKey)
		}
		if site == threads.SiteID {
			valid = threads.ValidSelection(selected.PostID, selected.MediaID, selected.StreamKey)
		}
		if site == tiktok.SiteID {
			valid = tiktok.ValidSelection(selected.PostID, selected.MediaID, selected.StreamKey)
		}
		if site == pinterest.SiteID {
			valid = pinterest.ValidSelection(selected.PostID, selected.MediaID, selected.StreamKey)
		}
		if site == xiaohongshu.SiteID {
			valid = xiaohongshu.ValidSelection(selected.PostID, selected.MediaID, selected.StreamKey)
		}
		if !valid || selected.PostID != postID || seen[selected.MediaID] {
			return errors.New("无效的媒体选择")
		}
		seen[selected.MediaID] = true
	}
	return nil
}

func MatchSelection(site string, media *extractor.MediaInfo, selected MediaSelection) (extractor.MediaItem, extractor.VideoStream, error) {
	if media.SiteID == site && media.ID == selected.PostID {
		for _, item := range media.MediaItems {
			if item.ID != selected.MediaID || item.PostID != selected.PostID {
				continue
			}
			stream, err := SelectStream(item.ProgressiveStreams, -1, selected.StreamKey)
			if err == nil && stream.StreamKey == selected.StreamKey && (stream.URL != "" || item.DownloadPlans[stream.StreamKey].Main.URL != "") {
				return item, stream, nil
			}
		}
	}
	return extractor.MediaItem{}, extractor.VideoStream{}, extractor.ErrResourceExpired
}
