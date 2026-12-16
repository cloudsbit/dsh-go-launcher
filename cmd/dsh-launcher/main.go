//go:build windows

package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"dsh-go-launcher/internal/config"
	"dsh-go-launcher/internal/health"
	"dsh-go-launcher/internal/platform"
	"dsh-go-launcher/internal/wsl"

	"github.com/getlantern/systray"
	webview2 "github.com/jchv/go-webview2"
)

//go:embed assets/dsh.ico
var trayIcon []byte

// titleBarThemeScript runs at document-start in the WebView2 page and mirrors
// the web app's resolved colour scheme into the native window frame. DSH owns
// the palette (`body[data-ds-dark-theme]`, published from the Host-backed
// preference) and publishes the preference on `html[data-ds-theme-source]`, so
// the launcher follows the page instead of guessing from the OS. Before the
// boot script has run, the renderer's `prefers-color-scheme` (which WebView2
// derives from the Windows app theme) is the best available answer.
const titleBarThemeScript = `(() => {
  // Only the top document owns the window frame; an embedded frame with a
  // different palette must not repaint the caption bar.
  try {
    if (window.top !== window) return
  } catch (_) {
    return
  }
  const DARK = 'data-ds-dark-theme'
  const SOURCE = 'data-ds-theme-source'
  const media = typeof matchMedia === 'function' ? matchMedia('(prefers-color-scheme: dark)') : undefined
  let last
  const current = () => {
    const body = document.body
    if (body && body.hasAttribute(DARK)) return true
    const root = document.documentElement
    if (root) {
      const source = root.getAttribute(SOURCE)
      if (source === 'dark') return true
      if (source === 'light') return false
    }
    return media !== undefined && media.matches
  }
  const sync = () => {
    const dark = current()
    if (dark === last) return
    // Bind() installs window.dshTitleBarDark before this script runs; if the
    // bridge is missing, leave last untouched so the next mutation retries.
    if (typeof window.dshTitleBarDark !== 'function') return
    try {
      window.dshTitleBarDark(dark)
    } catch (_) {}
    last = dark
  }
  new MutationObserver(sync).observe(document, {
    attributes: true,
    attributeFilter: [DARK, SOURCE],
    childList: true,
    subtree: true,
  })
  if (media !== undefined && typeof media.addEventListener === 'function') {
    media.addEventListener('change', sync)
  }
  sync()
})()`

