package wsl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// DSHPackage is the npm package the dsh binary of the service comes from.
const DSHPackage = "@deepseek-ai/dsh"

// servicePath is the PATH dsh-web.service runs with (install-wsl-service.sh).
// node and npm live in /root/n/bin, which a plain `wsl -u root` command does
// not have on its PATH, so every npm call repeats it.
const servicePath = "/root/n/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// InstalledDSHVersion returns the version of the globally installed
// @deepseek-ai/dsh, as npm reports it, e.g. "0.4.0-rc.2".
func InstalledDSHVersion(ctx context.Context, distro string) (string, error) {
	if distro == "" {
		distro = "Ubuntu"
	}
	stdout, stderr, err := runWSLSplit(ctx, "-d", distro, "-u", "root", "--",
		"env", "PATH="+servicePath, "npm", "ls", "-g", "--depth=0", "--json", DSHPackage)
	if version, ok := parseNPMGlobalVersion(stdout); ok {
		return version, nil
	}
	if err != nil {
		if json.Valid([]byte(stdout)) {
			// npm answered with a report that has no such package, and
			// failed for that reason alone.
			return "", errors.New("WSL 中没有全局安装的 " + DSHPackage)
		}
		return "", fmt.Errorf("读取 WSL 中已安装的 dsh 版本失败: %w; output=%s", err, tail(stderr))
	}
	return "", errors.New("WSL 中没有全局安装的 " + DSHPackage)
}

// InstallDSH installs a version of @deepseek-ai/dsh globally, the same
// command a user would run in WSL:
//
//	npm install -g @deepseek-ai/dsh@v0.4.0-rc.2
//
// It returns npm's output, which the caller shows when the install failed.
func InstallDSH(ctx context.Context, distro, version string) (string, error) {
	if distro == "" {
		distro = "Ubuntu"
	}
	if version == "" || strings.HasPrefix(version, "-") {
		return "", fmt.Errorf("无效的版本号 %q", version)
	}
	stdout, stderr, err := runWSLSplit(ctx, "-d", distro, "-u", "root", "--",
		"env", "PATH="+servicePath, "npm", "install", "-g", DSHPackage+"@"+version)
	out := strings.TrimSpace(stdout + "\n" + stderr)
	if err != nil {
		return out, fmt.Errorf("npm install -g %s@%s 失败: %w; output=%s", DSHPackage, version, err, tail(out))
	}
	return out, nil
}

// maxOutput bounds what an error carries: npm's output can run to thousands
// of lines, which no dialog can show.
const maxOutput = 2000

func tail(s string) string {
	r := []rune(s)
	if len(r) <= maxOutput {
		return s
	}
	return "…\n" + string(r[len(r)-maxOutput:])
}

// parseNPMGlobalVersion reads the version of DSHPackage from the JSON of
// `npm ls -g --depth=0 --json <package>`.
func parseNPMGlobalVersion(out string) (string, bool) {
	var doc struct {
		Dependencies map[string]struct {
			Version string `json:"version"`
		} `json:"dependencies"`
	}
	if json.Unmarshal([]byte(out), &doc) != nil {
		return "", false
	}
	dep, ok := doc.Dependencies[DSHPackage]
	if !ok || dep.Version == "" {
		return "", false
	}
	return dep.Version, true
}

// runWSLSplit is runWSL with the two streams kept apart: npm writes the JSON
// of `ls --json` to standard output and its warnings to standard error, and
// only the former can be parsed.
func runWSLSplit(ctx context.Context, args ...string) (stdout, stderr string, err error) {
	exe, err := wslExe()
	if err != nil {
		return "", "", err
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	hideConsole(cmd)
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err = cmd.Run()
	return strings.TrimSpace(decodeWSLOutput(out.Bytes())), strings.TrimSpace(decodeWSLOutput(errOut.Bytes())), err
}
