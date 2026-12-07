package xiaohongshu

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"

	_ "golang.org/x/image/webp"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

const (
	maxImageBytes  = 64 << 20
	maxVideoBytes  = 2 << 30
	probePrefixMax = 64 << 10
)

type prefixProbe struct {
	data        []byte
	total       int64
	ranged      bool
	contentType string
}

type mediaVariant struct {
	stream     extractor.VideoStream
	plan       extractor.MediaDownloadPlan
	backupURLs []string
}

func (e *Extractor) probePrefix(ctx context.Context, rawURL string, limit int) (prefixProbe, error) {
	if !IsMediaURL(rawURL) {
		return prefixProbe{}, extractor.ErrAPIDenied
	}
	if limit <= 0 {
		limit = probePrefixMax
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return prefixProbe{}, extractor.ErrInvalidURL
	}
	req.Header.Set("User-Agent", mobileUA)
	req.Header.Set("Referer", "https://www.xiaohongshu.com/")
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", limit-1))

	resp, err := e.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return prefixProbe{}, ctx.Err()
		}
		return prefixProbe{}, fmt.Errorf("%w：探测小红书媒体失败", extractor.ErrNetworkFailed)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return prefixProbe{}, errRateLimited
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone {
		return prefixProbe{}, extractor.ErrResourceExpired
	}
	if resp.StatusCode == http.StatusNotFound {
		return prefixProbe{}, extractor.ErrUnsupportedMedia
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return prefixProbe{}, fmt.Errorf("%w：媒体响应异常（HTTP %d）", extractor.ErrNetworkFailed, resp.StatusCode)
	}

	out := prefixProbe{
		total:       max(int64(0), resp.ContentLength),
		contentType: resp.Header.Get("Content-Type"),
	}
	if resp.StatusCode == http.StatusPartialContent {
		if total, ok := parseContentRangeTotal(resp.Header.Get("Content-Range")); ok {
			out.ranged = true
			out.total = total
		}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)))
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		if ctx.Err() != nil {
			return prefixProbe{}, ctx.Err()
		}
		return prefixProbe{}, fmt.Errorf("%w：读取小红书媒体头失败", extractor.ErrNetworkFailed)
	}
	if len(data) == 0 {
		return prefixProbe{}, extractor.ErrUnsupportedMedia
	}
	out.data = data
	return out, nil
}

func parseContentRangeTotal(hdr string) (int64, bool) {
	// 形如 "bytes 0-65535/9548638"
	rest, ok := strings.CutPrefix(strings.TrimSpace(hdr), "bytes ")
	if !ok {
		return 0, false
	}
	_, totalText, ok := strings.Cut(rest, "/")
	if !ok || totalText == "*" {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(totalText), 10, 64)
	return n, err == nil && n > 0
}

// detectImageFormatAndDims 依据真实字节魔数和图像头解析扩展名与真实像素宽高。
// 不依赖 HTTP Content-Type，避免将 HTML 错误页或转码图误判。
func detectImageFormatAndDims(data []byte) (ext string, width, height int, ok bool) {
	if len(data) < 12 {
		return "", 0, 0, false
	}
	switch {
	case data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		ext = "jpg"
	case bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}):
		ext = "png"
	case string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		ext = "webp"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		ext = "gif"
	case isHEICMagic(data):
		w, h := parseISOBMFFImageDims(data)
		return "heic", w, h, true
	default:
		return "", 0, 0, false
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		return ext, cfg.Width, cfg.Height, true
	}
	// 前缀分片足够识别魔数，但某些大 EXIF JPEG 的 SOF 帧可能在 64KB 之后，允许调用方结合声明宽高。
	return ext, 0, 0, true
}

func isHEICMagic(data []byte) bool {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	boxSize := int(binary.BigEndian.Uint32(data[0:4]))
	if boxSize < 12 || boxSize > len(data) {
		boxSize = min(len(data), 64)
	}
	for off := 8; off+4 <= boxSize; off += 4 {
		brand := string(data[off : off+4])
		switch brand {
		case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
			return true
		}
	}
	return false
}

