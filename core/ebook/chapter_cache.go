package ebook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"media-fetcher/pkg/fsutil"
)

const checkpointName = "chapter.json"
const maxCheckpoint = 6 << 20

type chapterFileRecord struct {
	Image
	Digest [32]byte
}
type chapterRecord struct {
	Key, ID, Title, Volume, Revision, Body string
	Images                                 []chapterFileRecord
}
type chapterCheckpoint struct {
	Data   json.RawMessage
	Digest [32]byte
}

// RestoreChapter 校验任务范围、正文及插图后，返回可直接归档的章节。
func RestoreChapter(ctx context.Context, dir, key string) (Chapter, []Image, bool) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Chapter{}, nil, false
	}
	defer root.Close()
	info, err := root.Lstat(checkpointName)
	if err != nil || !info.Mode().IsRegular() {
		return Chapter{}, nil, false
	}
	f, err := root.Open(checkpointName)
	if err != nil {
		return Chapter{}, nil, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxCheckpoint+1))
	if err != nil || len(raw) > maxCheckpoint {
		return Chapter{}, nil, false
	}
	var saved chapterCheckpoint
	var record chapterRecord
	if json.Unmarshal(raw, &saved) != nil || sha256.Sum256(saved.Data) != saved.Digest ||
		json.Unmarshal(saved.Data, &record) != nil || record.Key != key || !boundedMarkup([]byte(record.Body)) {
		return Chapter{}, nil, false
	}
	images := make([]Image, 0, len(record.Images))
	for _, asset := range record.Images {
		digest, err := hashChapterImage(ctx, root, asset.File, false)
		if err != nil || digest != asset.Digest {
			return Chapter{}, nil, false
		}
		asset.File = filepath.Join(dir, asset.File)
		images = append(images, asset.Image)
	}
	nodes, err := html.ParseFragment(strings.NewReader(record.Body), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		return Chapter{}, nil, false
	}
	// 章节只参与电子书输出，HTML 元素不作为远程来源重新解释。
	body := &html.Node{Type: html.DocumentNode}
	for _, node := range nodes {
		body.AppendChild(node)
	}
	return Chapter{ID: record.ID, Title: record.Title, Volume: record.Volume, Revision: record.Revision, Body: body}, images, true
}

// CheckpointChapter 在插图落盘后原子发布章节和校验值。
func CheckpointChapter(ctx context.Context, dir, key string, chapter Chapter, images []Image) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var body bytes.Buffer
	if err := html.Render(&body, chapter.Body); err != nil {
		return err
	}
	if body.Len() > maxChapter || !boundedMarkup(body.Bytes()) {
		return invalidBook
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	record := chapterRecord{Key: key, ID: chapter.ID, Title: chapter.Title, Volume: chapter.Volume, Revision: chapter.Revision, Body: body.String()}
	for _, asset := range images {
		rel, err := filepath.Rel(dir, asset.File)
		if err != nil {
			return err
		}
		digest, err := hashChapterImage(ctx, root, rel, true)
		if err != nil {
			return err
		}
		asset.File = rel
		record.Images = append(record.Images, chapterFileRecord{Image: asset, Digest: digest})
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(chapterCheckpoint{Data: data, Digest: sha256.Sum256(data)})
	if err != nil {
		return err
	}
	if len(raw) > maxCheckpoint {
		return invalidBook
	}
	f, err := os.CreateTemp(dir, ".chapter-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	// 章节检查点通过临时文件写满后原子替换发布，恢复时强制校验 SHA-256 摘要；
	// 不对每个纯文本检查点逐章调用 f.Sync()，避免千章归档在 NTFS 上触发数千次刷盘阻塞。
	_, err = f.Write(raw)
	if err == nil && len(images) > 0 {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return fsutil.PublishFile(f.Name(), filepath.Join(dir, checkpointName), fsutil.StrategyReplace)
}

func hashChapterImage(ctx context.Context, root *os.Root, name string, syncFile bool) (digest [32]byte, err error) {
	if !filepath.IsLocal(name) {
		return digest, invalidBook
	}
	flag := os.O_RDONLY
	if syncFile {
		flag = os.O_RDWR
	}
	f, err := root.OpenFile(name, flag, 0)
	if err != nil {
		return digest, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxImageBytes {
		return digest, invalidBook
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(contextReader{ctx: ctx, source: f}, MaxImageBytes+1))
	if err != nil {
		return digest, err
	}
	if n != info.Size() {
		return digest, invalidBook
	}
	if syncFile {
		if err = f.Sync(); err != nil {
			return digest, err
		}
	}
	copy(digest[:], h.Sum(nil))
	return digest, nil
}
