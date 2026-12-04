package desktop

import (
	_ "embed"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

//go:embed assets/tray-light.png
var trayIconLightPNG []byte

//go:embed assets/tray-dark.png
var trayIconDarkPNG []byte

const (
	AppDisplayName  = "MFetch"
	TrayTooltipIdle = AppDisplayName
	TrayID          = "com.media.fetcher.main"

	CloseBehaviorAsk  = "ask"
	CloseBehaviorTray = "tray"
	CloseBehaviorQuit = "quit"

	notifyIDPrefix = "download:"
)

// LifecyclePreferences 由前端同步给 Go 侧的关闭与通知偏好（持久化仍在前端 preferences）。
type LifecyclePreferences struct {
	CloseBehavior         string `json:"closeBehavior"`
	DownloadNotifications bool   `json:"downloadNotifications"`
	DownloadDirectory     string `json:"downloadDirectory"`
}

// LifecycleState 向前端暴露托盘可用性、通知能力及当前生命周期偏好。
type LifecycleState struct {
	TrayAvailable          bool   `json:"trayAvailable"`
	CloseBehavior          string `json:"closeBehavior"`
	DownloadNotifications  bool   `json:"downloadNotifications"`
	NotificationsSupported bool   `json:"notificationsSupported"`
	HasActiveDownload      bool   `json:"hasActiveDownload"`
}

// LifecycleEvent 用于 Go 托盘、窗口关闭与系统通知点击向前端发出的轻量指令。
type LifecycleEvent struct {
	Action         string `json:"action"` // "open-home" | "tray-paste" | "open-downloads" | "open-settings" | "open-download" | "prompt-close" | "prompt-quit-downloading" | "window-hidden" | "window-minimized" | "window-restored"
	RecordID       string `json:"recordId,omitempty"`
	ActiveDownload bool   `json:"activeDownload,omitempty"`
	TrayAvailable  bool   `json:"trayAvailable,omitempty"`
}

// LifecycleEventStream 推送系统托盘菜单动作、关闭确认与通知点击定位事件。
var LifecycleEventStream = mygo.NewEvent[LifecycleEvent]("lifecycle")

// trayHandle 抽象底层托盘操作，便于单元测试注入。
type trayHandle interface {
	SetIcon(png []byte, template bool) error
	SetToolTip(tip string)
	Dark() bool
	OnClick(fn func()) func()
	OnAppearanceChange(fn func()) func()
	Destroy()
}

// notifierBackend 抽象底层系统通知能力，便于单元测试注入。
type notifierBackend interface {
	Supported() bool
	Show(id, title, body string) error
}

type mygoNotifier struct{}

func (mygoNotifier) Supported() bool {
	return mygo.NotificationsSupported()
}

func (mygoNotifier) Show(id, title, body string) error {
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:    id,
		Title: title,
		Body:  body,
	})
	return n.Show()
}

// windowController 抽象窗口可见性与焦点控制，便于单测注入生命周期状态机。
type windowController interface {
	IsVisible() bool
	IsMinimized() bool
	IsFocused() bool
	Show()
	Hide()
	Restore()
	Focus()
}

type mygoWindowController struct {
	w *mygo.Window
}

func (c mygoWindowController) IsVisible() bool   { return c.w != nil && c.w.IsVisible() }
func (c mygoWindowController) IsMinimized() bool { return c.w != nil && c.w.IsMinimized() }
func (c mygoWindowController) IsFocused() bool   { return c.w != nil && c.w.IsFocused() }
func (c mygoWindowController) Show() {
	if c.w != nil {
		c.w.Show()
	}
}
func (c mygoWindowController) Hide() {
	if c.w != nil {
		c.w.Hide()
	}
}
func (c mygoWindowController) Restore() {
	if c.w != nil {
		c.w.Restore()
	}
}
func (c mygoWindowController) Focus() {
	if c.w != nil {
		c.w.Focus()
	}
}

type taskCompletionSummary struct {
	TaskID       string
	Count        int
	LastRecordID string
	Title        string
	ImagesOnly   bool
}