// parseISOBMFFImageDims 从 HEIC/HEIF 容器前缀中查找 ispe（Image Spatial Extents）盒子以获取真实像素尺寸。
func parseISOBMFFImageDims(data []byte) (int, int) {
	var bestW, bestH int
	for i := 0; i+20 <= len(data); i++ {
		if data[i+4] == 'i' && data[i+5] == 's' && data[i+6] == 'p' && data[i+7] == 'e' {
			sz := binary.BigEndian.Uint32(data[i : i+4])
			if sz == 20 {
				w := int(binary.BigEndian.Uint32(data[i+12 : i+16]))
				h := int(binary.BigEndian.Uint32(data[i+16 : i+20]))
				if w > 0 && h > 0 && w <= 32768 && h <= 32768 && w*h > bestW*bestH {
					bestW, bestH = w, h
				}
			}
		}
	}
	return bestW, bestH
}

func isMP4Magic(data []byte) bool {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	return !isHEICMagic(data)
}

func pickPreviewCover(img xhsImage) string {
	for _, info := range img.InfoList {
		if strings.EqualFold(info.ImageScene, "H5_DTL") {
			if u := normalizeCDNURL(info.URL); u != "" {
				return u
			}
		}
	}
	for _, candidate := range []string{img.URL, img.URLDefault, img.URLPre} {
		if u := normalizeCDNURL(candidate); u != "" {
			return u
		}
	}
	for _, info := range img.InfoList {
		if u := normalizeCDNURL(info.URL); u != "" {
			return u
		}
	}
	if fid := sanitizeFileID(img.FileID); fid != "" {
		return "https://ci.xiaohongshu.com/" + fid + "?imageView2/2/w/1080/format/jpg"
	}
	return ""
}

func rawImageURL(fileID string) string {
	fid := sanitizeFileID(fileID)
	if fid == "" {
		return ""
	}
	return "https://sns-img-bd.xhscdn.com/" + fid
}

func ciImageURL(fileID, format string) string {
	fid := sanitizeFileID(fileID)
	if fid == "" {
		return ""
	}
	return "https://ci.xiaohongshu.com/" + fid + "?imageView2/format/" + format
}

