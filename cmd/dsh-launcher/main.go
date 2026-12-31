//go:build windows

package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"dsh-go-launcher/internal/config"
	"dsh-go-launcher/internal/health"
	"dsh-go-launcher/internal/platform"
	"dsh-go-launcher/internal/update"
	"dsh-go-launcher/internal/wsl"

	"github.com/egoist/mygo"
)

var (
	//go:embed assets/window.png
	windowIcon []byte

	//go:embed assets/tray.png
	trayIcon []byte
)

const (
	windowTitle       = "DeepSeek Harness"
	dialogTitle       = "DSH Launcher"
	trayTooltip       = "DeepSeek Harness Launcher"
	startingTooltip   = "DeepSeek Harness Launcher — 正在启动 DSH 服务…"
	restartingTitle   = "正在重启 DSH 服务…"
	restartingTooltip = "DeepSeek Harness Launcher — 正在重启 DSH 服务…"
	checkingTitle     = "正在检查 DSH 更新…"
	checkingTooltip   = "DeepSeek Harness Launcher — 正在检查 DSH 更新…"
	updatingTitle     = "正在更新 DSH…"
	updatingTooltip   = "DeepSeek Harness Launcher — 正在更新 DSH…"

	// trayID names the tray icon from one launch to the next, and stateKey
	// where mygo remembers the window's position, size and state
	// (WindowOptions.StateKey), in window-state.json next to the log.
	trayID   = "main"
	stateKey = "main"

	// pageStartTimeout is how long a created window may show no sign of
	// life from its page before the launcher reports WebView2 as broken.
	pageStartTimeout = 30 * time.Second

	// maxListedVersions caps what the dialog of a check lists; the tray
	// menu still offers every newer version.
	maxListedVersions = 10
)

// app holds what the tray actions and the startup goroutine share. Every
// method may run from any goroutine: mygo forwards its own calls to the main
// thread, and the fields under mu are guarded.
type app struct {
	cfg    config.Config
	logger *platform.Logger

	mu          sync.Mutex // guards the fields below it
	tray        *mygo.Tray
	noTray      bool         // the tray could not be made: closing the window must close it
	win         *mygo.Window // nil until the service is up, and once the window closed
	items       trayItems
	menuItems   []*mygo.MenuItem // the items a window enables once it exists
	updates     []string         // newer DSH versions offered in the tray, newest first
	entryURL    string           // the token-bearing URL; it never reaches the log or config.json
	pageTitle   string           // what the page last asked the caption to say
	statusTitle string           // non-empty while a tray action overrides the caption
	dshVersion  string           // the version of the DSH installed in WSL, shown in the caption
	dark        bool             // the scheme the page resolved
	schemeKnown bool             // the page reported its scheme; OS theme changes must not win

	serviceOp sync.Mutex // held while a tray service operation runs
}

// trayItems are the tray menu's own items. They are kept, and reused every
// time the menu is built again with the versions a check found, because
// their state (enabled, shown) lives in them.
type trayItems struct {
	show, recheck, restart, check, log, exit *mygo.MenuItem
}

func (a *app) window() *mygo.Window {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.win
}

func (a *app) setWindow(w *mygo.Window) {
	a.mu.Lock()
	a.win = w
	a.mu.Unlock()
}

// setEntryURL replaces the entry point. A service restart invalidates the
// launch token captured before, so later re-navigations that pass no URL
// need the fresh one.
func (a *app) setEntryURL(u string) {
	a.mu.Lock()
	a.entryURL = u
	a.mu.Unlock()
}

func (a *app) currentEntryURL() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.entryURL
}

// showWindow brings the window to the front, from the tray or a second
// launch. It does nothing while the service is still starting.
func (a *app) showWindow() {
	if w := a.window(); w != nil {
		if w.IsMinimized() {
			w.Restore()
		}
		// Before it draws again, undo the memory target the hide to the
		// tray set (OnShow restores it for the other paths too).
		if p := w.Page(); p != nil {
			p.SetMemoryTarget(mygo.MemoryNormal)
		}
		w.Show()
	}
}

// navigate loads url, or the entry point when url is empty, in the window.
func (a *app) navigate(url string) {
	if url == "" {
		url = a.currentEntryURL()
	}
	if w := a.window(); w != nil && url != "" {
		if err := w.Page().LoadURL(url); err != nil {
			// The error may name the URL, so only its type is logged.
			a.logger.Warnf("navigate: %T", err)
		}
	}
}