func normalizeCloseBehavior(v string) string {
	switch strings.TrimSpace(strings.ToLower(v)) {
	case CloseBehaviorTray:
		return CloseBehaviorTray
	case CloseBehaviorQuit:
		return CloseBehaviorQuit
	default:
		return CloseBehaviorAsk
	}
}

func (s *DesktopService) initLifecycleDefaultsLocked() {
	if s.closeBehavior == "" {
		s.closeBehavior = CloseBehaviorAsk
	}
	if !s.lifecycleInited {
		s.downloadNotifications = true
		s.lifecycleInited = true
	}
}

func (s *DesktopService) winCtrl() windowController {
	s.lifecycleMu.Lock()
	ctrl := s.windowCtrl
	w := s.win
	s.lifecycleMu.Unlock()
	if ctrl != nil {
		return ctrl
	}
	if w != nil {
		return mygoWindowController{w: w}
	}
	return nil
}

func (s *DesktopService) notifier() notifierBackend {
	s.lifecycleMu.Lock()
	n := s.notifierImpl
	s.lifecycleMu.Unlock()
	if n != nil {
		return n
	}
	return mygoNotifier{}
}

func (s *DesktopService) quitApp() {
	s.lifecycleMu.Lock()
	fn := s.quitFunc
	s.lifecycleMu.Unlock()
	if fn != nil {
		fn()
		return
	}
	mygo.App.Quit()
}

func (s *DesktopService) focusApp() {
	s.lifecycleMu.Lock()
	fn := s.appFocusFunc
	s.lifecycleMu.Unlock()
	if fn != nil {
		fn()
		return
	}
	if mygo.App.IsReady() {
		mygo.App.Focus()
	}
}

func (s *DesktopService) emitLifecycle(ev LifecycleEvent) {
	s.lifecycleMu.Lock()
	hook := s.lifecycleEmitHook
	w := s.win
	s.lifecycleMu.Unlock()
	if hook != nil {
		hook(ev)
		return
	}
	if w != nil {
		LifecycleEventStream.Emit(w, ev)
	}
}

// RegisterAppLifecycleHooks 在 mygo.App.Run() 前注册应用级退出与通知点击钩子。
func (s *DesktopService) RegisterAppLifecycleHooks() {
	s.lifecycleMu.Lock()
	s.initLifecycleDefaultsLocked()
	s.lifecycleMu.Unlock()

	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		s.handleBeforeQuit(e != nil && e.SessionEnding)
	})
	mygo.App.OnQuitCanceled(func() {
		s.lifecycleMu.Lock()
		if !s.sessionEnding {
			s.allowQuit = false
		}
		s.lifecycleMu.Unlock()
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		s.revokeLocalViews("")
		s.destroyTray()
	})
	mygo.App.OnQuit(func() {
		s.destroyTray()
	})
	mygo.App.OnNotificationClick(func(id string) {
		s.handleNotificationClick(id)
	})
}

func (s *DesktopService) handleBeforeQuit(sessionEnding bool) {
	s.lifecycleMu.Lock()
	if sessionEnding {
		s.sessionEnding = true
	}
	alreadyAllowed := s.allowQuit
	s.allowQuit = true
	s.lifecycleMu.Unlock()

	// 系统关机/注销或外部终止信号：同步取消活跃下载并给短暂清理窗口，绝不弹窗阻塞关机。
	if sessionEnding || !alreadyAllowed {
		if s.hasActiveDownload() {
			s.stopDownloads()
			s.waitDownloadStopped(1500 * time.Millisecond)
		}
		s.destroyTray()
	}
}

func (s *DesktopService) markWindowSuspended(action string) {
	s.lifecycleMu.Lock()
	already := s.windowSuspended
	s.windowSuspended = true
	s.lifecycleMu.Unlock()
	if already {
		return
	}
	s.emitLifecycle(LifecycleEvent{Action: action})
}

func (s *DesktopService) markWindowRestored() {
	s.lifecycleMu.Lock()
	wasSuspended := s.windowSuspended
	s.windowSuspended = false
	s.lifecycleMu.Unlock()
	if !wasSuspended {
		return
	}
	s.emitLifecycle(LifecycleEvent{Action: "window-restored"})
}