// buildImageVariants 探测单张小红书图片并组装真实可下载规格：
// - 优先使用 sns-img-bd 原图（保留上传者原始 JPEG/PNG/WebP/HEIC 格式与像素）；
// - 若原图为 HEIC，额外提供 ci.xiaohongshu.com 同分辨率高清 JPEG 兼容规格（不将转码图冒充原图）；
// - 若原图不可达，诚实回退至页面标准图并标注真实分辨率，不冒充原图。
func (e *Extractor) buildImageVariants(ctx context.Context, img xhsImage, isLive bool) ([]mediaVariant, string, error) {
	declW, declH := int(img.Width), int(img.Height)
	var variants []mediaVariant
	var articleImgURL string

	rawLabel := "原图"
	if isLive {
		rawLabel = "实况原图"
	}

	if rawURL := rawImageURL(img.FileID); rawURL != "" {
		probe, err := e.probe(ctx, rawURL, probePrefixMax)
		if err == nil {
			if ext, w, h, ok := detectImageFormatAndDims(probe.data); ok {
				if w <= 0 || h <= 0 {
					w, h = declW, declH
				}
				mimeType := imageMIME(ext)
				v := mediaVariant{
					stream: extractor.VideoStream{
						ID:           1,
						StreamKey:    "img:raw",
						QualityLabel: rawLabel,
						Container:    ext,
						MIMEType:     mimeType,
						Width:        w,
						Height:       h,
						Size:         probe.total,
						URL:          rawURL,
						Headers: map[string]string{
							"User-Agent": mobileUA,
							"Referer":    "https://www.xiaohongshu.com/",
						},
					},
					plan: extractor.MediaDownloadPlan{
						Kind: extractor.DownloadImage,
						Main: extractor.MediaDownloadTrack{
							URL:    rawURL,
							Size:   probe.total,
							Width:  w,
							Height: h,
							Range:  probe.ranged,
						},
					},
				}
				variants = append(variants, v)
				if ext == "jpg" || ext == "png" || ext == "webp" || ext == "gif" {
					articleImgURL = rawURL
				}
				// HEIC 原图额外提供同分辨率高清 JPEG 兼容规格，方便跨平台查看与图文文档归档。
				if ext == "heic" {
					if jpgURL := ciImageURL(img.FileID, "jpeg"); jpgURL != "" {
						jpgW, jpgH := w, h
						var jpgSize int64
						var jpgRanged bool
						if jp, jErr := e.probe(ctx, jpgURL, probePrefixMax); jErr == nil {
							if jExt, jw, jh, jOK := detectImageFormatAndDims(jp.data); jOK && jExt == "jpg" {
								if jw > 0 && jh > 0 {
									jpgW, jpgH = jw, jh
								}
								jpgSize = jp.total
								jpgRanged = jp.ranged
							}
						}
						compatLabel := "高清 JPEG"
						if isLive {
							compatLabel = "实况静态 JPEG"
						}
						variants = append(variants, mediaVariant{
							stream: extractor.VideoStream{
								ID:           2,
								StreamKey:    "img:ci:jpeg",
								QualityLabel: compatLabel,
								Container:    "jpg",
								MIMEType:     "image/jpeg",
								Width:        jpgW,
								Height:       jpgH,
								Size:         jpgSize,
								URL:          jpgURL,
								Headers: map[string]string{
									"User-Agent": mobileUA,
									"Referer":    "https://www.xiaohongshu.com/",
								},
							},
							plan: extractor.MediaDownloadPlan{
								Kind: extractor.DownloadImage,
								Main: extractor.MediaDownloadTrack{
									URL:    jpgURL,
									Size:   jpgSize,
									Width:  jpgW,
									Height: jpgH,
									Range:  jpgRanged,
								},
							},
						})
						articleImgURL = jpgURL
					}
				}
			}
		}
	}

	// 原图不可用时，诚实回退至官方页面标准图（绝不标为「原图」）
	if len(variants) == 0 {
		h5URL := pickPreviewCover(img)
		if h5URL == "" {
			return nil, "", fmt.Errorf("%w：图片缺少可用下载地址", extractor.ErrUnsupportedMedia)
		}
		probe, err := e.probe(ctx, h5URL, probePrefixMax)
		if err != nil {
			return nil, "", err
		}
		ext, w, h, ok := detectImageFormatAndDims(probe.data)
		if !ok {
			return nil, "", fmt.Errorf("%w：图片响应内容非有效图像", extractor.ErrUnsupportedMedia)
		}
		if w <= 0 || h <= 0 {
			w, h = declW, declH
		}
		fallbackLabel := "标准图"
		if isLive {
			fallbackLabel = "实况标准图"
		}
		variants = append(variants, mediaVariant{
			stream: extractor.VideoStream{
				ID:           3,
				StreamKey:    "img:h5",
				QualityLabel: fallbackLabel,
				Container:    ext,
				MIMEType:     imageMIME(ext),
				Width:        w,
				Height:       h,
				Size:         probe.total,
				URL:          h5URL,
				Headers: map[string]string{
					"User-Agent": mobileUA,
					"Referer":    "https://www.xiaohongshu.com/",
				},
			},
			plan: extractor.MediaDownloadPlan{
				Kind: extractor.DownloadImage,
				Main: extractor.MediaDownloadTrack{
					URL:    h5URL,
					Size:   probe.total,
					Width:  w,
					Height: h,
					Range:  probe.ranged,
				},
			},
		})
		if ext != "heic" {
			articleImgURL = h5URL
		}
	}

	return variants, articleImgURL, nil
}

func imageMIME(ext string) string {
	switch ext {
	case "png":
		return "image/png"
	case "webp":
		return "image/webp"
	case "gif":
		return "image/gif"
	case "heic":
		return "image/heic"
	default:
		return "image/jpeg"
	}
}

func collectLiveStreams(img xhsImage) []struct {
	codecKey string
	variant  xhsStreamVariant
} {
	if !img.LivePhoto || len(img.Stream) == 0 {
		return nil
	}
	var out []struct {
		codecKey string
		variant  xhsStreamVariant
	}
	for _, key := range []string{"h264", "h265", "av1", "h266"} {
		for _, s := range img.Stream[key] {
			if normalizeCDNURL(s.MasterURL) != "" {
				out = append(out, struct {
					codecKey string
					variant  xhsStreamVariant
				}{codecKey: key, variant: s})
			}
		}
	}
	return out
}

