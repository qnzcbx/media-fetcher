package instagram

import (
	"encoding/xml"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"media-fetcher/core/extractor"
)

const maxManifest = 512 << 10

type scope struct {
	Base       []string     `xml:"BaseURL"`
	MIME       string       `xml:"mimeType,attr"`
	Type       string       `xml:"contentType,attr"`
	Codec      string       `xml:"codecs,attr"`
	FPS        string       `xml:"frameRate,attr"`
	Width      int          `xml:"width,attr"`
	Height     int          `xml:"height,attr"`
	Bandwidth  int64        `xml:"bandwidth,attr"`
	Segment    *segmentBase `xml:"SegmentBase"`
	Template   *struct{}    `xml:"SegmentTemplate"`
	List       *struct{}    `xml:"SegmentList"`
	Protection *struct{}    `xml:"ContentProtection"`
}

type segmentBase struct {
	Index  string     `xml:"indexRange,attr"`
	Init   *dashRange `xml:"Initialization"`
	Source *dashRange `xml:"RepresentationIndex"`
}

type dashRange struct {
	URL   string `xml:"sourceURL,attr"`
	Bytes string `xml:"range,attr"`
}

type mpd struct {
	XMLName xml.Name `xml:"MPD"`
	scope
	Mode     string `xml:"type,attr"`
	Duration string `xml:"mediaPresentationDuration,attr"`
	Periods  []struct {
		scope
		Sets []struct {
			scope
			Tracks []struct {
				scope
				ID string `xml:"id,attr"`
			} `xml:"Representation"`
		} `xml:"AdaptationSet"`
	} `xml:"Period"`
}

type dashTrack struct {
	id        string
	kind      string
	track     extractor.MediaDownloadTrack
	fps       string
	bandwidth int64
}

type dashInfo struct {
	video, audio           []dashTrack
	duration               float64
	unsupported, protected bool
}

