# DSH Go Desktop Launcher

[English](README.md) | [简体中文](README.zh-CN.md)

Windows amd64 desktop launcher for DeepSeek Harness running inside WSL2 Ubuntu.

The window, tray and dialogs come from [mygo](https://github.com/egoist/mygo), a desktop framework in pure Go: no cgo and no vendored tray library, so the Windows exe cross-compiles from WSL or Linux.

## What it does

- Starts `dsh-web.service` in WSL Ubuntu.
- Waits until `http://127.0.0.1:5080/` responds (some HTTP status codes such as 401 are normal before login).
- Reads the process launch token from the service journal and opens the authenticated URL automatically, so no token needs to be pasted manually.
- Opens the DSH site directly in Microsoft Edge WebView2 (no Chrome process).
- Native window frame with the app icon, so the page gets the full client area (same layout model as `chrome --app`).
- Native title bar that follows the page's colour scheme (dark caption bar in dark mode).
- Minimize, maximize/restore, close-to-tray (native window controls).
- System tray, there from the first moment while WSL starts: a left click shows the window, and the menu rechecks the service, restarts it, opens the log, or exits (embedded tray icon).
- "Check for Updates" in the tray menu compares the DSH installed in WSL with the releases published on GitHub, lists the newer ones in a dialog and under "Install Update"; choosing one runs `npm install -g @deepseek-ai/dsh@<version>` in WSL and offers to restart the service.
- User zoom (Ctrl+wheel), touchpad pinch, swipe through history, and reload/zoom/print shortcuts on a menu bar that stays hidden until Alt is pressed.
- Remembers window position, size and maximized state.
- Single instance: launching the exe again brings the running window to the front.
- Optional HKCU Run login startup.
- Logs to `%APPDATA%\DSHLauncher\logs\launcher.log`.

## WSL service setup

This project expects WSL distro `Ubuntu` and this exact command:

```bash
/root/n/bin/dsh --profile web --no-open --port 5080
```

Enable systemd in WSL (`/etc/wsl.conf`):

```ini
[boot]
systemd=true
```

Then in WSL:

```bash
sudo tee /etc/systemd/system/dsh-web.service >/dev/null <<'EOF'
[Unit]
Description=DeepSeek Harness Web
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=root
WorkingDirectory=/root
Environment=HOME=/root
Environment=PATH=/root/n/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
ExecStart=/root/n/bin/dsh --profile web --no-open --port 5080
Restart=on-failure
RestartSec=5
KillSignal=SIGINT
TimeoutStopSec=20

[Install]
WantedBy=multi-user.target
EOF

sudo systemctl daemon-reload
sudo systemctl enable dsh-web.service
sudo systemctl start dsh-web.service
curl -I http://127.0.0.1:5080/
```

If systemd is not enabled, `wsl.exe --system`/`systemctl` won't work; enable systemd and run `wsl --shutdown` once from Windows.

## Build on Windows (recommended)

Install:
- Go 1.27.3 or newer (an older `go` command downloads the toolchain that `go.mod` names)
- Git
- Microsoft Edge WebView2 Runtime (Evergreen)
- Windows SDK is not required for this Go-only build.

In PowerShell, from this folder:

```powershell
.\build.ps1
```

The script tidies modules, builds `dist\dsh-launcher.exe`, and calls `Unblock-File` on the result so Windows treats the exe as locally built — no "Unblock" checkbox or SmartScreen warning on every run. Equivalent manual steps:

```powershell
go mod tidy
go build -trimpath -ldflags="-s -w -H windowsgui" -o dist\dsh-launcher.exe .\cmd\dsh-launcher
Unblock-File -LiteralPath dist\dsh-launcher.exe
```

Explorer shows the EXE with `cmd/dsh-launcher/assets/dsh.ico`, embedded through the checked-in `cmd/dsh-launcher/rsrc_windows_amd64.syso`. After changing the ICO, run `make icon` (or `go run github.com/akavel/rsrc@v0.10.2 -ico cmd/dsh-launcher/assets/dsh.ico -o cmd/dsh-launcher/rsrc_windows_amd64.syso`) to regenerate it. The window's icon in its title bar and on the taskbar, and the tray icon, are `window.png` and `tray.png` next to it.

## Build from WSL (cross-compile Windows amd64)

This project uses Go and Windows system APIs. Build:

```bash
sudo apt update
sudo apt install -y golang-go
make windows
```

`make windows` (or `make build GOOS=windows`) cross-compiles the exe and then runs an `unblock` step that removes the Windows Mark-of-the-Web (`Zone.Identifier`) from the output, so the exe is trusted/unlocked by default when moved to Windows. Equivalent manual steps:

```bash
go mod tidy
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build \
  -trimpath -ldflags="-s -w -H windowsgui" \
  -o dist/dsh-launcher.exe ./cmd/dsh-launcher
# On a Windows-visible path (e.g. /mnt/c/...), clear the alternate data stream:
setfattr -x user.Zone.Identifier dist/dsh-launcher.exe 2>/dev/null || true
```

Note: mygo needs Go 1.27.3 or newer. With `GOTOOLCHAIN=auto` (the default), an older `go` downloads it the first time; otherwise install Go from go.dev. Build from a directory under `/mnt/c/...` if you want the EXE immediately visible to Windows. If you copy the exe through a channel that re-applies Mark-of-the-Web (email, browser download, Explorer out of `\\wsl$`), the copy is marked again: point the same step at it from WSL, `make unblock EXE=/mnt/d/Apps/dsh-launcher.exe`, or unblock it once on Windows.

## First run

1. Run `dsh-launcher.exe`.
2. The tray icon appears at once. The launcher starts WSL and the service, then waits for the HTTP endpoint; until then the tray's menu only offers Exit.
3. The WebView2 window opens once the page is ready.
4. Close button hides to tray by default. Use tray > Exit to quit.

When upgrading from a version before the mygo rewrite, exit the old launcher first: both read the same WebView2 profile. That profile moves on the first launch from `%APPDATA%\DSHLauncher\WebView2` to where it lives now, `%LOCALAPPDATA%\DSHLauncher\WebView2`, keeping the DSH login. A profile another launcher is still running on stays where it is, and this launcher signs a fresh one in with the launch token.

## Configuration

Edit `config.json` next to the EXE. The app creates a default config if missing. `start_with_windows` writes/removes the current user's `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` entry.

The default endpoint is `http://127.0.0.1:5080/`. Keep `url` in sync with the port passed to `dsh` in the systemd unit (`--port 5080`).

`window.width` and `window.height` are the window's size in DIPs. With `window.remember` (default `true`) mygo saves the position, size and maximized state to `%APPDATA%\DSHLauncher\window-state.json` when the app quits and restores them at the next launch; `window.x` and `window.y` serve as the position until a state was saved.

`debug: true` enables WebView2 DevTools (F12 / Ctrl+Shift+I) and the page's context menu; set false to disable both.

`sync_titlebar_theme: true` (default) makes the launcher follow the colour scheme DSH actually renders: a document-start script watches `body[data-ds-dark-theme]` / `html[data-ds-theme-source]` and reports the scheme to Go, which pins the app's appearance to it and remembers it in `%APPDATA%\DSHLauncher\titlebar-theme`, so the next launch starts in that scheme from the first frame. The window frame and the tray menu follow that scheme rather than Windows'; changing the appearance in DSH settings repaints everything at once. On Windows 10 builds before 2004 the caption colour is applied through the older DWM attribute as well. Set it to `false` to leave the appearance to Windows.

## Important notes / limitations

- This is source code, not a prebuilt/Windows-tested binary. It must be built and tested on your Windows machine.
- WebView2 Evergreen Runtime must be installed. Windows 11 usually includes it; otherwise install Microsoft's Evergreen Runtime.
- The app starts the systemd service but intentionally does not stop it when the desktop window exits; DSH remains available to other clients.
- `close_to_tray` hides the window rather than terminating the process. While it is hidden, the page hands its memory back until it shows again.
- DSH may use the system's notifications; the camera, microphone and location it asks for are denied.
- `sync_titlebar_theme` needs Windows 10 1809 or newer; on older builds the title bar stays light.
- DSH is served on localhost. Do not change the bind address to `0.0.0.0` unless you intend to expose the service to your LAN.
- WebView2 profile data is stored under `%LOCALAPPDATA%\DSHLauncher\WebView2`.
- Window placement restore is best-effort: mygo restores the saved state only where it lies on a connected display, and the window gets its configured position otherwise.
- WSL localhost forwarding must be enabled (default in modern WSL2). If `127.0.0.1:5080` is not reachable from Windows, inspect `wsl --status`, WSL networking mode, and the service logs.

## Keyboard shortcuts

- The window has a menu bar that stays hidden until Alt is pressed; its shortcuts work all along: F5 / Ctrl+R reload, Ctrl+Shift+R force-reload, Ctrl+Plus / Ctrl+Minus / Ctrl+0 zoom, Ctrl+P print. `debug: true` adds the developer tools (F12 / Ctrl+Shift+I) and the page's context menu; with `debug: false` it has neither, and there is no in-page find.

## Troubleshooting

WSL service:

```powershell
wsl.exe -d Ubuntu -u root -- systemctl status dsh-web.service
wsl.exe -d Ubuntu -u root -- journalctl -u dsh-web.service -n 100 --no-pager
```

Logs (lines prefixed `[mygo]` are the framework's own, about WebView2 and the notification area; if WebView2 fails to start, a dialog says so 30 seconds after the window was created, and these lines say why):

```powershell
notepad "$env:APPDATA\DSHLauncher\logs\launcher.log"
```
