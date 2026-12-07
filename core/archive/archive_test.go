package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"
	yekazip "github.com/yeka/zip"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func sha256File(t *testing.T, p string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return sha256.Sum256(b)
}

func TestDetectFormatMagicAndDocumentExclusion(t *testing.T) {
	dir := t.TempDir()

	// 1. 即使扩展名改成 .bin，也必须按魔数识别为 ZIP。
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, _ := zw.Create("hello.txt")
	_, _ = w.Write([]byte("hi"))
	_ = zw.Close()

	misnamedZip := filepath.Join(dir, "opaque.bin")
	if err := os.WriteFile(misnamedZip, zbuf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	if fmtGot, err := DetectFormat(misnamedZip); err != nil || fmtGot != FormatZip {
		t.Fatalf("应按魔数识别为 zip，实际 fmt=%q err=%v", fmtGot, err)
	}

	// 2. EPUB / DOCX 虽然底层是 ZIP，但必须保持文档打开方式而不被误判为普通压缩包。
	for _, docName := range []string{"book.epub", "report.docx"} {
		docPath := filepath.Join(dir, docName)
		if err := os.WriteFile(docPath, zbuf.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
		if IsKnownArchiveFilename(docName) {
			t.Fatalf("%s 不应归类为普通压缩包", docName)
		}
		if _, err := DetectFormat(docPath); !errors.Is(err, ErrUnsupportedFormat) {
			t.Fatalf("%s 应返回 ErrUnsupportedFormat，实际 %v", docName, err)
		}
	}
}

func TestZipBrowseSelectiveExtractEncryptedGBKAndSplitVolumes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	largeData := bytes.Repeat([]byte("ZIP-REAL-PAYLOAD-中文测试-0123456789ABCDEF\n"), 40000) // ~1.9 MiB
	largeSum := sha256.Sum256(largeData)
	noteData := []byte("说明内容：含中文、空格与 Emoji 🎉")
	noteSum := sha256.Sum256(noteData)

	// 1. 真实标准 ZIP：包含中文名、空格、Emoji、多级目录、空目录、零字节文件、大文件与 GBK 文件名。
	zipPath := filepath.Join(dir, "素材 合集.zip")
	func() {
		f, err := os.Create(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		zw := zip.NewWriter(f)
		// 空目录
		_, _ = zw.Create("空目录/")
		// 多级目录 + 中文 + 空格 + Emoji
		w1, _ := zw.Create("设计 素材/文档 🎉/说明 文档.txt")
		_, _ = w1.Write(noteData)
		// 零字节文件
		_, _ = zw.Create("zero.txt")
		// 大文件
		w2, _ := zw.Create("设计 素材/二进制/large.bin")
		_, _ = w2.Write(largeData)
		// 模拟旧版 Windows GBK 编码非 UTF-8 文件名（Flags 不置 0x800）
		gbkName, _ := simplifiedchinese.GB18030.NewEncoder().String("中文GBK说明.txt")
		hdr := &zip.FileHeader{Name: gbkName, Method: zip.Deflate, NonUTF8: true}
		w3, _ := zw.CreateHeader(hdr)
		_, _ = w3.Write([]byte("gbk-ok"))
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	origZipSum := sha256File(t, zipPath)

	info, err := Inspect(ctx, zipPath, "")
	if err != nil || info.Format != FormatZip || info.Encrypted || info.EntryCount != 5 {
		t.Fatalf("Inspect(zip) 异常: info=%+v err=%v", info, err)
	}
	rootPage, err := ListDirectory(ctx, zipPath, "", "", 1, 50)
	if err != nil || len(rootPage.Items) != 4 { // 空目录、设计 素材、zero.txt、中文GBK说明.txt
		t.Fatalf("ListDirectory(root) 异常: page=%+v err=%v", rootPage, err)
	}
	subPage, err := ListDirectory(ctx, zipPath, "", "设计 素材/文档 🎉", 1, 50)
	if err != nil || len(subPage.Items) != 1 || subPage.Items[0].Name != "说明 文档.txt" {
		t.Fatalf("ListDirectory(sub) 异常: page=%+v err=%v", subPage, err)
	}

	// 验证选择性解压（仅解压一个子目录）与默认同级独立文件夹命名
	selRes, err := Extract(ctx, zipPath, ExtractOptions{
		Mode:          DestinationSibling,
		SelectedPaths: []string{"设计 素材/文档 🎉"},
	})
	if err != nil || selRes.ExtractedCount != 1 {
		t.Fatalf("选择性解压失败: res=%+v err=%v", selRes, err)
	}
	if sha256File(t, filepath.Join(selRes.OutputDir, "设计 素材", "文档 🎉", "说明 文档.txt")) != noteSum {
		t.Fatal("选择性解压文件 SHA-256 不匹配")
	}

	// 验证全量解压到已有同名文件夹时自动顺延新文件夹、保留原压缩包、不覆盖用户已有文件
	var progressEvents int
	fullRes, err := Extract(ctx, zipPath, ExtractOptions{
		Mode: DestinationSibling,
		OnProgress: func(p ExtractProgress) {
			progressEvents++
		},
	})
	if err != nil || fullRes.ExtractedCount != 4 || progressEvents == 0 {
		t.Fatalf("全量解压失败: res=%+v err=%v progress=%d", fullRes, err, progressEvents)
	}
	if fullRes.OutputDir == selRes.OutputDir {
		t.Fatalf("同级同名目标目录必须自动顺延，实际复用了 %q", fullRes.OutputDir)
	}
	if sha256File(t, filepath.Join(fullRes.OutputDir, "设计 素材", "二进制", "large.bin")) != largeSum {
		t.Fatal("大文件 SHA-256 校验失败")
	}
	if fi, err := os.Stat(filepath.Join(fullRes.OutputDir, "zero.txt")); err != nil || fi.Size() != 0 {
		t.Fatalf("零字节文件校验失败: fi=%v err=%v", fi, err)
	}
	if fi, err := os.Stat(filepath.Join(fullRes.OutputDir, "空目录")); err != nil || !fi.IsDir() {
		t.Fatalf("空目录未正确创建: fi=%v err=%v", fi, err)
	}
	if gotGBK, err := os.ReadFile(filepath.Join(fullRes.OutputDir, "中文GBK说明.txt")); err != nil || string(gotGBK) != "gbk-ok" {
		t.Fatalf("GBK 文件名解码失败: got=%q err=%v", string(gotGBK), err)
	}
	if sha256File(t, zipPath) != origZipSum {
		t.Fatal("原压缩包必须完整保留不得修改或删除")
	}

	// 验证解压到自定义目录时绝不覆盖用户已有同名文件
	customDir := t.TempDir()
	existing := filepath.Join(customDir, "zero.txt")
	_ = os.WriteFile(existing, []byte("KEEP-MY-FILE"), 0644)
	noOverwriteRes, err := Extract(ctx, zipPath, ExtractOptions{
		Mode:           DestinationCustom,
		DestinationDir: customDir,
		SelectedPaths:  []string{"zero.txt"},
	})
	if err != nil || noOverwriteRes.ExtractedCount != 1 {
		t.Fatalf("不覆盖解压失败: res=%+v err=%v", noOverwriteRes, err)
	}
	if got, _ := os.ReadFile(existing); string(got) != "KEEP-MY-FILE" {
		t.Fatalf("已存在用户文件被覆盖: %q", string(got))
	}

	// 2. 真实 WinZip AES-256 与 ZipCrypto 加密 ZIP
	for _, tc := range []struct {
		name   string
		method yekazip.EncryptionMethod
	}{
		{"aes256", yekazip.AES256Encryption},
		{"zipcrypto", yekazip.StandardEncryption},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encPath := filepath.Join(dir, tc.name+".zip")
			f, err := os.Create(encPath)
			if err != nil {
				t.Fatal(err)
			}
			zw := yekazip.NewWriter(f)
			w, err := zw.Encrypt("secret/私密文档.txt", "Pass#2026!", tc.method)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write(noteData)
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			_ = f.Close()

			eInfo, err := Inspect(ctx, encPath, "")
			if err != nil || !eInfo.Encrypted || eInfo.NeedsPasswordToList {
				t.Fatalf("加密 ZIP Inspect 异常: info=%+v err=%v", eInfo, err)
			}
			if _, err := Extract(ctx, encPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir()}); !errors.Is(err, ErrPasswordRequired) {
				t.Fatalf("未提供密码应返回 ErrPasswordRequired，实际 %v", err)
			}
			if _, err := Extract(ctx, encPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir(), Password: "wrong-password"}); !errors.Is(err, ErrPasswordInvalid) {
				t.Fatalf("错误密码应返回 ErrPasswordInvalid，实际 %v", err)
			}
			okDir := t.TempDir()
			okRes, err := Extract(ctx, encPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: okDir, Password: "Pass#2026!"})
			if err != nil || okRes.ExtractedCount != 1 {
				t.Fatalf("正确密码解压加密 ZIP 失败: res=%+v err=%v", okRes, err)
			}
			if sha256File(t, filepath.Join(okDir, "secret", "私密文档.txt")) != noteSum {
				t.Fatal("解密后的文件内容校验失败")
			}
		})
	}

	// 3. 真实分卷 ZIP（.zip.001/.002/.003）：支持从中间分卷点开，防混拼其他包，缺卷精准报错
	rawZipBytes, _ := os.ReadFile(zipPath)
	splitDir := t.TempDir()
	chunkLen := len(rawZipBytes) / 3
	p1 := filepath.Join(splitDir, "bundle.zip.001")
	p2 := filepath.Join(splitDir, "bundle.zip.002")
	p3 := filepath.Join(splitDir, "bundle.zip.003")
	_ = os.WriteFile(p1, rawZipBytes[:chunkLen], 0644)
	_ = os.WriteFile(p2, rawZipBytes[chunkLen:2*chunkLen], 0644)
	_ = os.WriteFile(p3, rawZipBytes[2*chunkLen:], 0644)
	// 同目录放一个无关分卷，验证绝不混拼
	_ = os.WriteFile(filepath.Join(splitDir, "unrelated.zip.001"), []byte("junk"), 0644)

	mvInfo, err := Inspect(ctx, p2, "")
	if err != nil || !mvInfo.IsMultiVolume || mvInfo.VolumeCount != 3 || mvInfo.Path != p1 {
		t.Fatalf("从 .002 打开分卷应自动定位 .001 并识别 3 卷: info=%+v err=%v", mvInfo, err)
	}
	mvDest := t.TempDir()
	mvRes, err := Extract(ctx, p2, ExtractOptions{Mode: DestinationCustom, DestinationDir: mvDest})
	if err != nil || mvRes.ExtractedCount != 4 {
		t.Fatalf("分卷 ZIP 解压失败: res=%+v err=%v", mvRes, err)
	}
	if sha256File(t, filepath.Join(mvDest, "设计 素材", "二进制", "large.bin")) != largeSum {
		t.Fatal("分卷 ZIP 大文件 SHA-256 校验失败")
	}

	// 删除中间分卷 .002，验证准确报告缺失分卷名
	_ = os.Remove(p2)
	missInfo, err := Inspect(ctx, p1, "")
	if err != nil || len(missInfo.MissingVolumes) != 1 || missInfo.MissingVolumes[0] != "bundle.zip.002" {
		t.Fatalf("缺失分卷诊断异常: info=%+v err=%v", missInfo, err)
	}
	if _, err := Extract(ctx, p1, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir()}); !errors.Is(err, ErrMissingVolume) {
		t.Fatalf("缺失分卷解压应返回 ErrMissingVolume，实际 %v", err)
	}
}

