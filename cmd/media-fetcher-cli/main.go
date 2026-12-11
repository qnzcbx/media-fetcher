package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mdp/qrterminal/v3"

	"media-fetcher/core/auth"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/bluesky"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/extractor/threads"
	"media-fetcher/core/extractor/tiktok"
	"media-fetcher/core/extractor/xiaohongshu"
	mediacore "media-fetcher/core/media"
	coreruntime "media-fetcher/core/runtime"
	"media-fetcher/pkg/vault"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], mediacore.NewRegistry)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, newRegistry func(*auth.CredentialService) *extractor.Registry) int {
	if len(args) == 0 {
		printUsage()
		return 0
	}

	var err error
	switch args[0] {
	case "extract":
		err = handleExtract(ctx, args[1:], newRegistry)
	case "download":
		err = handleDownload(ctx, args[1:], newRegistry)
	case "book":
		err = handleBook(ctx, args[1:])
	case "archive":
		err = handleArchive(ctx, args[1:])
	case "accounts":
		err = handleAccounts()
	case "bili-qr":
		err = handleBiliQR(ctx, args[1:])
	case "quark-qr":
		err = handleQuarkQR(ctx, args[1:])
	case "baidu-qr":
		err = handleBaiduQR(ctx, args[1:])
	case "xunlei-qr":
		err = handleXunleiQR(ctx, args[1:])
	case "runtime":
		err = handleRuntime(ctx)
	case "version":
		fmt.Println("media-fetcher core v1.0.0 (Windows Native DPAPI, Go 1.27+)")
	case "help", "-h", "--help":
		printUsage()
	default:
		printUsage()
		err = fmt.Errorf("未知命令: %s", args[0])
	}
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "操作已取消。")
	} else {
		fmt.Fprintln(os.Stderr, err)
	}
	return 1
}

func printUsage() {
	fmt.Println(`Media Fetcher CLI — 跨站点媒体解析与凭证中心

用法:
  media-fetcher-cli extract [-account ID] <URL>     解析媒体资源信息（音画轨道/图片列表）
  media-fetcher-cli download [选项] <URL>           下载媒体资源
  media-fetcher-cli book inspect|download -source RULE.json <URL>  解析或归档文学书源
  media-fetcher-cli archive list|extract [选项] <FILE>  浏览或解压本地压缩包（ZIP/RAR/7Z/TAR）
  media-fetcher-cli accounts                        查看已保存的站点账号列表（脱敏）
  media-fetcher-cli bili-qr                         申请 Bilibili 扫码登录会话
  media-fetcher-cli quark-qr                        申请夸克网盘扫码登录会话
  media-fetcher-cli baidu-qr                        申请百度网盘扫码登录会话
  media-fetcher-cli xunlei-qr                       申请迅雷云盘扫码登录会话
  media-fetcher-cli runtime                         检查运行组件（yt-dlp / JS / FFmpeg）状态与来源
  media-fetcher-cli version                         查看版本信息`)
}

func handleRuntime(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	snap := coreruntime.InspectStatus(ctx, coreruntime.Options{})
	if err := ctx.Err(); err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(snap)
}

