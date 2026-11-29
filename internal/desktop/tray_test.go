package desktop

import (
	"bytes"
	"errors"
	"image/png"
	"testing"
	"time"
)

type fakeTray struct {
	dark         bool
	icons        [][]byte
	tooltips     []string
	destroyed    bool
	onClick      func()
	onAppearance func()
}

func (f *fakeTray) SetIcon(data []byte, _ bool) error {
	f.icons = append(f.icons, append([]byte(nil), data...))
	return nil
}
func (f *fakeTray) SetToolTip(tip string) { f.tooltips = append(f.tooltips, tip) }
func (f *fakeTray) Dark() bool            { return f.dark }
func (f *fakeTray) OnClick(fn func()) func() {
	f.onClick = fn
	return func() { f.onClick = nil }
}
func (f *fakeTray) OnAppearanceChange(fn func()) func() {
	f.onAppearance = fn
	return func() { f.onAppearance = nil }
}
func (f *fakeTray) Destroy() { f.destroyed = true }

type fakeWindow struct {
	visible   bool
	minimized bool
	focused   bool
	showCalls int
	hideCalls int
	restores  int
	focuses   int
}

func (w *fakeWindow) IsVisible() bool   { return w.visible }
func (w *fakeWindow) IsMinimized() bool { return w.minimized }
func (w *fakeWindow) IsFocused() bool   { return w.focused }
func (w *fakeWindow) Show()             { w.visible = true; w.showCalls++ }
func (w *fakeWindow) Hide()             { w.visible = false; w.hideCalls++ }
func (w *fakeWindow) Restore()          { w.minimized = false; w.restores++ }
func (w *fakeWindow) Focus()            { w.focused = true; w.focuses++ }

type fakeNotifier struct {
	supported bool
	err       error
	shown     []struct{ id, title, body string }
}

func (n *fakeNotifier) Supported() bool { return n.supported }
func (n *fakeNotifier) Show(id, title, body string) error {
	n.shown = append(n.shown, struct{ id, title, body string }{id, title, body})
	return n.err
}

func TestEmbeddedTrayPNGIconsValid(t *testing.T) {
	for name, data := range map[string][]byte{"light": trayIconLightPNG, "dark": trayIconDarkPNG} {
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("tray %s PNG decode failed: %v", name, err)
		}
		if cfg.Width != 64 || cfg.Height != 64 {
			t.Fatalf("tray %s PNG size = %dx%d, want 64x64", name, cfg.Width, cfg.Height)
		}
	}
}

func TestTrayInitAndAppearanceSwitch(t *testing.T) {
	ft := &fakeTray{dark: false}
	win := &fakeWindow{visible: false, minimized: true}
	var appFocused int
	svc := &DesktopService{
		trayFactory:  func() (trayHandle, error) { return ft, nil },
		windowCtrl:   win,
		appFocusFunc: func() { appFocused++ },
	}
	if err := svc.InitTray(); err != nil {
		t.Fatalf("InitTray failed: %v", err)
	}
	if !svc.GetLifecycleState().TrayAvailable {
		t.Fatalf("expected TrayAvailable=true")
	}
	if len(ft.icons) != 1 || !bytes.Equal(ft.icons[0], trayIconLightPNG) {
		t.Fatalf("expected initial light tray icon")
	}
	// 任务栏切换深色时自动切换为深色适配图标
	ft.dark = true
	ft.onAppearance()
	if len(ft.icons) != 2 || !bytes.Equal(ft.icons[1], trayIconDarkPNG) {
		t.Fatalf("expected dark tray icon after appearance change")
	}
	// 左键点击托盘恢复并聚焦主窗口
	ft.onClick()
	if !win.visible || win.minimized || !win.focused || appFocused != 1 {
		t.Fatalf("expected tray click to restore & focus window: win=%+v appFocused=%d", win, appFocused)
	}
}

