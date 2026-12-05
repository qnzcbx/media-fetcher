package booksource

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	maxJSONBytes = 4 << 20
	maxJSONDepth = 32
)

var (
	jsonPathSegmentRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	embedVarRe        = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_.$]{0,96}$`)
	templateTokenRe   = regexp.MustCompile(`\{([a-zA-Z][a-zA-Z0-9_]{0,31})\}`)
	jsUndefinedRe     = regexp.MustCompile(`(:\s*)undefined(\s*[,}\]])`)
)

// validJSONPath 仅允许有限的点分字段路径与非负数组下标（例如 data.book.title 或 items.0.name）。
func validJSONPath(raw string) bool {
	if raw == "" || len(raw) > 160 {
		return false
	}
	parts := strings.Split(raw, ".")
	if len(parts) > 12 {
		return false
	}
	for _, p := range parts {
		if !jsonPathSegmentRe.MatchString(p) {
			return false
		}
	}
	return true
}

func validTemplate(raw string) bool {
	s := strings.TrimSpace(raw)
	return len(s) > 0 && len(s) <= 512 && !strings.ContainsAny(s, "\r\n\x00\\")
}

// decodeBoundedJSON 解析受大小与嵌套深度约束的 JSON 载荷。
func decodeBoundedJSON(data []byte) (any, error) {
	if len(data) == 0 || len(data) > maxJSONBytes || !utf8.Valid(data) {
		return nil, errors.New("书源 JSON 响应为空、无效或超过大小限制")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, errors.New("书源 JSON 响应格式无效")
	}
	if err := checkJSONDepth(root, 0); err != nil {
		return nil, err
	}
	return root, nil
}

func checkJSONDepth(v any, depth int) error {
	if depth > maxJSONDepth {
		return errors.New("书源 JSON 嵌套层级过深")
	}
	switch x := v.(type) {
	case map[string]any:
		for _, child := range x {
			if err := checkJSONDepth(child, depth+1); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range x {
			if err := checkJSONDepth(child, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func jsonLookup(root any, path string) (any, bool) {
	if root == nil || path == "" {
		return nil, false
	}
	cur := root
	for _, seg := range strings.Split(path, ".") {
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[seg]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func jsonString(root any, path string, limit int) string {
	val, ok := jsonLookup(root, path)
	if !ok || val == nil {
		return ""
	}
	var s string
	switch v := val.(type) {
	case string:
		s = v
	case json.Number:
		s = v.String()
	case bool:
		s = strconv.FormatBool(v)
	default:
		return ""
	}
	s = strings.TrimSpace(s)
	if limit > 0 && len(s) > limit {
		s = s[:limit]
		for !utf8.ValidString(s) && len(s) > 0 {
			s = s[:len(s)-1]
		}
	}
	return s
}

func jsonLabel(root any, path string, limit int) string {
	return strings.Join(strings.Fields(jsonString(root, path, limit)), " ")
}

func jsonBool(root any, path string) bool {
	val, ok := jsonLookup(root, path)
	if !ok || val == nil {
		return false
	}
	switch v := val.(type) {
	case bool:
		return v
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i != 0
		}
		if f, err := v.Float64(); err == nil {
			return f != 0
		}
	case string:
		low := strings.ToLower(strings.TrimSpace(v))
		return low == "true" || low == "1" || low == "yes"
	}
	return false
}

func jsonSlice(root any, path string) []any {
	val, ok := jsonLookup(root, path)
	if !ok || val == nil {
		return nil
	}
	arr, _ := val.([]any)
	return arr
}

func jsonStringSlice(root any, path string) ([]string, bool) {
	val, ok := jsonLookup(root, path)
	if !ok || val == nil {
		return nil, false
	}
	arr, ok := val.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out, true
}

// extractEmbeddedJSON 从 HTML 页面内嵌 <script> 或变量赋值中提取静态 JSON，不执行任何 JavaScript。
func extractEmbeddedJSON(doc *html.Node, rawHTML []byte, embedScript, embedVar string) (any, error) {
	if embedScript != "" {
		node := first(doc, embedScript)
		if node == nil {
			return nil, errors.New("页面中未找到内嵌 JSON 脚本节点")
		}
		var sb strings.Builder
		for n := range node.Descendants() {
			if n.Type == html.TextNode {
				sb.WriteString(n.Data)
			}
		}
		return decodeBoundedJSON([]byte(strings.TrimSpace(sb.String())))
	}
	if embedVar != "" {
		payload, err := scanAssignedJSONObject(rawHTML, embedVar)
		if err != nil {
			return nil, err
		}
		return decodeBoundedJSON(payload)
	}
	return nil, errors.New("未配置内嵌 JSON 提取规则")
}

func scanAssignedJSONObject(rawHTML []byte, varName string) ([]byte, error) {
	marker := []byte(varName)
	idx := bytes.Index(rawHTML, marker)
	if idx < 0 {
		return nil, fmt.Errorf("页面不包含内嵌状态 %s", varName)
	}
	rest := rawHTML[idx+len(marker):]
	eq := bytes.IndexByte(rest, '=')
	if eq < 0 || eq > 32 {
		return nil, errors.New("内嵌状态赋值格式无效")
	}
	rest = bytes.TrimLeftFunc(rest[eq+1:], unicode.IsSpace)
	if len(rest) == 0 || (rest[0] != '{' && rest[0] != '[') {
		return nil, errors.New("内嵌状态不是有效的 JSON 对象或数组")
	}
	openCh := rest[0]
	closeCh := byte('}')
	if openCh == '[' {
		closeCh = ']'
	}
	depth := 0
	inString := false
	escaped := false
	end := -1
	for i, b := range rest {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' {
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case openCh:
			depth++
		case closeCh:
			depth--
			if depth == 0 {
				end = i + 1
			}
		}
		if end > 0 {
			break
		}
	}
	if end <= 0 {
		return nil, errors.New("内嵌 JSON 状态未完整闭合")
	}
	return jsUndefinedRe.ReplaceAll(rest[:end], []byte(`${1}null${2}`)), nil
}

// renderTemplate 将模板中的 {var} 替换为安全编码后的值；query 变量做 QueryEscape，其余路径变量校验并做 PathEscape。
func renderTemplate(tpl string, pathVars map[string]string, queryValue string) (string, error) {
	var renderErr error
	out := templateTokenRe.ReplaceAllStringFunc(tpl, func(token string) string {
		if renderErr != nil {
			return ""
		}
		name := token[1 : len(token)-1]
		if name == "query" {
			if strings.TrimSpace(queryValue) == "" {
				renderErr = errors.New("搜索关键词为空")
				return ""
			}
			return url.QueryEscape(queryValue)
		}
		val, ok := pathVars[name]
		val = strings.TrimSpace(val)
		if !ok || val == "" {
			renderErr = fmt.Errorf("缺少模板参数 %q", name)
			return ""
		}
		if strings.Contains(val, "..") || strings.ContainsAny(val, "/\\\r\n\x00?#") {
			renderErr = fmt.Errorf("模板参数 %q 包含非法字符", name)
			return ""
		}
		return url.PathEscape(val)
	})
	if renderErr != nil {
		return "", renderErr
	}
	return out, nil
}

func extractNamedCaptures(re *regexp.Regexp, input string) map[string]string {
	if re == nil {
		return nil
	}
	match := re.FindStringSubmatch(input)
	if match == nil {
		return nil
	}
	out := map[string]string{}
	for i, name := range re.SubexpNames() {
		if i > 0 && name != "" && match[i] != "" {
			out[name] = match[i]
		}
	}
	return out
}