func handleExtract(ctx context.Context, args []string, newRegistry func(*auth.CredentialService) *extractor.Registry) error {
	fs := flag.NewFlagSet("extract", flag.ContinueOnError)
	accountID := fs.String("account", "", "使用的账号ID（留空使用匿名模式）")
	requireAuth := fs.Bool("require-auth", false, "强制要求登录凭证，凭证不可用时不降级")
	passcode := fs.String("passcode", "", "网盘分享提取码（仅用于需要提取码的分享）")
	dirID := fs.String("dir", "", "网盘分享子目录ID（留空浏览根目录）")
	page := fs.Int("page", 1, "网盘目录分页页码（从 1 开始）")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if fs.NArg() != 1 {
		return errors.New("请提供一个需要解析的链接")
	}
	input := fs.Arg(0)

	v := vault.NewDefaultVault()
	credService, err := auth.NewCredentialService("", v)
	if err != nil {
		return fmt.Errorf("初始化凭证服务失败: %w", err)
	}

	reg := newRegistry(credService)
	ext, targetURL, err := reg.FindSharedURL(input)
	if err != nil {
		return fmt.Errorf("匹配站点解析器失败: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()

	_, isFileShare := ext.(extractor.FileShareExtractor)
	resolvedPasscode := strings.TrimSpace(*passcode)
	if isFileShare && resolvedPasscode == "" {
		resolvedPasscode = extractor.SharePasscode(input, targetURL)
	}
	displayURL := targetURL
	if ext.SiteID() == tiktok.SiteID || ext.SiteID() == lofter.SiteID || mediacore.IsNativeBookSite(ext.SiteID()) {
		targetURL = mediacore.CleanSource(targetURL)
		displayURL = targetURL
	} else if ext.SiteID() == xiaohongshu.SiteID {
		targetURL = mediacore.CleanSource(targetURL)
		displayURL = xiaohongshu.RedactURL(targetURL)
	} else if isFileShare {
		displayURL = mediacore.CleanSource(targetURL)
	}
	fmt.Printf("正在使用 [%s] 解析器解析: %s\n", ext.SiteID(), displayURL)
	media, err := ext.Extract(ctx, targetURL, extractor.ExtractOptions{
		AccountID:   *accountID,
		RequireAuth: *requireAuth,
		Passcode:    resolvedPasscode,
	})
	if err != nil {
		return fmt.Errorf("解析失败: %w", err)
	}

	fmt.Println("=========================================")
	fmt.Printf("站点: %s\n", media.SiteID)
	fmt.Printf("ID:   %s\n", media.ID)
	fmt.Printf("标题: %s\n", media.Title)
	if media.Author != "" {
		fmt.Printf("作者: %s\n", media.Author)
	}
	fmt.Printf("模式: 匿名=%v (使用账号: %s)\n", media.IsAnonymous, media.UsedAccountID)
	if collection := media.LofterCollection; collection != nil {
		fmt.Printf("合集：%d 篇，当前接口返回 %d 篇\n", collection.Total, len(collection.Works))
		for i, work := range collection.Works {
			availability := ""
			if work.Unavailable {
				availability = "（不可用）"
			}
			fmt.Printf("  [%d] %s%s\n", i+1, work.Title, availability)
		}
	}
	if work := media.LofterWork; work != nil {
		fmt.Printf("正文：%d 字，图片：%d 张\n", work.WordCount, len(media.Images))
	}
	if fse, ok := ext.(extractor.FileShareExtractor); ok && media.FileShare != nil {
		if err := printFileShareExtract(ctx, fse, media, targetURL, resolvedPasscode, *accountID, strings.TrimSpace(*dirID), *page); err != nil {
			return err
		}
	}
	if art := media.Article; art != nil {
		fmt.Printf("文章/正文：%s，%d 字，插图：%d 张（完整=%v，推荐格式=%s）\n", art.Kind, art.WordCount, len(art.Images), art.Complete, art.DefaultFormat)
	}
	if book := media.BookSource; book != nil {
		if book.Status != "" {
			fmt.Printf("状态: %s\n", book.Status)
		}
		avail, locked, unknown := 0, 0, 0
		for _, ch := range book.Chapters {
			if !ch.Locked && ch.ID != "" {
				avail++
			} else if ch.AccessStatus == extractor.ChapterAccessUnknown {
				unknown++
			} else {
				locked++
			}
		}
		fmt.Printf("来源: %s (%s)\n", book.SourceName, book.SourceURL)
		if book.MatchWarning != "" {
			fmt.Printf("提示: %s\n", book.MatchWarning)
		}
		fmt.Printf("目录: 共 %d 章（可归档 %d 章，不可访问 %d 章，状态未知 %d 章）\n", len(book.Chapters), avail, locked, unknown)
		limit := min(len(book.Chapters), 15)
		for i := 0; i < limit; i++ {
			ch := book.Chapters[i]
			status := ""
			if ch.Locked {
				status = " [不可访问]"
				if ch.AccessStatus == extractor.ChapterAccessUnknown {
					status = " [状态未知]"
				}
			}
			vol := ""
			if ch.Volume != "" {
				vol = "[" + ch.Volume + "] "
			}
			fmt.Printf("  [%d] %s%s%s\n", i+1, vol, ch.Title, status)
		}
		if len(book.Chapters) > limit {
			fmt.Printf("  ... 其余 %d 章已省略\n", len(book.Chapters)-limit)
		}
	}

	for i, item := range media.MediaItems {
		fmt.Printf("  媒体 [%d] %s（ID %s，%s）\n", i+1, item.Title, item.ID, item.Type)
		for j, f := range item.ProgressiveStreams {
			size := "大小未知"
			if f.Size > 0 {
				size = fmt.Sprintf("%d 字节", f.Size)
			} else if f.SizeEstimate > 0 {
				size = fmt.Sprintf("约 %d 字节", f.SizeEstimate)
			}
			fmt.Printf("    %s [%d] %s %dx%d（%s，key=%s）\n",
				strings.ToUpper(f.Container), j, f.QualityLabel, f.Width, f.Height, size, f.StreamKey)
		}
	}

	if len(media.VideoStreams) > 0 {
		fmt.Printf("\n可用视频流 (%d 条):\n", len(media.VideoStreams))
		for i, v := range media.VideoStreams {
			authNote := ""
			if v.NeedAuth {
				authNote = " [需登录]"
			}
			keyNote := ""
			if v.StreamKey != "" {
				keyNote = fmt.Sprintf(", key=%s", v.StreamKey)
			}
			fmt.Printf("  [%d] %s %dx%d (codec=%s%s, 码率=%d bps, 大小=%d B)%s\n",
				i, v.QualityLabel, v.Width, v.Height, v.Codec, keyNote, v.Bandwidth, v.Size, authNote)
		}
	}

	if len(media.AudioStreams) > 0 {
		fmt.Printf("\n可用音轨 (%d 条):\n", len(media.AudioStreams))
		for i, a := range media.AudioStreams {
			keyNote := ""
			if a.StreamKey != "" {
				keyNote = fmt.Sprintf(", key=%s", a.StreamKey)
			}
			fmt.Printf("  [%d] %s (codec=%s%s, 码率=%d bps, 大小=%d B)\n", i, a.Quality, a.Codec, keyNote, a.Bandwidth, a.Size)
		}
	}

	if len(media.Images) > 0 {
		fmt.Printf("\n可用图片列表 (%d 张):\n", len(media.Images))
		for _, img := range media.Images {
			preview := img.URL
			if len(preview) > 80 {
				preview = preview[:77] + "..."
			}
			fmt.Printf("  [%03d] %s\n", img.Index, preview)
		}
	}
	fmt.Println("=========================================")
	return ctx.Err()
}

func handleAccounts() error {
	v := vault.NewDefaultVault()
	credService, err := auth.NewCredentialService("", v)
	if err != nil {
		return fmt.Errorf("初始化凭证服务失败: %w", err)
	}

	accounts := credService.ListAccounts("")
	if len(accounts) == 0 {
		fmt.Println("当前没有任何已保存的站点账号。")
		return nil
	}

	fmt.Printf("已配置的站点账号列表 (%d 个):\n", len(accounts))
	for _, a := range accounts {
		activeMarker := " "
		if a.IsActive {
			activeMarker = "*"
		}
		fmt.Printf("[%s] 平台: %-10s 账号ID: %-12s 昵称: %-15s 状态: %s\n",
			activeMarker, a.SiteID, a.AccountID, a.Name, a.Status)
	}
	return nil
}

func handleBiliQR(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("bili-qr", flag.ContinueOnError)
	debug := fs.Bool("debug", false, "输出调试信息")
	if err := fs.Parse(args); err != nil {
		return err
	}

	v := vault.NewDefaultVault()
	credService, err := auth.NewCredentialService("", v)
	if err != nil {
		return fmt.Errorf("初始化凭证服务失败: %w", err)
	}

	coord := auth.NewBilibiliQRLoginCoordinator(credService)
	requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	sess, err := coord.GenerateQRCode(requestCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("申请二维码失败: %w", err)
	}

	fmt.Println("已成功申请 Bilibili 扫码登录:")
	fmt.Printf("  扫码链接: %s\n", sess.URL)
	fmt.Println("  请使用 Bilibili 手机客户端扫描以下二维码：")
	qrterminal.GenerateHalfBlock(sess.URL, qrterminal.L, os.Stdout)

	fmt.Println("\n开始轮询扫码状态...")
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	lastState := auth.QRStateWaiting
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			res, err := coord.PollStatus(ctx, sess.QRCodeKey)
			if err != nil {
				fmt.Printf("\n轮询状态错误: %v", err)
				continue
			}
			if *debug {
				fmt.Printf("\n[DEBUG] RawCode: %d, State: %s, Message: %s\n", res.RawCode, res.State, res.Message)
			}
			if res.State != lastState {
				fmt.Printf("\n[%s] %s", res.State, res.Message)
				lastState = res.State
			} else if res.State == auth.QRStateWaiting && !*debug {
				fmt.Print(".")
			}

			if res.State == auth.QRStateConfirmed {
				if res.AccountInfo != nil {
					fmt.Printf("\n登录成功！已保存账号: %s (ID: %s)\n", res.AccountInfo.Name, res.AccountInfo.AccountID)
				} else {
					fmt.Println("\n登录成功！凭证已保存。")
				}
				return nil
			} else if res.State == auth.QRStateExpired {
				return errors.New("二维码已过期，请重新运行命令")
			} else if res.State == auth.QRStateFailed {
				return errors.New("扫码流程失败，请重试")
			}
		}
	}
}

