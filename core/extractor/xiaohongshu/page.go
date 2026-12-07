package xiaohongshu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"media-fetcher/core/extractor"
)

type pageResponse struct {
	finalURL string
	status   int
	body     []byte
}

func fetchPage(ctx context.Context, client *http.Client, t target) (pageResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.fetchURL, nil)
	if err != nil {
		return pageResponse{}, extractor.ErrInvalidURL
	}
	req.Header.Set("User-Agent", mobileUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return pageResponse{}, ctx.Err()
		}
		if errors.Is(err, extractor.ErrAPIDenied) {
			return pageResponse{}, err
		}
		return pageResponse{}, fmt.Errorf("%w：访问小红书页面失败", extractor.ErrNetworkFailed)
	}
	defer resp.Body.Close()

	finalURL := t.fetchURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return pageResponse{}, errRateLimited
	}
	if resp.StatusCode >= 500 {
		return pageResponse{}, fmt.Errorf("%w：小红书服务暂时不可用（HTTP %d）", extractor.ErrNetworkFailed, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusForbidden {
		return pageResponse{}, errCaptchaRequired
	}
	if resp.StatusCode == http.StatusNotFound {
		return pageResponse{}, classifyNotFoundError(t, finalURL)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return pageResponse{}, ctx.Err()
		}
		return pageResponse{}, fmt.Errorf("%w：读取小红书页面失败", extractor.ErrNetworkFailed)
	}
	if len(body) > maxPageBytes {
		return pageResponse{}, fmt.Errorf("%w：小红书页面体积超出安全限制", extractor.ErrUnsupportedMedia)
	}
	return pageResponse{
		finalURL: finalURL,
		status:   resp.StatusCode,
		body:     body,
	}, nil
}

func classifyRedirectError(t target, finalURL string) error {
	u, err := url.Parse(finalURL)
	if err != nil {
		return nil
	}
	p := strings.ToLower(u.Path)
	switch {
	case strings.HasPrefix(p, "/website-login/captcha"), strings.Contains(p, "/captcha"):
		return errCaptchaRequired
	case p == "/login", strings.HasPrefix(p, "/login/"):
		return errLoginRequired
	case strings.HasPrefix(p, "/404"):
		return classifyNotFoundError(t, finalURL)
	case p == "/" || p == "" || p == "/explore":
		return errLinkExpired
	}
	return nil
}

func classifyNotFoundError(t target, finalURL string) error {
	if !t.isShort && t.xsecToken == "" {
		return errMissingContext
	}
	if strings.Contains(strings.ToLower(finalURL), "/404/sec_") {
		return errLinkExpired
	}
	return errLinkExpired
}

// --- 灵活 JSON 字段类型（处理字符串/数字混合字段） ---

type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*f = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return nil
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			*f = flexInt64(v)
			return nil
		}
		if vf, err := strconv.ParseFloat(s, 64); err == nil {
			*f = flexInt64(vf)
		}
		return nil
	}
	var v int64
	if err := json.Unmarshal(b, &v); err == nil {
		*f = flexInt64(v)
		return nil
	}
	var vf float64
	if err := json.Unmarshal(b, &vf); err == nil {
		*f = flexInt64(vf)
	}
	return nil
}

type flexFloat64 float64

func (f *flexFloat64) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*f = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return nil
		}
		if vf, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			*f = flexFloat64(vf)
		}
		return nil
	}
	var vf float64
	if err := json.Unmarshal(b, &vf); err == nil {
		*f = flexFloat64(vf)
	}
	return nil
}

// --- Mobile H5 SSR 数据模型 ---

type initialStateEnvelope struct {
	NoteData struct {
		Data struct {
			NoteData xhsNote `json:"noteData"`
		} `json:"data"`
	} `json:"noteData"`
	Note struct {
		NoteDetailMap map[string]struct {
			Note xhsNote `json:"note"`
		} `json:"noteDetailMap"`
	} `json:"note"`
}

type xhsNote struct {
	NoteID         string      `json:"noteId"`
	Type           string      `json:"type"`
	Title          string      `json:"title"`
	Desc           string      `json:"desc"`
	Time           flexInt64   `json:"time"`
	LastUpdateTime flexInt64   `json:"lastUpdateTime"`
	IPLocation     string      `json:"ipLocation"`
	User           xhsUser     `json:"user"`
	TagList        []xhsTag    `json:"tagList"`
	AtUserList     []xhsAtUser `json:"atUserList"`
	ImageList      []xhsImage  `json:"imageList"`
	Video          *xhsVideo   `json:"video"`
}