// setStatus overrides the window caption and the tray tooltip while a slow
// tray action runs, and returns what restores them. The page re-applies its
// own document title on the next navigation, so a title it reports while a
// status is set is kept for later, not shown.
func (a *app) setStatus(title, tooltip string) func() {
	a.mu.Lock()
	a.statusTitle = title
	a.mu.Unlock()
	if w := a.window(); w != nil {
		w.SetTitle(title)
	}
	a.setToolTip(tooltip)
	return func() {
		a.mu.Lock()
		a.statusTitle = ""
		a.mu.Unlock()
		if w := a.window(); w != nil {
			w.SetTitle(a.pageCaption())
		}
		a.setToolTip(trayTooltip)
	}
}

// pageCaption is what the window caption shows while no tray action
// overrides it: the page's own title with the version of the DSH installed
// in WSL after it.
func (a *app) pageCaption() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dshVersion == "" {
		return a.pageTitle
	}
	return a.pageTitle + " " + a.dshVersion
}

// refreshVersion reads the version of the DSH installed in WSL and shows it
// in the window caption. A version that cannot be read leaves the caption
// as the page's own title.
func (a *app) refreshVersion(ctx context.Context) {
	version, err := wsl.InstalledDSHVersion(ctx, a.cfg.WSLDistro)
	if err != nil {
		a.logger.Warnf("dsh version: %v", err)
		return
	}
	a.logger.Printf("dsh version: %s", version)
	a.mu.Lock()
	a.dshVersion = "v" + strings.TrimPrefix(version, "v")
	status := a.statusTitle
	a.mu.Unlock()
	if status != "" {
		return // a tray action owns the caption; its restore shows the version
	}
	if w := a.window(); w != nil {
		w.SetTitle(a.pageCaption())
	}
}

func (a *app) setToolTip(tip string) {
	a.mu.Lock()
	tray := a.tray
	a.mu.Unlock()
	if tray != nil {
		tray.SetToolTip(tip)
	}
}

// showError shows an error dialog and blocks until it is dismissed, so tray
// actions, whose thread must stay free, call it on a goroutine. The first
// line of message becomes the caption, the rest the detail.
func (a *app) showError(message string) {
	caption, detail := platform.SplitMessage(message)
	_, _ = mygo.Dialog.Message(mygo.MessageOptions{
		Type:    mygo.MessageError,
		Title:   dialogTitle,
		Message: caption,
		Detail:  detail,
	})
}

// showInfo shows an informational dialog and blocks until it is dismissed.
func (a *app) showInfo(message, detail string) {
	_, _ = mygo.Dialog.Message(mygo.MessageOptions{
		Type:    mygo.MessageInfo,
		Title:   dialogTitle,
		Message: message,
		Detail:  detail,
	})
}

// reportPageScheme pins the app's appearance to the scheme the page
// resolved, remembers it for the next launch, and repaints the frame once
// more through the older DWM attribute, which Windows 10 builds before 2004
// answer where mygo's own does not.
func (a *app) reportPageScheme(dark bool) {
	a.mu.Lock()
	a.schemeKnown, a.dark = true, dark
	a.mu.Unlock()
	mygo.Theme.SetSource(themeSource(dark))
	if err := platform.SaveTitleBarTheme(dark); err != nil {
		a.logger.Debugf("save title bar theme: %v", err)
	}
	a.applyTitleBarTheme(dark)
}

func themeSource(dark bool) mygo.ThemeSource {
	if dark {
		return mygo.ThemeDark
	}
	return mygo.ThemeLight
}

// applyTitleBarTheme paints the frame on the UI thread, which owns the
// window's handle.
func (a *app) applyTitleBarTheme(dark bool) {
	mygo.RunOnMain(func() {
		if w := a.window(); w != nil {
			platform.SetTitleBarDark(w.NativeHandle(), dark)
		}
	})
}