func TestSevenZipRealAndSplitVolumes(t *testing.T) {
	ctx := context.Background()
	sevenPath := filepath.Join("testdata", "sample.7z")
	raw7z, err := os.ReadFile(sevenPath)
	if err != nil {
		t.Fatalf("读取固定真实 7z 样本失败: %v", err)
	}
	const wantFixtureSHA = "17c282b72b47511b3fe609c6f4ce2fddfd8a82898ace1ccb5a62d2b05b4ae80c"
	if got := hex.EncodeToString(func() []byte { s := sha256.Sum256(raw7z); return s[:] }()); got != wantFixtureSHA {
		t.Fatalf("固定 7z 样本 SHA-256 异常: got=%s want=%s", got, wantFixtureSHA)
	}
	payload := bytes.Repeat([]byte("SEVENZIP-REAL-CONTENT-0123456789-中文验证内容\n"), 2000)
	payloadSum := sha256.Sum256(payload)

	info, err := Inspect(ctx, sevenPath, "")
	if err != nil || info.Format != Format7Z || info.EntryCount < 2 {
		t.Fatalf("Inspect(7z) 失败: info=%+v err=%v", info, err)
	}
	dest := t.TempDir()
	res, err := Extract(ctx, sevenPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: dest})
	if err != nil || res.ExtractedCount < 2 {
		t.Fatalf("Extract(7z) 失败: res=%+v err=%v", res, err)
	}
	if sha256File(t, filepath.Join(dest, "中文目录", "nested", "data.bin")) != payloadSum {
		t.Fatal("7z 解压文件 SHA-256 校验失败")
	}
	if st, err := os.Stat(filepath.Join(dest, "empty.txt")); err != nil || st.Size() != 0 {
		t.Fatalf("7z 空文件校验失败: st=%v err=%v", st, err)
	}

	// 将固定真实 7z 拆分为 .7z.001 / .7z.002 / .7z.003，验证零拷贝多卷读取与中间缺卷报错
	splitDir := t.TempDir()
	p1 := len(raw7z) / 3
	p2 := (len(raw7z) * 2) / 3
	v1 := filepath.Join(splitDir, "split.7z.001")
	v2 := filepath.Join(splitDir, "split.7z.002")
	v3 := filepath.Join(splitDir, "split.7z.003")
	_ = os.WriteFile(v1, raw7z[:p1], 0644)
	_ = os.WriteFile(v2, raw7z[p1:p2], 0644)
	_ = os.WriteFile(v3, raw7z[p2:], 0644)

	mvInfo, err := Inspect(ctx, v2, "")
	if err != nil || mvInfo.Format != Format7Z || !mvInfo.IsMultiVolume || mvInfo.VolumeCount != 3 {
		t.Fatalf("7z 分卷识别失败: info=%+v err=%v", mvInfo, err)
	}
	mvDest := t.TempDir()
	mvRes, err := Extract(ctx, v2, ExtractOptions{Mode: DestinationCustom, DestinationDir: mvDest})
	if err != nil || mvRes.ExtractedCount < 2 {
		t.Fatalf("7z 分卷解压失败: res=%+v err=%v", mvRes, err)
	}
	if sha256File(t, filepath.Join(mvDest, "中文目录", "nested", "data.bin")) != payloadSum {
		t.Fatal("7z 分卷解压内容校验失败")
	}

	// 删除中间分卷 .7z.002 验证缺卷诊断与拒绝解压
	_ = os.Remove(v2)
	missInfo, err := Inspect(ctx, v1, "")
	if err != nil || len(missInfo.MissingVolumes) != 1 || missInfo.MissingVolumes[0] != "split.7z.002" {
		t.Fatalf("7z 缺失分卷诊断异常: info=%+v err=%v", missInfo, err)
	}
	if _, err := Extract(ctx, v1, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir()}); !errors.Is(err, ErrMissingVolume) {
		t.Fatalf("7z 缺失分卷解压应返回 ErrMissingVolume，实际 %v", err)
	}

	// 若本地 Go 模块缓存存在上游官方 7-Zip 生成的 AES 加密样例（aes7z.7z），同步验证加密 7z 无密码/错密码/正密码行为。
	if out, err := exec.Command("go", "env", "GOMODCACHE").Output(); err == nil {
		aesPath := filepath.Join(strings.TrimSpace(string(out)), "github.com", "bodgit", "sevenzip@v1.6.5", "testdata", "aes7z.7z")
		if _, stErr := os.Stat(aesPath); stErr == nil {
			aInfo, err := Inspect(ctx, aesPath, "")
			if err != nil || aInfo.Format != Format7Z || !aInfo.Encrypted {
				t.Fatalf("加密 7z Inspect 异常: info=%+v err=%v", aInfo, err)
			}
			if _, err := Extract(ctx, aesPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir()}); !errors.Is(err, ErrPasswordRequired) {
				t.Fatalf("加密 7z 缺密码应返回 ErrPasswordRequired，实际 %v", err)
			}
			if _, err := Extract(ctx, aesPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir(), Password: "wrong-password"}); !errors.Is(err, ErrPasswordInvalid) {
				t.Fatalf("加密 7z 错密码应返回 ErrPasswordInvalid，实际 %v", err)
			}
			okRes, err := Extract(ctx, aesPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir(), Password: "password"})
			if err != nil || okRes.ExtractedCount == 0 {
				t.Fatalf("加密 7z 正确密码解压失败: res=%+v err=%v", okRes, err)
			}
		}
	}
}

