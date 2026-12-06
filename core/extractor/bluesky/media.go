package bluesky

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	_ "golang.org/x/image/webp"

	"media-fetcher/core/extractor"
)

// DownloadLimit 优先使用解析时确认的长度。没有长度的 CDN 图片使用有限上限。
func DownloadLimit(stream extractor.VideoStream) int64 {
	if stream.Size > 0 {
		return stream.Size
	}
	return 8 << 20
}

func DownloadClient(stream extractor.VideoStream) *http.Client {
	if strings.HasSuffix(stream.StreamKey, ":cdn") {
		return PreviewClient()
	}
	if strings.HasSuffix(stream.StreamKey, ":gif") {
		return clientFor(isDirectGIF, 30*time.Second)
	}
	return MediaClient()
}

const maxBlobSize = 300_000_000

type candidate struct {
	blob
	kind extractor.MediaType
	dimensions
	cover, fullsize, playlist string
	gifURL                    string
	alt                       string
	animated                  bool
}

func formatOf(mimeType string) string {
	switch mimeType {
	case "image/jpeg":
		return "jpg"
	case "image/png":
		return "png"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	case "video/mp4":
		return "mp4"
	case "video/webm":
		return "webm"
	case "video/quicktime":
		return "mov"
	default:
		return ""
	}
}

func ownMedia(record *recordEmbed, view *embedView) ([]candidate, error) {
	if record != nil && view != nil && record.Type == "app.bsky.embed.recordWithMedia" && view.Type == record.Type+"#view" {
		record, view = record.Media, view.Media
	}
	if record == nil || view == nil || view.Type != record.Type+"#view" {
		return nil, fmt.Errorf("%w：帖子没有公开可下载的自身媒体", extractor.ErrUnsupportedMedia)
	}
	switch record.Type {
	case "app.bsky.embed.images", "app.bsky.embed.gallery":
		images, previews, limit := record.Images, view.Images, 4
		gallery := record.Type == "app.bsky.embed.gallery"
		if gallery {
			images, previews, limit = record.Items, view.Items, 20
		}
		if len(images) == 0 || len(images) > limit || len(previews) != len(images) {
			return nil, fmt.Errorf("%w：Bluesky 图片列表不可用", extractor.ErrResourceExpired)
		}
		items := make([]candidate, len(images))
		for i, img := range images {
			preview := previews[i]
			cover := preview.Thumb
			if gallery {
				if img.Type != record.Type+"#image" || preview.Type != record.Type+"#viewImage" {
					continue
				}
				cover = preview.Thumbnail
			}
			alt := strings.TrimSpace(img.Alt)
			if alt == "" {
				alt = strings.TrimSpace(preview.Alt)
			}
			items[i] = candidate{blob: img.Image, kind: extractor.MediaTypeImage, dimensions: img.AspectRatio,
				cover: cover, fullsize: preview.Fullsize, alt: alt}
			if items[i].Width <= 0 || items[i].Height <= 0 {
				items[i].dimensions = preview.AspectRatio
			}
		}
		return items, nil
	case "app.bsky.embed.video":
		if view.CID == "" || view.CID != record.Video.Ref.Link {
			return nil, fmt.Errorf("%w：Bluesky 视频不可用或没有公开 Blob", extractor.ErrResourceExpired)
		}
		size := record.AspectRatio
		if size.Width <= 0 || size.Height <= 0 {
			size = view.AspectRatio
		}
		return []candidate{{blob: record.Video, kind: extractor.MediaTypeVideo, dimensions: size, cover: view.Thumbnail, playlist: view.Playlist,
			animated: record.Presentation == "gif" || view.Presentation == "gif"}}, nil
	case "app.bsky.embed.external":
		u, err := url.Parse(record.External.URI)
		if err == nil && record.External.URI == view.External.URI && isDirectGIF(u) {
			u.Fragment = ""
			var size dimensions
			if u.Host == "media.tenor.com" {
				w, _ := strconv.Atoi(u.Query().Get("ww"))
				h, _ := strconv.Atoi(u.Query().Get("hh"))
				if w > 0 && h > 0 && w <= 8192 && h <= 8192 {
					size = dimensions{w, h}
				}
			}
			return []candidate{{kind: extractor.MediaTypeImage, dimensions: size, gifURL: u.String(), cover: view.External.Thumb}}, nil
		}
		return nil, fmt.Errorf("%w：Bluesky 外链嵌入（含外部动图）没有可下载的帖子媒体", extractor.ErrUnsupportedMedia)
	default:
		return nil, fmt.Errorf("%w：引用帖中的媒体请打开原帖解析", extractor.ErrUnsupportedMedia)
	}
}