func (s *DesktopService) setupWindowLifecycle(w *mygo.Window) {
	s.lifecycleMu.Lock()
	s.initLifecycleDefaultsLocked()
	offs := s.windowLifecycleOff
	s.windowLifecycleOff = nil
	s.windowSuspended = false
	s.lifecycleMu.Unlock()
	for _, off := range offs {
		if off != nil {
			off()
		}
	}
	if w == nil {
		return
	}
	offClose := w.OnClose(func(e *mygo.CloseEvent) {
		if s.handleWindowClose() {
			e.PreventDefault()
		}
	})
	offHide := w.OnHide(func() {
		s.markWindowSuspended("window-hidden")
	})
	offMinimize := w.OnMinimize(func() {
		s.markWindowSuspended("window-minimized")
	})
	offRestore := w.OnRestore(func() {
		s.markWindowRestored()
	})
	offShow := w.OnShow(func() {
		s.markWindowRestored()
	})
	s.lifecycleMu.Lock()
	s.windowLifecycleOff = []func(){offClose, offHide, offMinimize, offRestore, offShow}
	s.lifecycleMu.Unlock()
}

// InitTray 在 mygo.App.WhenReady 内创建原生系统托盘；创建失败时优雅降级并禁止隐藏主窗口。
func (s *DesktopService) InitTray() error {
	s.lifecycleMu.Lock()
	s.initLifecycleDefaultsLocked()
	factory := s.trayFactory
	s.lifecycleMu.Unlock()

	var (
		t   trayHandle
		err error
	)
	if factory != nil {
		t, err = factory()
	} else {
		menu := mygo.NewMenu([]*mygo.MenuItem{
			{
				ID:    "show",
				Label: "打开 " + AppDisplayName,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					s.ShowMainWindow()
				},
			},
			{
				ID:    "paste",
				Label: "粘贴链接",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					s.ShowMainWindow()
					s.emitLifecycle(LifecycleEvent{Action: "tray-paste"})
				},
			},
			{
				ID:    "downloads",
				Label: "我的下载",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					s.ShowMainWindow()
					s.emitLifecycle(LifecycleEvent{Action: "open-downloads"})
				},
			},
			{
				ID:    "open-dir",
				Label: "下载目录",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					go func() {
						_ = s.OpenDownloadDirectory(s.configuredDownloadDir())
					}()
				},
			},
			{
				ID:    "settings",
				Label: "设置",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					s.ShowMainWindow()
					s.emitLifecycle(LifecycleEvent{Action: "open-settings"})
				},
			},
			mygo.Separator(),
			{
				ID:    "quit",
				Label: "退出",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					go s.RequestQuit()
				},
			},
		})
		t, err = mygo.NewTray(mygo.TrayOptions{
			ID:      TrayID,
			Icon:    trayIconLightPNG,
			ToolTip: TrayTooltipIdle,
			Menu:    menu,
		})
	}
	if err != nil || t == nil {
		s.lifecycleMu.Lock()
		s.tray = nil
		s.trayAvailable = false
		s.lifecycleMu.Unlock()
		if err != nil {
			log.Printf("tray initialization failed, continuing without tray: %v", err)
		}
		return err
	}

	applyIcon := func() {
		icon := trayIconLightPNG
		if t.Dark() {
			icon = trayIconDarkPNG
		}
		_ = t.SetIcon(icon, false)
	}
	applyIcon()
	offClick := t.OnClick(func() {
		s.ShowMainWindow()
	})
	offAppear := t.OnAppearanceChange(func() {
		applyIcon()
	})

	s.lifecycleMu.Lock()
	s.tray = t
	s.trayAvailable = true
	s.trayOff = []func(){offClick, offAppear}
	s.lastTrayTooltip = TrayTooltipIdle
	s.lifecycleMu.Unlock()
	return nil
}

func (s *DesktopService) destroyTray() {
	s.lifecycleMu.Lock()
	t := s.tray
	offs := s.trayOff
	s.tray = nil
	s.trayOff = nil
	s.trayAvailable = false
	s.lifecycleMu.Unlock()
	for _, off := range offs {
		if off != nil {
			off()
		}
	}
	if t != nil {
		t.Destroy()
	}
}

