// TikTok PoC 记录公开网页与现有 yt-dlp 的媒体规格，独立于正式应用。
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http/cookiejar"
	"os"
	"os/signal"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
	"media-fetcher/core/extractor"
)

type videoCandidate struct {
	Source  string `json:"source"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
	Bitrate int    `json:"bitrate,omitempty"`
	Codec   string `json:"codec,omitempty"`
	Size    int64  `json:"page_size,omitempty"`
	address string
}

type photo struct {
	Index    int    `json:"index"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	URLs     int    `json:"candidate_count"`
	AssetKey string `json:"asset_key,omitempty"`
	links    []string
}

type report struct {
	PostID         string           `json:"post_id"`
	Source         string           `json:"source"`
	Structure      string           `json:"structure"`
	Author         string           `json:"author"`
	Title          string           `json:"title"`
	Cover          bool             `json:"cover"`
	Duration       int              `json:"duration_seconds,omitempty"`
	PageElapsedMS  int64            `json:"page_elapsed_ms"`
	Video          []videoCandidate `json:"video,omitempty"`
	Photos         []photo          `json:"photos,omitempty"`
	MusicID        string           `json:"music_id,omitempty"`
	MusicCandidate bool             `json:"music_candidate,omitempty"`
	Music          *mediaResult     `json:"music_sample,omitempty"`
	MusicError     string           `json:"music_error,omitempty"`
	NativeFile     *mediaResult     `json:"native_file,omitempty"`
	NativeError    string           `json:"native_error,omitempty"`
	YTDLP          *toolReport      `json:"yt_dlp,omitempty"`
}

func describe(p *post, final target, structure string) report {
	r := report{
		PostID: string(p.ID), Source: final.address, Structure: structure, Author: p.Author.Handle,
		Title: strings.Join(strings.Fields(p.Caption), " "), Cover: mediaURL(p.Video.Cover),
	}
	if p.ImagePost != nil {
		for i, img := range p.ImagePost.Images {
			var links []string
			for _, raw := range img.Image.URLs {
				if mediaURL(raw) && !slices.Contains(links, raw) {
					links = append(links, raw)
				}
			}
			// 不可用的图片仍保留原始位置，便于观察是否缺项。
			r.Photos = append(r.Photos, photo{
				Index: i + 1, Width: img.Width, Height: img.Height, URLs: len(links), AssetKey: photoAssetKey(links), links: links,
			})
			r.Cover = r.Cover || len(links) > 0
		}
		r.MusicID = string(p.Music.ID)
		r.MusicCandidate = r.MusicID != "" && mediaURL(p.Music.PlayURL)
		return r
	}
	v := p.Video
	r.Duration = v.Duration
	for _, f := range v.BitrateInfo {
		if !strings.EqualFold(f.Format, "mp4") {
			continue
		}
		for _, raw := range f.PlayAddr.URLs {
			if mediaURL(raw) {
				size, _ := f.PlayAddr.Size.Int64()
				r.Video = append(r.Video, videoCandidate{"bitrateInfo", f.PlayAddr.Width, f.PlayAddr.Height, f.Bitrate, f.CodecType, size, raw})
				break
			}
		}
	}
	if mediaURL(v.PlayAddr) {
		size, _ := v.PlayAddrStruct.Size.Int64()
		r.Video = append(r.Video, videoCandidate{"playAddr", v.Width, v.Height, 0, v.CodecType, size, v.PlayAddr})
	}
	if mediaURL(v.DownloadAddr) {
		// 下载版本可能包含不同尺寸、时长和水印，以文件实际规格为准。
		r.Video = append(r.Video, videoCandidate{Source: "downloadAddr", address: v.DownloadAddr})
	}
	return r
}

func photoAssetKey(links []string) string {
	var key string
	for _, raw := range links {
		u := httpsURL(raw)
		if u == nil {
			return ""
		}
		object, _, transformed := strings.Cut(path.Base(u.Path), "~")
		if !transformed || object == "" || key != "" && key != object {
			return ""
		}
		key = object
	}
	if key == "" {
		return ""
	}
	// 仅在同项的 CDN 候选共享对象名时记录，便于对照刷新前后的顺序和身份。
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
}

func main() {
	verify := flag.Int("verify", 0, "验证一个视频候选或图片位置，从 1 开始")
	compare := flag.Bool("compare", false, "对照现有 yt-dlp，验证视频时同时校验其首选文件")
	out := flag.String("out", "", "可选的本地留样目录，默认自动清理")
	flag.Parse()
	if flag.NArg() != 1 || *verify < 0 {
		fmt.Fprintln(os.Stderr, "用法：go run ./test/tiktok-poc [-verify N] [-compare] [ -out 本地目录 ] <TikTok 单帖链接>")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, flag.Arg(0), *verify, *compare, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, raw string, index int, compare bool, out string) error {
	start, err := parseTarget(raw)
	if err != nil {
		return err
	}
	begin := time.Now()
	// 每个链接使用全新的匿名会话，只使用网站正常下发的同站 Cookie。
	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	if err != nil {
		return err
	}
	page, current, err := extract(ctx, start, jar)
	if err != nil {
		if current.id != "" {
			fmt.Fprintln(os.Stderr, "已定位公开链接", current.address)
		}
		return err
	}
	r := describe(page.Post, current, page.Structure)
	r.PageElapsedMS = time.Since(begin).Milliseconds()
	if len(r.Video) == 0 && len(r.Photos) == 0 {
		r.NativeError = extractor.ErrUnsupportedMedia.Error()
	}
	client := newMediaClient(jar)
	defer client.CloseIdleConnections()
	accessDenied := false
	if r.MusicCandidate && index > 0 {
		m, err := probeMusic(ctx, client, current.address, page.Post.Music.PlayURL)
		if err == nil {
			r.Music = &m
		} else {
			r.MusicError = err.Error()
		}
	}
	if index > 0 {
		verified, err := verifyNative(ctx, client, r, index, out)
		if err == nil {
			r.NativeFile = &verified
		} else {
			r.NativeError = err.Error()
			accessDenied = errors.Is(err, extractor.ErrAPIDenied)
		}
	}
	if compare && !accessDenied {
		r.YTDLP = compareTool(ctx, client, current, page.Post.ImagePost == nil && index > 0, out)
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(r)
}
