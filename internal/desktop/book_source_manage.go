package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"

	"media-fetcher/core/booksource"
	mediacore "media-fetcher/core/media"
	"media-fetcher/pkg/fsutil"
)

type bookSourceStateFile struct {
	Disabled []string `json:"disabled,omitempty"`
}

func (s *DesktopService) bookSourcesDirectory() (string, error) {
	if s.bookSourcesDir != "" {
		return s.bookSourcesDir, nil
	}
	if s.historyDir != "" {
		return filepath.Join(filepath.Dir(s.historyDir), "book-sources"), nil
	}
	return "", errors.New("本地书源目录未配置")
}

func (s *DesktopService) reloadBookSourcesLocked() error {
	dir, err := s.bookSourcesDirectory()
	if err != nil {
		return err
	}
	loaded, loadErr := mediacore.LoadDefaultBookSources(dir, booksource.Options{
		AllowTunFakeIPFunc: s.allowBookSourceTun,
	})
	s.bookSources = loaded
	return loadErr
}

// ListBookSources 返回已配置的本地书源摘要列表（包含启用/停用状态与搜索能力）。
func (s *DesktopService) ListBookSources() []mediacore.SourceInfo {
	if srcs := s.currentBookSources(); srcs != nil {
		return srcs.ListAll()
	}
	return []mediacore.SourceInfo{}
}

// ImportBookSource 通过系统文件选择框导入并校验单个本地书源 JSON。
func (s *DesktopService) ImportBookSource() (mediacore.SourceInfo, error) {
	if !directoryDialogMu.TryLock() {
		return mediacore.SourceInfo{}, errors.New("文件选择窗口已打开")
	}
	defer directoryDialogMu.Unlock()

	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: s.win,
		Title:  "导入本地书源 JSON",
		Filters: []mygo.FileFilter{
			{Name: "JSON 书源配置", Extensions: []string{"json"}},
		},
	})
	if err != nil {
		return mediacore.SourceInfo{}, errors.New("无法打开文件选择窗口")
	}
	if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
		return mediacore.SourceInfo{}, nil
	}
	return s.importBookSourceFile(paths[0])
}

func (s *DesktopService) importBookSourceFile(srcPath string) (mediacore.SourceInfo, error) {
	info, err := os.Stat(srcPath)
	if err != nil || !info.Mode().IsRegular() {
		return mediacore.SourceInfo{}, errors.New("所选书源不是有效文件")
	}
	f, err := os.Open(srcPath)
	if err != nil {
		return mediacore.SourceInfo{}, errors.New("无法读取所选书源文件")
	}
	raw, err := io.ReadAll(io.LimitReader(f, (32<<10)+1))
	f.Close()
	if err != nil || len(raw) > 32<<10 {
		return mediacore.SourceInfo{}, errors.New("书源配置过大或读取失败")
	}
	parsed, err := booksource.LoadWithOptions(bytes.NewReader(raw), booksource.Options{
		AllowTunFakeIPFunc: s.allowBookSourceTun,
	})
	if err != nil {
		return mediacore.SourceInfo{}, err
	}

	dir, err := s.bookSourcesDirectory()
	if err != nil {
		return mediacore.SourceInfo{}, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return mediacore.SourceInfo{}, errors.New("无法创建本地书源目录")
	}

	s.bookSourcesMu.Lock()
	defer s.bookSourcesMu.Unlock()
	if s.bookSources != nil {
		if s.bookSources.IsBuiltin(parsed.ID()) {
			return mediacore.SourceInfo{}, errors.New("书源 ID 与内置来源冲突，请修改 ID 后再导入")
		}
		if s.bookSources.HasID(parsed.ID()) {
			return mediacore.SourceInfo{}, errors.New("已存在相同 ID 的书源，请先删除旧配置后再导入")
		}
		if conflict, exists := s.bookSources.FindByHost(parsed.BaseURL()); exists {
			return mediacore.SourceInfo{}, errors.New("已存在相同域名的书源「" + conflict.Name() + "」，避免域名重叠冲突")
		}
	}

	dest := filepath.Join(dir, parsed.ID()+".json")
	tmp, err := os.CreateTemp(dir, ".import-*.tmp")
	if err != nil {
		return mediacore.SourceInfo{}, errors.New("无法写入本地书源目录")
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return mediacore.SourceInfo{}, errors.New("写入书源配置失败")
	}
	if err := tmp.Close(); err != nil {
		return mediacore.SourceInfo{}, errors.New("写入书源配置失败")
	}
	if err := fsutil.PublishFile(tmpPath, dest, fsutil.StrategyCreateNew); err != nil {
		return mediacore.SourceInfo{}, errors.New("保存书源配置文件失败，可能存在同名文件")
	}
	_ = s.reloadBookSourcesLocked()
	return mediacore.SourceInfo{
		ID:          parsed.ID(),
		Name:        parsed.Name(),
		Edition:     parsed.Edition(),
		Base:        parsed.BaseURL(),
		Builtin:     false,
		DirectMatch: true,
		Enabled:     true,
		Searchable:  parsed.HasSearch(),
		Filename:    filepath.Base(dest),
		Revision:    parsed.Revision(),
	}, nil
}

