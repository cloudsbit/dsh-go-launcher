package wsl

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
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
	return strings.TrimSpace(decodeWSLOutput(out)), err
}

// decodeWSLOutput normalises the bytes captured from wsl.exe. Output of the
// Linux program is forwarded as-is, but wsl.exe's own diagnostics (transport
// failures such as `Wsl/Service/0x8007274c`) are UTF-16LE. Decoding those
// keeps error messages readable instead of NUL-separated mojibake.
func decodeWSLOutput(out []byte) string {
	if len(out) >= 2 && out[0] == 0xFF && out[1] == 0xFE {
		return decodeUTF16LE(out[2:])
	}
	// Linux output is UTF-8, so it has no NUL bytes at all. A NUL-heavy odd
	// byte positions is the signature of UTF-16LE ASCII text.
	odd, pairs := 0, 0
	for i := 1; i < len(out) && pairs < 256; i += 2 {
		pairs++
		if out[i] == 0 {
			odd++
		}
	}
	if pairs >= 4 && odd*2 >= pairs {
		return decodeUTF16LE(out)
	}
	return string(out)
}

func decodeUTF16LE(b []byte) string {
	units := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		units = append(units, binary.LittleEndian.Uint16(b[i:]))
	}
	return string(utf16.Decode(units))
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

// ErrRestartUnverified reports that the restart request could not be confirmed.
// wsl.exe can lose its session with the distro mid-command (for example
// Wsl/Service/0x8007274c), and the unit is still active, so the DSH process
// may or may not have been replaced. The caller should reload the page and
// let the user retry instead of showing a hard failure.
var ErrRestartUnverified = errors.New("未能确认 DSH 服务已重启")

// RestartService replaces the running DSH process with a fresh one. The new
// process prints its own launch token, so callers must fetch the launch URL
// again instead of re-navigating to the token obtained before the restart.
//
// wsl.exe sometimes reports a transport failure after systemd has already
// executed the command, so success is decided by observing the unit's MainPID
// change rather than by wsl.exe's exit status alone; a request that provably
// did nothing is retried once.
func RestartService(ctx context.Context, distro, service string) error {
	_, err := RestartServiceSince(ctx, distro, service)
	return err
}

// RestartServiceSince is RestartService that also returns the journal cursor
// of the unit's newest entry from before the restart. FetchLaunchURLAfter
// takes it to read only the token the restarted process prints.
func RestartServiceSince(ctx context.Context, distro, service string) (string, error) {
	if distro == "" {
		distro = "Ubuntu"
	}
	if service == "" {
		service = "dsh-web.service"
	}

	// Read before anything is sent to systemd: once the restart runs, the
	// old process's last lines and the new process's first ones interleave.
	cursor := journalCursor(ctx, distro, service)

	before, pidErr := serviceMainPID(ctx, distro, service)
	canVerify := pidErr == nil && before != "" && before != "0"

	var lastErr error
	for attempt := 1; attempt <= 2; attempt++ {
		out, err := runWSL(ctx, "-d", distro, "-u", "root", "--", "systemctl", "restart", service)
		if err == nil {
			return cursor, waitActive(ctx, distro, service)
		}
		lastErr = fmt.Errorf("wsl %s systemctl restart %s: %w; output=%s", distro, service, err, out)
		if ctx.Err() != nil {
			return cursor, lastErr
		}
		if canVerify {
			if restarted, _ := waitRestarted(ctx, distro, service, before); restarted {
				// systemd did replace the process; only the wsl.exe session died.
				return cursor, nil
			}
			continue
		}
		// Without a baseline PID the only available evidence is the unit
		// state, and a still-active unit proves nothing: keep retrying.
	}

	// Both attempts lost their session. If the unit is still active the old
	// process may be serving (the restart never reached systemd) or the new one
	// may already be up; only a changed MainPID can tell when we have a
	// baseline, otherwise report the soft failure so the caller reloads.
	if active, err := isActive(ctx, distro, service); err == nil && active {
		if canVerify {
			if restarted, _ := waitRestarted(ctx, distro, service, before); restarted {
				return cursor, nil
			}
		} else {
			return cursor, fmt.Errorf("%w: %v", ErrRestartUnverified, lastErr)
		}
	}
	return cursor, lastErr
}

// serviceMainPID returns the unit's current main PID, or "0" when the unit is
// not running.
func serviceMainPID(ctx context.Context, distro, service string) (string, error) {
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := runWSL(checkCtx, "-d", distro, "-u", "root", "--",
		"systemctl", "show", "-p", "MainPID", "--value", service)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// isActive reports whether systemd considers the unit running.
func isActive(ctx context.Context, distro, service string) (bool, error) {
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := runWSL(checkCtx, "-d", distro, "-u", "root", "--", "systemctl", "is-active", service)
	return out == "active", err
}

// waitRestarted reports whether the unit's main PID moved away from before,
// i.e. systemd really replaced the process even if wsl.exe lost the session.
func waitRestarted(ctx context.Context, distro, service, before string) (bool, error) {
	deadline := time.Now().Add(20 * time.Second)
	var lastErr error
	for {
		pid, err := serviceMainPID(ctx, distro, service)
		if err == nil {
			if pid != "" && pid != "0" && pid != before {
				return true, nil
			}
		} else {
			lastErr = err
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			if lastErr == nil {
				lastErr = fmt.Errorf("main PID did not change from %s", before)
			}
			return false, lastErr
		}
		time.Sleep(700 * time.Millisecond)
	}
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
