package downloader

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"

	"media-fetcher/core/extractor"
)

var ErrOutputFailed = errors.New("文件输出失败")

// DownloadWithBackup 保持主备资源顺序，取消时停止尝试。
func (d *Downloader) DownloadWithBackup(ctx context.Context, url string, backups []string, opts DownloadOptions) (string, error) {
	path, err := d.Download(ctx, nil, url, opts)
	for _, backup := range backups {
		if err == nil || ctx.Err() != nil || IsRateLimited(err) {
			break
		}
		path, err = d.Download(ctx, nil, backup, opts)
	}
	if err != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	return path, err
}

// DownloadImage 使用平台图片原始顺序及主备 URL，返回工作目录中的文件。
func (d *Downloader) DownloadImage(ctx context.Context, postID string, item extractor.ImageItem, opts DownloadOptions) (string, error) {
	opts.Filename = fmt.Sprintf("%s_%s", postID, item.Filename)
	if item.Filename == "" {
		opts.Filename = fmt.Sprintf("%s_%03d.jpg", postID, item.Index)
	}
	return d.DownloadWithBackup(ctx, item.URL, item.BackupURLs, opts)
}

// DownloadTracks 并行传输实际选中的轨道，所有中间文件留在同一任务目录。
func (d *Downloader) DownloadTracks(ctx context.Context, work string, video *extractor.VideoStream, audio *extractor.AudioStream, progress func(stage string, n, total int64)) (TrackFiles, error) {
	var files TrackFiles
	fetch := func(stage, url string, backups []string, headers map[string]string, size, chunkSize int64) (string, error) {
		if chunkSize == 0 && taskNetwork(ctx) != nil && (size <= 0 || size >= 8<<20) {
			chunkSize = 8 << 20
		}
		opts := DownloadOptions{
			OutputDir: work, Filename: stage + ".tmp", Headers: headers,
			ExpectedSize: size, ChunkSize: chunkSize, Resume: PersistentWorkspace(ctx),
		}
		if progress != nil {
			opts.OnProgress = func(n, total int64) { progress(stage, n, total) }
		}
		return d.DownloadWithBackup(ctx, url, backups, opts)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	var mu sync.Mutex
	report := progress
	if report != nil {
		progress = func(stage string, n, total int64) {
			mu.Lock()
			defer mu.Unlock()
			report(stage, n, total)
		}
	}
	errs := make(chan error, 2)
	run := func(stage string, read func() error) {
		wg.Go(func() {
			if err := read(); err != nil {
				errs <- fmt.Errorf("%s下载失败: %w", stage, err)
				cancel()
			}
		})
	}
	if video != nil {
		files.VideoCodec = video.Codec
		run("视频", func() error {
			var err error
			files.Video, err = fetch("video", video.URL, video.BackupURLs, video.Headers, video.Size, video.ChunkSize)
			return err
		})
	}
	if audio != nil {
		files.AudioCodec = audio.Codec
		run("音频", func() error {
			var err error
			files.Audio, err = fetch("audio", audio.URL, audio.BackupURLs, audio.Headers, audio.Size, audio.ChunkSize)
			return err
		})
	}
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		return files, err
	}
	return files, nil
}

// SelectTracks 按已选规格找回轨道。CLI 的索引须先转换为实际轨道。
func SelectTracks(media *extractor.MediaInfo, videoID int, videoCodec, videoKey string, audioID int, audioKey string) (*extractor.VideoStream, *extractor.AudioStream, error) {
	var video *extractor.VideoStream
	var audio *extractor.AudioStream
	if videoID >= 0 || videoKey != "" {
		for i := range media.VideoStreams {
			v := &media.VideoStreams[i]
			match := v.ID == videoID && v.Codec == videoCodec
			if videoKey != "" {
				match = v.StreamKey == videoKey && (videoCodec == "" || v.Codec == videoCodec)
			}
			if match {
				if video != nil {
					return nil, nil, fmt.Errorf("%w：视频轨道标识存在冲突", extractor.ErrResourceExpired)
				}
				video = v
			}
		}
		if video == nil {
			return nil, nil, fmt.Errorf("%w：所选视频画质或编码已失效", extractor.ErrResourceExpired)
		}
	}
	if audioID >= 0 || audioKey != "" {
		for i := range media.AudioStreams {
			a := &media.AudioStreams[i]
			match := a.ID == audioID && (audioKey == "" || audioKey == fmt.Sprintf("%d|%s|%s", a.ID, a.Codec, a.Kind))
			if audioKey != "" && a.StreamKey != "" {
				match = a.StreamKey == audioKey
			}
			if match {
				if audio != nil {
					return nil, nil, fmt.Errorf("%w：音轨标识存在冲突", extractor.ErrResourceExpired)
				}
				audio = a
			}
		}
		if audio == nil {
			return nil, nil, fmt.Errorf("%w：所选音质已失效", extractor.ErrResourceExpired)
		}
	}
	return video, audio, nil
}

type TrackFiles struct {
	Video, Audio           string
	VideoCodec, AudioCodec string
}

func (files TrackFiles) Prepare(ctx context.Context, work, audioFormat string, stage func(string)) (string, string, error) {
	if files.Video != "" && files.Audio != "" {
		format, err := ResolveVideoContainerFromFiles(ctx, files.VideoCodec, files.AudioCodec, files.Video, files.Audio)
		if err != nil {
			return "", "", err
		}
		path := filepath.Join(work, "output."+format)
		stage("muxing")
		return path, format, MuxVideoAudio(ctx, "", files.Video, files.Audio, path)
	}
	input, format := files.Audio, audioFormat
	var err error
	switch {
	case files.Video != "":
		input = files.Video
		format, err = ResolveVideoContainerFromFiles(ctx, files.VideoCodec, "", input, "")
	case input == "":
		return "", "", extractor.ErrUnsupportedMedia
	case format == "original":
		format, err = OriginalAudioFormat(ctx, input)
	}
	if err != nil {
		return "", "", err
	}
	path, err := PrepareSingleTrack(ctx, input, filepath.Join(work, "output."+format), format, stage)
	return path, format, err
}
