package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/media"
)

func downloadLofterArchive(ctx context.Context, ext extractor.Extractor, parsed *extractor.MediaInfo, dir, format, save, works string, creds *auth.CredentialService) error {
	if save != "separate" && save != "merge" {
		return errors.New("无效的合集保存方式")
	}
	opt := media.LofterArchiveOptions{Format: format, Merge: save == "merge"}
	if works != "" {
		if parsed.LofterCollection == nil {
			return errors.New("作品序号仅适用于合集")
		}
		for _, raw := range strings.Split(works, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil || n < 1 || n > len(parsed.LofterCollection.Works) {
				return errors.New("无效的合集作品序号")
			}
			opt.WorkIDs = append(opt.WorkIDs, parsed.LofterCollection.Works[n-1].ID)
		}
	} else if format == "images" && parsed.LofterCollection != nil {
		for _, item := range parsed.LofterCollection.Works {
			if item.HasImages {
				opt.WorkIDs = append(opt.WorkIDs, item.ID)
			}
		}
		if len(opt.WorkIDs) == 0 {
			return errors.New("合集没有标记为含图的作品")
		}
	}
	fetch := media.LofterImageDownloader(creds.GetAnonymousClient(lofter.SiteID))
	result, err := media.ArchiveLofter(ctx, ext, parsed, dir, opt, fetch, func(out media.LofterArchiveOutput) {
		fmt.Println("下载完成:", out.Path)
	}, func(id string, _ error) { fmt.Fprintln(os.Stderr, "作品未能归档：", id) }, nil)
	if parsed.LofterCollection != nil {
		fmt.Printf("归档结果：成功 %d 篇，失败 %d 篇，未完成 %d 篇\n", result.Succeeded, result.Failed, result.Pending)
	}
	return err
}
