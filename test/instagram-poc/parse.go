package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

type candidate struct {
	address string
	Type    int          `json:"type,omitempty"`
	Host    string       `json:"host"`
	Width   int          `json:"declared_width,omitempty"`
	Height  int          `json:"declared_height,omitempty"`
	Actual  *fileDetails `json:"actual,omitempty"`
	Error   string       `json:"error,omitempty"`
}

type dashTrack struct {
	ID     string `xml:"id,attr" json:"id,omitempty"`
	MIME   string `xml:"mimeType,attr" json:"mime,omitempty"`
	Codec  string `xml:"codecs,attr" json:"codec,omitempty"`
	Width  int    `xml:"width,attr" json:"width,omitempty"`
	Height int    `xml:"height,attr" json:"height,omitempty"`
}

type item struct {
	Index       int         `json:"index"`
	MediaID     string      `json:"media_id,omitempty"`
	PK          string      `json:"platform_pk,omitempty"`
	Kind        string      `json:"kind"`
	Width       int         `json:"declared_width,omitempty"`
	Height      int         `json:"declared_height,omitempty"`
	Duration    float64     `json:"declared_duration_seconds,omitempty"`
	HasAudio    *bool       `json:"declared_has_audio,omitempty"`
	Cover       *candidate  `json:"cover,omitempty"`
	Candidates  []candidate `json:"candidates"`
	HasManifest bool        `json:"has_dash_manifest,omitempty"`
	DASH        []dashTrack `json:"dash_representations,omitempty"`
	Best        int         `json:"best_verified_candidate,omitempty"`
}

type postReport struct {
	PostID    string `json:"post_id"`
	PK        string `json:"platform_pk,omitempty"`
	SourceURL string `json:"source_url"`
	Author    string `json:"author,omitempty"`
	Title     string `json:"title,omitempty"`
	ExtractMS int64  `json:"extract_ms"`
	Items     []item `json:"items"`
}

type nativeCandidate struct {
	URL           string
	Type          int
	Width, Height int
}

type nativeMedia struct {
	Code           string
	PK             json.Number
	MediaType      int     `json:"media_type"`
	OriginalWidth  int     `json:"original_width"`
	OriginalHeight int     `json:"original_height"`
	VideoDuration  float64 `json:"video_duration"`
	HasAudio       *bool   `json:"has_audio"`
	Caption        struct{ Text string }
	User           struct {
		Username  string
		IsPrivate bool `json:"is_private"`
	}
	Carousel   []nativeMedia     `json:"carousel_media"`
	Videos     []nativeCandidate `json:"video_versions"`
	DASH       string            `json:"video_dash_manifest"`
	DisplayURL string            `json:"display_uri"`
	Images     struct {
		Candidates []nativeCandidate
	} `json:"image_versions2"`
}

var shortcodePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
var numericPK = regexp.MustCompile(`^[1-9][0-9]{0,23}$`)

func parsePublicPage(body []byte, code string) (postReport, error) {
	tokenizer := html.NewTokenizer(bytes.NewReader(body))
	tokenizer.SetMaxBuf(maxPageBytes)
	waiting, gated := false, false
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			if gated {
				return postReport{}, errors.New("access_restricted: 该帖子未向未登录访客提供媒体")
			}
			return postReport{}, errors.New("no_public_media: 页面中未找到对应帖子的公开媒体数据")
		case html.StartTagToken:
			tag := tokenizer.Token()
			waiting = false
			if tag.Data == "script" {
				for _, attr := range tag.Attr {
					waiting = waiting || attr.Key == "type" && attr.Val == "application/json"
				}
			}
		case html.TextToken:
			if !waiting {
				continue
			}
			waiting = false
			var document any
			raw := tokenizer.Raw()
			if !bytes.Contains(raw, []byte("xig_polaris_media")) {
				continue
			}
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.UseNumber()
			if decoder.Decode(&document) != nil {
				continue
			}
			node, accessRestricted := findPublicNode(document, code)
			gated = gated || accessRestricted
			if node != nil && !node.User.IsPrivate {
				return buildReport(*node)
			}
			gated = gated || node != nil && node.User.IsPrivate
		case html.EndTagToken:
			waiting = false
		}
	}
}