func main() {
	cfg, cfgPath, err := config.Load()
	if err != nil {
		platform.MessageBox("DSH Launcher", "读取配置失败: "+err.Error())
		os.Exit(1)
	}
	logger, err := platform.NewLogger(cfg.LogLevel)
	if err != nil {
		platform.MessageBox("DSH Launcher", "初始化日志失败: "+err.Error())
		os.Exit(1)
	}
	defer logger.Close()
	logger.Printf("DSH Launcher starting; config=%s", cfgPath)
	// Route systray diagnostics (e.g. menu display failures) to the launcher
	// log; a GUI process has no console, so golog's default stderr is lost.
	systray.SetErrorOutput(logger.Writer())

	if cfg.StartWithWindows {
		if err := platform.SetAutoStart(true); err != nil {
			logger.Printf("enable autostart failed: %v", err)
		}
	} else {
		_ = platform.SetAutoStart(false)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if err := wsl.StartService(ctx, cfg.WSLDistro, cfg.ServiceName); err != nil {
		logger.Printf("start WSL service failed: %v", err)
		platform.MessageBox("DSH Launcher", "启动 WSL 中的 DSH 服务失败。\n\n"+err.Error()+"\n\n日志: "+platform.LogPath())
		os.Exit(2)
	}

	timeout := time.Duration(cfg.StartupTimeoutSeconds) * time.Second
	poll := time.Duration(cfg.PollIntervalMS) * time.Millisecond
	waitCtx, waitCancel := context.WithTimeout(ctx, timeout)
	defer waitCancel()

	logger.Printf("waiting for %s", cfg.URL)
	if err := health.WaitReady(waitCtx, cfg.URL, poll); err != nil {
		logger.Printf("DSH health check failed: %v", err)
		platform.MessageBox("DSH Launcher", fmt.Sprintf("DSH Web 在 %s 内未就绪。\n\n%s\n\n查看日志: %s", timeout, err, platform.LogPath()))
		os.Exit(3)
	}
	logger.Printf("DSH is ready: %s", cfg.URL)

	//Fetch the one-time launch URL from the service journal. DSH exchanges this
	//token for a signed browser cookie on the first navigation, so the user does
	//not have to paste the token manually. The URL (and its token) stays in
	//memory only — it is never written to config.json or the log file.
	entryURL := cfg.URL
	if tokenURL, err := wsl.FetchLaunchURL(ctx, cfg.WSLDistro, cfg.ServiceName); err != nil {
		logger.Warnf("could not obtain launch token URL; opening the plain URL: %v", err)
	} else {
		entryURL = tokenURL
		// Log only the origin; the query string carries the secret token.
		if u, e := url.Parse(tokenURL); e == nil {
			logger.Printf("obtained launch URL (token redacted): %s://%s", u.Scheme, u.Host)
		}
	}

	// Signal handling runs on its own goroutine so Ctrl+C / SIGTERM can end the app.
	go func() {
		<-ctx.Done()
		logger.Printf("shutdown signal received")
		platform.ExitActiveApp()
	}()

	// Systray runs its own message loop. The WebView2 window is created on main goroutine.
	// Windows owns each window's message queue on the thread that created it, so the
	// goroutine driving systray must stay pinned to one OS thread. Without this the
	// Go scheduler can migrate it across GetMessage bounds: WM_RBUTTONUP then lands
	// on the creating thread's queue while GetMessage drains another thread's queue,
	// and the context menu silently fails to appear.
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		systray.Run(func() { onTrayReady(cfg, logger) }, func() {})
	}()
	time.Sleep(250 * time.Millisecond)

	dataDir, _ := os.UserConfigDir()
	webviewData := filepath.Join(dataDir, "DSHLauncher", "WebView2")
	_ = os.MkdirAll(webviewData, 0700)

	wv := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     cfg.Debug,
		AutoFocus: true,
		DataPath:  webviewData,
		WindowOptions: webview2.WindowOptions{
			Title:  "DeepSeek Harness",
			Width:  uint(cfg.Window.Width),
			Height: uint(cfg.Window.Height),
			IconId: 1, // embedded RT_GROUP_ICON from rsrc_windows_amd64.syso
			Center: cfg.Window.X < 0 || cfg.Window.Y < 0,
		},
	})
	if wv == nil {
		platform.MessageBox("DSH Launcher", "创建 WebView2 窗口失败。请确认已安装 Microsoft Edge WebView2 Runtime。")
		os.Exit(4)
	}

	hwnd := uintptr(wv.Window())
	platform.SetWindowIcon(hwnd, trayIcon)
	platform.HookCloseToTray(hwnd, cfg.CloseToTray, cfg.SyncTitleBarTheme)
	if cfg.SyncTitleBarTheme {
		// Paint the frame from the Windows app theme before the page loads so
		// a dark desktop never flashes a white caption bar. The page then
		// reports its own resolved scheme and takes over.
		platform.ApplySystemTitleBarTheme(hwnd)
		if err := wv.Bind("dshTitleBarDark", func(dark bool) {
			platform.SetTitleBarDark(hwnd, dark)
		}); err != nil {
			logger.Warnf("could not bind title bar theme bridge: %v", err)
		} else {
			wv.Init(titleBarThemeScript)
		}
	}
	if cfg.Window.Remember && cfg.Window.X >= 0 && cfg.Window.Y >= 0 {
		platform.RestoreWindow(hwnd, cfg.Window.X, cfg.Window.Y, cfg.Window.Width, cfg.Window.Height)
	}
	platform.AttachWindow(hwnd, logger)

	wv.Navigate(entryURL)
	logger.Printf("WebView2 navigating to launch URL (token redacted)")

	// Keep a handle for tray callbacks. activeURL is the token-bearing URL so
	// tray "recheck" re-navigates with the one-time token if the cookie was not
	// yet established; once authentication succeeds the browser stays logged in.
	platform.SetActiveWebView(wv, hwnd, entryURL, logger)
	wv.Run()

	if cfg.Window.Remember {
		x, y, width, height, ok := platform.GetWindowRect(hwnd)
		if ok {
			cfg.Window.X, cfg.Window.Y = x, y
			cfg.Window.Width, cfg.Window.Height = width, height
			_ = config.Save(cfgPath, cfg)
		}
	}
	logger.Printf("DSH Launcher exiting")
	wv.Destroy()
	systray.Quit()
}

