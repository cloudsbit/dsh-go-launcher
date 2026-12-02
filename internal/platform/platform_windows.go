//go:build windows

package platform

import (
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	procGetWindowLongPtr    = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtr    = user32.NewProc("SetWindowLongPtrW")
	procSetWindowPos        = user32.NewProc("SetWindowPos")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSendMessage         = user32.NewProc("SendMessageW")
	procGetWindowRect       = user32.NewProc("GetWindowRect")
	procMessageBox          = user32.NewProc("MessageBoxW")
	procCallWindowProc      = user32.NewProc("CallWindowProcW")
	procCreateIconFromResEx = user32.NewProc("CreateIconFromResourceEx")

	activeMu   sync.RWMutex
	activeView webview2.WebView
	activeHWND uintptr
	activeLog  *Logger
	activeURL  string

	closeToTrayHook    uintptr
	previousWndProc    uintptr
	closeToTrayHWND    uintptr
	closeToTrayEnabled bool
)

const (
	gwlpWndProc   = ^uint32(3) // -4 as GWLP_WNDPROC
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
	swHide        = 0
	swShow        = 5
	swRestore     = 9
	wmClose       = 0x0010
	wmSetIcon     = 0x0080
	iconSmall     = 0
	iconBig       = 1
)

// HookCloseToTray intercepts the native close button so that closing the
// window hides it to the tray instead of destroying the WebView2 host window.
func HookCloseToTray(hwnd uintptr, enabled bool) {
	if hwnd == 0 || !enabled {
		return
	}
	closeToTrayHWND = hwnd
	closeToTrayEnabled = true
	if closeToTrayHook == 0 {
		closeToTrayHook = windows.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
			if msg == wmClose && h == closeToTrayHWND && closeToTrayEnabled {
				procShowWindow.Call(h, swHide)
				return 0
			}
			r, _, _ := procCallWindowProc.Call(previousWndProc, h, msg, wp, lp)
			return r
		})
	}
	previousWndProc, _, _ = procGetWindowLongPtr.Call(hwnd, uintptr(gwlpWndProc))
	procSetWindowLongPtr.Call(hwnd, uintptr(gwlpWndProc), closeToTrayHook)
}

// SetWindowIcon applies the ICO bytes to the window's small (titlebar/taskbar)
// and big (Alt+Tab) slots. go-webview2 creates the window with the class icon
// loaded from the embedded resource; doing it per-window as well keeps the
// taskbar correct even if the resource id is unavailable.
func SetWindowIcon(hwnd uintptr, ico []byte) {
	entries := parseICO(ico)
	if len(entries) == 0 {
		return
	}
	if e, ok := nearestIcon(entries, 16); ok {
		if h := createHIcon(ico, e); h != 0 {
			procSendMessage.Call(hwnd, wmSetIcon, iconSmall, h)
		}
	}
	if e, ok := nearestIcon(entries, 32); ok {
		if h := createHIcon(ico, e); h != 0 {
			procSendMessage.Call(hwnd, wmSetIcon, iconBig, h)
		}
	}
}

type icoEntry struct {
	width, height int
	size, offset  int
}