func isDirectGIF(u *url.URL) bool {
	return publicHTTPS(u) && (u.Host == "media.tenor.com" || u.Host == "media.giphy.com") &&
		strings.HasSuffix(strings.ToLower(u.Path), ".gif")
}

func postTitle(post postView, rkey string) string {
	title := strings.Join(strings.Fields(post.Record.Text), " ")
	if words := []rune(title); len(words) > 100 {
		title = string(words[:100])
	}
	if title == "" {
		title = "Bluesky " + rkey
	}
	return title
}

func (e *Extractor) extractMedia(ctx context.Context, t target, post postView) (*extractor.MediaInfo, error) {
	author := strings.TrimSpace(post.Author.DisplayName)
	if author == "" {
		author = post.Author.Handle
	}
	title := postTitle(post, t.key)
	info := &extractor.MediaInfo{SiteID: SiteID, ID: t.uri(), Title: title, Author: author, SourceURL: t.link(), IsAnonymous: true}

	candidates, mediaErr := ownMedia(post.Record.Embed, post.Embed)
	if mediaErr != nil {
		// 纯文本、纯引用或普通外链帖：直接构建正文归档，不触发无意义的 PDS 发现或媒体探测。
		article := buildArticleWork(t, post, mediaOutcome{})
		if article == nil {
			return nil, mediaErr
		}
		info.Type = extractor.MediaTypeDocument
		info.Article = article
		return info, nil
	}

	var pds string
	var pdsErr error
	if candidates[0].gifURL == "" {
		pds, pdsErr = e.pdsEndpoint(ctx, t.actor)
		if errors.Is(pdsErr, extractor.ErrAPIDenied) {
			return nil, pdsErr
		}
	}

	var (
		firstErr error
		outcome  mediaOutcome
	)
	for i, c := range candidates {
		outcome.alts = append(outcome.alts, c.alt)
		if c.kind == extractor.MediaTypeVideo {
			outcome.expectedVideos++
		} else {
			outcome.expectedImages++
		}
		item, err := e.resolveMedia(ctx, t, c, pds, pdsErr, i+1)
		if err != nil {
			info.UnavailableMedia++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		item.Title = title
		if len(candidates) > 1 {
			item.Title = fmt.Sprintf("%s %02d", title, item.Index)
		}
		info.MediaItems = append(info.MediaItems, item)
		if c.kind == extractor.MediaTypeVideo {
			outcome.resolvedVideos++
			outcome.videoItems = append(outcome.videoItems, item)
		} else {
			outcome.resolvedImages++
			outcome.imageItems = append(outcome.imageItems, item)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	article := buildArticleWork(t, post, outcome)
	info.Article = article

	if len(info.MediaItems) == 0 {
		if errors.Is(firstErr, extractor.ErrAPIDenied) || article == nil {
			return nil, firstErr
		}
		info.Type = extractor.MediaTypeDocument
		return info, nil
	}
	first := info.MediaItems[0]
	info.Type, info.CoverURL = first.Type, first.CoverURL
	info.Duration = time.Duration(first.DurationSeconds * float64(time.Second))
	return info, nil
}

func (e *Extractor) resolveMedia(ctx context.Context, t target, c candidate, pds string, pdsErr error, index int) (extractor.MediaItem, error) {
	if c.gifURL != "" {
		return e.resolveExternalGIF(ctx, t, c)
	}
	cid := c.Ref.Link
	if !blobPattern.MatchString(cid) {
		return extractor.MediaItem{}, fmt.Errorf("%w：Bluesky 媒体 Blob 身份无效", extractor.ErrUnsupportedMedia)
	}
	id := fmt.Sprintf("%d-%s", index, cid)
	item := extractor.MediaItem{ID: id, PostID: t.uri(), Index: index, Type: c.kind, SourceURL: t.link()}
	if IsCoverURL(c.cover) {
		item.CoverURL = c.cover
	}
	var stream extractor.VideoStream
	err := pdsErr
	format := formatOf(c.MIMEType)
	if err == nil && format != "" && strings.HasPrefix(c.MIMEType, string(c.kind)+"/") && c.Size > 0 && c.Size <= maxBlobSize {
		q := url.Values{"did": {t.actor}, "cid": {cid}}
		address := pds + "/xrpc/com.atproto.sync.getBlob?" + q.Encode()
		stream, err = e.inspectMedia(ctx, address, c, e.mediaClient, false)
	} else if err == nil {
		err = fmt.Errorf("%w：Bluesky Blob 格式或大小不受支持", extractor.ErrUnsupportedMedia)
	}

	suffix := ":blob"
	if err != nil && c.kind == extractor.MediaTypeImage && !errors.Is(err, extractor.ErrAPIDenied) &&
		fullsizeImage(c.fullsize, t.actor, cid) {
		stream, err = e.inspectMedia(ctx, c.fullsize, c, PreviewClient(), true)
		suffix = ":cdn"
	}
	if err != nil {
		if c.kind == extractor.MediaTypeVideo && errors.Is(err, extractor.ErrResourceExpired) {
			return extractor.MediaItem{}, fmt.Errorf("%w：视频 Blob 不可用，暂不支持 HLS", err)
		}
		return extractor.MediaItem{}, err
	}
	stream.ID, stream.StreamKey = index, id+suffix
	if stream.Container == "gif" || c.animated {
		item.Type, stream.Animated = extractor.MediaTypeAnimated, true
	}
	if c.kind == extractor.MediaTypeVideo {
		item.DurationSeconds = playlistDuration(ctx, c.playlist)
	}
	item.ProgressiveStreams = []extractor.VideoStream{stream}
	return item, nil
}

func (e *Extractor) resolveExternalGIF(ctx context.Context, t target, c candidate) (extractor.MediaItem, error) {
	digest := sha256.Sum256([]byte(c.gifURL))
	id := "1-gif-" + hex.EncodeToString(digest[:])
	key := id + ":gif"
	stream, err := e.inspectMedia(ctx, c.gifURL, c, DownloadClient(extractor.VideoStream{StreamKey: key}), true)
	if err != nil {
		return extractor.MediaItem{}, err
	}
	if stream.Container != "gif" {
		return extractor.MediaItem{}, fmt.Errorf("%w：外部资源不是 GIF", extractor.ErrUnsupportedMedia)
	}
	stream.ID, stream.StreamKey, stream.Animated = 1, key, true
	item := extractor.MediaItem{ID: id, PostID: t.uri(), Index: 1, Type: extractor.MediaTypeAnimated,
		SourceURL: t.link(), ProgressiveStreams: []extractor.VideoStream{stream}}
	if IsCoverURL(c.cover) {
		item.CoverURL = c.cover
	}
	return item, nil
}

func fullsizeImage(raw, did, cid string) bool {
	u, err := url.Parse(raw)
	return err == nil && publicHTTPS(u) && u.Host == "cdn.bsky.app" &&
		(u.Path == "/img/feed_fullsize/plain/"+did+"/"+cid+"@jpeg" ||
			u.Path == "/img/feed_fullsize/plain/"+did+"/"+cid)
}

func (e *Extractor) inspectMedia(ctx context.Context, address string, c candidate, client *http.Client, cdn bool) (extractor.VideoStream, error) {
	method := http.MethodHead
	if c.kind == extractor.MediaTypeImage && c.gifURL == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return extractor.VideoStream{}, fmt.Errorf("%w：Bluesky 媒体地址无效", extractor.ErrUnsupportedMedia)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return extractor.VideoStream{}, ctx.Err()
		}
		if errors.Is(err, errNonPublicHost) {
			return extractor.VideoStream{}, fmt.Errorf("%w：Bluesky 媒体服务器未解析到允许的公网地址", extractor.ErrNetworkFailed)
		}
		return extractor.VideoStream{}, fmt.Errorf("%w：无法连接 Bluesky 媒体服务器", extractor.ErrNetworkFailed)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return extractor.VideoStream{}, blobHTTPError(resp)
	}
	mimeType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	size := resp.ContentLength
	if !cdn {
		if size >= 0 && size != c.Size || mimeType != "" && mimeType != "application/octet-stream" && mimeType != c.MIMEType {
			return extractor.VideoStream{}, fmt.Errorf("%w：Blob 响应与帖子声明不一致", extractor.ErrResourceExpired)
		}
		size, mimeType = c.Size, c.MIMEType
	}
	if formatOf(mimeType) == "" || !strings.HasPrefix(mimeType, string(c.kind)+"/") || size > maxBlobSize {
		return extractor.VideoStream{}, fmt.Errorf("%w：Bluesky 媒体格式不受支持", extractor.ErrUnsupportedMedia)
	}
	label := "平台存储"
	if cdn {
		label = "全尺寸图片"
	}
	if c.gifURL != "" {
		label = "直连动图"
	}
	stream := extractor.VideoStream{Container: formatOf(mimeType), MIMEType: mimeType, Size: max(0, size),
		Width: c.Width, Height: c.Height, URL: address, QualityLabel: label}
	if method == http.MethodGet {
		config, decoded, err := image.DecodeConfig(io.LimitReader(resp.Body, 256<<10))
		if err != nil || "image/"+decoded != mimeType {
			return extractor.VideoStream{}, fmt.Errorf("%w：无法识别 Bluesky 图片", extractor.ErrUnsupportedMedia)
		}
		stream.Width, stream.Height = config.Width, config.Height
	}
	if c.kind == extractor.MediaTypeVideo && stream.Width > 0 && stream.Height > 0 {
		stream.QualityLabel = fmt.Sprintf("%dP", min(stream.Width, stream.Height))
	}
	return stream, nil
}

func matchesVideo(prefix []byte, format string) bool {
	switch format {
	case "mp4", "mov":
		return len(prefix) >= 12 && bytes.Equal(prefix[4:8], []byte("ftyp"))
	case "webm":
		return bytes.HasPrefix(prefix, []byte{0x1a, 0x45, 0xdf, 0xa3})
	default:
		return false
	}
}

func blobHTTPError(resp *http.Response) error {
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return fmt.Errorf("%w：Bluesky 媒体文件不存在", extractor.ErrResourceExpired)
	}
	if resp.StatusCode == http.StatusBadRequest {
		var body struct{ Error string }
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body) == nil && body.Error == "BlobNotFound" {
			return fmt.Errorf("%w：Bluesky Blob 不存在", extractor.ErrResourceExpired)
		}
	}
	return fmt.Errorf("%w：Bluesky 媒体服务器返回 HTTP %d", extractor.ErrAPIDenied, resp.StatusCode)
}