func onTrayReady(cfg config.Config, logger *platform.Logger) {
	systray.SetIcon(trayIcon)
	systray.SetTitle("DSH Launcher")
	systray.SetTooltip("DeepSeek Harness Launcher")
	show := systray.AddMenuItem("显示 DSH", "显示 DSH 窗口")
	recheck := systray.AddMenuItem("重新检查服务", "重新打开 DSH 页面以检查服务状态")
	restart := systray.AddMenuItem("重启 DSH 服务", "重启 WSL 中的 DSH 服务并重新加载页面")
	systray.AddSeparator()
	exit := systray.AddMenuItem("退出", "退出启动器")

	// Restarting the service takes tens of seconds: systemd stops the old
	// process, starts a new one, and only then does DSH print its next token.
	// Service actions therefore run on their own goroutine while the dispatch
	// loop stays free, so "显示 DSH" and "退出" still react during a restart. A
	// mutex, never taken by the loop itself, drops overlapping clicks instead
	// of queueing them behind a long operation.
	var serviceOp sync.Mutex
	runServiceOp := func(name string, op func(context.Context)) {
		if !serviceOp.TryLock() {
			logger.Printf("tray %s ignored: another service operation is still running", name)
			return
		}
		go func() {
			defer serviceOp.Unlock()
			op(context.Background())
		}()
	}

	go func() {
		for {
			select {
			case <-show.ClickedCh:
				platform.ShowActiveWindow()
			case <-recheck.ClickedCh:
				runServiceOp("recheck", func(ctx context.Context) { recheckService(ctx, cfg, logger) })
			case <-restart.ClickedCh:
				runServiceOp("restart", func(ctx context.Context) { restartService(ctx, cfg, logger) })
			case <-exit.ClickedCh:
				logger.Printf("tray requested exit")
				platform.ExitActiveApp()
				return
			}
		}
	}()
}

// recheckService starts the service if needed, waits for the web UI and reloads
// the window. It runs away from the tray dispatch loop.
func recheckService(parent context.Context, cfg config.Config, logger *platform.Logger) {
	logger.Printf("tray requested service status check")
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()

	if err := wsl.StartService(ctx, cfg.WSLDistro, cfg.ServiceName); err != nil {
		logger.Warnf("tray recheck: service not healthy: %v", err)
		go platform.MessageBox("DSH Launcher", "DSH 服务未就绪。\n\n"+err.Error())
		return
	}
	if err := health.WaitReady(ctx, cfg.URL, time.Duration(cfg.PollIntervalMS)*time.Millisecond); err != nil {
		logger.Warnf("tray recheck: health check failed: %v", err)
		go platform.MessageBox("DSH Launcher", "DSH Web 仍未就绪。\n\n"+err.Error())
		return
	}
	logger.Printf("tray recheck: service healthy, reloading")
	platform.NavigateActive("")
}

// restartService replaces the WSL service, waits until the new web UI answers
// and re-navigates the window to the freshly issued launch token.
func restartService(parent context.Context, cfg config.Config, logger *platform.Logger) {
	logger.Printf("tray requested service restart")
	// Long enough to cover systemd's stop timeout, startup and the health wait
	// even on a slow VM; a hung wsl.exe must not pin the action forever.
	ctx, cancel := context.WithTimeout(parent, 4*time.Minute)
	defer cancel()

	platform.SetWindowTitle("正在重启 DSH 服务…")
	systray.SetTooltip("DeepSeek Harness Launcher — 正在重启 DSH 服务…")
	defer func() {
		platform.SetWindowTitle("DeepSeek Harness")
		systray.SetTooltip("DeepSeek Harness Launcher")
	}()

	err := wsl.RestartService(ctx, cfg.WSLDistro, cfg.ServiceName)
	if errors.Is(err, wsl.ErrRestartUnverified) {
		// systemd lost the session with wsl.exe before answering. Reloading is
		// harmless: if the old process is still serving, the user can retry.
		logger.Warnf("tray restart: restart not confirmed, reloading anyway: %v", err)
	} else if err != nil {
		logger.Warnf("tray restart: service restart failed: %v", err)
		go platform.MessageBox("DSH Launcher", "重启 DSH 服务失败。\n\n"+err.Error())
		return
	}

	if err := health.WaitReady(ctx, cfg.URL, time.Duration(cfg.PollIntervalMS)*time.Millisecond); err != nil {
		logger.Warnf("tray restart: health check failed: %v", err)
		go platform.MessageBox("DSH Launcher", "DSH 服务已重启，但 Web 仍未就绪。\n\n"+err.Error())
		return
	}

	// The restarted process prints a fresh launch token; the one captured at
	// startup no longer authenticates.
	entryURL := cfg.URL
	if tokenURL, err := wsl.FetchLaunchURL(ctx, cfg.WSLDistro, cfg.ServiceName); err != nil {
		logger.Warnf("tray restart: could not obtain launch token URL; opening the plain URL: %v", err)
	} else {
		entryURL = tokenURL
	}
	platform.SetActiveURL(entryURL)
	platform.NavigateActive(entryURL)
	logger.Printf("tray restart: service restarted, reloading")
}