func main() {
	cfg, cfgPath, err := config.Load()
	if err != nil {
		platform.MessageBox(dialogTitle, "读取配置失败: "+err.Error())
		os.Exit(1)
	}
	logger, err := platform.NewLogger(cfg.LogLevel)
	if err != nil {
		platform.MessageBox(dialogTitle, "初始化日志失败: "+err.Error())
		os.Exit(1)
	}
	defer logger.Close()
	logger.Printf("DSH Launcher starting; config=%s", cfgPath)
	// mygo reports what goes wrong under it (WebView2, the notification area)
	// through the standard logger, and a GUI process has no console.
	log.SetPrefix("[mygo] ")
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.SetOutput(logger)

	a := &app{cfg: cfg, logger: logger, entryURL: cfg.URL, pageTitle: windowTitle}

	// The same name as earlier versions keeps the app's folder under
	// %APPDATA% (the log, the window state), the Run entry and the tray's
	// identity.
	mygo.App.SetName(platform.AppName)

	if !mygo.App.RequestSingleInstanceLock() {
		// A second launch brings the running instance to the front instead.
		logger.Printf("another instance is running; handing over")
		return
	}
	if !mygo.WebViewAvailable() {
		platform.MessageBox(dialogTitle, "未检测到 Microsoft Edge WebView2 Runtime。\n\n请安装 WebView2 Evergreen Runtime 后重试。\n\n日志: "+platform.LogPath())
		os.Exit(4)
	}
	adoptLegacyWebView2Profile(logger)

	// The windows carry their own menu bar, hidden until Alt is pressed;
	// without this call a default application menu would be installed too.
	mygo.App.SetMenu(nil)

	// The scheme the page resolved last time pins the appearance before
	// any window exists, so the frame and the page agree from the first
	// frame; the page reports its own as soon as it has resolved it.
	if cfg.SyncTitleBarTheme {
		if dark, ok := platform.LoadTitleBarTheme(); ok {
			a.mu.Lock()
			a.schemeKnown, a.dark = true, dark
			a.mu.Unlock()
			mygo.Theme.SetSource(themeSource(dark))
		}
	}

	mygo.App.OnSecondInstance(func(args []string, workingDir string) { a.showWindow() })
	mygo.App.WhenReady(a.start)
	if err := mygo.App.Run(); err != nil {
		logger.Errorf("mygo: %v", err)
		platform.MessageBox(dialogTitle, "运行失败: "+err.Error())
	}
	logger.Printf("DSH Launcher exiting")
}

// adoptLegacyWebView2Profile moves the WebView2 profile from where earlier
// versions kept it, %APPDATA%\DSHLauncher\WebView2, to where mygo keeps it,
// %LOCALAPPDATA%\DSHLauncher\WebView2, so the DSH login cookie and the
// page's site data survive the upgrade. It runs before the first window
// creates the WebView2 environment, and once: a profile another launcher is
// running on (its files are locked), or one on another volume, stays where
// it is, and this launcher starts a fresh one, which the launch token signs
// in anyway.
func adoptLegacyWebView2Profile(logger *platform.Logger) {
	roaming, err := os.UserConfigDir()
	if err != nil {
		return
	}
	local := os.Getenv("LOCALAPPDATA")
	if local == "" || filepath.Clean(local) == filepath.Clean(roaming) {
		return
	}
	legacy := filepath.Join(roaming, platform.AppName, "WebView2")
	current := filepath.Join(local, platform.AppName, "WebView2")
	if _, err := os.Stat(current); err == nil {
		return // already moved, or made by a launch before this one
	}
	if _, err := os.Stat(legacy); err != nil {
		return // never had one
	}
	if err := os.MkdirAll(filepath.Dir(current), 0700); err != nil {
		logger.Warnf("WebView2 profile: %v", err)
		return
	}
	if err := os.Rename(legacy, current); err != nil {
		logger.Printf("WebView2 profile left at %s: %v", legacy, err)
		return
	}
	logger.Printf("WebView2 profile moved to %s", current)
}

// start runs on the main thread once the app is ready. The tray is there
// from the first moment, while the service takes its time on a goroutine:
// earlier versions showed nothing until DSH answered, for as long as two
// minutes on a cold WSL.
func (a *app) start() {
	if err := platform.SetAutoStart(a.cfg.StartWithWindows); err != nil && a.cfg.StartWithWindows {
		a.logger.Printf("enable autostart failed: %v", err)
	}
	a.setupTray()
	go a.bootstrap()
}