func buildLiveVideoVariants(img xhsImage) ([]mediaVariant, float64) {
	rawStreams := collectLiveStreams(img)
	if len(rawStreams) == 0 {
		return nil, 0
	}
	var (
		variants    []mediaVariant
		durationSec float64
		seenKeys    = make(map[string]int)
		dedup       = make(map[string]int)
	)
	for i, entry := range rawStreams {
		s := entry.variant
		master := normalizeCDNURL(s.MasterURL)
		if master == "" {
			continue
		}
		backups := normalizeBackupURLs(s.BackupURLs, master)
		w, h := int(s.Width), int(s.Height)
		durMs := int64(s.Duration)
		if durMs <= 0 {
			durMs = int64(s.VideoDuration)
		}
		if durationSec <= 0 && durMs > 0 {
			durationSec = float64(durMs) / 1000.0
		}
		vCodec := canonicalVideoCodec(s.VideoCodec, entry.codecKey)
		hasAudio := s.AudioChannels > 0 || s.AudioDuration > 0 || s.AudioBitrate > 0 || strings.TrimSpace(s.AudioCodec) != ""
		fpsStr := formatFPS(float64(s.FPS))
		hdrStr := ""
		if int(s.HDRType) > 0 {
			hdrStr = "HDR"
		}

		// 同规格去重（仅当编码、宽高、帧率、HDR、音频状态和大小完全一致时合并为备用 CDN）
		fp := fmt.Sprintf("%s|%dx%d|%s|%s|%v|%s|%d", vCodec, w, h, fpsStr, hdrStr, hasAudio, strings.ToLower(s.AudioCodec), int64(s.Size))
		if idx, exists := dedup[fp]; exists {
			variants[idx].backupURLs = mergeUniqueURLs(variants[idx].backupURLs, append([]string{master}, backups...), variants[idx].plan.Main.URL)
			variants[idx].stream.BackupURLs = variants[idx].backupURLs
			continue
		}

		baseKey := fmt.Sprintf("live:%s:%d", entry.codecKey, int64(s.StreamType))
		seenKeys[baseKey]++
		key := baseKey
		if seenKeys[baseKey] > 1 {
			key = fmt.Sprintf("%s.%d", baseKey, seenKeys[baseKey])
		}

		label := "实况动态"
		if q := resolutionLabel(w, h); q != "" {
			label = "实况动态 " + q
		}
		kind := extractor.DownloadSilent
		if hasAudio {
			kind = extractor.DownloadProgressive
		}
		v := mediaVariant{
			stream: extractor.VideoStream{
				ID:           100 + i,
				StreamKey:    key,
				QualityLabel: label,
				Container:    "mp4",
				MIMEType:     "video/mp4",
				Width:        w,
				Height:       h,
				FrameRate:    fpsStr,
				DynamicRange: hdrStr,
				Codec:        vCodec,
				Bandwidth:    int64(s.AvgBitrate),
				Size:         int64(s.Size),
				HasAudio:     hasAudio,
				URL:          master,
				BackupURLs:   backups,
				Headers: map[string]string{
					"User-Agent": mobileUA,
					"Referer":    "https://www.xiaohongshu.com/",
				},
			},
			plan: extractor.MediaDownloadPlan{
				Kind: kind,
				Main: extractor.MediaDownloadTrack{
					URL:    master,
					Codec:  vCodec,
					Size:   int64(s.Size),
					Width:  w,
					Height: h,
				},
			},
			backupURLs: backups,
		}
		dedup[fp] = len(variants)
		variants = append(variants, v)
	}
	sortVideoVariants(variants)
	return variants, durationSec
}

