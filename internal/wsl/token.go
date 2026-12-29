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
//	dsh web: http://127.0.0.1:5080/?token=<launch token>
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
	// Bound the lookup so a hung `wsl.exe` cannot stall the caller. A missing
	// token only degrades to the plain URL, so failing eventually is safe.
	lookupCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		found, err := fetchLaunchURLOnce(lookupCtx, distro, service)
		if err == nil {
			return found, nil
		}
		lastErr = err
		// Right after a restart the health check can pass a beat before the
		// token line reaches the journal; re-read instead of giving up.
		if lookupCtx.Err() != nil || !errors.Is(err, errNoLaunchURL) {
			break
		}
		select {
		case <-time.After(2 * time.Second):
		case <-lookupCtx.Done():
		}
	}
	return "", lastErr
}

// errNoLaunchURL marks a successful journal read that contained no token line,
// which is worth retrying.
var errNoLaunchURL = errors.New("未在 journal 中找到 dsh web: 启动 URL（请确认服务已启动且 --no-open 仍打印 URL）")

// FetchLaunchURLAfter is FetchLaunchURL for a service that was just
// restarted: it only accepts a `dsh web:` line printed after the journal
// cursor, so it can never return the previous process's token. The health
// check passes as soon as the port listens, which can be before the new
// process prints its line; the lookup then retries until ctx ends.
func FetchLaunchURLAfter(ctx context.Context, distro, service, cursor string) (string, error) {
	if cursor == "" {
		return FetchLaunchURL(ctx, distro, service)
	}
	if distro == "" {
		distro = "Ubuntu"
	}
	if service == "" {
		service = "dsh-web.service"
	}
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		found, err := fetchLaunchURLAfterOnce(ctx, distro, service, cursor)
		if err == nil {
			return found, nil
		}
		lastErr = err
		if ctx.Err() != nil || !errors.Is(err, errNoLaunchURL) {
			break
		}
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
		}
	}
	return "", lastErr
}

func fetchLaunchURLAfterOnce(ctx context.Context, distro, service, cursor string) (string, error) {
	// --after-cursor is inclusive: the entry it names is returned too. When
	// the cursor sits on the old process's own `dsh web:` line, that line
	// would come back and pose as the new token, so it is dropped here and
	// only what the restart printed afterwards counts.
	out, err := runWSL(ctx, "-d", distro, "-u", "root", "--",
		"journalctl", "-u", service, "-b", "--no-pager", "--no-hostname",
		"--after-cursor="+cursor, "-n", "5000")
	if err != nil {
		// Do not echo `out`: it contains the token.
		return "", fmt.Errorf("读取 dsh-web 启动日志失败: %w", err)
	}
	found, ok := parseLaunchURL(out)
	if !ok {
		return "", errNoLaunchURL
	}
	return found, nil
}

// journalCursor returns the cursor of the unit's newest journal entry in
// this boot, for FetchLaunchURLAfter. An empty string when the journal has
// no entry yet (a first start), which makes FetchLaunchURLAfter accept any
// entry: there is no older process whose token could be picked up.
func journalCursor(ctx context.Context, distro, service string) string {
	if distro == "" {
		distro = "Ubuntu"
	}
	if service == "" {
		service = "dsh-web.service"
	}
	cursorCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := runWSL(cursorCtx, "-d", distro, "-u", "root", "--",
		"journalctl", "-u", service, "-b", "--no-pager", "-n", "1", "--show-cursor")
	if err != nil {
		return ""
	}
	return parseJournalCursor(out)
}

// parseJournalCursor extracts the cursor from the last line journalctl
// prints with --show-cursor, which reads `-- Cursor: <cursor>`.
func parseJournalCursor(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if rest, ok := strings.CutPrefix(line, "-- Cursor: "); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

func fetchLaunchURLOnce(ctx context.Context, distro, service string) (string, error) {
	// journalctl is local to the WSL distro; run as root to read the service
	// journal. -b confines the search to this boot so we never pick up a token
	// from a previous process. --no-hostname keeps the format predictable, and
	// the generous -n keeps a chatty service from pushing the token line out of
	// the window before the launcher gets to read it.
	out, err := runWSL(ctx, "-d", distro, "-u", "root", "--",
		"journalctl", "-u", service, "-b", "--no-pager", "--no-hostname", "-n", "5000")
	if err != nil {
		// Do not echo `out`: it contains the token.
		return "", fmt.Errorf("读取 dsh-web 启动日志失败: %w", err)
	}
	found, ok := parseLaunchURL(out)
	if !ok {
		return "", errNoLaunchURL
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