func TestTrayFailureForbidsHidingWindow(t *testing.T) {
	win := &fakeWindow{visible: true, focused: true}
	quitCalled := 0
	svc := &DesktopService{
		trayFactory:  func() (trayHandle, error) { return nil, errors.New("shell tray failed") },
		windowCtrl:   win,
		quitFunc:     func() { quitCalled++ },
		appFocusFunc: func() {},
	}
	if err := svc.InitTray(); err == nil {
		t.Fatalf("expected tray init error")
	}
	svc.SyncLifecyclePreferences(LifecyclePreferences{CloseBehavior: CloseBehaviorTray})
	if svc.HideToTray() {
		t.Fatalf("HideToTray must return false when tray is unavailable")
	}
	if !win.visible {
		t.Fatalf("window must never be hidden when tray is unavailable")
	}
	// 关闭主窗口时应直接走退出流程，而非隐藏
	svc.handleWindowClose()
	if quitCalled != 1 {
		t.Fatalf("expected quit when tray is unavailable, quitCalled=%d", quitCalled)
	}
}

func TestWindowCloseAndQuitLifecycleStateMachine(t *testing.T) {
	t.Run("hide_to_tray_keeps_webview_alive", func(t *testing.T) {
		ft := &fakeTray{}
		win := &fakeWindow{visible: true, focused: true}
		var events []LifecycleEvent
		svc := &DesktopService{
			trayFactory:       func() (trayHandle, error) { return ft, nil },
			windowCtrl:        win,
			appFocusFunc:      func() {},
			lifecycleEmitHook: func(ev LifecycleEvent) { events = append(events, ev) },
		}
		_ = svc.InitTray()
		svc.SyncLifecyclePreferences(LifecyclePreferences{CloseBehavior: CloseBehaviorTray})

		prevent := svc.handleWindowClose()
		if !prevent || win.visible {
			t.Fatalf("expected prevented close & hidden window, prevent=%v visible=%v", prevent, win.visible)
		}
		if len(events) != 1 || events[0].Action != "window-hidden" {
			t.Fatalf("expected window-hidden event, got %+v", events)
		}
	})

	t.Run("ask_behavior_emits_prompt_close", func(t *testing.T) {
		ft := &fakeTray{}
		win := &fakeWindow{visible: true}
		var events []LifecycleEvent
		svc := &DesktopService{
			trayFactory:       func() (trayHandle, error) { return ft, nil },
			windowCtrl:        win,
			appFocusFunc:      func() {},
			lifecycleEmitHook: func(ev LifecycleEvent) { events = append(events, ev) },
		}
		_ = svc.InitTray()

		prevent := svc.handleWindowClose()
		if !prevent || len(events) != 1 || events[0].Action != "prompt-close" {
			t.Fatalf("expected prompt-close event, prevent=%v events=%+v", prevent, events)
		}
	})

	t.Run("active_download_quit_prompts_and_force_quit_cancels_and_cleans_up", func(t *testing.T) {
		ft := &fakeTray{}
		win := &fakeWindow{visible: false}
		var events []LifecycleEvent
		doneCh := make(chan struct{})
		cancelled := false
		quitCalled := make(chan struct{}, 1)

		svc := &DesktopService{
			trayFactory:       func() (trayHandle, error) { return ft, nil },
			windowCtrl:        win,
			appFocusFunc:      func() {},
			lifecycleEmitHook: func(ev LifecycleEvent) { events = append(events, ev) },
			quitFunc:          func() { quitCalled <- struct{}{} },
			activeDownload:    true,
			downloadDone:      doneCh,
			cancelDownload: func() {
				cancelled = true
				close(doneCh)
			},
		}
		_ = svc.InitTray()

		// 主动退出时有活跃下载：恢复窗口并提示确认，不直接退出
		svc.RequestQuit()
		if !win.visible || len(events) != 1 || events[0].Action != "prompt-quit-downloading" {
			t.Fatalf("expected restore + prompt-quit-downloading, visible=%v events=%+v", win.visible, events)
		}

		// 确认强制退出：取消下载、等待清理、销毁托盘、允许 OnClose 放行并退出
		svc.ConfirmForceQuit()
		select {
		case <-quitCalled:
		case <-time.After(2 * time.Second):
			t.Fatal("ConfirmForceQuit timed out")
		}
		if !cancelled || !ft.destroyed {
			t.Fatalf("expected cancelled=%v and tray destroyed=%v", cancelled, ft.destroyed)
		}
		// App.Quit 再次触发 OnClose 时不得再次拦截！
		if svc.handleWindowClose() {
			t.Fatalf("OnClose must NOT intercept after allowQuit=true")
		}
	})

	t.Run("session_ending_bypasses_close_interception", func(t *testing.T) {
		ft := &fakeTray{}
		win := &fakeWindow{visible: true}
		svc := &DesktopService{
			trayFactory:  func() (trayHandle, error) { return ft, nil },
			windowCtrl:   win,
			appFocusFunc: func() {},
		}
		_ = svc.InitTray()
		svc.SyncLifecyclePreferences(LifecyclePreferences{CloseBehavior: CloseBehaviorTray})

		svc.handleBeforeQuit(true)
		if !ft.destroyed {
			t.Fatalf("expected tray destroyed on session ending")
		}
		if svc.handleWindowClose() {
			t.Fatalf("OnClose must NOT intercept during OS session ending")
		}
	})
}