func (a *app) setupTray() {
	items := trayItems{
		show:    &mygo.MenuItem{ID: "show", Label: "Show DSH", ToolTip: "Show the DSH window", Disabled: true},
		recheck: &mygo.MenuItem{ID: "recheck", Label: "Recheck Service", ToolTip: "Reopen the DSH page to check the service status", Disabled: true},
		restart: &mygo.MenuItem{ID: "restart", Label: "Restart DSH Service", ToolTip: "Restart the DSH service in WSL and reload the page", Disabled: true},
		check:   &mygo.MenuItem{ID: "check", Label: "Check for Updates", ToolTip: "Look for a newer DSH release on GitHub"},
		log:     &mygo.MenuItem{ID: "log", Label: "Open Log", ToolTip: "Show the launcher log in Explorer"},
		exit:    &mygo.MenuItem{ID: "exit", Label: "Exit", ToolTip: "Quit the launcher"},
	}
	items.show.Click = func(*mygo.MenuItem, *mygo.Window) { a.showWindow() }
	items.recheck.Click = func(*mygo.MenuItem, *mygo.Window) { a.runServiceOp("recheck", a.recheckService) }
	items.restart.Click = func(*mygo.MenuItem, *mygo.Window) { a.runServiceOp("restart", a.restartService) }
	items.check.Click = func(*mygo.MenuItem, *mygo.Window) { a.runServiceOp("update-check", a.checkUpdates) }
	items.log.Click = func(*mygo.MenuItem, *mygo.Window) {
		go func() {
			if err := mygo.Shell.RevealItem(platform.LogPath()); err != nil {
				a.logger.Warnf("reveal log: %v", err)
			}
		}()
	}
	items.exit.Click = func(*mygo.MenuItem, *mygo.Window) {
		a.logger.Printf("tray requested exit")
		mygo.App.Quit()
	}
	a.mu.Lock()
	a.items = items
	a.menuItems = []*mygo.MenuItem{items.show, items.recheck, items.restart}
	a.mu.Unlock()

	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      trayID,
		Icon:    trayIcon,
		ToolTip: startingTooltip,
		Menu:    a.trayMenu(),
	})
	if err != nil {
		// Without a tray icon the window is the only way out: closing it
		// must close it, not hide it.
		a.logger.Errorf("tray icon: %v", err)
		a.mu.Lock()
		a.noTray = true
		a.mu.Unlock()
		return
	}
	// A left click shows the window; the menu stays on the right click.
	tray.OnClick(a.showWindow)
	a.mu.Lock()
	a.tray = tray
	a.mu.Unlock()
}

// trayMenu builds the tray menu from the launcher's own items and the newer
// DSH versions a check found, which are installed with npm from a submenu.
func (a *app) trayMenu() *mygo.Menu {
	a.mu.Lock()
	items, versions := a.items, a.updates
	a.mu.Unlock()

	menu := []*mygo.MenuItem{items.show, items.recheck, items.restart, mygo.Separator(), items.check}
	if len(versions) > 0 {
		sub := make([]*mygo.MenuItem, 0, len(versions))
		for _, v := range versions {
			sub = append(sub, &mygo.MenuItem{
				ID:      "install-" + v,
				Label:   v,
				ToolTip: "npm install -g " + wsl.DSHPackage + "@" + v,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					a.runServiceOp("update-install", func(ctx context.Context) { a.installUpdate(ctx, v) })
				},
			})
		}
		menu = append(menu, &mygo.MenuItem{
			ID:      "install",
			Label:   "Install Update",
			ToolTip: "Install a newer DSH version in WSL with npm",
			Submenu: sub,
		})
	}
	menu = append(menu, mygo.Separator(), items.log, mygo.Separator(), items.exit)
	return mygo.NewMenu(menu)
}

// setUpdates offers versions in the tray menu, newest first; none removes
// the submenu again.
func (a *app) setUpdates(versions []string) {
	a.mu.Lock()
	a.updates = versions
	tray := a.tray
	a.mu.Unlock()
	if tray != nil {
		tray.SetMenu(a.trayMenu())
	}
}