func (s *DesktopService) configuredDownloadDir() string {
	s.lifecycleMu.Lock()
	dir := s.downloadDirPref
	s.lifecycleMu.Unlock()
	return dir
}

// GetLifecycleState 返回当前托盘可用性、通知能力及生命周期设置，供设置页与关闭逻辑使用。
func (s *DesktopService) GetLifecycleState() LifecycleState {
	s.lifecycleMu.Lock()
	s.initLifecycleDefaultsLocked()
	st := LifecycleState{
		TrayAvailable:         s.trayAvailable,
		CloseBehavior:         s.closeBehavior,
		DownloadNotifications: s.downloadNotifications,
	}
	s.lifecycleMu.Unlock()

	st.HasActiveDownload = s.hasActiveDownload()
	if s.notifierImpl != nil || mygo.App.IsReady() {
		st.NotificationsSupported = s.notifier().Supported()
	}
	return st
}

// SyncLifecyclePreferences 将前端持久化偏好同步到 Go 侧内存状态。
func (s *DesktopService) SyncLifecyclePreferences(prefs LifecyclePreferences) {
	s.lifecycleMu.Lock()
	s.initLifecycleDefaultsLocked()
	s.closeBehavior = normalizeCloseBehavior(prefs.CloseBehavior)
	s.downloadNotifications = prefs.DownloadNotifications
	s.downloadDirPref = strings.TrimSpace(prefs.DownloadDirectory)
	s.lifecycleMu.Unlock()
}

// SetViewContext 同步前端当前所在视图与抽屉状态，用于判断用户是否正停留在下载页。
func (s *DesktopService) SetViewContext(view string, drawerOpen bool) {
	s.lifecycleMu.Lock()
	s.viewingDownloads = strings.EqualFold(strings.TrimSpace(view), "downloads") || drawerOpen
	s.lifecycleMu.Unlock()
}

// ShowMainWindow 恢复隐藏或最小化的主窗口并置前聚焦，保持现有页面与任务状态不变。
func (s *DesktopService) ShowMainWindow() {
	ctrl := s.winCtrl()
	if ctrl == nil {
		return
	}
	if ctrl.IsMinimized() {
		ctrl.Restore()
	}
	ctrl.Show()
	ctrl.Focus()
	s.focusApp()
	s.markWindowRestored()
}

// HideToTray 将主窗口隐藏至系统托盘；若托盘不可用则拒绝隐藏并返回 false。
func (s *DesktopService) HideToTray() bool {
	s.lifecycleMu.Lock()
	avail := s.trayAvailable
	s.lifecycleMu.Unlock()
	if !avail {
		return false
	}
	ctrl := s.winCtrl()
	if ctrl == nil {
		return false
	}
	s.markWindowSuspended("window-hidden")
	ctrl.Hide()
	return true
}

// handleWindowClose 实现主窗口 OnClose 状态机，返回 true 表示阻止窗口销毁。
func (s *DesktopService) handleWindowClose() bool {
	s.lifecycleMu.Lock()
	s.initLifecycleDefaultsLocked()
	if s.sessionEnding || s.allowQuit {
		s.lifecycleMu.Unlock()
		return false
	}
	behavior := s.closeBehavior
	trayAvail := s.trayAvailable
	s.lifecycleMu.Unlock()

	if trayAvail {
		switch behavior {
		case CloseBehaviorTray:
			s.HideToTray()
			return true
		case CloseBehaviorAsk:
			s.ShowMainWindow()
			s.emitLifecycle(LifecycleEvent{
				Action:         "prompt-close",
				ActiveDownload: s.hasActiveDownload(),
				TrayAvailable:  true,
			})
			return true
		}
	}

	// behavior == "quit" 或托盘创建失败（严禁隐藏到无法恢复的状态）
	if s.hasActiveDownload() {
		s.ShowMainWindow()
		s.emitLifecycle(LifecycleEvent{
			Action:         "prompt-quit-downloading",
			ActiveDownload: true,
			TrayAvailable:  trayAvail,
		})
		return true
	}

	s.beginGracefulQuit()
	return true
}

