package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mdp/qrterminal/v3"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	mediacore "media-fetcher/core/media"
	"media-fetcher/pkg/vault"
)

func handleQuarkQR(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("quark-qr", flag.ContinueOnError)
	debug := fs.Bool("debug", false, "输出调试信息")
	if err := fs.Parse(args); err != nil {
		return err
	}

	v := vault.NewDefaultVault()
	credService, err := auth.NewCredentialService("", v)
	if err != nil {
		return fmt.Errorf("初始化凭证服务失败: %w", err)
	}

	coord := auth.NewQuarkQRLoginCoordinator(credService)
	requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	sess, err := coord.GenerateQRCode(requestCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("申请夸克网盘二维码失败: %w", err)
	}

	fmt.Println("已成功申请夸克网盘扫码登录:")
	fmt.Println("  请使用夸克手机客户端扫描以下二维码：")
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

			switch res.State {
			case auth.QRStateConfirmed:
				if res.AccountInfo != nil {
					fmt.Printf("\n登录成功！已保存夸克账号: %s (ID: %s)\n", res.AccountInfo.Name, res.AccountInfo.AccountID)
				} else {
					fmt.Println("\n登录成功！夸克网盘凭证已保存。")
				}
				return nil
			case auth.QRStateExpired:
				return errors.New("二维码已过期，请重新运行命令")
			case auth.QRStateFailed:
				return errors.New("扫码流程失败，请重试")
			}
		}
	}
}

func handleBaiduQR(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("baidu-qr", flag.ContinueOnError)
	debug := fs.Bool("debug", false, "输出调试信息")
	if err := fs.Parse(args); err != nil {
		return err
	}

	v := vault.NewDefaultVault()
	credService, err := auth.NewCredentialService("", v)
	if err != nil {
		return fmt.Errorf("初始化凭证服务失败: %w", err)
	}

	coord := auth.NewBaiduQRLoginCoordinator(credService)
	defer coord.Close()
	requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	sess, err := coord.GenerateQRCode(requestCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("申请百度网盘二维码失败: %w", err)
	}

	fmt.Println("已成功申请百度网盘扫码登录:")
	fmt.Println("  请使用百度网盘或百度手机客户端扫描以下二维码：")
	qrterminal.GenerateHalfBlock(sess.URL, qrterminal.L, os.Stdout)

	fmt.Println("\n开始轮询扫码状态...")
	ticker := time.NewTicker(2 * time.Second)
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

			switch res.State {
			case auth.QRStateConfirmed:
				if res.AccountInfo != nil {
					fmt.Printf("\n登录成功！已保存百度网盘账号: %s (ID: %s)\n", res.AccountInfo.Name, res.AccountInfo.AccountID)
				} else {
					fmt.Println("\n登录成功！百度网盘凭证已保存。")
				}
				return nil
			case auth.QRStateExpired:
				return errors.New("二维码已过期，请重新运行命令")
			case auth.QRStateFailed:
				return fmt.Errorf("扫码流程失败: %s", res.Message)
			}
		}
	}
}

func handleXunleiQR(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("xunlei-qr", flag.ContinueOnError)
	debug := fs.Bool("debug", false, "输出调试信息")
	if err := fs.Parse(args); err != nil {
		return err
	}

	v := vault.NewDefaultVault()
	credService, err := auth.NewCredentialService("", v)
	if err != nil {
		return fmt.Errorf("初始化凭证服务失败: %w", err)
	}

	coord := auth.NewXunleiQRLoginCoordinator(credService)
	defer coord.Close()
	requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	sess, err := coord.GenerateQRCode(requestCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("申请迅雷云盘二维码失败: %w", err)
	}

	fmt.Println("已成功申请迅雷云盘扫码登录:")
	fmt.Println("  请使用迅雷 App 扫描以下二维码确认登录：")
	qrterminal.GenerateHalfBlock(sess.URL, qrterminal.L, os.Stdout)

	fmt.Println("\n开始轮询扫码状态...")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	lastState := auth.QRStateWaiting
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			res, err := coord.PollQRCode(ctx, sess.QRCodeKey)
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

			switch res.State {
			case auth.QRStateConfirmed:
				if res.AccountInfo != nil {
					fmt.Printf("\n登录成功！已保存迅雷云盘账号: %s (ID: %s)\n", res.AccountInfo.Name, res.AccountInfo.AccountID)
				} else {
					fmt.Println("\n登录成功！迅雷云盘凭证已保存。")
				}
				return nil
			case auth.QRStateExpired:
				return errors.New("二维码已过期，请重新运行命令")
			case auth.QRStateFailed:
				return fmt.Errorf("扫码流程失败: %s", res.Message)
			}
		}
	}
}

