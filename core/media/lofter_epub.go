package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
)

func (d *lofterDocument) writeEPUB(ctx context.Context, file string, info *extractor.MediaInfo, fetch LofterImageDownload) error {
	book := ebook.Work{
		ID:    "urn:mfetch:" + info.SiteID + ":" + info.ID,
		Title: info.Title, Author: info.Author, Language: "und", Platform: info.SiteID, Source: info.SourceURL,
	}
	if d.scope != "" {
		book.Title += "（选集）"
	}
	if d.partial {
		book.Title += "（部分）"
	}
	book.Chapters = d.epubChapters
	book.Scope = d.scope
	book.Images = d.epubImages
	if collection := info.LofterCollection; collection != nil {
		book.Description = collection.Description
		d.coverUnavailable = d.skipCoverNetwork && collection.CoverURL != ""
		if !d.skipCoverNetwork && collection.CoverURL != "" {
			finish, err := beginLofterEPUBRequest(ctx)
			var local string
			if err == nil {
				local, err = fetch(ctx, "epub-cover", extractor.ImageItem{URL: collection.CoverURL, Filename: "cover.jpg"}, downloader.DownloadOptions{OutputDir: d.work})
				finish(err)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err == nil {
				var img ebook.Image
				img, err = epubImage(local, "")
				if err == nil {
					book.Cover = &img
					d.coverFile = img.File
				}
			}
			d.coverUnavailable = err != nil
		}
	}
	return ebook.Write(ctx, file, book)
}

func epubImage(file, ref string) (ebook.Image, error) {
	mime := map[string]string{".png": "image/png", ".jpeg": "image/jpeg", ".jpg": "image/jpeg", ".gif": "image/gif"}[strings.ToLower(filepath.Ext(file))]
	if mime == "" {
		converted, _, _, err := docxImage(file)
		if err != nil {
			return ebook.Image{}, err
		}
		return epubImage(converted, ref)
	}
	info, err := os.Stat(file)
	if err != nil {
		return ebook.Image{}, err
	}
	if info.Size() > ebook.MaxImageBytes {
		return ebook.Image{}, errors.New("EPUB 图片超过大小限制")
	}
	return ebook.Image{File: file, Reference: ref, MIME: mime}, nil
}