var representationID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,70}$`)
var byteRange = regexp.MustCompile(`^[0-9]{1,15}-[0-9]{1,15}$`)
var isoSeconds = regexp.MustCompile(`^PT(?:([0-9]+)H)?(?:([0-9]+)M)?(?:([0-9]+(?:\.[0-9]+)?)S)?$`)

func durationSeconds(raw string) float64 {
	m := isoSeconds.FindStringSubmatch(raw)
	if m == nil {
		return 0
	}
	h, _ := strconv.ParseFloat(m[1], 64)
	minutes, _ := strconv.ParseFloat(m[2], 64)
	s, _ := strconv.ParseFloat(m[3], 64)
	if total := h*3600 + minutes*60 + s; total > 0 && total <= 86400 {
		return total
	}
	return 0
}

func resolveBase(base, ref string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return "", false
	}
	if !u.IsAbs() && base != "" {
		parent, _ := url.Parse(base)
		u = parent.ResolveReference(u)
	}
	resolved := u.String()
	return resolved, IsMediaURL(resolved)
}

func validRange(raw string) bool {
	if raw == "" {
		return true
	}
	if !byteRange.MatchString(raw) {
		return false
	}
	a, b, _ := strings.Cut(raw, "-")
	start, _ := strconv.ParseInt(a, 10, 64)
	end, _ := strconv.ParseInt(b, 10, 64)
	return start <= end
}

// SegmentBase 的范围只描述同一个文件的索引及初始化段。
func wholeFile(base string, s *segmentBase) bool {
	if s == nil {
		return true
	}
	if !validRange(s.Index) {
		return false
	}
	for _, r := range []*dashRange{s.Init, s.Source} {
		if r == nil {
			continue
		}
		if !validRange(r.Bytes) {
			return false
		}
		if r.URL != "" {
			u, ok := resolveBase(base, r.URL)
			if !ok || u != base {
				return false
			}
		}
	}
	return true
}

func inherit(parent, child scope) (scope, bool) {
	if len(child.Base) > 1 {
		return scope{}, false
	}
	if len(child.Base) == 1 {
		base := ""
		if len(parent.Base) > 0 {
			base = parent.Base[0]
		}
		u, ok := resolveBase(base, child.Base[0])
		if !ok {
			return scope{}, false
		}
		child.Base = []string{u}
	} else {
		child.Base = parent.Base
	}
	if child.MIME == "" {
		child.MIME = parent.MIME
	}
	if child.Type == "" {
		child.Type = parent.Type
	}
	if child.Codec == "" {
		child.Codec = parent.Codec
	}
	if child.FPS == "" {
		child.FPS = parent.FPS
	}
	if child.Width == 0 {
		child.Width = parent.Width
	}
	if child.Height == 0 {
		child.Height = parent.Height
	}
	if child.Bandwidth == 0 {
		child.Bandwidth = parent.Bandwidth
	}
	if child.Segment == nil {
		child.Segment = parent.Segment
	} else if parent.Segment != nil {
		if child.Segment.Index == "" {
			child.Segment.Index = parent.Segment.Index
		}
		if child.Segment.Init == nil {
			child.Segment.Init = parent.Segment.Init
		}
		if child.Segment.Source == nil {
			child.Segment.Source = parent.Segment.Source
		}
	}
	if child.List == nil {
		child.List = parent.List
	}
	if child.Template == nil {
		child.Template = parent.Template
	}
	return child, true
}

func parseDASH(raw string) dashInfo {
	if raw == "" {
		return dashInfo{}
	}
	var m mpd
	if len(raw) > maxManifest || xml.Unmarshal([]byte(raw), &m) != nil {
		return dashInfo{unsupported: true}
	}
	protected := m.Protection != nil
	for _, p := range m.Periods {
		protected = protected || p.Protection != nil
		for _, s := range p.Sets {
			protected = protected || s.Protection != nil
			for _, r := range s.Tracks {
				protected = protected || r.Protection != nil
			}
		}
	}
	if protected {
		return dashInfo{protected: true}
	}
	if len(m.Periods) != 1 || (m.Mode != "" && m.Mode != "static") {
		return dashInfo{unsupported: true}
	}
	result := dashInfo{duration: durationSeconds(m.Duration)}
	root, ok := inherit(scope{}, m.scope)
	if !ok {
		return dashInfo{unsupported: true}
	}
	period, ok := inherit(root, m.Periods[0].scope)
	if !ok {
		return dashInfo{unsupported: true}
	}
	seen := make(map[string]bool)
	trackCount := 0
	for _, set := range m.Periods[0].Sets {
		inherited, ok := inherit(period, set.scope)
		if !ok {
			result.unsupported = true
			continue
		}
		for _, row := range set.Tracks {
			trackCount++
			if trackCount > 64 {
				return dashInfo{unsupported: true}
			}
			r, ok := inherit(inherited, row.scope)
			if !ok {
				result.unsupported = true
				continue
			}
			kind := r.Type
			if kind == "" {
				kind, _, _ = strings.Cut(r.MIME, "/")
			}
			if kind != "video" && kind != "audio" {
				continue
			}
			if seen[row.ID] {
				return dashInfo{unsupported: true}
			}
			seen[row.ID] = true
			if (r.MIME != "" && r.MIME != kind+"/mp4") || r.List != nil || r.Template != nil ||
				len(r.Base) != 1 || !wholeFile(r.Base[0], r.Segment) || !representationID.MatchString(row.ID) ||
				kind == "video" && (r.Width <= 0 || r.Height <= 0 || r.Width > 8192 || r.Height > 8192) {
				result.unsupported = true
				continue
			}
			t := dashTrack{id: row.ID, kind: kind, fps: r.FPS, bandwidth: max(0, r.Bandwidth),
				track: extractor.MediaDownloadTrack{URL: r.Base[0], Codec: r.Codec, Width: r.Width, Height: r.Height}}
			if kind == "video" {
				result.video = append(result.video, t)
			} else {
				result.audio = append(result.audio, t)
			}
		}
	}
	return result
}
