package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// AppName is the launcher's identity on disk and in the system: the folder
// of its logs and WebView2 profile, the Run entry and the mygo app name.
// It is deliberately the name earlier versions used, so what they left
// under it is where the launcher looks for it.
const AppName = "DSHLauncher"

type logLevel int

const (
	levelDebug logLevel = iota
	levelInfo
	levelWarn
	levelError
)

func parseLogLevel(s string) logLevel {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug", "trace":
		return levelDebug
	case "warn", "warning":
		return levelWarn
	case "error":
		return levelError
	default:
		return levelInfo
	}
}

// Logger writes to launcher.log with a level filter. A nil *Logger discards
// everything, so callers need not check for one.
type Logger struct {
	mu    sync.Mutex
	file  *os.File
	level logLevel
}

func NewLogger(levelName string) (*Logger, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(base, AppName, "logs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "launcher.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	return &Logger{file: f, level: parseLogLevel(levelName)}, nil
}

func (l *Logger) Close() {
	if l != nil && l.file != nil {
		_ = l.file.Close()
	}
}

func (l *Logger) logf(prefix, format string, v ...any) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.file, "[DSH] %s %s\n", time.Now().Format("2006/01/02 15:04:05.000000"), fmt.Sprintf(prefix+format, v...))
}

// Write makes the Logger the output of the standard logger, which mygo
// reports its own failures through (WebView2, the notification area): a GUI
// process has no console, so stderr is lost. It bypasses the level filter,
// as those lines are what a bug report needs.
func (l *Logger) Write(p []byte) (int, error) {
	if l == nil || l.file == nil {
		return len(p), nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.file.Write(p)
}

func (l *Logger) Printf(format string, v ...any) {
	if l != nil && l.level <= levelInfo {
		l.logf("", format, v...)
	}
}

func (l *Logger) Debugf(format string, v ...any) {
	if l != nil && l.level <= levelDebug {
		l.logf("[DEBUG] ", format, v...)
	}
}

func (l *Logger) Warnf(format string, v ...any) {
	if l != nil && l.level <= levelWarn {
		l.logf("[WARN] ", format, v...)
	}
}

func (l *Logger) Errorf(format string, v ...any) {
	if l != nil && l.level <= levelError {
		l.logf("[ERROR] ", format, v...)
	}
}

func LogPath() string {
	base, _ := os.UserConfigDir()
	return filepath.Join(base, AppName, "logs", "launcher.log")
}
