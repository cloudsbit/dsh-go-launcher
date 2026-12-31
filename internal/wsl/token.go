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
		out, err := fetchLaunchLines(lookupCtx, distro, service)
		if err == nil {
			if found, ok := parseLaunchURL(out); ok {
				return found, nil
			}
			err = errNoLaunchURL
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

// DistroNow returns the distro's own clock in the form journalctl's --since
// takes. A caller that is about to restart the service reads it first and
// hands it to FetchLaunchURLSince: the Windows clock can drift from the
// distro's after a suspend, and it is the distro's that journalctl compares
// against.
func DistroNow(ctx context.Context, distro string) (string, error) {
	if distro == "" {
		distro = "Ubuntu"
	}
	nowCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := runWSL(nowCtx, "-d", distro, "-u", "root", "--", "date", "-Is")
	if err != nil {
		return "", fmt.Errorf("读取 WSL 时间失败: %w", err)
	}
	return out, nil
}

// FetchLaunchURLSince returns the last launch URL printed after since, the
// distro's clock as DistroNow reported it just before a restart: the restarted
// process prints its own token, and every line of the process it replaced is
// older. It polls until the line appears or ctx ends.
func FetchLaunchURLSince(ctx context.Context, distro, service, since string) (string, error) {
	if since == "" {
		return "", errors.New("未获取到重启前的时间，无法确认新启动令牌")
	}
	if distro == "" {
		distro = "Ubuntu"
	}
	if service == "" {
		service = "dsh-web.service"
	}
	// DSH prints its launch line well after the port answers (about 7 s after
	// systemd "Started" on this host), and slower while plugins load. Poll
	// until it appears, bounded by the caller ctx and a 45 s ceiling.
	deadline := time.Now().Add(45 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	var lastErr error
	for {
		out, err := runWSL(ctx, "-d", distro, "-u", "root", "--",
			"journalctl", "-u", service, "-b", "--no-pager", "--no-hostname",
			"--since", since, "--grep", "dsh web:", "-n", "200")
		if err == nil {
			if found, ok := parseLaunchURL(out); ok {
				return found, nil
			}
			err = errNoLaunchURL
		} else {
			// Do not echo `out`: it contains the token.
			err = fmt.Errorf("读取 dsh-web 启动日志失败: %w", err)
		}
		lastErr = err
		// A wsl.exe session can drop while systemd restarts the unit, so a
		// failed read is retried as well, until the deadline.
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return "", lastErr
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return "", lastErr
		}
	}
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
		// Never fall back to FetchLaunchURL here: right after a restart the
		// last launch line in the journal is still the old process token,
		// and navigating to it is what left the page unauthorized.
		return "", errors.New("未获取到重启前的 journal 游标，无法确认新启动令牌")
	}
	if distro == "" {
		distro = "Ubuntu"
	}
	if service == "" {
		service = "dsh-web.service"
	}
	// DSH prints its launch line well after the port answers (about 7 s after
	// systemd "Started" on this host, 5 s after the port listens), and slower
	// while plugins load. Poll until it appears, bounded by the caller ctx
	// and a 45 s ceiling so a format change cannot stall a restart.
	deadline := time.Now().Add(45 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	var lastErr error
	for {
		found, err := fetchLaunchURLAfterOnce(ctx, distro, service, cursor)
		if err == nil {
			return found, nil
		}
		lastErr = err
		// A wsl.exe session can drop while systemd restarts the unit, so a
		// failed read is retried as well, until the deadline.
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return "", lastErr
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return "", lastErr
		}
	}
}

func fetchLaunchURLAfterOnce(ctx context.Context, distro, service, cursor string) (string, error) {
	// --after-cursor is exclusive (verified on systemd 255): the entry the
	// cursor names is not returned, only entries after it. Even a cursor
	// sitting on the old process's own launch line cannot yield that token.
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
// cannot be read or has no entry yet, in which case FetchLaunchURLAfter
// refuses to guess.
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
// prints with --show-cursor. The marker case varies by systemd version:
// systemd 255 prints lowercase "-- cursor: ", older ones "-- Cursor: ".
func parseJournalCursor(out string) string {
	const marker = "-- cursor: "
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if len(line) >= len(marker) && strings.EqualFold(line[:len(marker)], marker) {
			if cur := strings.TrimSpace(line[len(marker):]); strings.HasPrefix(cur, "s=") {
				return cur
			}
		}
	}
	return ""
}

// fetchLaunchLines reads the unit's journal entries that carry a launch URL,
// oldest first. journalctl is local to the WSL distro; run as root to read the
// service journal, and -b confines the search to this boot so a token from a
// previous boot is never picked up.
//
// --grep makes journalctl search the whole boot for the line and then keep the
// last few matches, so a chatty service cannot push the launch line out of
// reach, as it does with a plain -n window. A systemd without --grep, or a
// journal that cannot be searched, falls back to that window.
func fetchLaunchLines(ctx context.Context, distro, service string) (string, error) {
	out, err := runWSL(ctx, "-d", distro, "-u", "root", "--",
		"journalctl", "-u", service, "-b", "--no-pager", "--no-hostname",
		"--grep", "dsh web:", "-n", "200")
	if err != nil {
		out, err = runWSL(ctx, "-d", distro, "-u", "root", "--",
			"journalctl", "-u", service, "-b", "--no-pager", "--no-hostname", "-n", "5000")
	}
	if err != nil {
		// Do not echo `out`: it contains the token.
		return "", fmt.Errorf("读取 dsh-web 启动日志失败: %w", err)
	}
	return out, nil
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