// RequestQuit 由托盘「退出」或前端「退出应用」触发；有活跃下载时先弹出确认，否则安全退出。
func (s *DesktopService) RequestQuit() {
	s.lifecycleMu.Lock()
	trayAvail := s.trayAvailable
	s.lifecycleMu.Unlock()

	if s.hasActiveDownload() {
		s.ShowMainWindow()
		s.emitLifecycle(LifecycleEvent{
			Action:         "prompt-quit-downloading",
			ActiveDownload: true,
			TrayAvailable:  trayAvail,
		})
		return
	}
	s.beginGracefulQuit()
}

// ConfirmForceQuit 在用户明确确认退出活跃下载后取消任务、等待清理并退出应用。
func (s *DesktopService) ConfirmForceQuit() {
	go s.beginGracefulQuit()
}

func (s *DesktopService) beginGracefulQuit() {
	s.lifecycleMu.Lock()
	if s.quittingNow {
		s.lifecycleMu.Unlock()
		return
	}
	s.quittingNow = true
	s.lifecycleMu.Unlock()

	s.stopDownloads()
	s.waitDownloadStopped(5 * time.Second)

	s.lifecycleMu.Lock()
	s.allowQuit = true
	s.lifecycleMu.Unlock()

	s.destroyTray()
	s.quitApp()
}

func (s *DesktopService) hasActiveDownload() bool {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	for _, t := range s.downloadTasks {
		if t.done != nil || t.Task.Stage == "queued" {
			return true
		}
	}
	return false
}

func (s *DesktopService) waitDownloadStopped(timeout time.Duration) {
	s.downloadMu.Lock()
	var pending []chan struct{}
	for _, t := range s.downloadTasks {
		if t.done != nil {
			pending = append(pending, t.done)
		}
	}
	s.downloadMu.Unlock()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for _, done := range pending {
		select {
		case <-done:
		case <-timer.C:
			return
		}
	}
}

// 下载工作线程异步通知托盘，避免窗口关闭等待下载时发生主线程锁反转。
func (s *DesktopService) postDownloadTray(info ProgressInfo) {
	if s.win == nil {
		return
	}
	mygo.App.WhenReady(func() {
		s.downloadMu.Lock()
		active := s.downloadWorkersLocked()
		s.downloadMu.Unlock()
		if !active {
			s.resetTrayTooltip()
		} else {
			s.updateTrayDownloadProgress(info)
		}
	})
}

func formatTrayDownloadTooltip(info ProgressInfo) string {
	switch info.Stage {
	case "muxing", "remuxing":
		return AppDisplayName + " — 正在封装媒体"
	case "transcoding":
		return AppDisplayName + " — 正在转码音频"
	case "publishing":
		return AppDisplayName + " — 正在保存文件"
	case "cancelling":
		return AppDisplayName + " — 正在取消下载"
	case "video", "audio", "images":
		total := info.OverallTotal
		downloaded := info.OverallDownloaded
		if info.Stage == "images" || total <= 0 {
			total = info.Total
			downloaded = info.Downloaded
		}
		if total > 0 && downloaded >= 0 {
			pct := int(math.Floor(math.Min(1, math.Max(0, float64(downloaded)/float64(total))) * 100))
			if pct > 99 {
				pct = 99
			}
			return fmt.Sprintf("%s — 正在下载 (%d%%)", AppDisplayName, pct)
		}
		return AppDisplayName + " — 正在下载"
	case "starting":
		return AppDisplayName + " — 准备下载"
	default:
		return TrayTooltipIdle
	}
}

func (s *DesktopService) updateTrayDownloadProgress(info ProgressInfo) {
	tip := formatTrayDownloadTooltip(info)
	now := s.now()

	s.lifecycleMu.Lock()
	t := s.tray
	if t == nil {
		s.lifecycleMu.Unlock()
		return
	}
	// 相同文本不重复调用；高频百分比文本按 800ms 节流，阶段切换立即更新。
	stageChanged := info.Stage != s.lastTrayStage
	if tip == s.lastTrayTooltip {
		s.lifecycleMu.Unlock()
		return
	}
	if !stageChanged && !s.lastTrayTipAt.IsZero() && now.Sub(s.lastTrayTipAt) < 800*time.Millisecond {
		s.lifecycleMu.Unlock()
		return
	}
	s.lastTrayTooltip = tip
	s.lastTrayStage = info.Stage
	s.lastTrayTipAt = now
	s.lifecycleMu.Unlock()

	t.SetToolTip(tip)
}

