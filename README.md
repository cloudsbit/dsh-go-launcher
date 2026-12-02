# DSH Go Desktop Launcher

[English](README.md) | [简体中文](README.zh-CN.md)

Windows amd64 desktop launcher for DeepSeek Harness running inside WSL2 Ubuntu.

## What it does

- Starts `dsh-web.service` in WSL Ubuntu.
- Waits until `http://127.0.0.1:5080/` responds (some HTTP status codes such as 401 are normal before login).
- Reads the process launch token from the service journal and opens the authenticated URL automatically, so no token needs to be pasted manually.
- Opens the DSH site directly in Microsoft Edge WebView2 (no Chrome process).
- Native window frame with the app icon, so the page gets the full client area (same layout model as `chrome --app`).
- Minimize, maximize/restore, close-to-tray (native window controls).
- System tray: show/hide, recheck entry, exit (embedded tray icon).
- Remembers window position and size.
- Optional HKCU Run login startup.
- Logs to `%LOCALAPPDATA%\DSHLauncher\logs\launcher.log`.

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
- Go 1.23+
- Git
- Microsoft Edge WebView2 Runtime (Evergreen)
- Windows SDK is not required for this Go-only build.

In PowerShell, from this folder:

```powershell
go mod tidy
go build -trimpath -ldflags="-s -w -H windowsgui" -o dist\dsh-launcher.exe .\cmd\dsh-launcher
```

The EXE and window/taskbar icon come from `cmd/dsh-launcher/assets/dsh.ico` through the checked-in `cmd/dsh-launcher/rsrc_windows_amd64.syso`. After changing the ICO, run `make icon` (or `go run github.com/akavel/rsrc@v0.10.2 -ico cmd/dsh-launcher/assets/dsh.ico -o cmd/dsh-launcher/rsrc_windows_amd64.syso`) to regenerate it.

## Build from WSL (cross-compile Windows amd64)

This project uses Go and Windows system APIs. Build:

```bash
sudo apt update
sudo apt install -y golang-go
go mod tidy
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build \
  -trimpath -ldflags="-s -w -H windowsgui" \
  -o dist/dsh-launcher.exe ./cmd/dsh-launcher
```

Note: dependency versions may require a newer Go toolchain than Ubuntu's default package. If so, install Go 1.23+ from go.dev. Build from a directory under `/mnt/c/...` if you want the EXE immediately visible to Windows.

## First run

1. Run `dsh-launcher.exe`.
2. The launcher starts WSL and the service, then waits for the HTTP endpoint.
3. The WebView2 window opens once ready.
4. Close button hides to tray by default. Use tray > Exit to quit.

## Configuration

Edit `config.json` next to the EXE. The app creates a default config if missing. `start_with_windows` writes/removes the current user's `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` entry.

The default endpoint is `http://127.0.0.1:5080/`. Keep `url` in sync with the port passed to `dsh` in the systemd unit (`--port 5080`).

`debug: true` enables WebView2 DevTools (F12 / Ctrl+Shift+I); set false to disable them.

## Important notes / limitations

- This is source code, not a prebuilt/Windows-tested binary. It must be built and tested on your Windows machine.
- WebView2 Evergreen Runtime must be installed. Windows 11 usually includes it; otherwise install Microsoft's Evergreen Runtime.
- The app starts the systemd service but intentionally does not stop it when the desktop window exits; DSH remains available to other clients.
- `close_to_tray` hides the window rather than terminating the process.
- DSH is served on localhost. Do not change the bind address to `0.0.0.0` unless you intend to expose the service to your LAN.
- WebView2 profile data is stored under `%LOCALAPPDATA%\DSHLauncher\WebView2`.
- Window placement restore is best-effort; Windows may reposition a window if saved coordinates are outside the current monitor layout.
- WSL localhost forwarding must be enabled (default in modern WSL2). If `127.0.0.1:5080` is not reachable from Windows, inspect `wsl --status`, WSL networking mode, and the service logs.

## Keyboard shortcuts

- Standard WebView2/Chromium shortcuts apply. `debug: true` keeps DevTools available.

## Troubleshooting

WSL service:

```powershell
wsl.exe -d Ubuntu -u root -- systemctl status dsh-web.service
wsl.exe -d Ubuntu -u root -- journalctl -u dsh-web.service -n 100 --no-pager
```

Logs:

```powershell
notepad "$env:LOCALAPPDATA\DSHLauncher\logs\launcher.log"
```
