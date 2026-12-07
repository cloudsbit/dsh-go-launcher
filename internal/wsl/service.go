package wsl

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// wslExe resolves the WSL launcher. On Windows it lives in System32, which is
// normally on PATH, but fall back to the absolute location for stripped-down
// environments. On other platforms "wsl" may be present for development/tests.
func wslExe() (string, error) {
	if runtime.GOOS == "windows" {
		if path, err := exec.LookPath("wsl.exe"); err == nil {
			return path, nil
		}
		for _, candidate := range []string{`C:\Windows\System32\wsl.exe`, `C:\Windows\SysWOW64\wsl.exe`} {
			if _, err := exec.LookPath(candidate); err == nil {
				return candidate, nil
			}
		}
		return "", fmt.Errorf("找不到 wsl.exe：请确认 WSL 已安装")
	}
	if path, err := exec.LookPath("wsl"); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("找不到 wsl：此启动器面向 Windows，WSL 仅在开发/测试中可用")
}

func runWSL(ctx context.Context, args ...string) (string, error) {
	exe, err := wslExe()
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	hideConsole(cmd)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// StartService ensures the systemd service is running. Starting an already
// active service is a no-op, so this is safe to call on every launcher start
// and from the tray's "recheck" action.
func StartService(ctx context.Context, distro, service string) error {
	if distro == "" {
		distro = "Ubuntu"
	}
	if service == "" {
		service = "dsh-web.service"
	}

	if out, err := runWSL(ctx, "-d", distro, "-u", "root", "--", "systemctl", "is-active", service); err == nil && out == "active" {
		return nil
	}

	out, err := runWSL(ctx, "-d", distro, "-u", "root", "--", "systemctl", "start", service)
	if err != nil {
		hint := ""
		if strings.Contains(strings.ToLower(out), "systemd") || strings.Contains(strings.ToLower(out), "not been booted") {
			hint = "；请在 WSL 中启用 systemd（/etc/wsl.conf 中 [boot] systemd=true）后执行 wsl --shutdown"
		}
		return fmt.Errorf("wsl %s systemctl start %s: %w%s; output=%s", distro, service, err, hint, out)
	}

	return waitActive(ctx, distro, service)
}

// RestartService replaces the running DSH process with a fresh one. The new
// process prints its own launch token, so callers must fetch the launch URL
// again instead of re-navigating to the token obtained before the restart.
func RestartService(ctx context.Context, distro, service string) error {
	if distro == "" {
		distro = "Ubuntu"
	}
	if service == "" {
		service = "dsh-web.service"
	}

	out, err := runWSL(ctx, "-d", distro, "-u", "root", "--", "systemctl", "restart", service)
	if err != nil {
		return fmt.Errorf("wsl %s systemctl restart %s: %w; output=%s", distro, service, err, out)
	}

	return waitActive(ctx, distro, service)
}

// waitActive polls until systemd reports the service as active, so callers
// never report success for a unit that failed right after being started.
func waitActive(ctx context.Context, distro, service string) error {
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		out, err := runWSL(checkCtx, "-d", distro, "-u", "root", "--", "systemctl", "is-active", service)
		if err == nil && out == "active" {
			// A short settle delay avoids racing the WSL localhost forwarder on cold boot.
			time.Sleep(400 * time.Millisecond)
			return nil
		}
		select {
		case <-checkCtx.Done():
			return fmt.Errorf("wsl %s: service %s did not become active; last output=%s", distro, service, out)
		case <-time.After(500 * time.Millisecond):
		}
	}
}