func TestRAR5PlainEncryptedHeaderEncryptedMultiVolumeAndSafety(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	body := bytes.Repeat([]byte("RAR5-NATIVE-PURE-GO-CONTENT-中文\n"), 5000)
	bodySum := sha256.Sum256(body)

	// 1. 普通 RAR5（含目录、文件、中文）
	plainPath := filepath.Join(dir, "plain.rar")
	plainBytes := buildRAR5Archive([]rar5FixtureFile{
		{Name: "资料", IsDir: true},
		{Name: "资料/文档.txt", Data: body},
	}, "")
	_ = os.WriteFile(plainPath, plainBytes, 0644)

	info, err := Inspect(ctx, plainPath, "")
	if err != nil || info.Format != FormatRAR || info.Encrypted || info.EntryCount != 2 {
		t.Fatalf("Inspect(RAR5) 异常: info=%+v err=%v", info, err)
	}
	dest := t.TempDir()
	res, err := Extract(ctx, plainPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: dest})
	if err != nil || res.ExtractedCount != 1 {
		t.Fatalf("Extract(RAR5) 失败: res=%+v err=%v", res, err)
	}
	if sha256File(t, filepath.Join(dest, "资料", "文档.txt")) != bodySum {
		t.Fatal("RAR5 解压内容校验失败")
	}

	// 2. 加密文件 RAR5（目录可见、文件加密）
	encFilePath := filepath.Join(dir, "enc-file.rar")
	_ = os.WriteFile(encFilePath, buildRAR5Archive([]rar5FixtureFile{
		{Name: "secret.txt", Data: body, Password: "RarPwd!99"},
	}, ""), 0644)
	efInfo, err := Inspect(ctx, encFilePath, "")
	if err != nil || !efInfo.Encrypted || efInfo.NeedsPasswordToList {
		t.Fatalf("文件加密 RAR5 Inspect 异常: info=%+v err=%v", efInfo, err)
	}
	if _, err := Extract(ctx, encFilePath, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir()}); !errors.Is(err, ErrPasswordRequired) {
		t.Fatalf("缺少密码应返回 ErrPasswordRequired，实际 %v", err)
	}
	if _, err := Extract(ctx, encFilePath, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir(), Password: "bad"}); !errors.Is(err, ErrPasswordInvalid) {
		t.Fatalf("错误密码应返回 ErrPasswordInvalid，实际 %v", err)
	}
	efDest := t.TempDir()
	if _, err := Extract(ctx, encFilePath, ExtractOptions{Mode: DestinationCustom, DestinationDir: efDest, Password: "RarPwd!99"}); err != nil {
		t.Fatalf("正确密码解压加密 RAR5 失败: %v", err)
	}
	if sha256File(t, filepath.Join(efDest, "secret.txt")) != bodySum {
		t.Fatal("加密 RAR5 解密内容不匹配")
	}

	// 3. 加密目录头 RAR5（-hp）：不输密码时 NeedsPasswordToList=true，输对密码后可浏览与解压
	encHdrPath := filepath.Join(dir, "enc-header.rar")
	_ = os.WriteFile(encHdrPath, buildRAR5Archive([]rar5FixtureFile{
		{Name: "hidden/私密.txt", Data: body},
	}, "HeaderKey#42"), 0644)
	ehInfo, err := Inspect(ctx, encHdrPath, "")
	if err != nil || !ehInfo.Encrypted || !ehInfo.NeedsPasswordToList || ehInfo.EntryCount != -1 {
		t.Fatalf("加密头 RAR5 Inspect 异常: info=%+v err=%v", ehInfo, err)
	}
	if _, err := Inspect(ctx, encHdrPath, "wrong-key"); !errors.Is(err, ErrPasswordInvalid) {
		t.Fatalf("加密头 RAR5 错误密码应返回 ErrPasswordInvalid，实际 %v", err)
	}
	ehUnlocked, err := Inspect(ctx, encHdrPath, "HeaderKey#42")
	if err != nil || ehUnlocked.NeedsPasswordToList || ehUnlocked.EntryCount != 1 {
		t.Fatalf("加密头 RAR5 正确密码解锁失败: info=%+v err=%v", ehUnlocked, err)
	}
	ehDest := t.TempDir()
	if _, err := Extract(ctx, encHdrPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: ehDest, Password: "HeaderKey#42"}); err != nil {
		t.Fatalf("加密头 RAR5 解压失败: %v", err)
	}
	if sha256File(t, filepath.Join(ehDest, "hidden", "私密.txt")) != bodySum {
		t.Fatal("加密头 RAR5 解压内容不匹配")
	}

	// 4. 多分卷 RAR5（.part1.rar + .part2.rar）：从 part2 打开、完整解压、缺卷报错
	volDir := t.TempDir()
	v1Bytes, v2Bytes := buildRAR5TwoVolumeArchive(rar5FixtureFile{Name: "span/video.bin", Data: body}, len(body)/2)
	part1 := filepath.Join(volDir, "movie.part1.rar")
	part2 := filepath.Join(volDir, "movie.part2.rar")
	_ = os.WriteFile(part1, v1Bytes, 0644)
	_ = os.WriteFile(part2, v2Bytes, 0644)

	mvInfo, err := Inspect(ctx, part2, "")
	if err != nil || !mvInfo.IsMultiVolume || mvInfo.VolumeCount != 2 || mvInfo.Path != part1 {
		t.Fatalf("RAR5 分卷识别异常: info=%+v err=%v", mvInfo, err)
	}
	mvDest := t.TempDir()
	if _, err := Extract(ctx, part2, ExtractOptions{Mode: DestinationCustom, DestinationDir: mvDest}); err != nil {
		t.Fatalf("RAR5 分卷解压失败: %v", err)
	}
	if sha256File(t, filepath.Join(mvDest, "span", "video.bin")) != bodySum {
		t.Fatal("RAR5 分卷跨卷重组内容不匹配")
	}
	_ = os.Remove(part2)
	if _, err := Extract(ctx, part1, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir()}); !errors.Is(err, ErrMissingVolume) {
		t.Fatalf("RAR5 缺少 part2 应返回 ErrMissingVolume，实际 %v", err)
	}

	// 5. RAR5 符号链接 / 硬链接攻击条目必须被严格拒绝
	symlinkRar := filepath.Join(dir, "evil-link.rar")
	_ = os.WriteFile(symlinkRar, buildRAR5Archive([]rar5FixtureFile{
		{Name: "escape-link", LinkType: 1, LinkTarget: "../../outside"},
	}, ""), 0644)
	if _, err := Extract(ctx, symlinkRar, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir()}); !errors.Is(err, ErrUnsafeArchivePath) {
		t.Fatalf("RAR5 符号链接必须被拒绝，实际 %v", err)
	}
}