func parseICO(data []byte) []icoEntry {
	if len(data) < 6 || binary.LittleEndian.Uint16(data[2:4]) != 1 {
		return nil
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	entries := make([]icoEntry, 0, count)
	off := 6
	for i := 0; i < count && off+16 <= len(data); i++ {
		w, h := int(data[off]), int(data[off+1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		size := int(binary.LittleEndian.Uint32(data[off+8 : off+12]))
		offset := int(binary.LittleEndian.Uint32(data[off+12 : off+16]))
		if size > 0 && offset >= 0 && offset+size <= len(data) {
			entries = append(entries, icoEntry{width: w, height: h, size: size, offset: offset})
		}
		off += 16
	}
	return entries
}

func nearestIcon(entries []icoEntry, target int) (icoEntry, bool) {
	var best icoEntry
	bestDiff := int(^uint(0) >> 1)
	found := false
	for _, e := range entries {
		d := e.width - target
		if d < 0 {
			d = -d
		}
		if !found || d < bestDiff {
			best, bestDiff, found = e, d, true
		}
	}
	return best, found
}

func createHIcon(data []byte, e icoEntry) uintptr {
	h, _, _ := procCreateIconFromResEx.Call(
		uintptr(unsafe.Pointer(&data[e.offset])),
		uintptr(e.size),
		1,          // fIcon
		0x00030000, // hicon version
		uintptr(e.width),
		uintptr(e.height),
		0, // LR_DEFAULTCOLOR
	)
	return h
}

func AttachWindow(hwnd uintptr, logger *Logger) {
	activeMu.Lock()
	activeHWND, activeLog = hwnd, logger
	activeMu.Unlock()
}

func SetActiveWebView(w webview2.WebView, hwnd uintptr, url string, logger *Logger) {
	activeMu.Lock()
	activeView, activeHWND, activeLog, activeURL = w, hwnd, logger, url
	activeMu.Unlock()
}

func ShowWindow(hwnd uintptr) {
	procShowWindow.Call(hwnd, swShow)
	procShowWindow.Call(hwnd, swRestore)
}

type rect struct{ Left, Top, Right, Bottom int32 }

func GetWindowRect(hwnd uintptr) (int, int, int, int, bool) {
	var r rect
	ret, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if ret == 0 {
		return 0, 0, 0, 0, false
	}
	return int(r.Left), int(r.Top), int(r.Right - r.Left), int(r.Bottom - r.Top), true
}

func RestoreWindow(hwnd uintptr, x, y, width, height int) {
	procSetWindowPos.Call(hwnd, 0, uintptr(int32(x)), uintptr(int32(y)), uintptr(width), uintptr(height), swpNoZOrder|swpNoActivate)
}

func ShowActiveWindow() {
	activeMu.RLock()
	hwnd := activeHWND
	activeMu.RUnlock()
	if hwnd != 0 {
		ShowWindow(hwnd)
	}
}
func ExitActiveApp() {
	activeMu.RLock()
	w := activeView
	activeMu.RUnlock()
	if w != nil {
		w.Dispatch(func() { w.Terminate() })
	}
}

// NavigateActive reloads the launcher's current entry point on the UI thread.
// It is used by the tray "recheck" action after the service becomes healthy again.
func NavigateActive(url string) {
	activeMu.RLock()
	w, current := activeView, activeURL
	activeMu.RUnlock()
	if url == "" {
		url = current
	}
	if w != nil && url != "" {
		w.Dispatch(func() { w.Navigate(url) })
	}
}

func MessageBox(title, message string) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(message)
	procMessageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x10)
}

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

type Logger struct {
	*log.Logger
	file  *os.File
	level logLevel
}

func NewLogger(levelName string) (*Logger, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(base, "DSHLauncher", "logs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "launcher.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	return &Logger{
		Logger: log.New(f, "[DSH] ", log.LstdFlags|log.Lmicroseconds),
		file:   f,
		level:  parseLogLevel(levelName),
	}, nil
}
func (l *Logger) Close() {
	if l.file != nil {
		_ = l.file.Close()
	}
}

func (l *Logger) Printf(format string, v ...any) {
	if l.level <= levelInfo {
		l.Logger.Printf(format, v...)
	}
}
func (l *Logger) Debugf(format string, v ...any) {
	if l.level <= levelDebug {
		l.Logger.Printf("[DEBUG] "+format, v...)
	}
}
func (l *Logger) Warnf(format string, v ...any) {
	if l.level <= levelWarn {
		l.Logger.Printf("[WARN] "+format, v...)
	}
}
func (l *Logger) Errorf(format string, v ...any) {
	if l.level <= levelError {
		l.Logger.Printf("[ERROR] "+format, v...)
	}
}
func LogPath() string {
	base, _ := os.UserConfigDir()
	return filepath.Join(base, "DSHLauncher", "logs", "launcher.log")
}

func SetAutoStart(enable bool) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	name := "DSHLauncher"
	if !enable {
		if err := key.DeleteValue(name); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Quote executable path for paths containing spaces.
	value := fmt.Sprintf(`"%s"`, exe)
	return key.SetStringValue(name, value)
}