// bootstrap starts the DSH service, waits for its web UI and opens the
// window on the launch URL. It runs off the main thread, which keeps
// answering the tray meanwhile.
func (a *app) bootstrap() {
	cfg := a.cfg
	if err := wsl.StartService(context.Background(), cfg.WSLDistro, cfg.ServiceName); err != nil {
		a.logger.Printf("start WSL service failed: %v", err)
		a.showError("启动 WSL 中的 DSH 服务失败。\n\n" + err.Error() + "\n\n日志: " + platform.LogPath())
		mygo.App.Exit(2)
		return
	}

	timeout := time.Duration(cfg.StartupTimeoutSeconds) * time.Second
	poll := time.Duration(cfg.PollIntervalMS) * time.Millisecond
	waitCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	a.logger.Printf("waiting for %s", cfg.URL)
	if err := health.WaitReady(waitCtx, cfg.URL, poll); err != nil {
		a.logger.Printf("DSH health check failed: %v", err)
		a.showError(fmt.Sprintf("DSH Web 在 %s 内未就绪。\n\n%s\n\n查看日志: %s", timeout, err, platform.LogPath()))
		mygo.App.Exit(3)
		return
	}
	a.logger.Printf("DSH is ready: %s", cfg.URL)

	// DSH exchanges this token for a signed browser cookie on the first
	// navigation, so the user does not have to paste it. The URL stays in
	// memory only: it never reaches config.json or the log.
	entryURL := cfg.URL
	if tokenURL, err := wsl.FetchLaunchURL(context.Background(), cfg.WSLDistro, cfg.ServiceName); err != nil {
		a.logger.Warnf("could not obtain launch token URL; opening the plain URL: %v", err)
	} else {
		entryURL = tokenURL
		if u, e := url.Parse(tokenURL); e == nil {
			a.logger.Printf("obtained launch URL (token redacted): %s://%s", u.Scheme, u.Host)
		}
	}
	a.setEntryURL(entryURL)

	// The caption names the version serving the page. Reading it can fail
	// (npm missing, a slow WSL) and must not hold the window back.
	go func() {
		versionCtx, cancelVersion := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancelVersion()
		a.refreshVersion(versionCtx)
	}()

	// On the main thread, in one turn: the listeners must be in place
	// before the page can report anything.
	mygo.RunOnMain(func() { a.openWindow(entryURL) })
}

