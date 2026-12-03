package desktop

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"image"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

const wordNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

var errWordDocument = errors.New("DOCX 文件损坏、超出阅读限制或采用了暂不支持的结构，请使用系统程序打开")

type wordRelationship struct {
	ID     string `xml:"Id,attr"`
	Type   string `xml:"Type,attr"`
	Target string `xml:"Target,attr"`
	Mode   string `xml:"TargetMode,attr"`
}

type wordParagraph struct {
	Style struct {
		Value string `xml:"val,attr"`
	} `xml:"pStyle"`
}

func readWordArchive(file io.ReaderAt, size int64) (string, map[string]localAsset, error) {
	if size <= 0 || size > 64<<20 {
		return "", nil, errWordDocument
	}
	archive, err := zip.NewReader(file, size)
	if err != nil || len(archive.File) > 1024 {
		return "", nil, errWordDocument
	}
	entries := make(map[string]*zip.File)
	var total uint64
	for _, entry := range archive.File {
		name := strings.TrimSuffix(entry.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") || entries[name] != nil || entry.UncompressedSize64 > 16<<20 {
			return "", nil, errWordDocument
		}
		total += entry.UncompressedSize64
		if total > 96<<20 {
			return "", nil, errWordDocument
		}
		entries[name] = entry
	}
	document, err := readWordEntry(entries["word/document.xml"], maxReaderText)
	if err != nil {
		return "", nil, errWordDocument
	}
	relationships := make(map[string]wordRelationship)
	if entry := entries["word/_rels/document.xml.rels"]; entry != nil {
		raw, err := readWordEntry(entry, 1<<20)
		var list struct {
			Items []wordRelationship `xml:"Relationship"`
		}
		if err != nil || xml.Unmarshal(raw, &list) != nil {
			return "", nil, errWordDocument
		}
		for _, relation := range list.Items {
			relationships[relation.ID] = relation
		}
	}

	var out strings.Builder
	images := make(map[string]localAsset)
	imageNames := make(map[string]string)
	imageBytes := 0
	// 只读取正文实际引用的归档内位图，不解析外部关系或活动对象。
	imageTag := func(id string) string {
		relation := relationships[id]
		if relation.Mode != "" && relation.Mode != "Internal" || !strings.HasSuffix(relation.Type, "/image") {
			return "[图片不可用]"
		}
		target := relation.Target
		if strings.HasPrefix(target, "/word/media/") {
			target = strings.TrimPrefix(target, "/")
		} else if strings.HasPrefix(target, "media/") {
			target = "word/" + target
		}
		if !strings.HasPrefix(target, "word/media/") || path.Clean(target) != target {
			return "[图片不可用]"
		}
		if name := imageNames[target]; name != "" {
			return `<img src="` + name + `">`
		}
		mimeType := localMediaTypes[strings.ToLower(path.Ext(target))]
		if !strings.HasPrefix(mimeType, "image/") {
			return "[图片不可用]"
		}
		raw, err := readWordEntry(entries[target], min(16<<20, (48<<20)-imageBytes))
		if err != nil {
			return "[图片不可用]"
		}
		config, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 32_000_000 || mimeType != "image/"+format {
			return "[图片不可用]"
		}
		name := "docx-image-" + strconv.Itoa(len(images)+1)
		imageNames[target] = name
		images[name] = localAsset{data: raw, mimeType: mimeType}
		imageBytes += len(raw)
		return `<img src="` + name + `">`
	}

	decoder := xml.NewDecoder(bytes.NewReader(document))
	inBody, hasBody := false, false
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil || out.Len() > maxReaderText*2 {
			return "", nil, errWordDocument
		}
		switch node := token.(type) {
		case xml.StartElement:
			if node.Name.Space != wordNamespace {
				// 跳过兼容性备用内容及非 Word 活动对象。
				if err := decoder.Skip(); err != nil {
					return "", nil, errWordDocument
				}
				continue
			}
			if node.Name.Local == "body" {
				inBody, hasBody = true, true
			}
			if inBody && node.Name.Local == "p" {
				paragraph, err := readWordParagraph(decoder, node, relationships, imageTag)
				if err != nil {
					return "", nil, errWordDocument
				}
				out.WriteString(paragraph)
			}
		case xml.EndElement:
			if node.Name.Space == wordNamespace && node.Name.Local == "body" {
				inBody = false
			}
		}
	}
	if !hasBody {
		return "", nil, errWordDocument
	}
	return out.String(), images, nil
}