// ValidateFile 检查发布前的文件。原生 Blob 必须匹配帖子的内容哈希与大小。
func ValidateFile(ctx context.Context, path string, stream extractor.VideoStream) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	if strings.HasSuffix(stream.StreamKey, ":cdn") || strings.HasSuffix(stream.StreamKey, ":gif") {
		if info, err := f.Stat(); err != nil || stream.Size > 0 && info.Size() != stream.Size {
			return errors.New("Bluesky 图片大小与解析结果不一致")
		}
		var prefix [512]byte
		n, err := io.ReadFull(f, prefix[:])
		if err != nil && err != io.ErrUnexpectedEOF {
			return err
		}
		if http.DetectContentType(prefix[:n]) != stream.MIMEType {
			return errors.New("Bluesky CDN 图片格式与解析结果不一致")
		}
		return nil
	}

	if strings.HasPrefix(stream.MIMEType, "video/") {
		var prefix [12]byte
		if _, err := f.ReadAt(prefix[:], 0); err != nil || !matchesVideo(prefix[:], stream.Container) {
			return errors.New("Bluesky 视频格式与解析结果不一致")
		}
	}
	hash := sha256.New()
	buf := make([]byte, 64<<10)
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := f.Read(buf)
		hash.Write(buf[:n])
		size += int64(n)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	// CIDv1、raw 编码、SHA-256 多哈希、32 字节摘要。
	cid := "b" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).
		EncodeToString(hash.Sum([]byte{1, 0x55, 0x12, 0x20})))
	if size != stream.Size || !strings.HasSuffix(stream.StreamKey, "-"+cid+":blob") {
		return errors.New("Bluesky 媒体内容与帖子 Blob 不一致")
	}
	return nil
}
