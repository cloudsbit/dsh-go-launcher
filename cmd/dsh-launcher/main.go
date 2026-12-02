//go:build windows

package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"dsh-go-launcher/internal/config"
	"dsh-go-launcher/internal/health"
	"dsh-go-launcher/internal/platform"
	"dsh-go-launcher/internal/wsl"

	webview2 "github.com/jchv/go-webview2"
	"github.com/getlantern/systray"
)

//go:embed assets/dsh.ico
var trayIcon []byte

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

	// Signal handling runs on its own goroutine so Ctrl+C / SIGTERM can end the app.
	go func() {
		<-ctx.Done()
		logger.Printf("shutdown signal received")
		platform.ExitActiveApp()
	}()

	// Systray runs its own message loop. The WebView2 window is created on main goroutine.
	go systray.Run(func() { onTrayReady(cfg, logger) }, func() {})
	time.Sleep(250 * time.Millisecond)

	dataDir, _ := os.UserConfigDir()
	webviewData := filepath.Join(dataDir, "DSHLauncher", "WebView2")
	_ = os.MkdirAll(webviewData, 0700)

	wv := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug: cfg.Debug,
		AutoFocus: true,
		DataPath: webviewData,
		WindowOptions: webview2.WindowOptions{
			Title: "DeepSeek Harness",
			Width: uint(cfg.Window.Width),
			Height: uint(cfg.Window.Height),
			Center: cfg.Window.X < 0 || cfg.Window.Y < 0,
		},
	})
	if wv == nil {
		platform.MessageBox("DSH Launcher", "创建 WebView2 窗口失败。请确认已安装 Microsoft Edge WebView2 Runtime。")
		os.Exit(4)
	}

	hwnd := uintptr(wv.Window())
	platform.ApplyFrameless(hwnd)
	if cfg.Window.Remember && cfg.Window.X >= 0 && cfg.Window.Y >= 0 {
		platform.RestoreWindow(hwnd, cfg.Window.X, cfg.Window.Y, cfg.Window.Width, cfg.Window.Height)
	}
	platform.AttachWindow(hwnd, logger)

	_ = wv.Bind("dshMinimize", func() { platform.Minimize(hwnd) })
	_ = wv.Bind("dshMaximize", func() { platform.ToggleMaximize(hwnd) })
	_ = wv.Bind("dshClose", func() {
		if cfg.CloseToTray {
			platform.HideWindow(hwnd)
		} else {
			wv.Terminate()
		}
	})
	_ = wv.Bind("dshDrag", func() { platform.BeginDrag(hwnd) })
	_ = wv.Bind("dshFullscreen", func() bool { return platform.ToggleFullscreen(hwnd) })
	_ = wv.Bind("dshExit", func() { exitApp(wv) })

	wv.Init(platform.TitlebarInjection(cfg.Debug))
	wv.Navigate(cfg.URL)
	logger.Printf("WebView2 navigating to %s", cfg.URL)

	// Keep a handle for tray callbacks.
	platform.SetActiveWebView(wv, hwnd, cfg.URL, logger)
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

func exitApp(w webview2.WebView) {
	// systray.Run owns its own goroutine; quit it before ending the message loop
	// so no stale icon is left behind.
	systray.Quit()
	w.Terminate()
}

func onTrayReady(cfg config.Config, logger *platform.Logger) {
	systray.SetIcon(trayIcon)
	systray.SetTitle("DSH Launcher")
	systray.SetTooltip("DeepSeek Harness Launcher")
	show := systray.AddMenuItem("显示 DSH", "显示 DSH 窗口")
	recheck := systray.AddMenuItem("重新检查服务", "重新打开 DSH 页面以检查服务状态")
	systray.AddSeparator()
	exit := systray.AddMenuItem("退出", "退出启动器")
	go func() {
		for {
			select {
			case <-show.ClickedCh:
				platform.ShowActiveWindow()
			case <-recheck.ClickedCh:
				logger.Printf("tray requested service status check")
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				if err := wsl.StartService(ctx, cfg.WSLDistro, cfg.ServiceName); err != nil {
					logger.Warnf("tray recheck: service not healthy: %v", err)
					platform.MessageBox("DSH Launcher", "DSH 服务未就绪。\n\n"+err.Error())
				} else if err := health.WaitReady(ctx, cfg.URL, time.Duration(cfg.PollIntervalMS)*time.Millisecond); err != nil {
					logger.Warnf("tray recheck: health check failed: %v", err)
					platform.MessageBox("DSH Launcher", "DSH Web 仍未就绪。\n\n"+err.Error())
				} else {
					logger.Printf("tray recheck: service healthy, reloading")
					platform.NavigateActive("")
				}
				cancel()
			case <-exit.ClickedCh:
				logger.Printf("tray requested exit")
				platform.ExitActiveApp()
				return
			}
		}
	}()
}