func cloudLoginCommand(siteID string) (label, cmd string) {
	switch strings.ToLower(strings.TrimSpace(siteID)) {
	case "baidu":
		return "百度网盘", "media-fetcher-cli baidu-qr"
	case "xunlei":
		return "迅雷云盘", "media-fetcher-cli xunlei-qr"
	default:
		return "夸克网盘", "media-fetcher-cli quark-qr"
	}
}

func formatCLISize(size int64) string {
	if size < 0 {
		return "未知大小"
	}
	const (
		kb = 1024.0
		mb = kb * 1024
		gb = mb * 1024
	)
	v := float64(size)
	switch {
	case v >= gb:
		return fmt.Sprintf("%.2f GB", v/gb)
	case v >= mb:
		return fmt.Sprintf("%.1f MB", v/mb)
	case v >= kb:
		return fmt.Sprintf("%.1f KB", v/kb)
	default:
		return fmt.Sprintf("%d B", size)
	}
}

func printFileItems(items []extractor.FileItem) {
	for i, item := range items {
		kind := "FILE"
		sizeStr := formatCLISize(item.Size)
		if item.Kind == extractor.FileKindDirectory {
			kind = "DIR "
			sizeStr = "-"
		}
		fmt.Printf("  [%d] [%s] %-10s %s (id=%s)\n", i+1, kind, sizeStr, item.Name, item.ID)
	}
}

func printFileShareExtract(ctx context.Context, fse extractor.FileShareExtractor, media *extractor.MediaInfo, rawURL, passcode, accountID, dirID string, page int) error {
	fs := media.FileShare
	if fs == nil {
		return nil
	}
	if fs.NeedsPasscode {
		if fs.PasscodeError != "" {
			fmt.Printf("访问状态: %s（请使用 -passcode 提供正确提取码）\n", fs.PasscodeError)
		} else {
			fmt.Println("访问状态: 需要提取码（请使用 -passcode 提供提取码）")
		}
		return nil
	}
	if fs.NeedsLogin {
		label, cmd := cloudLoginCommand(fs.SiteID)
		fmt.Printf("提示: 当前处于匿名浏览模式；下载%s文件通常需要登录账号，可运行 %s 扫码登录。\n", label, cmd)
	}
	if dirID != "" || page > 1 {
		targetDir := dirID
		if targetDir == "" {
			targetDir = fs.RootID
		}
		if page <= 0 {
			page = 1
		}
		dirPage, err := fse.ListShareDirectory(ctx, rawURL, passcode, accountID, targetDir, page)
		if err != nil {
			return fmt.Errorf("列举子目录失败: %w", err)
		}
		fmt.Printf("目录 %s（第 %d 页，共 %d 项，还有更多=%v）:\n", dirPage.ParentID, dirPage.Page, dirPage.Total, dirPage.HasMore)
		printFileItems(dirPage.Items)
		return nil
	}
	fmt.Printf("分享目录（共 %d 项，当前展示 %d 项，还有更多=%v）:\n", fs.Total, len(fs.Items), fs.HasMore)
	printFileItems(fs.Items)
	return nil
}