func handleDownload(ctx context.Context, args []string, newRegistry func(*auth.CredentialService) *extractor.Registry) (runErr error) {
	ctx = downloader.NewBudget(0).Task(ctx, downloader.MaxTaskConnections, true, 0)
	fs := flag.NewFlagSet("download", flag.ContinueOnError)
	outputDir := fs.String("output", ".", "输出目录")
	resume := fs.Bool("resume", false, "保留单视频轨道断点或合并 EPUB 章节，使用同一命令继续")
	accountID := fs.String("account", "", "指定登录账号ID")
	mediaIndex := fs.Int("media", 0, "多媒体帖子列表序号（从 1 开始）")
	videoIdx := fs.Int("video", -1, "选择视频流序号")
	videoKey := fs.String("video-key", "", "按平台轨道键精确选择视频流")
	audioIdx := fs.Int("audio", -1, "选择音频流序号")
	audioKey := fs.String("audio-key", "", "按平台轨道键精确选择音频流")
	audioFormat := fs.String("audio-format", "original", "音频输出 original/m4a/mp3")
	audioOnly := fs.Bool("audio-only", false, "仅下载音频")
	videoOnly := fs.Bool("video-only", false, "仅下载视频")
	documentFormat := fs.String("format", "", "文档导出格式 txt/md/docx/epub（LOFTER 另支持 images）")
	saveMode := fs.String("save", "separate", "LOFTER 合集保存方式 separate/merge")
	works := fs.String("works", "", "LOFTER 合集作品序号，从 1 开始并用逗号分隔")
	chapters := fs.String("chapters", "", "小说章节序号或区间，例如 1,4-7")
	exportPartial := fs.Bool("export-partial", false, "部分章节失败时显式将已获取章节导出为选集（默认不导出）")
	passcode := fs.String("passcode", "", "网盘分享提取码")
	dirID := fs.String("dir", "", "网盘分享子目录ID（留空从根目录选择）")
	filesSpec := fs.String("files", "", "网盘文件或目录选择（从 1 开始的序号或文件ID，逗号分隔）")
	confirmTransfer := fs.Bool("confirm-transfer", false, "允许在直下不可用时通过个人网盘临时中转下载")
	cleanupTemp := fs.Bool("cleanup-temp", true, "配合 -confirm-transfer 使用：下载完成后自动清理本次创建的临时云端副本")
	requireAuth := fs.Bool("require-auth", false, "必须使用登录账号")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if fs.NArg() != 1 {
		return errors.New("请提供一个需要下载的链接")
	}
	if *audioOnly && *videoOnly {
		return errors.New("不能同时选择仅音频和仅视频")
	}
	if *videoIdx < -1 || *audioIdx < -1 {
		return errors.New("无效的音视频轨道序号")
	}
	input := fs.Arg(0)

	v := vault.NewDefaultVault()
	credService, err := auth.NewCredentialService("", v)
	if err != nil {
		return fmt.Errorf("初始化凭证服务失败: %w", err)
	}

	reg := newRegistry(credService)
	ext, targetURL, err := reg.FindSharedURL(input)
	if err != nil {
		return fmt.Errorf("匹配站点解析器失败: %w", err)
	}

	nativeBook, isNativeNovel := ext.(extractor.NativeBookExtractor)
	fileShareExt, isFileShare := ext.(extractor.FileShareExtractor)
	resolvedPasscode := strings.TrimSpace(*passcode)
	if isFileShare && resolvedPasscode == "" {
		resolvedPasscode = extractor.SharePasscode(input, targetURL)
	}
	var resumeWorkDir string
	if *resume {
		mergedEPUB := ext.SiteID() == lofter.SiteID && *saveMode == "merge" && (*documentFormat == "" || *documentFormat == "epub")
		if !mergedEPUB && !isNativeNovel && !isFileShare && ext.SiteID() != "bilibili" && ext.SiteID() != "youtube" {
			return errors.New("CLI 恢复适用于 Bilibili、YouTube 单视频轨道、LOFTER 合并 EPUB、原生小说归档及网盘文件下载")
		}
		out, err := filepath.Abs(*outputDir)
		if err != nil {
			return err
		}
		work, cleanup, err := resumeWorkspace(args, out)
		if err != nil {
			return err
		}
		defer func() { cleanup(runErr == nil) }()
		resumeWorkDir = work
		ctx = downloader.WithWorkspace(ctx, work)
	}
	if ext.SiteID() != lofter.SiteID && (*saveMode != "separate" || *works != "") {
		return errors.New("合集参数仅适用于 LOFTER")
	}
	if ext.SiteID() != lofter.SiteID && ext.SiteID() != "twitter" && ext.SiteID() != threads.SiteID && ext.SiteID() != bluesky.SiteID && ext.SiteID() != xiaohongshu.SiteID && !isNativeNovel && *documentFormat != "" {
		return errors.New("文档格式参数仅适用于 LOFTER、X、Threads、Bluesky、小红书或小说平台")
	}
	if !isNativeNovel && *chapters != "" {
		return errors.New("章节参数仅适用于小说平台")
	}
	displayURL := targetURL
	if ext.SiteID() == tiktok.SiteID || ext.SiteID() == threads.SiteID || ext.SiteID() == lofter.SiteID || isNativeNovel {
		targetURL = mediacore.CleanSource(targetURL)
		displayURL = targetURL
	} else if ext.SiteID() == xiaohongshu.SiteID {
		targetURL = mediacore.CleanSource(targetURL)
		displayURL = xiaohongshu.RedactURL(targetURL)
	} else if isFileShare {
		displayURL = mediacore.CleanSource(targetURL)
	}
	fmt.Printf("正在解析资源: %s\n", displayURL)
	resolve, download, closeBatch := mediacore.OpenBatch(ext, targetURL)
	defer closeBatch()
	media, err := resolve(ctx, extractor.ExtractOptions{
		AccountID:   *accountID,
		RequireAuth: *requireAuth,
		Passcode:    resolvedPasscode,
	})
	if err != nil {
		return fmt.Errorf("解析失败: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(*outputDir, 0755); err != nil {
		return fmt.Errorf("创建输出目录失败: %w", err)
	}

	if media.FileShare != nil && isFileShare {
		if *audioOnly || *videoOnly || *audioIdx != -1 || *videoIdx != -1 || *audioKey != "" || *videoKey != "" || *mediaIndex != 0 {
			return errors.New("网盘文件下载不接受音视频轨道参数")
		}
		return downloadFileShareCLI(
			ctx,
			fileShareExt,
			media,
			targetURL,
			*accountID,
			resolvedPasscode,
			strings.TrimSpace(*dirID),
			*filesSpec,
			*outputDir,
			resumeWorkDir,
			*confirmTransfer,
			*cleanupTemp,
		)
	}

	if media.BookSource != nil && isNativeNovel {
		if *audioOnly || *videoOnly || *audioIdx != -1 || *videoIdx != -1 || *audioKey != "" || *videoKey != "" || *mediaIndex != 0 {
			return errors.New("小说平台不接受音视频轨道参数")
		}
		book := *media.BookSource
		revision := nativeBook.Revision()
		source := nativeBook.BookChapterAdapter(book.ID)
		fmtChoice := *documentFormat
		if fmtChoice == "" {
			fmtChoice = "epub"
		}
		ids, err := selectBookChapters(ctx, revision, book, *chapters)
		if err != nil {
			return err
		}
		out, err := filepath.Abs(*outputDir)
		if err != nil {
			return err
		}
		archiveCtx := ctx
		if *exportPartial && !downloader.PersistentWorkspace(archiveCtx) {
			tmpWork, err := os.MkdirTemp("", "mfetch-partial-work-*")
			if err != nil {
				return err
			}
			defer os.RemoveAll(tmpWork)
			archiveCtx = downloader.WithWorkspace(archiveCtx, tmpWork)
		}
		path, err := mediacore.ArchiveBookSource(archiveCtx, source, book, ids, out, fmtChoice, func(p mediacore.BookArchiveProgress) {
			if p.Publishing {
				fmt.Fprintf(os.Stderr, "正在生成最终文档（已成功 %d / %d 章）...\n", p.Ready, p.Total)
				return
			}
			if p.Ready > 0 && (p.Ready == p.Total || p.Ready%10 == 0) {
				fmt.Fprintf(os.Stderr, "已成功 %d / %d 章\n", p.Ready, p.Total)
			}
		})
		if err != nil {
			var bf *mediacore.BookArchiveFailure
			if errors.As(err, &bf) && bf.Ready > 0 {
				if *exportPartial {
					fmt.Fprintf(os.Stderr, "%s，正在按 -export-partial 要求导出已获取的 %d 章为选集...\n", bf.UserMessage(), bf.Ready)
					exported, count, exportErr := mediacore.ExportCachedBookArchive(archiveCtx, source, book, ids, out, fmtChoice, nil)
					if exportErr != nil {
						return fmt.Errorf("导出已获取章节失败: %w（原始原因：%v）", exportErr, bf)
					}
					fmt.Fprintf(os.Stderr, "已将已获取的 %d / %d 章导出为选集（跳过 %d 章未获取）\n", count, bf.Total, bf.Total-count)
					fmt.Fprintln(os.Stdout, exported)
					return nil
				}
				return fmt.Errorf("%s（未自动生成不完整成品；如需将已获取章节导出为选集，请显式附加 -export-partial）：%w", bf.UserMessage(), bf)
			}
			return err
		}
		fmt.Fprintln(os.Stdout, path)
		return nil
	}

	if media.LofterWork != nil || media.LofterCollection != nil {
		if *audioOnly || *videoOnly || *audioIdx != -1 || *videoIdx != -1 || *audioKey != "" || *videoKey != "" || *mediaIndex != 0 {
			return errors.New("LOFTER 不接受音视频轨道参数")
		}
		if *documentFormat == "" && (media.LofterCollection != nil || media.Type == extractor.MediaTypeDocument) {
			*documentFormat = "md"
			if media.LofterCollection != nil && *saveMode == "merge" {
				*documentFormat = "epub"
			}
		}
		if *documentFormat == "images" && media.LofterCollection == nil {
			*documentFormat = ""
		}
		if *documentFormat != "" || *saveMode != "separate" || *works != "" {
			return downloadLofterArchive(ctx, ext, media, *outputDir, *documentFormat, *saveMode, *works, credService)
		}
	}

	if media.Article != nil && (*documentFormat != "" || len(media.MediaItems) == 0) {
		if *audioOnly || *videoOnly || *audioIdx != -1 || *videoIdx != -1 || *audioKey != "" || *videoKey != "" || *mediaIndex != 0 {
			return errors.New("文章归档不接受音视频轨道参数")
		}
		format := *documentFormat
		if format == "" {
			format = media.Article.DefaultFormat
			if format == "" {
				format = "md"
			}
		}
		fetch := mediacore.ArticleImageDownloader(media.SiteID, credService.GetAnonymousClient(media.SiteID))
		res, err := mediacore.ArchiveArticle(ctx, media, *outputDir, mediacore.ArticleArchiveOptions{Format: format}, fetch, func(out mediacore.ArticleArchiveOutput) {
			fmt.Println("下载完成:", out.Path)
		}, nil)
		if res.CoverUnavailable {
			fmt.Fprintln(os.Stderr, "文章封面不可用，已保存正文。")
		}
		return err
	}

	if media.SiteID == "twitter" {
		if len(media.MediaItems) == 0 {
			return errors.New("当前 X 帖子没有可下载的图片或视频附件")
		}
		client := mediacore.TwitterDownloadClient(credService.GetAnonymousClient("twitter"))
		if *mediaIndex == 0 && !*videoOnly && !*audioOnly && *videoIdx == -1 && *videoKey == "" {
			return downloadBatch(ctx, len(media.MediaItems), func(i int) error {
				item := media.MediaItems[i]
				if err := downloadCollectionItem(ctx, media.SiteID, client, item, *outputDir, "complete", "", -1, "", nil); err != nil {
					return fmt.Errorf("媒体 %d：%w", item.Index, err)
				}
				return nil
			})
		}
		if len(media.MediaItems) == 1 && *mediaIndex == 0 {
			*mediaIndex = 1
		}
		if *mediaIndex < 1 || *mediaIndex > len(media.MediaItems) {
			for i, item := range media.MediaItems {
				fmt.Printf("%d: %s\n", i+1, item.Title)
			}
			return errors.New("请使用 -media 指定列表序号，或使用 /photo/N、/video/N 链接")
		}
		mode := "complete"
		if *videoOnly {
			mode = "video"
		}
		if *audioOnly {
			mode = "audio"
		}
		return downloadCollectionItem(ctx, media.SiteID, client, media.MediaItems[*mediaIndex-1], *outputDir, mode, *audioFormat, *videoIdx, *videoKey, nil)
	}
	if mediacore.IsCollectionSite(media.SiteID) {
		if *audioOnly || *videoOnly || *audioIdx != -1 || *audioKey != "" || *audioFormat != "original" {
			return errors.New("该媒体集合仅支持下载完整资源")
		}
		items := media.MediaItems
		if *mediaIndex < 0 || (*mediaIndex == 0 && len(items) > 1 && (*videoKey != "" || *videoIdx != -1)) {
			return errors.New("无效的媒体序号，指定规格时请使用 -media 选择单项")
		}
		if *mediaIndex > 0 {
			if media.SiteID == tiktok.SiteID {
				at := slices.IndexFunc(items, func(item extractor.MediaItem) bool { return item.Index == *mediaIndex })
				if at == -1 {
					return errors.New("所选媒体不可用")
				}
				items = items[at : at+1]
			} else {
				if *mediaIndex > len(items) {
					return errors.New("无效的媒体序号")
				}
				items = items[*mediaIndex-1 : *mediaIndex]
			}
		}
		return downloadBatch(ctx, len(items), func(i int) error {
			item := items[i]
			if err := downloadCollectionItem(ctx, media.SiteID, nil, item, *outputDir, "complete", "", *videoIdx, *videoKey, download); err != nil {
				return fmt.Errorf("媒体 %d：%w", item.Index, err)
			}
			return nil
		})
	}

	var client *http.Client
	if media.UsedAccountID != "" {
		client, err = credService.GetClient(media.SiteID, media.UsedAccountID)
		if err != nil {
			return fmt.Errorf("获取凭证客户端失败: %w", err)
		}
		fmt.Printf("使用账号 %s 登录态下载\n", media.UsedAccountID)
	} else {
		client = credService.GetAnonymousClient(media.SiteID)
		fmt.Println("使用匿名态下载")
	}

	var downloadClient *http.Client
	if client != nil {
		c := *client
		c.Timeout = 0
		downloadClient = &c
	}
	d := downloader.New(downloadClient)

	// LOFTER 图片下载逻辑
	if len(media.Images) > 0 && len(media.VideoStreams) == 0 && len(media.AudioStreams) == 0 {
		fmt.Printf("发现 %d 张图片，准备下载...\n", len(media.Images))
		work, err := os.MkdirTemp("", "mfetch-cli-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(work)
		fetchImage := d.DownloadImage
		if media.LofterWork != nil {
			fetchImage = mediacore.LofterImageDownloader(credService.GetAnonymousClient(lofter.SiteID))
		}
		return downloadBatch(ctx, len(media.Images), func(i int) error {
			img := media.Images[i]
			path, err := fetchImage(ctx, media.ID, img, downloader.DownloadOptions{OutputDir: work})
			if err != nil {
				return fmt.Errorf("图片 %d 下载失败: %w", img.Index, err)
			}
			return publishDownload(ctx, path, *outputDir, filepath.Base(path))
		})
	}

	// 视频/音频选择逻辑
	vIdx := *videoIdx
	aIdx := *audioIdx

	if !*audioOnly && *videoKey != "" {
		found := -1
		for i, vs := range media.VideoStreams {
			if vs.StreamKey == *videoKey {
				found = i
				break
			}
		}
		if found < 0 {
			return fmt.Errorf("未找到指定视频轨道 key=%s", *videoKey)
		}
		vIdx = found
	}
	if !*videoOnly && *audioKey != "" {
		found := -1
		for i, as := range media.AudioStreams {
			if as.StreamKey == *audioKey {
				found = i
				break
			}
		}
		if found < 0 {
			return fmt.Errorf("未找到指定音频轨道 key=%s", *audioKey)
		}
		aIdx = found
	}

	if !*audioOnly && len(media.VideoStreams) > 0 && vIdx < 0 {
		fmt.Printf("可用视频流:\n")
		for i, vs := range media.VideoStreams {
			fmt.Printf("  [%d] %s (codec=%s)\n", i, vs.QualityLabel, vs.Codec)
		}
		fmt.Print("请选择视频流序号 (直接回车默认 0, 输入 -1 放弃): ")
		vIdx, err = readTrackIndex(ctx)
		if err != nil {
			return err
		}
	}

	if !*videoOnly && len(media.AudioStreams) > 0 && aIdx < 0 {
		fmt.Printf("可用音轨:\n")
		for i, as := range media.AudioStreams {
			fmt.Printf("  [%d] %s (codec=%s)\n", i, as.Quality, as.Codec)
		}
		fmt.Print("请选择音轨序号 (直接回车默认 0, 输入 -1 放弃): ")
		aIdx, err = readTrackIndex(ctx)
		if err != nil {
			return err
		}
	}

	var selectedVideo *extractor.VideoStream
	var selectedAudio *extractor.AudioStream

	title := downloader.SanitizeFilename(media.Title)
	if title == "media_download" {
		title = downloader.SanitizeFilename(media.ID)
	}
	if !*audioOnly && vIdx >= len(media.VideoStreams) || !*videoOnly && aIdx >= len(media.AudioStreams) {
		return errors.New("所选音视频轨道不存在")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	work, cleanup, err := downloader.ResourceWorkspace(ctx, "media")
	if err != nil {
		return err
	}
	defer cleanup()

	if !*audioOnly && vIdx >= 0 {
		selectedVideo = &media.VideoStreams[vIdx]
		fmt.Printf("选择视频: %s (codec=%s)\n", selectedVideo.QualityLabel, selectedVideo.Codec)
	}
	if !*videoOnly && aIdx >= 0 {
		selectedAudio = &media.AudioStreams[aIdx]
		fmt.Printf("选择音轨: %s (codec=%s)\n", selectedAudio.Quality, selectedAudio.Codec)
	}
	files, err := d.DownloadTracks(ctx, work, selectedVideo, selectedAudio, nil)
	if err != nil {
		return err
	}
	staged, format, err := files.Prepare(ctx, work, *audioFormat, func(stage string) { fmt.Println(stage) })
	if err != nil {
		if files.Video != "" && files.Audio != "" {
			return fmt.Errorf("合并失败: %w", err)
		}
		return err
	}
	return publishDownload(ctx, staged, *outputDir, title+"."+format)
}

// readTrackIndex 在等待控制台输入时也能响应中断。
func readTrackIndex(ctx context.Context) (int, error) {
	line := make(chan string, 1)
	go func() {
		var input string
		fmt.Scanln(&input)
		line <- input
	}()
	select {
	case <-ctx.Done():
		return -1, ctx.Err()
	case input := <-line:
		if input == "" {
			return 0, nil
		}
		index, err := strconv.Atoi(input)
		if err != nil || index < -1 {
			return -1, errors.New("无效的音视频轨道序号")
		}
		return index, nil
	}
}