// 只接受服务端明确发给未登录访客的目标帖子节点。
func findPublicNode(value any, code string) (*nativeMedia, bool) {
	var gated bool
	switch v := value.(type) {
	case map[string]any:
		if root, ok := v["xig_polaris_media"].(map[string]any); ok && root["code"] == code {
			if public, ok := root["if_not_gated_logged_out"]; ok {
				if public == nil {
					return nil, true
				}
				encoded, err := json.Marshal(public)
				var node nativeMedia
				if err == nil && json.Unmarshal(encoded, &node) == nil && node.Code == code {
					return &node, false
				}
			}
		}
		for _, child := range v {
			node, denied := findPublicNode(child, code)
			if node != nil {
				return node, false
			}
			gated = gated || denied
		}
	case []any:
		for _, child := range v {
			node, denied := findPublicNode(child, code)
			if node != nil {
				return node, false
			}
			gated = gated || denied
		}
	}
	return nil, gated
}

func buildReport(node nativeMedia) (postReport, error) {
	report := postReport{PostID: node.Code, PK: string(node.PK), Author: node.User.Username}
	report.Title = strings.Join(strings.Fields(node.Caption.Text), " ")
	if chars := []rune(report.Title); len(chars) > 160 {
		report.Title = string(chars[:160])
	}
	if report.Title == "" {
		report.Title = node.Code
	}
	nodes := []nativeMedia{node}
	if node.MediaType == 8 {
		nodes = node.Carousel
	}
	if len(nodes) == 0 {
		return postReport{}, errors.New("no_public_media: 轮播未返回媒体条目")
	}
	report.Items = make([]item, 0, len(nodes))
	for i, row := range nodes {
		entry := item{Index: i + 1, PK: string(row.PK), Width: row.OriginalWidth, Height: row.OriginalHeight,
			Duration: row.VideoDuration, HasAudio: row.HasAudio, Candidates: []candidate{}}
		switch {
		case shortcodePattern.MatchString(row.Code):
			entry.MediaID = row.Code
		case numericPK.MatchString(string(row.PK)):
			entry.MediaID = "pk:" + string(row.PK)
		}
		images := normalizeCandidates(row.Images.Candidates)
		if len(images) == 0 {
			images = normalizeCandidates([]nativeCandidate{{URL: row.DisplayURL}})
		}
		if len(images) > 0 {
			entry.Cover = &images[0]
		}
		switch row.MediaType {
		case 1:
			entry.Kind, entry.Candidates = "image", images
		case 2:
			entry.Kind, entry.Candidates = "video", normalizeCandidates(row.Videos)
			entry.HasManifest, entry.DASH = row.DASH != "", summarizeDASH(row.DASH)
		default:
			entry.Kind = "unsupported"
		}
		report.Items = append(report.Items, entry)
	}
	return report, nil
}

func normalizeCandidates(raw []nativeCandidate) []candidate {
	result := make([]candidate, 0, len(raw))
	seen := make(map[string]bool)
	for _, v := range raw {
		u, err := url.Parse(v.URL)
		if err != nil || !allowedCDN(u) || seen[v.URL] {
			continue
		}
		seen[v.URL] = true
		result = append(result, candidate{address: v.URL, Type: v.Type, Host: u.Hostname(), Width: v.Width, Height: v.Height})
	}
	return result
}

func summarizeDASH(raw string) []dashTrack {
	var manifest struct {
		XMLName xml.Name `xml:"MPD"`
		Periods []struct {
			Sets []struct {
				MIME  string      `xml:"mimeType,attr"`
				Type  string      `xml:"contentType,attr"`
				Codec string      `xml:"codecs,attr"`
				Reps  []dashTrack `xml:"Representation"`
			} `xml:"AdaptationSet"`
		} `xml:"Period"`
	}
	if raw == "" || xml.Unmarshal([]byte(raw), &manifest) != nil {
		return nil
	}
	var tracks []dashTrack
	for _, period := range manifest.Periods {
		for _, set := range period.Sets {
			for _, rep := range set.Reps {
				if rep.MIME == "" {
					rep.MIME = set.MIME
					if rep.MIME == "" {
						rep.MIME = set.Type
					}
				}
				if rep.Codec == "" {
					rep.Codec = set.Codec
				}
				tracks = append(tracks, rep)
			}
		}
	}
	return tracks
}
