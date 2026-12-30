# DSH Go 桌面启动器

[English](README.md) | 简体中文

面向运行在 WSL2 Ubuntu 中的 DeepSeek Harness 的 Windows amd64 桌面启动器。

窗口、托盘和对话框由 [mygo](https://github.com/egoist/mygo) 提供——一个纯 Go 的桌面框架：不需要 cgo，也不再内置第三方托盘库，因此在 WSL/Linux 下即可交叉编译出 Windows exe。

## 功能

- 在 WSL Ubuntu 中启动 `dsh-web.service`。
- 等待 `http://127.0.0.1:5080/` 可响应（登录前返回 401 等 HTTP 状态码属于正常情况）。
- 从服务日志（journal）中读取一次性启动令牌，自动打开已认证的 URL，无需手动粘贴令牌。
- 直接使用 Microsoft Edge WebView2 打开 DSH 站点（不会启动 Chrome 进程）。
- 使用原生窗口边框和应用图标，页面占满整个客户区（与 `chrome --app` 的布局模型一致）。
- 原生标题栏跟随页面配色（深色主题时同步为深色标题栏）。
- 最小化、最大化/还原、关闭到托盘（使用原生窗口控件）。
- 系统托盘，在 WSL 启动期间就已出现：左键单击显示窗口，菜单可重新检查、重启 DSH 服务、打开日志或退出（内嵌托盘图标）。
- 托盘菜单 "Check for Updates" 会把 WSL 中已安装的 DSH 与 GitHub 上发布的 releases 比较，把更新的版本列在对话框和 "Install Update" 子菜单中；选择某个版本即在 WSL 中执行 `npm install -g @deepseek-ai/dsh@<版本>`，并可立即重启服务使其生效。
- 用户缩放（Ctrl+滚轮）、触控板捏合、左右滑动前进后退，以及刷新/缩放/打印快捷键——放在一条按 Alt 才出现的菜单栏上。
- 记住窗口位置、大小和最大化状态。
- 单实例：再次运行 exe 只会把正在运行的窗口带到前台。
- 可选开机自启（写入 HKCU Run）。
- 日志输出到 `%APPDATA%\DSHLauncher\logs\launcher.log`。

## WSL 服务配置

本项目默认使用 WSL 发行版 `Ubuntu`，并期望服务使用以下命令启动：

```bash
/root/n/bin/dsh --profile web --no-open --port 5080
```

在 WSL 中启用 systemd（`/etc/wsl.conf`）：

```ini
[boot]
systemd=true
```

然后在 WSL 中执行：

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

如果未启用 systemd，则 `wsl.exe --system`/`systemctl` 无法工作；请先启用 systemd，并在 Windows 中执行一次 `wsl --shutdown`。

## 在 Windows 上构建（推荐）

安装：

- Go 1.27.3 及以上（较旧的 `go` 命令会自动下载 `go.mod` 指定的工具链）
- Git
- Microsoft Edge WebView2 Runtime（Evergreen）
- 此项目为纯 Go 构建，不需要 Windows SDK。

在 PowerShell 中，于项目目录执行：

```powershell
.\build.ps1
```

该脚本会整理依赖、构建 `dist\dsh-launcher.exe`，并对产物调用 `Unblock-File` 清除 Mark-of-the-Web（Zone.Identifier），使 exe 默认就是"已解除锁定"状态，不会每次运行都弹出 SmartScreen 警告或要求勾选"解除锁定"。等价的手动步骤：

```powershell
go mod tidy
go build -trimpath -ldflags="-s -w -H windowsgui" -o dist\dsh-launcher.exe .\cmd\dsh-launcher
Unblock-File -LiteralPath dist\dsh-launcher.exe
```

资源管理器里 EXE 显示的图标来自 `cmd/dsh-launcher/assets/dsh.ico`，通过已提交的 `cmd/dsh-launcher/rsrc_windows_amd64.syso` 嵌入。更换 ICO 后需要重新生成该资源文件，可执行 `make icon`（或 `go run github.com/akavel/rsrc@v0.10.2 -ico cmd/dsh-launcher/assets/dsh.ico -o cmd/dsh-launcher/rsrc_windows_amd64.syso`）。窗口标题栏/任务栏图标以及托盘图标则来自同目录下的 `window.png` 和 `tray.png`。

## 从 WSL 构建（交叉编译 Windows amd64）

本项目使用 Go 和 Windows 系统 API。构建方式：

```bash
sudo apt update
sudo apt install -y golang-go
make windows
```

`make windows`（或 `make build GOOS=windows`）会交叉编译 exe，然后执行 `unblock` 步骤清除产物的 Windows Mark-of-the-Web（Zone.Identifier），使 exe 移到 Windows 后默认就是"已解除锁定"状态。等价的手动步骤：

```bash
go mod tidy
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build \
  -trimpath -ldflags="-s -w -H windowsgui" \
  -o dist/dsh-launcher.exe ./cmd/dsh-launcher
# 在 Windows 可见路径（如 /mnt/c/...）下清除备用数据流：
setfattr -x user.Zone.Identifier dist/dsh-launcher.exe 2>/dev/null || true
```

注意：mygo 需要 Go 1.27.3 及以上。在默认的 `GOTOOLCHAIN=auto` 下，较旧的 `go` 第一次会自动下载该工具链；否则请从 go.dev 安装。如果希望 EXE 能立即被 Windows 看到，建议在 `/mnt/c/...` 下的目录中构建。如果你通过邮件、浏览器下载、从 `\\wsl$` 拖出等会重新写入 Mark-of-the-Web 的方式传输 exe，那份副本会再次被标记：在 WSL 中对该副本执行 `make unblock EXE=/mnt/d/Apps/dsh-launcher.exe` 即可解除，或在 Windows 上手动解除一次锁定。

## Makefile 用法

Makefile 提供了常用构建与维护目标。运行 `make help` 可以查看目标列表。

| 目标 | 说明 | 示例 |
| --- | --- | --- |
| `all`（默认） | 依次执行 `check` 和 `build`，即校验工具链后按当前 `GOOS` 构建 | `make` 或 `make all` |
| `check` | 检查 `go` 命令是否可用，不可用时报错退出 | `make check` |
| `build` | 按当前 `GOOS`/`GOARCH` 构建到 `dist/`，可通过变量覆盖 | `make build`、`make GOOS=windows build` |
| `windows` | 交叉编译 Windows amd64 GUI 可执行文件 `dist/dsh-launcher.exe`（WSL/Linux 下常用） | `make windows` |
| `cross` | `windows` 的别名 | `make cross` |
| `unblock` | 清除 `$(EXE)` 的 Windows Mark-of-the-Web（Zone.Identifier），即属性里的"解除锁定" | `make unblock EXE=/mnt/d/Apps/dsh-launcher.exe` |
| `tidy` | 整理依赖，执行 `go mod tidy` | `make tidy` |
| `fmt` | 格式化代码，执行 `go fmt ./...` | `make fmt` |
| `vet` | 静态检查，执行 `go vet ./...`（按当前 `GOOS`/`GOARCH`） | `make vet` |
| `test` | 运行测试，执行 `go test ./...` | `make test` |
| `install-service` | 在 WSL 中以 root 运行 `install-wsl-service.sh`，安装 `dsh-web.service` | `sudo make install-service` |
| `icon` | 从 `cmd/dsh-launcher/assets/dsh.ico` 重新生成 Windows 图标资源 `rsrc_windows_amd64.syso` | `make icon` |
| `clean` | 删除构建产物目录 `dist/` | `make clean` |
| `help` | 列出所有可用目标 | `make help` |

可用变量：

- `GO`：Go 可执行文件路径，默认 `go`，例如 `make GO=/usr/local/go/bin/go windows`。
- `GOOS` / `GOARCH`：目标平台，默认 `GOOS` 为宿主平台、`GOARCH` 为 `amd64`。
- `CGO_ENABLED`：默认 `0`。

说明：本启动器仅支持 Windows（`cmd/dsh-launcher` 只包含 Windows 构建文件）。在 Linux/WSL 下请使用 `make windows`；直接执行默认的 `make` 会按宿主 `GOOS=linux` 构建并因没有可构建的 Go 文件而失败。

常见流程示例：

```bash
make windows          # WSL/Linux 下交叉编译 dist/dsh-launcher.exe
make test             # 运行测试
make fmt vet          # 格式化并静态检查
make icon             # 更换图标后重新生成资源
sudo make install-service   # 在 WSL 内安装 systemd 服务
make clean            # 清理 dist/
```

## 首次运行

1. 运行 `dsh-launcher.exe`。
2. 托盘图标立即出现。启动器会启动 WSL 和服务，然后等待 HTTP 端点就绪；在此之前托盘菜单只有“退出”可用。
3. 页面就绪后打开 WebView2 窗口。
4. 默认情况下，点击关闭按钮会隐藏到托盘。可通过托盘菜单“退出”结束程序。

从 mygo 重写之前的版本升级时，请先退出旧版启动器：两者读取同一个 WebView2 配置。首次启动时，该配置会从 `%APPDATA%\DSHLauncher\WebView2` 移动到现在的位置 `%LOCALAPPDATA%\DSHLauncher\WebView2`，DSH 的登录状态随之保留。如果旧版启动器仍在运行并占用该配置，它不会被移动，新版会用启动令牌登录一个全新的配置。

## 配置

编辑与 EXE 同目录的 `config.json`。如果文件不存在，程序会创建默认配置。`start_with_windows` 会写入/删除当前用户的 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 项。

默认端点为 `http://127.0.0.1:5080/`。请保持 `url` 与 systemd 服务中传给 `dsh` 的端口（`--port 5080`）一致。

`window.width` 和 `window.height` 是窗口的尺寸，单位为 DIP。`window.remember`（默认 `true`）开启时，mygo 会在程序退出时把窗口位置、大小和最大化状态保存到 `%APPDATA%\DSHLauncher\window-state.json`，下次启动时恢复；`window.x` 和 `window.y` 只在尚无保存状态时作为初始位置使用。

`debug: true` 会启用 WebView2 DevTools（F12 / Ctrl+Shift+I）和页面的右键菜单；设为 `false` 会同时禁用两者。

`sync_titlebar_theme: true`（默认）让启动器跟随 DSH 实际渲染的配色：启动器在 document-start 阶段注入脚本，监听 `body[data-ds-dark-theme]` 与 `html[data-ds-theme-source]`，把配色方案报告给 Go，由 Go 把应用外观固定到该方案，并记入 `%APPDATA%\DSHLauncher\titlebar-theme`，下次启动从第一帧起就是正确的配色。窗口边框和托盘菜单跟随这个方案而不是 Windows 的；在 DSH 设置里切换外观时，一切立即重绘。Windows 10 2004 之前的版本上，标题栏颜色会同时通过旧版 DWM 属性设置。设为 `false` 则外观完全交给 Windows 决定。

## 重要说明 / 限制

- 这是源代码项目，不是预编译、也尚未在 Windows 上完整测试的二进制文件，需要你在自己的 Windows 机器上构建和测试。
- 必须安装 WebView2 Evergreen Runtime。Windows 11 通常已内置，否则请安装 Microsoft 的 Evergreen Runtime。
- 程序会启动 systemd 服务，但桌面窗口退出时有意不停止该服务，以便其他客户端继续访问 DSH。
- `close_to_tray` 为真时，关闭窗口只是隐藏，不会结束进程。隐藏期间页面会把内存交还给系统，再次显示时恢复。
- DSH 可以使用系统通知；它申请的摄像头、麦克风和定位一律拒绝。
- `sync_titlebar_theme` 需要 Windows 10 1809 及以上；更早的系统上标题栏会保持浅色。
- DSH 仅在 localhost 提供服务。除非确实需要将服务暴露到局域网，否则不要将监听地址改为 `0.0.0.0`。
- WebView2 的配置数据存放在 `%LOCALAPPDATA%\DSHLauncher\WebView2`。
- 窗口位置恢复是尽力而为的：mygo 只在保存的状态位于已连接的显示器上时才恢复它，否则窗口使用配置中的位置。
- 必须启用 WSL localhost 转发（现代 WSL2 默认开启）。如果 Windows 中无法访问 `127.0.0.1:5080`，请检查 `wsl --status`、WSL 网络模式和服务日志。

## 键盘快捷键

- 窗口有一条按 Alt 才会出现的菜单栏，其快捷键始终可用：F5 / Ctrl+R 刷新、Ctrl+Shift+R 强制刷新、Ctrl+Plus / Ctrl+Minus / Ctrl+0 缩放、Ctrl+P 打印。`debug: true` 另有开发者工具（F12 / Ctrl+Shift+I）和页面右键菜单；`debug: false` 两者都没有，页内查找（Ctrl+F）不提供。

## 故障排查

WSL 服务：

```powershell
wsl.exe -d Ubuntu -u root -- systemctl status dsh-web.service
wsl.exe -d Ubuntu -u root -- journalctl -u dsh-web.service -n 100 --no-pager
```

日志（以 `[mygo]` 开头的行来自框架本身，内容涉及 WebView2 和通知区域；如果 WebView2 启动失败，窗口创建 30 秒后会弹出提示，具体原因见这些行）：

```powershell
notepad "$env:APPDATA\DSHLauncher\logs\launcher.log"
```