func TestTarGzGzipTarZstAndSecurityAttacks(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	docBody := []byte("tarball-body-中文内容")
	docSum := sha256.Sum256(docBody)

	// 1. 真实 .tar.gz（含前导 ./ 路径、空目录、零字节文件与多级目录）
	tgzPath := filepath.Join(dir, "release.tar.gz")
	func() {
		f, _ := os.Create(tgzPath)
		defer f.Close()
		gw := gzip.NewWriter(f)
		tw := tar.NewWriter(gw)
		_ = tw.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0755})
		_ = tw.WriteHeader(&tar.Header{Name: "./empty-dir/", Typeflag: tar.TypeDir, Mode: 0755})
		_ = tw.WriteHeader(&tar.Header{Name: "./docs/readme.txt", Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(docBody))})
		_, _ = tw.Write(docBody)
		_ = tw.WriteHeader(&tar.Header{Name: "zero.dat", Typeflag: tar.TypeReg, Mode: 0644, Size: 0})
		_ = tw.Close()
		_ = gw.Close()
	}()
	tgzInfo, err := Inspect(ctx, tgzPath, "")
	if err != nil || tgzInfo.Format != FormatTarGz || tgzInfo.EntryCount != 3 {
		t.Fatalf("Inspect(tar.gz) 异常: info=%+v err=%v", tgzInfo, err)
	}
	tgzDest := t.TempDir()
	tgzRes, err := Extract(ctx, tgzPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: tgzDest})
	if err != nil || tgzRes.ExtractedCount != 2 {
		t.Fatalf("Extract(tar.gz) 失败: res=%+v err=%v", tgzRes, err)
	}
	if sha256File(t, filepath.Join(tgzDest, "docs", "readme.txt")) != docSum {
		t.Fatal("tar.gz 内容校验失败")
	}

	// 2. 单文件 .gz（大小未知 Size == -1）
	gzPath := filepath.Join(dir, "single.txt.gz")
	func() {
		f, _ := os.Create(gzPath)
		defer f.Close()
		gw := gzip.NewWriter(f)
		gw.Name = "single.txt"
		_, _ = gw.Write(docBody)
		_ = gw.Close()
	}()
	gzInfo, err := Inspect(ctx, gzPath, "")
	if err != nil || gzInfo.Format != FormatGzip || gzInfo.EntryCount != 1 {
		t.Fatalf("Inspect(gzip) 异常: info=%+v err=%v", gzInfo, err)
	}
	gzPage, err := ListDirectory(ctx, gzPath, "", "", 1, 20)
	if err != nil || len(gzPage.Items) != 1 || gzPage.Items[0].Size != -1 {
		t.Fatalf("单文件 gzip 应如实标明大小未知(-1): page=%+v err=%v", gzPage, err)
	}
	gzDest := t.TempDir()
	if _, err := Extract(ctx, gzPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: gzDest}); err != nil {
		t.Fatalf("Extract(gzip) 失败: %v", err)
	}
	if sha256File(t, filepath.Join(gzDest, "single.txt")) != docSum {
		t.Fatal("gzip 解压内容校验失败")
	}

	// 3. 真实 .tar.zst
	tzstPath := filepath.Join(dir, "data.tar.zst")
	func() {
		f, _ := os.Create(tzstPath)
		defer f.Close()
		zw, _ := zstd.NewWriter(f)
		tw := tar.NewWriter(zw)
		_ = tw.WriteHeader(&tar.Header{Name: "zst/file.txt", Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(docBody))})
		_, _ = tw.Write(docBody)
		_ = tw.Close()
		_ = zw.Close()
	}()
	if info, err := Inspect(ctx, tzstPath, ""); err != nil || info.Format != FormatTarZst {
		t.Fatalf("Inspect(tar.zst) 失败: info=%+v err=%v", info, err)
	}

	// 4. 恶意压缩包安全攻击测试（Zip Slip、绝对路径、盘符、UNC、NTFS ADS、Windows 保留名、符号链接、硬链接、资源超限、取消）
	attackPaths := []string{
		"../zipslip.txt",
		"sub/../../zipslip2.txt",
		"/etc/passwd",
		`C:\Windows\evil.dll`,
		`\\server\share\evil.txt`,
		"normal.txt:ads_stream",
		"dir/CON.txt",
		"NUL",
	}
	for _, evilName := range attackPaths {
		t.Run("zip_attack_"+evilName, func(t *testing.T) {
			attackZip := filepath.Join(t.TempDir(), "attack.zip")
			f, _ := os.Create(attackZip)
			zw := zip.NewWriter(f)
			w, _ := zw.Create(evilName)
			_, _ = w.Write([]byte("evil"))
			_ = zw.Close()
			_ = f.Close()

			parent := t.TempDir()
			dest := filepath.Join(parent, "out")
			if _, err := Extract(ctx, attackZip, ExtractOptions{Mode: DestinationCustom, DestinationDir: dest}); !errors.Is(err, ErrUnsafeArchivePath) {
				t.Fatalf("恶意条目 %q 必须返回 ErrUnsafeArchivePath，实际 %v", evilName, err)
			}
			// 确认父目录中除 out 外未逃逸生成任何文件
			parentEntries, _ := os.ReadDir(parent)
			for _, pe := range parentEntries {
				if pe.Name() != "out" {
					t.Fatalf("目标根目录外发现逃逸文件: %s", pe.Name())
				}
			}
		})
	}

	// TAR 符号链接与硬链接攻击
	for _, tc := range []struct {
		name string
		flag byte
	}{
		{"symlink", tar.TypeSymlink},
		{"hardlink", tar.TypeLink},
	} {
		t.Run("tar_"+tc.name, func(t *testing.T) {
			evilTar := filepath.Join(t.TempDir(), tc.name+".tar")
			f, _ := os.Create(evilTar)
			tw := tar.NewWriter(f)
			_ = tw.WriteHeader(&tar.Header{Name: "bad-link", Typeflag: tc.flag, Linkname: "../outside.txt", Mode: 0777})
			_ = tw.Close()
			_ = f.Close()
			if _, err := Extract(ctx, evilTar, ExtractOptions{Mode: DestinationCustom, DestinationDir: t.TempDir()}); !errors.Is(err, ErrUnsafeArchivePath) {
				t.Fatalf("TAR %s 必须返回 ErrUnsafeArchivePath，实际 %v", tc.name, err)
			}
		})
	}

	// 资源上限拦截（模拟超限压缩炸弹）
	bombZip := filepath.Join(dir, "bomb.zip")
	func() {
		f, _ := os.Create(bombZip)
		defer f.Close()
		zw := zip.NewWriter(f)
		w, _ := zw.Create("big.txt")
		_, _ = w.Write(bytes.Repeat([]byte("A"), 64*1024))
		_ = zw.Close()
	}()
	if _, err := Extract(ctx, bombZip, ExtractOptions{
		Mode:           DestinationCustom,
		DestinationDir: t.TempDir(),
		Limits:         Limits{MaxTotalBytes: 8 * 1024},
	}); !errors.Is(err, ErrResourceLimitExceeded) {
		t.Fatalf("超出总大小上限应返回 ErrResourceLimitExceeded，实际 %v", err)
	}

	// 目录联接逃逸防护
	jBase := t.TempDir()
	jDest := filepath.Join(jBase, "dest")
	jOutside := filepath.Join(jBase, "outside")
	_ = os.MkdirAll(jDest, 0755)
	_ = os.MkdirAll(jOutside, 0755)
	jLink := filepath.Join(jDest, "sub")
	if runtime.GOOS == "windows" {
		_ = exec.Command("cmd", "/c", "mklink", "/J", jLink, jOutside).Run()
	} else {
		_ = os.Symlink(jOutside, jLink)
	}
	jZip := filepath.Join(dir, "j.zip")
	func() {
		f, _ := os.Create(jZip)
		defer f.Close()
		zw := zip.NewWriter(f)
		w, _ := zw.Create("sub/escape.txt")
		_, _ = w.Write([]byte("nope"))
		_ = zw.Close()
	}()
	if _, err := Extract(ctx, jZip, ExtractOptions{Mode: DestinationCustom, DestinationDir: jDest}); !errors.Is(err, ErrUnsafeArchivePath) {
		t.Fatalf("目标目录含目录联接逃逸应返回 ErrUnsafeArchivePath，实际 %v", err)
	}
	if outsideItems, _ := os.ReadDir(jOutside); len(outsideItems) != 0 {
		t.Fatalf("通过目录联接向根外写入了文件: %v", outsideItems)
	}

	// 取消解压验证：即时中止、无残留临时文件、原包完好
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	cancelDest := t.TempDir()
	if _, err := Extract(cancelCtx, tgzPath, ExtractOptions{Mode: DestinationCustom, DestinationDir: cancelDest}); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消上下文应立即返回 context.Canceled，实际 %v", err)
	}
	if leftover, _ := os.ReadDir(cancelDest); len(leftover) != 0 {
		for _, lf := range leftover {
			if strings.HasPrefix(lf.Name(), ".mfetch-tmp-") {
				t.Fatalf("取消后残留临时文件: %s", lf.Name())
			}
		}
	}
}