func TestTrayTooltipThrottlingAndReset(t *testing.T) {
	ft := &fakeTray{}
	now := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
	svc := &DesktopService{
		trayFactory: func() (trayHandle, error) { return ft, nil },
		snapshotNow: func() time.Time { return now },
	}
	_ = svc.InitTray()

	svc.updateTrayDownloadProgress(ProgressInfo{Stage: "video", OverallDownloaded: 20, OverallTotal: 100})
	// 200ms 内高频刷新同一阶段被节流
	now = now.Add(200 * time.Millisecond)
	svc.updateTrayDownloadProgress(ProgressInfo{Stage: "video", OverallDownloaded: 35, OverallTotal: 100})
	// 超过 800ms 后允许更新
	now = now.Add(900 * time.Millisecond)
	svc.updateTrayDownloadProgress(ProgressInfo{Stage: "video", OverallDownloaded: 60, OverallTotal: 100})
	// 切换阶段立即更新
	svc.updateTrayDownloadProgress(ProgressInfo{Stage: "muxing"})
	// 任务结束立即恢复空闲文案
	svc.resetTrayTooltip()

	want := []string{
		"MFetch — 正在下载 (20%)",
		"MFetch — 正在下载 (60%)",
		"MFetch — 正在封装媒体",
		"MFetch",
	}
	if len(ft.tooltips) != len(want) {
		t.Fatalf("tooltips=%v, want=%v", ft.tooltips, want)
	}
	for i := range want {
		if ft.tooltips[i] != want[i] {
			t.Fatalf("tooltip[%d]=%q, want=%q", i, ft.tooltips[i], want[i])
		}
	}
}