func (e *Extractor) buildVideoVariants(ctx context.Context, note *xhsNote) ([]mediaVariant, float64, error) {
	if note == nil || note.Video == nil {
		return nil, 0, fmt.Errorf("%w：笔记缺少视频信息", extractor.ErrUnsupportedMedia)
	}
	v := note.Video

	var mv2 xhsMediaV2
	if strings.TrimSpace(v.MediaV2) != "" {
		_ = json.Unmarshal([]byte(v.MediaV2), &mv2)
	}
	if int(v.Media.Video.DRMType) != 0 || int(mv2.Video.DRMType) != 0 {
		return nil, 0, fmt.Errorf("%w：该小红书视频受 DRM 内容保护，不支持下载", extractor.ErrUnsupportedMedia)
	}

	durationSec := float64(v.Capa.Duration)
	if durationSec <= 0 {
		durationSec = float64(v.Media.Video.Duration)
	}
	if durationSec <= 0 {
		durationSec = float64(mv2.Video.Duration)
	}

	var variants []mediaVariant
	var maxStreamDurMs int64

	// 1. 探测原画视频（video.consumer.originVideoKey）：主 CDN sns-video-bd，备 CDN sns-video-hw
	if key := sanitizeFileID(v.Consumer.OriginVideoKey); key != "" {
		bdURL := "https://sns-video-bd.xhscdn.com/" + key
		hwURL := "https://sns-video-hw.xhscdn.com/" + key
		var (
			primaryURL string
			backups    []string
			probe      prefixProbe
			probedOK   bool
		)
		for idx, cand := range []string{bdURL, hwURL} {
			p, err := e.probe(ctx, cand, probePrefixMax)
			if err == nil && isMP4Magic(p.data) {
				primaryURL = cand
				probe = p
				probedOK = true
				if idx == 0 {
					backups = []string{hwURL}
				} else {
					backups = []string{bdURL}
				}
				break
			}
		}
		if probedOK {
			origW, origH := int(mv2.Video.Width), int(mv2.Video.Height)
			if (origW <= 0 || origH <= 0) && len(note.ImageList) > 0 {
				origW, origH = int(note.ImageList[0].Width), int(note.ImageList[0].Height)
			}
			hdrStr := ""
			if int(v.Media.Video.HDRType) > 0 || int(mv2.Video.HDRType) > 0 {
				hdrStr = "HDR"
			}
			label := "原画"
			if q := resolutionLabel(origW, origH); q != "" {
				label = "原画 " + q
			}
			if hdrStr != "" {
				label += " " + hdrStr
			}
			variants = append(variants, mediaVariant{
				stream: extractor.VideoStream{
					ID:           1,
					StreamKey:    "vid:origin",
					QualityLabel: label,
					Container:    "mp4",
					MIMEType:     "video/mp4",
					Width:        origW,
					Height:       origH,
					DynamicRange: hdrStr,
					Codec:        "mp4",
					Size:         probe.total,
					HasAudio:     true,
					URL:          primaryURL,
					BackupURLs:   backups,
					Headers: map[string]string{
						"User-Agent": mobileUA,
						"Referer":    "https://www.xiaohongshu.com/",
					},
				},
				plan: extractor.MediaDownloadPlan{
					Kind: extractor.DownloadProgressive,
					Main: extractor.MediaDownloadTrack{
						URL:    primaryURL,
						Size:   probe.total,
						Width:  origW,
						Height: origH,
						Range:  probe.ranged,
					},
				},
				backupURLs: backups,
			})
		}
	}

	// 2. 收集兼容转码规格（h264 / h265 / av1），不按分辨率粗暴去重，保留不同编码/帧率/HDR/音频差异
	seenKeys := make(map[string]int)
	dedup := make(map[string]int)
	streamID := 10
	for _, codecKey := range []string{"h264", "h265", "av1", "h266"} {
		for _, s := range v.Media.Stream[codecKey] {
			master := normalizeCDNURL(s.MasterURL)
			if master == "" {
				continue
			}
			if int64(s.Duration) > maxStreamDurMs {
				maxStreamDurMs = int64(s.Duration)
			}
			backups := normalizeBackupURLs(s.BackupURLs, master)
			w, h := int(s.Width), int(s.Height)
			vCodec := canonicalVideoCodec(s.VideoCodec, codecKey)
			fpsStr := formatFPS(float64(s.FPS))
			hdrStr := ""
			if int(s.HDRType) > 0 {
				hdrStr = "HDR"
			}
			hasAudio := s.AudioChannels > 0 || s.AudioDuration > 0 || s.AudioBitrate > 0 || strings.TrimSpace(s.AudioCodec) != ""

			fp := fmt.Sprintf("%s|%dx%d|%s|%s|%v|%s|%d", vCodec, w, h, fpsStr, hdrStr, hasAudio, strings.ToLower(s.AudioCodec), int64(s.Size))
			if idx, exists := dedup[fp]; exists {
				variants[idx].backupURLs = mergeUniqueURLs(variants[idx].backupURLs, append([]string{master}, backups...), variants[idx].plan.Main.URL)
				variants[idx].stream.BackupURLs = variants[idx].backupURLs
				continue
			}

			baseKey := fmt.Sprintf("vid:%s:%d", codecKey, int64(s.StreamType))
			seenKeys[baseKey]++
			key := baseKey
			if seenKeys[baseKey] > 1 {
				key = fmt.Sprintf("%s.%d", baseKey, seenKeys[baseKey])
			}

			label := resolutionLabel(w, h)
			if label == "" {
				label = strings.TrimSpace(s.QualityType)
			}
			if label == "" {
				label = "标准画质"
			}
			if fpsStr != "" && fpsStr != "24fps" && fpsStr != "25fps" && fpsStr != "30fps" {
				label += " " + strings.TrimSuffix(fpsStr, "fps") + "fps"
			}
			if hdrStr != "" {
				label += " " + hdrStr
			}
			if codecTag := displayCodecTag(vCodec); codecTag != "" {
				label += " " + codecTag
			}

			kind := extractor.DownloadSilent
			if hasAudio {
				kind = extractor.DownloadProgressive
			}
			streamID++
			variants = append(variants, mediaVariant{
				stream: extractor.VideoStream{
					ID:           streamID,
					StreamKey:    key,
					QualityLabel: label,
					Container:    "mp4",
					MIMEType:     "video/mp4",
					Width:        w,
					Height:       h,
					FrameRate:    fpsStr,
					DynamicRange: hdrStr,
					Codec:        vCodec,
					Bandwidth:    int64(s.AvgBitrate),
					Size:         int64(s.Size),
					HasAudio:     hasAudio,
					URL:          master,
					BackupURLs:   backups,
					Headers: map[string]string{
						"User-Agent": mobileUA,
						"Referer":    "https://www.xiaohongshu.com/",
					},
				},
				plan: extractor.MediaDownloadPlan{
					Kind: kind,
					Main: extractor.MediaDownloadTrack{
						URL:    master,
						Codec:  vCodec,
						Size:   int64(s.Size),
						Width:  w,
						Height: h,
					},
				},
				backupURLs: backups,
			})
			dedup[fp] = len(variants) - 1
		}
	}

	if durationSec <= 0 && maxStreamDurMs > 0 {
		durationSec = float64(maxStreamDurMs) / 1000.0
	}
	if len(variants) == 0 {
		return nil, durationSec, fmt.Errorf("%w：未找到可下载的小红书视频规格", extractor.ErrUnsupportedMedia)
	}
	sortVideoVariants(variants)
	return variants, durationSec, nil
}

