package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"media-fetcher/core/downloader"
)

const thumbnailEdge = 360

var videoThumbnailSlots = make(chan struct{}, 2)

type thumbnailJob struct {
	done chan struct{}
	data string
	err  error
}

func thumbnailConfig(data []byte) (image.Config, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 32_000_000 {
		return image.Config{}, errors.New("无法识别缩略图或尺寸过大")
	}
	return config, nil
}

func checkedPreviewType(header string, data []byte) (string, error) {
	declared, _, err := mime.ParseMediaType(header)
	detected := http.DetectContentType(data)
	switch detected {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
	default:
		return "", errors.New("不支持的封面格式")
	}
	if err != nil || declared != detected {
		return "", errors.New("封面 MIME 与实际内容不符")
	}
	if _, err := thumbnailConfig(data); err != nil {
		return "", err
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return "", err
	}
	return detected, nil
}

func isHEICPath(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return ext == ".heic" || ext == ".heif"
}

func canRepairThumbnail(record DownloadRecord) bool {
	if record.Status != "done" || record.FileIdentity == "" || !filepath.IsAbs(record.FinalPath) {
		return false
	}
	return record.Kind == "video" || (record.Kind == "image" && isHEICPath(record.FinalPath))
}

func thumbnailSource(record DownloadRecord) (os.FileInfo, error) {
	if !canRepairThumbnail(record) {
		return nil, errors.New("没有可确认的媒体文件")
	}
	info, err := os.Lstat(record.FinalPath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || record.FileIdentity != fileIdentity(info) {
		return nil, errors.New("媒体文件身份已变化")
	}
	return info, nil
}

func localVideoThumbnail(ctx context.Context, record DownloadRecord) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	select {
	case videoThumbnailSlots <- struct{}{}:
		defer func() { <-videoThumbnailSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	source, err := thumbnailSource(record)
	if err != nil {
		return nil, err
	}
	var frame []byte
	if record.Kind == "image" && isHEICPath(record.FinalPath) {
		frame, err = renderHEIC(ctx, record.FinalPath, thumbnailEdge)
	} else {
		frame, err = downloader.ExtractVideoFrame(ctx, record.FinalPath, thumbnailEdge)
	}
	if err != nil {
		return nil, err
	}
	current, err := thumbnailSource(record)
	if err != nil || !os.SameFile(source, current) {
		return nil, errors.New("抽帧时媒体文件已变化")
	}
	return makeThumbnail(frame)
}

func thumbnailDataURL(data []byte) string {
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)
}

func readGalleryThumbnail(dir, name string) []byte {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return nil
	}
	defer f.Close()
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return nil
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil {
		return nil
	}
	return data
}

// GalleryThumbnail 仅按可见卡片请求的历史记录 ID 按需读取或补齐缩略图。
func (s *DesktopService) GalleryThumbnail(id string) (string, error) {
	name := id + ".jpg"
	if id == "" || filepath.Base(name) != name || !filepath.IsLocal(name) {
		return "", nil
	}
	dir := filepath.Join(s.historyDir, "thumbnails")
	s.historyMu.Lock()
	records, err := readHistory(s.historyDir)
	if err != nil {
		s.historyMu.Unlock()
		return "", err
	}
	i := slices.IndexFunc(records, func(record DownloadRecord) bool { return record.ID == id })
	if i == -1 {
		s.historyMu.Unlock()
		return "", nil
	}
	record := records[i]
	if record.Thumbnail == name {
		if data := readGalleryThumbnail(dir, name); len(data) > 0 {
			s.historyMu.Unlock()
			return thumbnailDataURL(data), nil
		}
	}
	if !canRepairThumbnail(record) {
		s.historyMu.Unlock()
		return "", nil
	}
	if job := s.thumbnailJobs[id]; job != nil {
		s.historyMu.Unlock()
		<-job.done
		return job.data, job.err
	}
	if s.thumbnailJobs == nil {
		s.thumbnailJobs = make(map[string]*thumbnailJob)
	}
	job := &thumbnailJob{done: make(chan struct{})}
	s.thumbnailJobs[id] = job
	s.historyMu.Unlock()

	job.data, job.err = s.repairGalleryThumbnail(record, dir, name)
	s.historyMu.Lock()
	delete(s.thumbnailJobs, id)
	close(job.done)
	s.historyMu.Unlock()
	return job.data, job.err
}

func (s *DesktopService) repairGalleryThumbnail(record DownloadRecord, dir, name string) (string, error) {
	data, err := localVideoThumbnail(context.Background(), record)
	if err != nil {
		return "", nil
	}
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	records, err := readHistory(s.historyDir)
	if err != nil {
		return "", err
	}
	for i, current := range records {
		if current.ID != record.ID || current.FinalPath != record.FinalPath ||
			current.FileIdentity != record.FileIdentity || !current.CreatedAt.Equal(record.CreatedAt) {
			continue
		}
		if _, err := thumbnailSource(current); err != nil {
			return "", nil
		}
		if err := publishHistoryFile(dir, name, data); err != nil {
			return "", err
		}
		if current.Thumbnail != name {
			records[i].Thumbnail = name
			if err := writeHistory(s.historyDir, records); err != nil {
				_ = os.Remove(filepath.Join(dir, name))
				return "", err
			}
		}
		return thumbnailDataURL(data), nil
	}
	return "", nil
}
