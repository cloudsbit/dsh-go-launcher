// Package update reads the DSH releases published on GitHub and tells which
// of them are newer than the version installed in WSL.
package update

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// releasesURL lists the releases of the DSH repository, newest first.
const releasesURL = "https://api.github.com/repos/deepseek-ai/deepseek-harness/releases?per_page=100"

// Release is a published DSH release. Version is the tag without the "dsh-"
// prefix, e.g. "v0.4.0-rc.2", which is what npm installs.
type Release struct {
	Version string
	URL     string
}

// Fetch reads the published releases, newest version first. Drafts and tags
// that do not name a semantic version are left out.
func Fetch(ctx context.Context) ([]Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releasesURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	// The GitHub API rejects a request that names no user agent.
	req.Header.Set("User-Agent", "dsh-go-launcher")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("读取 GitHub releases 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub releases 返回 %s", resp.Status)
	}
	return parseReleases(resp.Body)
}

func parseReleases(r io.Reader) ([]Release, error) {
	var raw []struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Draft   bool   `json:"draft"`
	}
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, fmt.Errorf("解析 GitHub releases 失败: %w", err)
	}
	type entry struct {
		release Release
		version version
	}
	entries := make([]entry, 0, len(raw))
	for _, r := range raw {
		name := strings.TrimPrefix(r.TagName, "dsh-")
		v, err := parseVersion(name)
		if r.Draft || err != nil {
			continue
		}
		entries = append(entries, entry{Release{Version: name, URL: r.HTMLURL}, v})
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].version.compare(entries[j].version) > 0 })
	out := make([]Release, len(entries))
	for i, e := range entries {
		out[i] = e.release
	}
	return out, nil
}

// NewerThan returns the releases whose version is greater than current, in
// the order given, which Fetch makes newest first. current is the version as
// npm reports it, e.g. "0.4.0-rc.2".
func NewerThan(releases []Release, current string) ([]Release, error) {
	cur, err := parseVersion(current)
	if err != nil {
		return nil, fmt.Errorf("无法解析当前版本 %q: %w", current, err)
	}
	var out []Release
	for _, r := range releases {
		v, err := parseVersion(r.Version)
		if err != nil {
			continue
		}
		if v.compare(cur) > 0 {
			out = append(out, r)
		}
	}
	return out, nil
}

// version is a semantic version: three numbers and the dot-separated
// identifiers of its pre-release, empty for a final release.
type version struct {
	core [3]int
	pre  []string
}

// parseVersion reads a version as it is written in a release tag or by npm:
// a "v" prefix and build metadata are allowed and dropped.
func parseVersion(s string) (version, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	core, pre := s, ""
	if i := strings.IndexByte(s, '-'); i >= 0 {
		core, pre = s[:i], s[i+1:]
		if pre == "" {
			return version{}, fmt.Errorf("%q 的预发布标识为空", s)
		}
	}
	var v version
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return version{}, fmt.Errorf("%q 不是三段式版本号", s)
	}
	for i, p := range parts {
		if !isDigits(p) {
			return version{}, fmt.Errorf("%q 的版本号段 %q 不是数字", s, p)
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return version{}, fmt.Errorf("%q 的版本号段 %q 过大", s, p)
		}
		v.core[i] = n
	}
	if pre != "" {
		v.pre = strings.Split(pre, ".")
		for _, id := range v.pre {
			if !isIdentifier(id) {
				return version{}, fmt.Errorf("%q 的预发布标识 %q 非法", s, id)
			}
		}
	}
	return v, nil
}

// compare orders two versions the way semver does: a pre-release ranks below
// the release it leads to, and "rc.10" above "rc.2".
func (v version) compare(o version) int {
	for i := range v.core {
		if c := cmp.Compare(v.core[i], o.core[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(v.pre) == 0 && len(o.pre) == 0:
		return 0
	case len(v.pre) == 0:
		return 1
	case len(o.pre) == 0:
		return -1
	}
	for i := 0; i < min(len(v.pre), len(o.pre)); i++ {
		if c := comparePre(v.pre[i], o.pre[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(v.pre), len(o.pre))
}

func comparePre(a, b string) int {
	aNum, bNum := isDigits(a), isDigits(b)
	switch {
	case aNum && bNum:
		return compareNumeric(a, b)
	case aNum:
		return -1 // a numeric identifier ranks below an alphanumeric one
	case bNum:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

// compareNumeric orders two runs of digits by value, whatever their length.
func compareNumeric(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if c := cmp.Compare(len(a), len(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		digit := c >= '0' && c <= '9'
		letter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !digit && !letter && c != '-' {
			return false
		}
	}
	return true
}