// SetBookSourceEnabled 启用或停用内置或自定义书源，停用后不参与链接匹配、搜索或下载。
func (s *DesktopService) SetBookSourceEnabled(sourceID string, enabled bool) error {
	dir, err := s.bookSourcesDirectory()
	if err != nil {
		return err
	}
	s.bookSourcesMu.Lock()
	defer s.bookSourcesMu.Unlock()
	if s.bookSources == nil || !s.bookSources.HasID(sourceID) {
		return errors.New("未找到指定的文学书源")
	}
	var disabled []string
	for _, item := range s.bookSources.ListAll() {
		if item.ID == sourceID {
			if !enabled {
				disabled = append(disabled, item.ID)
			}
			continue
		}
		if !item.Enabled {
			disabled = append(disabled, item.ID)
		}
	}
	slices.Sort(disabled)
	payload, err := json.Marshal(bookSourceStateFile{Disabled: disabled})
	if err != nil {
		return err
	}
	if err := publishHistoryFile(dir, ".state.json", payload); err != nil {
		return errors.New("无法保存书源启用状态")
	}
	_ = s.reloadBookSourcesLocked()
	return nil
}

// DeleteBookSource 删除本地书源目录内对应配置并同步热重载。
func (s *DesktopService) DeleteBookSource(sourceID string) error {
	dir, err := s.bookSourcesDirectory()
	if err != nil {
		return err
	}
	s.bookSourcesMu.Lock()
	defer s.bookSourcesMu.Unlock()
	if s.bookSources == nil || !s.bookSources.HasID(sourceID) {
		return errors.New("未找到指定的本地书源")
	}
	if s.bookSources.IsBuiltin(sourceID) {
		return errors.New("内置文学书源不支持删除，可在列表中停用")
	}
	name := s.bookSources.Filename(sourceID)
	if name == "" || !filepath.IsLocal(name) || filepath.Base(name) != name || strings.HasPrefix(name, ".") {
		return errors.New("未找到指定的本地书源")
	}
	target := filepath.Join(dir, name)
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("无法删除本地书源配置文件")
	}
	// 同步清理停用状态记录。
	var remaining []string
	for _, item := range s.bookSources.ListAll() {
		if item.ID != sourceID && !item.Enabled {
			remaining = append(remaining, item.ID)
		}
	}
	if payload, merr := json.Marshal(bookSourceStateFile{Disabled: remaining}); merr == nil {
		_ = publishHistoryFile(dir, ".state.json", payload)
	}
	_ = s.reloadBookSourcesLocked()
	return nil
}

// OpenBookSourceDirectory 在系统文件管理器中打开本地书源目录。
func (s *DesktopService) OpenBookSourceDirectory() error {
	dir, err := s.bookSourcesDirectory()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return errors.New("无法创建本地书源目录")
	}
	if err := mygo.Shell.OpenPath(dir); err != nil {
		return errors.New("无法打开本地书源目录")
	}
	return nil
}