// openWindow creates the main window on the entry URL and wires the tray to
// it. Main thread only.
func (a *app) openWindow(entryURL string) {
	cfg := a.cfg
	devtools := mygo.DevToolsDisabled
	if cfg.Debug {
		devtools = mygo.DevToolsEnabled
	}
	opts := mygo.WindowOptions{
		Title:  a.pageCaption(),
		URL:    entryURL,
		Width:  cfg.Window.Width,
		Height: cfg.Window.Height,
		// Shown once the page is ready, so no blank window shows first.
		Hidden: true,
		// A menu bar hidden until Alt is pressed, whose shortcuts (reload,
		// zoom, print) work all along, as WebView2's own keys did before.
		AutoHideMenuBar: true,
		Page: mygo.PageOptions{
			DevTools: devtools,
			// The interactions WebView2 enables by default, which mygo
			// turns off for an app's own pages: the user's zoom, a
			// touchpad's pinch and its swipe through the history.
			ZoomControl:     true,
			PinchZoom:       true,
			SwipeNavigation: true,
		},
	}
	// Only the DSH origin is the launcher's own; the permission handler
	// below decides what it may use.
	if u, err := url.Parse(cfg.URL); err == nil && u.Host != "" {
		opts.Page.TrustedOrigins = []string{u.Scheme + "://" + u.Host}
	} else {
		a.logger.Warnf("config url %q does not name an origin", cfg.URL)
	}
	if cfg.Window.Remember {
		// mygo restores what it saved under the key, as long as it is on a
		// connected display; the position an earlier version wrote to
		// config.json is where the window goes until there is one.
		opts.StateKey = stateKey
		if cfg.Window.X >= 0 && cfg.Window.Y >= 0 {
			opts.Position = &mygo.Point{X: cfg.Window.X, Y: cfg.Window.Y}
		}
	}
	if cfg.SyncTitleBarTheme {
		opts.Page.PreloadScript = platform.TitleBarThemeScript
	}

	w := mygo.NewWindow(opts)
	a.setWindow(w)
	if err := w.SetIcon(windowIcon); err != nil {
		a.logger.Warnf("window icon: %v", err)
	}
	// The scheme the page pinned before: mygo has painted the frame from
	// the appearance already; this repeats it through the older DWM
	// attribute, which Windows 10 builds before 2004 answer.
	a.mu.Lock()
	pinnedScheme, pinnedDark := a.schemeKnown, a.dark
	a.mu.Unlock()
	if pinnedScheme {
		platform.SetTitleBarDark(w.NativeHandle(), pinnedDark)
	}
	// Shortcuts the auto-hidden menu bar carries even while it is hidden.
	w.SetMenu(a.pageMenu())
	// The window is created hidden and shows once its page is ready, so a
	// WebView2 that fails to start would leave it invisible with only the
	// log to say why (mygo raises no page event then). The first sign of
	// life from the page cancels a check that otherwise reports it.
	var alive atomic.Bool
	live := func() { alive.Store(true) }
	time.AfterFunc(pageStartTimeout, func() {
		if !alive.Load() {
			a.logger.Errorf("WebView2 did not start within %s", pageStartTimeout)
			a.showError("WebView2 窗口没有就绪。\n\n请确认已安装 Microsoft Edge WebView2 Runtime，且没有其他程序占用它的配置目录；然后从托盘退出并重试。\n\n日志: " + platform.LogPath())
		}
	})
	w.OnReadyToShow(func() {
		live()
		w.Show()
	})
	// Shown again: the page drew its caches down while it was hidden.
	w.OnShow(func() {
		if p := w.Page(); p != nil {
			p.SetMemoryTarget(mygo.MemoryNormal)
		}
	})
	w.OnClosed(func() {
		a.setWindow(nil)
		a.logger.Printf("window closed")
	})
	w.OnClose(func(e *mygo.CloseEvent) {
		// Closing hides the window to the tray. A quit closes it for good:
		// a window kept open would cancel the quit.
		a.mu.Lock()
		noTray := a.noTray
		a.mu.Unlock()
		if cfg.CloseToTray && !noTray && !e.Quitting {
			e.PreventDefault()
			w.Hide()
			// Hidden for who knows how long: let the web engine give its
			// caches back; the window's show restores it (OnShow).
			if p := w.Page(); p != nil {
				p.SetMemoryTarget(mygo.MemoryLow)
			}
			a.logger.Debugf("window hidden to the tray")
		}
	})
	page := w.Page()
	page.SetPermissionHandler(func(req mygo.PermissionRequest) bool {
		// DSH may have the notifications; the camera, the microphone and
		// the location it does not get, whichever mode decides what a
		// trusted page is.
		for _, p := range req.Permissions {
			if p != mygo.PermissionNotifications {
				a.logger.Debugf("denied %v of %s", req.Permissions, req.Origin)
				return false
			}
		}
		return true
	})
	page.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		a.mu.Lock()
		if e.Title != "" {
			a.pageTitle = e.Title
		}
		status := a.statusTitle
		a.mu.Unlock()
		if status != "" {
			e.PreventDefault()
			return
		}
		// The caption carries the installed version, which the page's own
		// title does not, so the launcher applies it instead of mygo.
		if caption := a.pageCaption(); caption != e.Title {
			e.PreventDefault()
			w.SetTitle(caption)
		}
	})
	page.OnDidNavigate(func(string) { live() })
	// WebView2 shows its own error page; the log tells which failure that
	// was. The URL of the failure carries the token, so it is left out.
	page.OnDidFailLoad(func(err *mygo.LoadError) {
		live()
		a.logger.Warnf("page failed to load: %s (code %d)", err.Description, err.Code)
	})
	if !cfg.Debug {
		// As before, without the inspector the page has no context menu.
		page.OnContextMenu(func(e *mygo.ContextMenuEvent) { e.PreventDefault() })
	}
	if cfg.SyncTitleBarTheme {
		page.OnConsoleMessage(func(m mygo.ConsoleMessage) {
			// The page's console may hold anything, the token included, so
			// nothing of it is logged.
			if dark, ok := platform.ParseSchemeReport(m.Text); ok {
				a.reportPageScheme(dark)
			}
		})
	}
	a.logger.Printf("WebView2 navigating to launch URL (token redacted)")

	for _, item := range a.trayMenuItems() {
		item.SetEnabled(true)
	}
	a.setToolTip(trayTooltip)
}

// pageMenu is the window's menu bar, hidden until Alt shows it. Its
// shortcuts work all along, which restores the keys WebView2's own answered
// before the mygo rewrite: reload, the user's zoom and print. The
// developer tools follow debug.
func (a *app) pageMenu() *mygo.Menu {
	items := []*mygo.MenuItem{
		{Role: mygo.RoleReload, Label: "刷新"},
		{Role: mygo.RoleForceReload, Label: "强制刷新"},
		mygo.Separator(),
		{Role: mygo.RoleZoomIn, Label: "放大"},
		{Role: mygo.RoleZoomOut, Label: "缩小"},
		{Role: mygo.RoleResetZoom, Label: "实际大小"},
		mygo.Separator(),
		{Label: "打印", Accelerator: "CmdOrCtrl+P", Click: func(*mygo.MenuItem, *mygo.Window) {
			if w := a.window(); w != nil {
				w.Page().Print()
			}
		}},
	}
	if a.cfg.Debug {
		items = append(items, &mygo.MenuItem{Role: mygo.RoleToggleDevTools, Label: "开发者工具"})
	}
	return mygo.NewMenu(items)
}