func readWordEntry(entry *zip.File, limit int) ([]byte, error) {
	if entry == nil || limit <= 0 || entry.UncompressedSize64 > uint64(limit) || !entry.Mode().IsRegular() {
		return nil, errWordDocument
	}
	reader, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil || len(data) > limit {
		return nil, errWordDocument
	}
	return data, nil
}

func readWordParagraph(decoder *xml.Decoder, start xml.StartElement, relationships map[string]wordRelationship, imageTag func(string) string) (string, error) {
	tag := "p"
	var body strings.Builder
	for {
		token, err := decoder.Token()
		if err != nil {
			return "", err
		}
		switch node := token.(type) {
		case xml.EndElement:
			if node.Name == start.Name {
				return "<" + tag + ">" + body.String() + "</" + tag + ">", nil
			}
			if node.Name.Local == "hyperlink" {
				body.WriteString("</a>")
			}
		case xml.StartElement:
			if node.Name.Space != wordNamespace {
				if err := decoder.Skip(); err != nil {
					return "", err
				}
				continue
			}
			switch node.Name.Local {
			case "pPr":
				var property wordParagraph
				if err := decoder.DecodeElement(&property, &node); err != nil {
					return "", err
				}
				style := strings.ToLower(property.Style.Value)
				if len(style) == len("heading1") && strings.HasPrefix(style, "heading") && style[7] >= '1' && style[7] <= '6' {
					tag = "h" + style[7:]
				}
			case "hyperlink":
				relation := relationships[wordAttribute(node, "id")]
				body.WriteString("<a")
				if strings.HasSuffix(relation.Type, "/hyperlink") && validReaderLink(relation.Target) {
					body.WriteString(` href="` + html.EscapeString(relation.Target) + `"`)
				}
				body.WriteString(">")
			case "r":
				run, err := readWordRun(decoder, node, imageTag)
				if err != nil {
					return "", err
				}
				body.WriteString(run)
			default:
				if err := decoder.Skip(); err != nil {
					return "", err
				}
			}
		}
	}
}

func readWordRun(decoder *xml.Decoder, start xml.StartElement, imageTag func(string) string) (string, error) {
	type property struct {
		Value string `xml:"val,attr"`
	}
	var style struct {
		Bold   *property `xml:"b"`
		Italic *property `xml:"i"`
	}
	var body strings.Builder
	for {
		token, err := decoder.Token()
		if err != nil {
			return "", err
		}
		switch node := token.(type) {
		case xml.EndElement:
			if node.Name == start.Name {
				result := body.String()
				if style.Bold != nil && style.Bold.Value != "false" && style.Bold.Value != "0" && style.Bold.Value != "off" {
					result = "<strong>" + result + "</strong>"
				}
				if style.Italic != nil && style.Italic.Value != "false" && style.Italic.Value != "0" && style.Italic.Value != "off" {
					result = "<em>" + result + "</em>"
				}
				return result, nil
			}
		case xml.StartElement:
			switch node.Name.Local {
			case "rPr":
				if err := decoder.DecodeElement(&style, &node); err != nil {
					return "", err
				}
			case "t":
				var content string
				if err := decoder.DecodeElement(&content, &node); err != nil {
					return "", err
				}
				body.WriteString(html.EscapeString(content))
			case "br", "cr", "tab":
				if node.Name.Local == "tab" {
					body.WriteString(" ")
				} else {
					body.WriteString("<br>")
				}
				if err := decoder.Skip(); err != nil {
					return "", err
				}
			case "drawing":
				for {
					item, err := decoder.Token()
					if err != nil {
						return "", err
					}
					if end, ok := item.(xml.EndElement); ok && end.Name == node.Name {
						break
					}
					if picture, ok := item.(xml.StartElement); ok && picture.Name.Local == "blip" {
						if id := wordAttribute(picture, "embed"); id != "" {
							body.WriteString(imageTag(id))
						}
					}
				}
			default:
				if err := decoder.Skip(); err != nil {
					return "", err
				}
			}
		}
	}
}

func wordAttribute(node xml.StartElement, name string) string {
	for _, attr := range node.Attr {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}
