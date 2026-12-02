package wsl

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// DSH prints one line at startup, e.g.:
//
//	dsh web: http://127.0.0.1:3080/?token=<launch token>
//
// The token is a fresh per-process credential that is exchanged for a signed
// browser cookie. We read it from the service journal so the launcher can do
// the first authentication automatically, without asking the user to paste it.
var launchURLLine = regexp.MustCompile(`dsh\s+web:\s+(\S+)`)

// FetchLaunchURL returns the most recent one-time authenticated URL printed by
// the DSH service in this boot. The returned string contains a secret: callers
// must keep it in memory only — never write it to config.json or the log file.
func FetchLaunchURL(ctx context.Context, distro, service string) (string, error) {
	if distro == "" {
		distro = "Ubuntu"
	}
	if service == "" {
		service = "dsh-web.service"
	}
	// Bound the lookup so a hung `wsl.exe` cannot stall startup. A missing
	// token only degrades to the plain URL, so failing fast is safe.
	lookupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// journalctl is local to the WSL distro; run as root to read the service
	// journal. -b confines the search to this boot so we never pick up a token
	// from a previous process. --no-hostname keeps the format predictable.
	out, err := runWSL(lookupCtx, "-d", distro, "-u", "root", "--",
		"journalctl", "-u", service, "-b", "--no-pager", "--no-hostname", "-n", "200")
	if err != nil {
		// Do not echo `out`: it contains the token.
		return "", fmt.Errorf("读取 dsh-web 启动日志失败: %w", err)
	}
	found, ok := parseLaunchURL(out)
	if !ok {
		return "", errors.New("未在 journal 中找到 dsh web: 启动 URL（请确认服务已启动且 --no-open 仍打印 URL）")
	}
	return found, nil
}

// parseLaunchURL extracts the last valid `dsh web:` URL carrying a token from
// journal output. Kept separate from FetchLaunchURL so it can be tested without
// a live WSL installation.
func parseLaunchURL(out string) (string, bool) {
	matches := launchURLLine.FindAllStringSubmatch(out, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		candidate := strings.TrimSpace(matches[i][1])
		u, err := url.Parse(candidate)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		if u.Query().Get("token") == "" {
			continue
		}
		return u.String(), true
	}
	return "", false
}