func TestDownloadCompletionNotifications(t *testing.T) {
	t.Run("suppressed_when_focused_and_viewing_downloads", func(t *testing.T) {
		n := &fakeNotifier{supported: true}
		win := &fakeWindow{visible: true, focused: true}
		svc := &DesktopService{notifierImpl: n, windowCtrl: win}
		svc.SetViewContext("downloads", false)

		svc.resetTaskCompletion("t1")
		svc.recordTaskCompletion("t1", "t1-media", "Demo Video", "video")
		svc.notifyTaskCompleted(svc.takeTaskCompletion("t1"))
		if len(n.shown) != 0 {
			t.Fatalf("expected no notification when focused on downloads view, got %+v", n.shown)
		}
	})

	t.Run("sent_once_for_multi_image_when_hidden_and_click_navigates", func(t *testing.T) {
		n := &fakeNotifier{supported: true}
		win := &fakeWindow{visible: false, focused: false}
		var events []LifecycleEvent
		svc := &DesktopService{
			notifierImpl:      n,
			windowCtrl:        win,
			appFocusFunc:      func() {},
			lifecycleEmitHook: func(ev LifecycleEvent) { events = append(events, ev) },
		}

		svc.resetTaskCompletion("t2")
		svc.recordTaskCompletion("t2", "t2-1", "LOFTER 图集", "image")
		svc.recordTaskCompletion("t2", "t2-2", "LOFTER 图集", "image")
		svc.recordTaskCompletion("t2", "t2-3", "LOFTER 图集", "image")
		summary := svc.takeTaskCompletion("t2")
		svc.notifyTaskCompleted(summary)
		// 重复调用同一 taskID 必须去重
		svc.notifyTaskCompleted(summary)

		if len(n.shown) != 1 {
			t.Fatalf("expected exactly 1 summary notification for 3 images, got %d", len(n.shown))
		}
		if n.shown[0].id != "download:t2-1" || n.shown[0].body != "LOFTER 图集（共 3 张图片）" {
			t.Fatalf("unexpected notification payload: %+v", n.shown[0])
		}

		// 点击通知恢复主窗口并定位到对应下载记录
		svc.handleNotificationClick(n.shown[0].id)
		if !win.visible || !win.focused || len(events) != 1 || events[0].Action != "open-download" || events[0].RecordID != "t2-1" {
			t.Fatalf("unexpected notification click result: win=%+v events=%+v", win, events)
		}
	})

	t.Run("disabled_or_denied_degrades_silently", func(t *testing.T) {
		n := &fakeNotifier{supported: true, err: errors.New("denied")}
		win := &fakeWindow{visible: false}
		svc := &DesktopService{notifierImpl: n, windowCtrl: win}
		svc.SyncLifecyclePreferences(LifecyclePreferences{DownloadNotifications: false})
		svc.notifyTaskCompleted(taskCompletionSummary{TaskID: "t3", Count: 1, LastRecordID: "t3-media", Title: "Clip"})
		if len(n.shown) != 0 {
			t.Fatalf("expected no notification when setting disabled")
		}

		svc.SyncLifecyclePreferences(LifecyclePreferences{DownloadNotifications: true})
		svc.notifyTaskCompleted(taskCompletionSummary{TaskID: "t4", Count: 1, LastRecordID: "t4-media", Title: "Clip"})
		if len(n.shown) != 1 {
			t.Fatalf("expected silent best-effort call even when OS denies notification")
		}
	})
}

func TestWindowSuspendAndRestoreLifecycleEvents(t *testing.T) {
	ft := &fakeTray{}
	win := &fakeWindow{visible: true, focused: true}
	var events []LifecycleEvent
	svc := &DesktopService{
		trayFactory:       func() (trayHandle, error) { return ft, nil },
		windowCtrl:        win,
		appFocusFunc:      func() {},
		lifecycleEmitHook: func(ev LifecycleEvent) { events = append(events, ev) },
	}
	_ = svc.InitTray()

	// 普通可见状态调用 ShowMainWindow 不得误发 window-restored
	svc.ShowMainWindow()
	if len(events) != 0 {
		t.Fatalf("expected no restore event when window was not suspended, got %+v", events)
	}

	// 隐藏至托盘仅发送一次 window-hidden（重复 OnHide 回调去重）
	if !svc.HideToTray() {
		t.Fatalf("expected HideToTray to succeed")
	}
	svc.markWindowSuspended("window-hidden")
	if len(events) != 1 || events[0].Action != "window-hidden" {
		t.Fatalf("expected single window-hidden event, got %+v", events)
	}

	// 从托盘恢复仅发送一次 window-restored（重复 OnShow 回调去重）
	svc.ShowMainWindow()
	svc.markWindowRestored()
	if len(events) != 2 || events[1].Action != "window-restored" {
		t.Fatalf("expected single window-restored event after tray restore, got %+v", events)
	}

	// 最小化与恢复成对触发 window-minimized / window-restored
	svc.markWindowSuspended("window-minimized")
	svc.markWindowRestored()
	if len(events) != 4 || events[2].Action != "window-minimized" || events[3].Action != "window-restored" {
		t.Fatalf("expected minimize/restore pair, got %+v", events)
	}
}