func downloadFileShareCLI(
	ctx context.Context,
	fse extractor.FileShareExtractor,
	media *extractor.MediaInfo,
	rawURL, accountID, passcode, dirID, filesSpec, outputDir, workDir string,
	confirmTransfer, cleanupTemp bool,
) error {
	fs := media.FileShare
	if fs == nil {
		return extractor.ErrUnsupportedMedia
	}
	if fs.NeedsPasscode {
		if fs.PasscodeError != "" {
			return fmt.Errorf("%s（请使用 -passcode 提供正确提取码）", fs.PasscodeError)
		}
		return errors.New("该分享需要提取码，请附加 -passcode <提取码> 重试")
	}

	var candidates []extractor.FileItem
	if dirID != "" {
		page := 1
		for {
			dirPage, err := fse.ListShareDirectory(ctx, rawURL, passcode, accountID, dirID, page)
			if err != nil {
				return fmt.Errorf("读取目录 %s 失败: %w", dirID, err)
			}
			candidates = append(candidates, dirPage.Items...)
			if !dirPage.HasMore || len(dirPage.Items) == 0 {
				break
			}
			page++
		}
	} else {
		candidates = append(candidates, fs.Items...)
		if fs.HasMore {
			page := fs.NextPage
			if page <= 1 {
				page = 2
			}
			for {
				dirPage, err := fse.ListShareDirectory(ctx, rawURL, passcode, accountID, fs.RootID, page)
				if err != nil {
					return fmt.Errorf("读取根目录第 %d 页失败: %w", page, err)
				}
				candidates = append(candidates, dirPage.Items...)
				if !dirPage.HasMore || len(dirPage.Items) == 0 {
					break
				}
				page++
			}
		}
	}
	if len(candidates) == 0 {
		return errors.New("目标目录为空，没有可下载的文件")
	}

	selections, err := selectFileShareItems(candidates, filesSpec)
	if err != nil {
		return err
	}

	outAbs, err := filepath.Abs(outputDir)
	if err != nil {
		return err
	}

	opts := extractor.FileDownloadOptions{
		Passcode:            passcode,
		Selections:          selections,
		ConfirmTransfer:     confirmTransfer,
		CleanupTempTransfer: confirmTransfer && cleanupTemp,
	}

	res, dlErr := mediacore.DownloadFileShare(ctx, fse, rawURL, accountID, outAbs, opts, workDir, nil, mediacore.FileShareCallbacks{
		OnExpanded: func(files []extractor.FileItem) {
			fmt.Fprintf(os.Stderr, "共解析出 %d 个待下载文件。\n", len(files))
		},
		OnProgress: func(file extractor.FileItem, downloaded, total int64) {
			if total > 0 {
				pct := float64(downloaded) * 100 / float64(total)
				fmt.Fprintf(os.Stderr, "\r正在下载 %s: %.1f%% (%s / %s)   ", file.Name, pct, formatCLISize(downloaded), formatCLISize(total))
			}
		},
		OnDone: func(out mediacore.FileShareItemOutput) {
			fmt.Fprintf(os.Stderr, "\r")
			fmt.Printf("下载完成 [%s]: %s (%s)\n", out.Kind, out.FinalPath, formatCLISize(out.Size))
		},
		OnError: func(file extractor.FileItem, itemErr error) {
			fmt.Fprintf(os.Stderr, "\n文件 %s 下载失败: %v\n", file.Name, itemErr)
		},
		OnCleanupError: func(file extractor.FileItem, _ string, tempDirFID string, cleanErr error) {
			fmt.Fprintf(os.Stderr, "\n警告: 文件 %s 的云端临时副本(%s)自动清理失败: %v\n", file.Name, tempDirFID, cleanErr)
		},
	})
	if dlErr != nil {
		label, loginCmd := cloudLoginCommand(fs.SiteID)
		var tr *extractor.TransferRequirement
		switch {
		case errors.Is(dlErr, extractor.ErrCredentialExpired):
			return fmt.Errorf("%s需要登录账号才能下载该文件，请先运行 `%s` 扫码登录: %w", label, loginCmd, dlErr)
		case errors.As(dlErr, &tr):
			dirName := tr.TargetDirName
			if dirName == "" {
				dirName = "MFetch 临时转存"
			}
			extra := ""
			if tr.FreeBytes > 0 {
				extra = fmt.Sprintf("（当前网盘剩余空间约 %s）", formatCLISize(tr.FreeBytes))
			}
			return fmt.Errorf("该文件不支持直接分享下载，需临时转存到%s“%s”%s 后再下载；确认转存请附加 `-confirm-transfer` 重试: %w", label, dirName, extra, dlErr)
		case errors.Is(dlErr, extractor.ErrTransferRequired):
			return fmt.Errorf("该文件需转存到个人网盘后再下载；确认转存请附加 `-confirm-transfer` 重试: %w", dlErr)
		case errors.Is(dlErr, extractor.ErrCloudCapacityExceeded):
			return fmt.Errorf("%s剩余空间不足，请清理云端空间后重试: %w", label, dlErr)
		}
		if res.Succeeded > 0 {
			return fmt.Errorf("部分下载完成（成功 %d 项，失败 %d 项）: %w", res.Succeeded, res.Failed, dlErr)
		}
		return dlErr
	}
	return nil
}

func selectFileShareItems(candidates []extractor.FileItem, spec string) ([]extractor.FileSelection, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		out := make([]extractor.FileSelection, 0, len(candidates))
		for _, item := range candidates {
			out = append(out, extractor.FileSelection{
				ID:       item.ID,
				ParentID: item.ParentID,
				Kind:     item.Kind,
				Name:     item.Name,
			})
		}
		return out, nil
	}

	byID := make(map[string]extractor.FileItem, len(candidates))
	for _, item := range candidates {
		byID[item.ID] = item
	}
	seen := make(map[string]bool)
	var out []extractor.FileSelection
	for _, token := range strings.Split(spec, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		var item extractor.FileItem
		if idx, err := strconv.Atoi(token); err == nil {
			if idx < 1 || idx > len(candidates) {
				return nil, fmt.Errorf("文件序号 %d 超出范围（1-%d）", idx, len(candidates))
			}
			item = candidates[idx-1]
		} else if found, ok := byID[token]; ok {
			item = found
		} else {
			return nil, fmt.Errorf("未找到指定文件或目录: %s", token)
		}
		if seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		out = append(out, extractor.FileSelection{
			ID:       item.ID,
			ParentID: item.ParentID,
			Kind:     item.Kind,
			Name:     item.Name,
		})
	}
	if len(out) == 0 {
		return nil, errors.New("未选择任何有效的文件或目录")
	}
	return out, nil
}