func (a *app) trayMenuItems() []*mygo.MenuItem {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.menuItems
}

// runServiceOp runs a service action of the tray on a goroutine. Restarting
// takes tens of seconds, so the action must not block the menu's thread,
// and the mutex, never taken by the menu itself, drops an overlapping click
// instead of queueing it behind the long operation.
func (a *app) runServiceOp(name string, op func(context.Context)) {
	if !a.serviceOp.TryLock() {
		a.logger.Printf("tray %s ignored: another service operation is still running", name)
		return
	}
	go func() {
		defer a.serviceOp.Unlock()
		op(context.Background())
	}()
}

// recheckService starts the service if needed, waits for the web UI and
// reloads the entry point.
func (a *app) recheckService(parent context.Context) {
	cfg := a.cfg
	a.logger.Printf("tray requested service status check")
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()

	if err := wsl.StartService(ctx, cfg.WSLDistro, cfg.ServiceName); err != nil {
		a.logger.Warnf("tray recheck: service not healthy: %v", err)
		go a.showError("DSH 服务未就绪。\n\n" + err.Error())
		return
	}
	if err := health.WaitReady(ctx, cfg.URL, time.Duration(cfg.PollIntervalMS)*time.Millisecond); err != nil {
		a.logger.Warnf("tray recheck: health check failed: %v", err)
		go a.showError("DSH Web 仍未就绪。\n\n" + err.Error())
		return
	}
	a.logger.Printf("tray recheck: service healthy, reloading")
	a.navigate("")
}

// restartService replaces the WSL service, waits until the new web UI
// answers and re-navigates the window to the freshly issued launch token.
func (a *app) restartService(parent context.Context) {
	cfg := a.cfg
	a.logger.Printf("tray requested service restart")
	// Long enough to cover systemd's stop timeout, startup and the health
	// wait even on a slow VM; a hung wsl.exe must not pin the action forever.
	ctx, cancel := context.WithTimeout(parent, 4*time.Minute)
	defer cancel()

	done := a.setStatus(restartingTitle, restartingTooltip)
	defer done()

	// Read before anything is sent to systemd: the restarted process prints
	// its own launch token, and only a line newer than this can be its.
	since, sinceErr := wsl.DistroNow(ctx, cfg.WSLDistro)
	if sinceErr != nil {
		a.logger.Warnf("tray restart: %v", sinceErr)
	}

	cursor, err := wsl.RestartServiceSince(ctx, cfg.WSLDistro, cfg.ServiceName)
	if errors.Is(err, wsl.ErrRestartUnverified) {
		// systemd lost the session with wsl.exe before answering. Reloading
		// is harmless: if the old process is still serving, the user can retry.
		a.logger.Warnf("tray restart: restart not confirmed, reloading anyway: %v", err)
	} else if err != nil {
		a.logger.Warnf("tray restart: service restart failed: %v", err)
		go a.showError("重启 DSH 服务失败。\n\n" + err.Error())
		return
	}

	if err := health.WaitReady(ctx, cfg.URL, time.Duration(cfg.PollIntervalMS)*time.Millisecond); err != nil {
		a.logger.Warnf("tray restart: health check failed: %v", err)
		go a.showError("DSH 服务已重启，但 Web 仍未就绪。\n\n" + err.Error())
		return
	}

	// The restarted process prints a fresh launch token; the one captured
	// before no longer authenticates, and the port answers before the new
	// process logs, so a plain "last line of the journal" read would still
	// find the old process's token and leave the page at "unauthorized".
	entryURL := cfg.URL
	if tokenURL, err := a.launchURLAfterRestart(ctx, since, cursor); err != nil {
		a.logger.Warnf("tray restart: could not obtain launch token URL: %v", err)
		a.showError("DSH 服务已重启，但没能读到新的启动令牌，页面会显示 unauthorized。\n\n" +
			err.Error() + "\n\n可在托盘菜单执行 “Recheck Service” 重试。")
	} else {
		entryURL = tokenURL
	}
	a.setEntryURL(entryURL)
	a.navigate(entryURL)
	a.logger.Printf("tray restart: service restarted, reloading")
}

