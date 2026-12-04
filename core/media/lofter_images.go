package media

import (
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
)

const lofterImageLimit = 32 << 20

type LofterImageDownload func(context.Context, string, extractor.ImageItem, downloader.DownloadOptions) (string, error)

// LofterImageDownloader 共享独立下载和文档内图片的原图、备用地址和内容校验。
func LofterImageDownloader(base *http.Client) LofterImageDownload {
	return func(ctx context.Context, id string, img extractor.ImageItem, opts downloader.DownloadOptions) (string, error) {
		opts.MaxBytes = lofterImageLimit
		var failed error
		for _, raw := range append([]string{img.URL}, img.BackupURLs...) {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			target := lofter.ImageURL(raw)
			if target == "" {
				failed = errors.Join(failed, fmt.Errorf("%w: 图片地址不可安全访问", extractor.ErrAPIDenied))
				continue
			}
			client := lofter.ImageClient(target, base)
			candidate := img
			candidate.URL, candidate.BackupURLs = target, nil
			opts.Headers = map[string]string{"User-Agent": "Mozilla/5.0"}
			if u, _ := url.Parse(target); u != nil && lofter.CDNHost(u.Hostname()) {
				opts.Headers["Referer"] = "https://www.lofter.com/"
			}
			file, err := downloader.New(client).DownloadImage(ctx, id, candidate, opts)
			client.CloseIdleConnections()
			if downloader.IsRateLimited(err) {
				return "", err
			}
			if err == nil {
				_, format, readErr := readLofterImage(file, false)
				if readErr == nil {
					return renameImageFormat(file, format)
				}
				_ = os.Remove(file)
				err = readErr
			}
			var requestErr *url.Error
			if errors.As(err, &requestErr) {
				// 保留底层原因，避免 CLI 错误显示带签名参数的图片 URL。
				err = fmt.Errorf("%w: %w", extractor.ErrNetworkFailed, requestErr.Err)
			}
			failed = errors.Join(failed, err)
		}
		return "", failed
	}
}

func renameImageFormat(file, format string) (string, error) {
	if format == "jpeg" {
		format = "jpg"
	}
	ext := filepath.Ext(file)
	if strings.EqualFold(ext, "."+format) || format == "jpg" && strings.EqualFold(ext, ".jpeg") {
		return file, nil
	}
	target := strings.TrimSuffix(file, ext) + "." + format
	return target, os.Rename(file, target)
}

// readLofterImage 先限制解码尺寸，再验证整个静态图像。文档只在转换时保留解码对象。
func readLofterImage(file string, keep bool) (image.Image, string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	config, _, err := image.DecodeConfig(f)
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Height > (32<<20)/config.Width {
		return nil, "", fmt.Errorf("%w: 图片格式或尺寸不受支持", extractor.ErrUnsupportedMedia)
	}
	if _, err = f.Seek(0, 0); err != nil {
		return nil, "", err
	}
	img, format, err := image.Decode(f)
	if err != nil {
		return nil, "", fmt.Errorf("%w: 图片数据损坏", extractor.ErrUnsupportedMedia)
	}
	if !keep {
		img = nil
	}
	return img, format, nil
}

func docxImage(file string) (string, int, int, error) {
	img, format, err := readLofterImage(file, true)
	if err != nil {
		return "", 0, 0, err
	}
	bounds := img.Bounds()
	if format == "png" || format == "jpeg" {
		return file, bounds.Dx(), bounds.Dy(), nil
	}
	dest := file + ".png"
	f, err := os.Create(dest)
	if err != nil {
		return "", 0, 0, err
	}
	err = errors.Join(png.Encode(f, img), f.Close())
	return dest, bounds.Dx(), bounds.Dy(), err
}