func sortVideoVariants(variants []mediaVariant) {
	sort.SliceStable(variants, func(i, j int) bool {
		a, b := variants[i].stream, variants[j].stream
		// 原画规格始终排首位
		aOrig := a.StreamKey == "vid:origin"
		bOrig := b.StreamKey == "vid:origin"
		if aOrig != bOrig {
			return aOrig
		}
		aArea, bArea := a.Width*a.Height, b.Width*b.Height
		if aArea != bArea {
			return aArea > bArea
		}
		if a.Bandwidth != b.Bandwidth {
			return a.Bandwidth > b.Bandwidth
		}
		return a.Size > b.Size
	})
}

func canonicalVideoCodec(raw, fallbackKey string) string {
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" {
		c = strings.ToLower(strings.TrimSpace(fallbackKey))
	}
	switch {
	case strings.Contains(c, "265"), strings.Contains(c, "hevc"), strings.Contains(c, "hev1"), strings.Contains(c, "hvc1"):
		return "hevc"
	case strings.Contains(c, "264"), strings.Contains(c, "avc"):
		return "h264"
	case strings.Contains(c, "av1"), strings.Contains(c, "av01"):
		return "av1"
	default:
		return c
	}
}

func displayCodecTag(codec string) string {
	switch codec {
	case "hevc":
		return "HEVC"
	case "h264":
		return "H.264"
	case "av1":
		return "AV1"
	default:
		return ""
	}
}