type xhsUser struct {
	UserID   string `json:"userId"`
	NickName string `json:"nickName"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
}

type xhsTag struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type xhsAtUser struct {
	UserID   string `json:"userId"`
	NickName string `json:"nickname"`
	Name     string `json:"nickName"`
}

type xhsImage struct {
	FileID     string                        `json:"fileId"`
	Width      flexInt64                     `json:"width"`
	Height     flexInt64                     `json:"height"`
	URL        string                        `json:"url"`
	URLPre     string                        `json:"urlPre"`
	URLDefault string                        `json:"urlDefault"`
	LivePhoto  bool                          `json:"livePhoto"`
	InfoList   []xhsImageInfo                `json:"infoList"`
	Stream     map[string][]xhsStreamVariant `json:"stream"`
}

type xhsImageInfo struct {
	ImageScene string `json:"imageScene"`
	URL        string `json:"url"`
}

type xhsVideo struct {
	Capa struct {
		Duration flexInt64 `json:"duration"` // 秒级时长
	} `json:"capa"`
	Consumer struct {
		OriginVideoKey string `json:"originVideoKey"`
	} `json:"consumer"`
	Media struct {
		Video struct {
			Duration flexInt64 `json:"duration"` // 秒级时长
			HDRType  flexInt64 `json:"hdrType"`
			DRMType  flexInt64 `json:"drmType"`
		} `json:"video"`
		Stream map[string][]xhsStreamVariant `json:"stream"`
	} `json:"media"`
	MediaV2 string `json:"mediaV2"`
}

type xhsStreamVariant struct {
	StreamType    flexInt64   `json:"streamType"`
	StreamDesc    string      `json:"streamDesc"`
	QualityType   string      `json:"qualityType"`
	Format        string      `json:"format"`
	Width         flexInt64   `json:"width"`
	Height        flexInt64   `json:"height"`
	FPS           flexFloat64 `json:"fps"`
	Duration      flexInt64   `json:"duration"`      // 毫秒级时长
	VideoDuration flexInt64   `json:"videoDuration"` // 毫秒级时长
	AudioDuration flexInt64   `json:"audioDuration"` // 毫秒级时长
	Size          flexInt64   `json:"size"`
	AvgBitrate    flexInt64   `json:"avgBitrate"`
	VideoBitrate  flexInt64   `json:"videoBitrate"`
	AudioBitrate  flexInt64   `json:"audioBitrate"`
	AudioChannels flexInt64   `json:"audioChannels"`
	HDRType       flexInt64   `json:"hdrType"`
	VideoCodec    string      `json:"videoCodec"`
	AudioCodec    string      `json:"audioCodec"`
	MasterURL     string      `json:"masterUrl"`
	BackupURLs    []string    `json:"backupUrls"`
}

type xhsMediaV2 struct {
	Video struct {
		Width    flexInt64 `json:"width"`
		Height   flexInt64 `json:"height"`
		Duration flexInt64 `json:"duration"`
		HDRType  flexInt64 `json:"hdr_type"`
		DRMType  flexInt64 `json:"drm_type"`
	} `json:"video"`
}

// extractNoteFromHTML 从页面 HTML 安全解析 window.__INITIAL_STATE__ 并严格核验目标 noteId。
func extractNoteFromHTML(body []byte, t target, finalURL string) (*xhsNote, error) {
	if err := classifyRedirectError(t, finalURL); err != nil {
		return nil, err
	}

	rawObj, ok := extractInitialStateObject(body)
	if !ok {
		return nil, errNoteUnavailable
	}

	sanitized := sanitizeInitialStateJSON(rawObj)
	var env initialStateEnvelope
	if err := json.Unmarshal(sanitized, &env); err != nil {
		return nil, fmt.Errorf("%w：小红书页面状态解析失败", extractor.ErrUnsupportedMedia)
	}

	expectedID := strings.ToLower(strings.TrimSpace(t.noteID))
	if expectedID == "" {
		if u, err := url.Parse(finalURL); err == nil {
			if m := notePathRe.FindStringSubmatch(u.EscapedPath()); m != nil {
				expectedID = strings.ToLower(m[2])
			}
		}
	}

	// 优先读取已验证的移动端 H5 SSR 路径 noteData.data.noteData
	if cand := env.NoteData.Data.NoteData; strings.TrimSpace(cand.NoteID) != "" {
		gotID := strings.ToLower(strings.TrimSpace(cand.NoteID))
		if !noteIDRe.MatchString(gotID) {
			return nil, errNoteUnavailable
		}
		if expectedID != "" && gotID != expectedID {
			return nil, errNoteUnavailable
		}
		cand.NoteID = gotID
		return &cand, nil
	}

	// 兼容可能出现的 PC SSR 路径 note.noteDetailMap，且严格限定命中目标 noteId（绝不误取推荐列表）
	if len(env.Note.NoteDetailMap) > 0 && expectedID != "" {
		if entry, exists := env.Note.NoteDetailMap[expectedID]; exists {
			cand := entry.Note
			gotID := strings.ToLower(strings.TrimSpace(cand.NoteID))
			if gotID == expectedID {
				cand.NoteID = gotID
				return &cand, nil
			}
		}
	}

	return nil, errNoteUnavailable
}

// extractInitialStateObject 使用字符串感知的括号匹配提取 window.__INITIAL_STATE__ 根对象，
// 避免正文中出现 "</script>" 或 "}" 时发生截断或误切。
func extractInitialStateObject(body []byte) ([]byte, bool) {
	const marker = "window.__INITIAL_STATE__"
	idx := bytes.Index(body, []byte(marker))
	if idx < 0 {
		return nil, false
	}
	rest := body[idx+len(marker):]
	eq := bytes.IndexByte(rest, '=')
	if eq < 0 || eq > 32 {
		return nil, false
	}
	rest = bytes.TrimLeft(rest[eq+1:], " \t\r\n")
	if len(rest) == 0 || rest[0] != '{' {
		return nil, false
	}

	depth := 0
	inString := false
	escaped := false
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
			if depth > 256 {
				return nil, false
			}
		case '}':
			depth--
			if depth == 0 {
				return rest[:i+1], true
			}
		}
	}
	return nil, false
}

// sanitizeInitialStateJSON 在严格区分 JSON 字符串字面量边界的前提下，
// 仅在字符串外部将 JS 非标准字面量（undefined、new Map([])、new Set([])、NaN、Infinity）
// 规范化为合法 JSON，绝不破坏笔记标题、正文或代码示例中的同名文本。
func sanitizeInitialStateJSON(src []byte) []byte {
	out := make([]byte, 0, len(src))
	n := len(src)
	inString := false
	escaped := false

	isIdentByte := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '$'
	}

	for i := 0; i < n; {
		c := src[i]
		if inString {
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			i++
			continue
		}
		if c == '"' {
			inString = true
			out = append(out, c)
			i++
			continue
		}

		prevIdent := i > 0 && isIdentByte(src[i-1])

		// 匹配独立标识符：undefined -> null
		if !prevIdent && c == 'u' && i+9 <= n && string(src[i:i+9]) == "undefined" && (i+9 == n || !isIdentByte(src[i+9])) {
			out = append(out, "null"...)
			i += 9
			continue
		}
		// 匹配独立标识符：NaN -> null
		if !prevIdent && c == 'N' && i+3 <= n && string(src[i:i+3]) == "NaN" && (i+3 == n || !isIdentByte(src[i+3])) {
			out = append(out, "null"...)
			i += 3
			continue
		}
		// 匹配独立标识符：Infinity / -Infinity -> null
		if !prevIdent && c == '-' && i+9 <= n && string(src[i:i+9]) == "-Infinity" && (i+9 == n || !isIdentByte(src[i+9])) {
			out = append(out, "null"...)
			i += 9
			continue
		}
		if !prevIdent && c == 'I' && i+8 <= n && string(src[i:i+8]) == "Infinity" && (i+8 == n || !isIdentByte(src[i+8])) {
			out = append(out, "null"...)
			i += 8
			continue
		}
		// 匹配 new Map([]) 或 new Set([])（允许内部空白） -> []
		if !prevIdent && c == 'n' && i+3 < n && string(src[i:i+3]) == "new" && (src[i+3] == ' ' || src[i+3] == '\t') {
			if end, ok := matchEmptyCollectionCtor(src, i); ok {
				out = append(out, '[', ']')
				i = end
				continue
			}
		}

		out = append(out, c)
		i++
	}
	return out
}

func matchEmptyCollectionCtor(src []byte, start int) (int, bool) {
	n := len(src)
	i := start + 3
	for i < n && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i+3 > n {
		return 0, false
	}
	ctor := string(src[i : i+3])
	if ctor != "Map" && ctor != "Set" {
		return 0, false
	}
	i += 3
	for i < n && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i >= n || src[i] != '(' {
		return 0, false
	}
	i++
	for i < n && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n') {
		i++
	}
	// 允许 new Map() / new Set() 以及 new Map([]) / new Set([])
	if i < n && src[i] == '[' {
		i++
		for i < n && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n') {
			i++
		}
		if i >= n || src[i] != ']' {
			return 0, false
		}
		i++
		for i < n && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n') {
			i++
		}
	}
	if i >= n || src[i] != ')' {
		return 0, false
	}
	return i + 1, true
}