func TestConcurrentExtractSameArchiveUniqueDirsAndBrowseCancel(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "concurrent.zip")
	func() {
		f, err := os.Create(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		zw := zip.NewWriter(f)
		w, _ := zw.Create("item.txt")
		_, _ = w.Write([]byte("parallel-extract-payload"))
		_ = zw.Close()
	}()

	// 1. 已取消上下文在浏览阶段必须立即拒绝
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Inspect(canceledCtx, zipPath, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("Inspect(canceled) 应返回 context.Canceled，实际 %v", err)
	}
	if _, err := ListDirectory(canceledCtx, zipPath, "", "", 1, 50); !errors.Is(err, context.Canceled) {
		t.Fatalf("ListDirectory(canceled) 应返回 context.Canceled，实际 %v", err)
	}

	// 2. 6 个并发解压任务同时使用 DestinationSibling，必须原子分配 6 个互不重叠的独立目录
	const workers = 6
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		outDirs = make(map[string]bool)
		errs    []error
		startCh = make(chan struct{})
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startCh
			res, err := Extract(context.Background(), zipPath, ExtractOptions{Mode: DestinationSibling})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			outDirs[res.OutputDir] = true
		}()
	}
	close(startCh)
	wg.Wait()

	if len(errs) != 0 {
		t.Fatalf("并发解压出现错误: %v", errs)
	}
	if len(outDirs) != workers {
		t.Fatalf("并发解压任务落入了重复目录: 期望 %d 个独立目录，实际 %d (%v)", workers, len(outDirs), outDirs)
	}
}