func formatFPS(fps float64) string {
	if fps <= 0 || fps > 240 {
		return ""
	}
	return fmt.Sprintf("%dfps", int(fps+0.5))
}

// resolutionLabel 根据短边（兼顾横屏与竖屏视频）生成可读画质标签。
func resolutionLabel(w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	short := min(w, h)
	switch {
	case short >= 2160:
		return "4K"
	case short >= 1440:
		return "2K"
	case short >= 1080:
		return "1080P"
	case short >= 720:
		return "720P"
	case short >= 480:
		return "480P"
	default:
		return fmt.Sprintf("%dP", short)
	}
}

func normalizeBackupURLs(raws []string, primary string) []string {
	var out []string
	seen := map[string]bool{primary: true}
	for _, r := range raws {
		if u := normalizeCDNURL(r); u != "" && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}

func mergeUniqueURLs(existing, extras []string, primary string) []string {
	seen := map[string]bool{primary: true}
	out := make([]string, 0, len(existing)+len(extras))
	for _, u := range existing {
		if u != "" && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	for _, u := range extras {
		if u != "" && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}

// validateDownloadedFile 校验落盘文件的真实魔数与容器格式，不依赖 HTTP Content-Type。
func validateDownloadedFile(ctx context.Context, path string, wantKind extractor.MediaDownloadKind, expectedExt string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("%w：无法读取已下载的小红书文件", downloader.ErrOutputFailed)
	}
	head := make([]byte, probePrefixMax)
	n, rErr := io.ReadFull(f, head)
	_ = f.Close()
	if rErr != nil && !errors.Is(rErr, io.EOF) && !errors.Is(rErr, io.ErrUnexpectedEOF) {
		return "", fmt.Errorf("%w：读取已下载文件头失败", downloader.ErrOutputFailed)
	}
	head = head[:n]
	if len(head) < 12 {
		return "", fmt.Errorf("%w：下载文件过小或为空", downloader.ErrIncompleteDownload)
	}

	if wantKind == extractor.DownloadImage {
		ext, _, _, ok := detectImageFormatAndDims(head)
		if !ok {
			return "", fmt.Errorf("%w：下载内容非有效图像文件（可能为错误页）", extractor.ErrUnsupportedMedia)
		}
		// 对 JPEG/PNG/WebP/GIF 执行完整文件头校验，确保文件可读
		if ext != "heic" {
			rf, oErr := os.Open(path)
			if oErr != nil {
				return "", oErr
			}
			_, _, decErr := image.DecodeConfig(rf)
			_ = rf.Close()
			if decErr != nil {
				return "", fmt.Errorf("%w：图像文件头校验失败", downloader.ErrIncompleteDownload)
			}
		}
		return ext, nil
	}

	// 视频或实况 MP4：必须通过 ftyp 魔数校验（正确兼容 application/octet-stream）
	if !isMP4Magic(head) {
		return "", fmt.Errorf("%w：下载内容非有效 MP4 容器", extractor.ErrUnsupportedMedia)
	}
	// 如随包 ffprobe 可用，额外验证媒体容器可读性（但不做任何不必要转码）
	if probe, err := downloader.ProbeMedia(ctx, path); err == nil {
		hasTrack := false
		for _, s := range probe.Streams {
			if s.Type == "video" || s.Type == "audio" {
				hasTrack = true
				break
			}
		}
		if !hasTrack {
			return "", fmt.Errorf("%w：MP4 文件未包含有效音视频轨", downloader.ErrIncompleteDownload)
		}
	}
	if expectedExt == "" {
		return "mp4", nil
	}
	return expectedExt, nil
}