// launchURLAfterRestart returns the launch URL the restarted process printed.
// The distro's clock, read before the restart, is what tells its line from the
// lines of the process it replaced; the journal cursor read before the restart
// is the fallback for when that read failed.
func (a *app) launchURLAfterRestart(ctx context.Context, since, cursor string) (string, error) {
	cfg := a.cfg
	if u, err := wsl.FetchLaunchURLSince(ctx, cfg.WSLDistro, cfg.ServiceName, since); err == nil {
		return u, nil
	} else {
		a.logger.Warnf("tray restart: launch URL since %s: %v", since, err)
	}
	return wsl.FetchLaunchURLAfter(ctx, cfg.WSLDistro, cfg.ServiceName, cursor)
}

// checkUpdates compares the DSH installed in WSL with the releases published
// on GitHub and leaves the newer ones in the tray menu, where each of them
// installs with npm.
func (a *app) checkUpdates(parent context.Context) {
	cfg := a.cfg
	a.logger.Printf("tray requested update check")
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()

	done := a.setStatus(checkingTitle, checkingTooltip)
	defer done()

	current, err := wsl.InstalledDSHVersion(ctx, cfg.WSLDistro)
	if err != nil {
		a.logger.Warnf("tray update check: %v", err)
		a.showError("读取 WSL 中已安装的 DSH 版本失败。\n\n" + err.Error())
		return
	}
	releases, err := update.Fetch(ctx)
	if err != nil {
		a.logger.Warnf("tray update check: %v", err)
		a.showError("检查 DSH 更新失败。\n\n" + err.Error())
		return
	}
	newer, err := update.NewerThan(releases, current)
	if err != nil {
		a.logger.Warnf("tray update check: %v", err)
		a.showError("检查 DSH 更新失败。\n\n" + err.Error())
		return
	}
	if len(newer) == 0 {
		a.logger.Printf("tray update check: %s is the newest version", current)
		a.setUpdates(nil)
		a.showInfo("DSH 已是最新版本。", "当前版本: "+current)
		return
	}

	versions := make([]string, len(newer))
	for i, r := range newer {
		versions[i] = r.Version
	}
	a.setUpdates(versions)
	a.logger.Printf("tray update check: %d version(s) newer than %s", len(versions), current)

	listed := versions
	detail := "当前版本: " + current + "\n\n可更新的版本（从新到旧）:\n"
	if len(listed) > maxListedVersions {
		detail += strings.Join(listed[:maxListedVersions], "\n") +
			fmt.Sprintf("\n… 另有 %d 个版本", len(listed)-maxListedVersions)
	} else {
		detail += strings.Join(listed, "\n")
	}
	detail += "\n\n在托盘菜单 “Install Update” 中选择版本，将执行:\nnpm install -g " +
		wsl.DSHPackage + "@<版本>"
	a.showInfo("发现新的 DSH 版本。", detail)
}

// installUpdate installs a version of DSH in WSL with npm and offers to
// restart the service, which is what makes the new binary serve.
func (a *app) installUpdate(parent context.Context, version string) {
	cfg := a.cfg
	a.logger.Printf("tray requested update to %s", version)
	// npm downloads and unpacks a whole release: generous, but a hung
	// wsl.exe must not pin the action forever.
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	defer cancel()

	done := a.setStatus(updatingTitle, updatingTooltip)
	defer done()

	if _, err := wsl.InstallDSH(ctx, cfg.WSLDistro, version); err != nil {
		a.logger.Warnf("tray update: installing %s failed: %v", version, err)
		a.showError("更新 DSH 失败。\n\n" + err.Error())
		return
	}
	a.logger.Printf("tray update: installed %s", version)
	// The submenu was built from the version installed before this one.
	a.setUpdates(nil)
	a.refreshVersion(ctx)

	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:          mygo.MessageQuestion,
		Title:         dialogTitle,
		Message:       "DSH 已更新到 " + version,
		Detail:        "重启 DSH 服务后才会使用新版本。",
		Buttons:       []string{"立即重启", "稍后"},
		DefaultButton: 0,
		CancelButton:  1,
	})
	if err != nil || res.Button != 0 {
		return
	}
	a.restartService(ctx)
}
