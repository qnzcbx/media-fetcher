package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/ytdlp"
	coreruntime "media-fetcher/core/runtime"
)

type toolFormat struct {
	ID             string `json:"format_id"`
	URL            string
	Protocol       string
	Ext            string
	VCodec, ACodec string
	Width, Height  int
	FPS            float64
	TBR            float64
	Size           int64  `json:"filesize"`
	Manifest       string `json:"manifest_url"`
	Fragments      []json.RawMessage
	DRM            json.RawMessage `json:"has_drm"`
}

type toolEntry struct {
	ID      string
	Formats []toolFormat
	Entries []*toolEntry
}

func ytdlpTracks(ctx context.Context, t target) (map[string][]dashTrack, error) {
	tool, err := coreruntime.ResolveYTDLP(coreruntime.Options{})
	if err != nil {
		return nil, fmt.Errorf("%w：Instagram 补充解析组件 yt-dlp 不可用", extractor.ErrUnsupportedMedia)
	}
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	data, diag, err := ytdlp.Run(ctx, tool.Path, []string{"--ignore-config", "--no-config-locations", "--no-cookies", "--no-cookies-from-browser",
		"--no-cache-dir", "--no-plugin-dirs", "--no-js-runtimes", "--use-extractors", "instagram", "--socket-timeout", "8", "--retries", "0",
		"--extractor-retries", "0", "--yes-playlist", "--ignore-errors", "--skip-download", "--dump-single-json", "--", t.source})
	if result := parseTool(data, t.code); len(result) > 0 {
		return result, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	message := strings.ToLower(diag)
	if strings.Contains(message, "login") || strings.Contains(message, "restricted") || strings.Contains(message, "http error 401") {
		return nil, errLogin
	}
	if strings.Contains(message, "429") {
		return nil, errRate
	}
	if strings.Contains(message, "403") {
		return nil, statusError(403)
	}
	if err != nil {
		return nil, fmt.Errorf("%w：Instagram 补充解析失败", extractor.ErrNetworkFailed)
	}
	return nil, fmt.Errorf("%w：Instagram 补充解析未返回可处理的同帖视频规格", extractor.ErrUnsupportedMedia)
}

func parseTool(data []byte, post string) map[string][]dashTrack {
	var root toolEntry
	if json.Unmarshal(data, &root) != nil || root.ID != post {
		return nil
	}
	entries := root.Entries
	if entries == nil {
		entries = []*toolEntry{&root}
	}
	if len(entries) > 20 {
		return nil
	}
	count := make(map[string]int)
	for _, entry := range entries {
		if entry != nil {
			count[entry.ID]++
		}
	}
	out := make(map[string][]dashTrack)
	for _, entry := range entries {
		if entry == nil || count[entry.ID] != 1 || !shortcode.MatchString(entry.ID) || len(entry.Formats) > 64 {
			continue
		}
		for _, f := range entry.Formats {
			if f.Protocol != "https" || !IsMediaURL(f.URL) || len(f.Fragments) != 0 ||
				(len(f.DRM) > 0 && string(f.DRM) != "null" && string(f.DRM) != "false") {
				continue
			}
			// yt-dlp 的 DASH 若有独立 HTTPS 文件，格式 ID 与原生 Representation 一致。
			id, dash := strings.CutPrefix(f.ID, "dash-")
			if !dash {
				if f.Ext == "mp4" && f.Manifest == "" && f.VCodec != "none" {
					out[entry.ID] = append(out[entry.ID], dashTrack{kind: "direct", track: extractor.MediaDownloadTrack{URL: f.URL}})
				}
				continue
			}
			if !representationID.MatchString(id) {
				continue
			}
			kind, codec := "", ""
			switch {
			case f.VCodec == "none" && f.ACodec != "" && f.ACodec != "none" && (f.Ext == "m4a" || f.Ext == "mp4"):
				kind, codec = "audio", f.ACodec
			case f.ACodec == "none" && f.VCodec != "" && f.VCodec != "none" && f.Ext == "mp4" && f.Width > 0 && f.Height > 0 && f.Width <= 8192 && f.Height <= 8192:
				kind, codec = "video", f.VCodec
			default:
				continue
			}
			t := dashTrack{id: id, kind: kind, track: extractor.MediaDownloadTrack{URL: f.URL, Codec: codec, Size: max(0, f.Size), Width: f.Width, Height: f.Height}}
			if f.FPS > 0 && f.FPS <= 240 {
				t.fps = fmt.Sprintf("%.3f", f.FPS)
			}
			if f.TBR > 0 && f.TBR < 1_000_000 {
				t.bandwidth = int64(f.TBR * 1000)
			}
			out[entry.ID] = append(out[entry.ID], t)
		}
	}
	return out
}

func (e *Extractor) fallbackVariants(ctx context.Context, t target, n postNode, native dashInfo, formats []dashTrack) []variant {
	dash := dashInfo{duration: native.duration}
	var result []variant
	seen := make(map[string]int)
	for _, f := range formats {
		seen[f.id]++
	}
	directSeen := make(map[string]bool)
	for _, f := range formats {
		switch f.kind {
		case "video":
			if seen[f.id] == 1 {
				dash.video = append(dash.video, f)
			}
		case "audio":
			if seen[f.id] == 1 {
				dash.audio = append(dash.audio, f)
			}
		case "direct":
			if len(directSeen) >= 2 || directSeen[f.track.URL] {
				continue
			}
			directSeen[f.track.URL] = true
			if spec, _, err := e.direct(ctx, t, n, f.track.URL); err == nil {
				result = mergeVariants(result, []variant{spec})
			} else if errors.Is(err, extractor.ErrAPIDenied) {
				return result
			}
		}
	}
	return mergeVariants(result, dashVariants(n, dash))
}

func (e *Extractor) retryVariant(ctx context.Context, t target, key string, kind extractor.MediaDownloadKind, formats []dashTrack) (variant, error) {
	audible := kind == extractor.DownloadMux || kind == extractor.DownloadProgressive
	node := postNode{HasAudio: &audible}
	if ids, dash := strings.CutPrefix(key, "dash:"); dash {
		video, audio, _ := strings.Cut(ids, ":")
		var matching []dashTrack
		for _, f := range formats {
			if f.kind == "video" && f.id == video || f.kind == "audio" && f.id == audio {
				matching = append(matching, f)
			}
		}
		for _, spec := range e.fallbackVariants(ctx, t, node, dashInfo{}, matching) {
			if spec.stream.StreamKey == key {
				return spec, nil
			}
		}
	} else if strings.HasPrefix(key, "mp4:") {
		seen := make(map[string]bool)
		for _, f := range formats {
			if f.kind != "direct" || seen[f.track.URL] {
				continue
			}
			if len(seen) == 2 {
				break
			}
			seen[f.track.URL] = true
			spec, _, err := e.direct(ctx, t, node, f.track.URL)
			if errors.Is(err, extractor.ErrAPIDenied) || ctx.Err() != nil {
				return variant{}, err
			}
			if err == nil && spec.stream.StreamKey == key {
				return spec, nil
			}
		}
	}
	return variant{}, fmt.Errorf("%w：Instagram 补充解析未返回所选原规格", extractor.ErrResourceExpired)
}