func (s *DesktopService) resetTrayTooltip() {
	s.lifecycleMu.Lock()
	t := s.tray
	changed := s.lastTrayTooltip != TrayTooltipIdle
	s.lastTrayTooltip = TrayTooltipIdle
	s.lastTrayStage = ""
	s.lastTrayTipAt = time.Time{}
	s.lifecycleMu.Unlock()
	if t != nil && changed {
		t.SetToolTip(TrayTooltipIdle)
	}
}

func (s *DesktopService) recordTaskCompletion(taskID, recordID, title, kind string) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.taskSummaries == nil {
		s.taskSummaries = make(map[string]taskCompletionSummary)
	}
	summary := s.taskSummaries[taskID]
	summary.TaskID = taskID
	summary.Count++
	if summary.LastRecordID == "" || kind != "image" {
		summary.LastRecordID = recordID
	}
	if title != "" {
		summary.Title = title
	}
	summary.ImagesOnly = kind == "image" && (summary.Count == 1 || summary.ImagesOnly)
	s.taskSummaries[taskID] = summary
}

func (s *DesktopService) takeTaskCompletion(taskID string) taskCompletionSummary {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	summary := s.taskSummaries[taskID]
	delete(s.taskSummaries, taskID)
	return summary
}

func (s *DesktopService) shouldSendDownloadNotification() bool {
	s.lifecycleMu.Lock()
	s.initLifecycleDefaultsLocked()
	enabled := s.downloadNotifications
	viewingDownloads := s.viewingDownloads
	s.lifecycleMu.Unlock()
	if !enabled {
		return false
	}

	ctrl := s.winCtrl()
	if ctrl == nil {
		return true
	}
	// 仅在窗口隐藏、最小化、处于后台或用户未关注下载页时发送系统通知。
	if !ctrl.IsVisible() || ctrl.IsMinimized() || !ctrl.IsFocused() {
		return true
	}
	return !viewingDownloads
}

func (s *DesktopService) notifyTaskCompleted(summary taskCompletionSummary) {
	if summary.Count <= 0 {
		return
	}
	if !s.shouldSendDownloadNotification() {
		return
	}

	s.lifecycleMu.Lock()
	if s.notifiedTasks == nil {
		s.notifiedTasks = map[string]bool{}
	}
	if summary.TaskID != "" {
		if s.notifiedTasks[summary.TaskID] {
			s.lifecycleMu.Unlock()
			return
		}
		if len(s.notifiedTasks) >= 64 {
			clear(s.notifiedTasks)
		}
		s.notifiedTasks[summary.TaskID] = true
	}
	s.lifecycleMu.Unlock()

	notifier := s.notifier()
	if !notifier.Supported() {
		return
	}

	title := "下载完成"
	name := strings.TrimSpace(summary.Title)
	if name == "" {
		name = "媒体文件"
	}
	body := name
	if summary.ImagesOnly && summary.Count > 1 {
		body = fmt.Sprintf("%s（共 %d 张图片）", name, summary.Count)
	}
	id := notifyIDPrefix + summary.LastRecordID
	if summary.LastRecordID == "" {
		id = notifyIDPrefix + summary.TaskID
	}

	// 权限拒绝或平台不支持时静默降级，绝不影响下载成功状态。
	_ = notifier.Show(id, title, body)
}

func (s *DesktopService) handleNotificationClick(id string) {
	if !strings.HasPrefix(id, notifyIDPrefix) {
		return
	}
	recordID := strings.TrimPrefix(id, notifyIDPrefix)
	s.ShowMainWindow()
	s.emitLifecycle(LifecycleEvent{
		Action:   "open-download",
		RecordID: recordID,
	})
}
