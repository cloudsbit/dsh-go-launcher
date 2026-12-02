package wsl

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

func StartService(ctx context.Context, distro, service string) error {
	if _, err := exec.LookPath("wsl.exe"); err != nil {
		return fmt.Errorf("找不到 wsl.exe：请在 Windows/WSL 环境中运行")
	}
	args := []string{"-d", distro, "-u", "root", "--", "systemctl", "start", service}
	cmd := exec.CommandContext(ctx, "wsl.exe", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("wsl %s systemctl start %s: %w; output=%s", distro, service, err, strings.TrimSpace(string(out)))
	}
	// A short settle delay avoids racing the WSL localhost forwarder on cold boot.
	time.Sleep(400 * time.Millisecond)
	return nil
}
