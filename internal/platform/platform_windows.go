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
	procSetWindowText       = user32.NewProc("SetWindowTextW")
	procCallWindowProc      = user32.NewProc("CallWindowProcW")
	procCreateIconFromResEx = user32.NewProc("CreateIconFromResourceEx")

	dwmapi                    = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")

	activeMu   sync.RWMutex
	activeView webview2.WebView
	activeHWND uintptr
	activeLog  *Logger
	activeURL  string

	closeToTrayHook    uintptr
	previousWndProc    uintptr
	closeToTrayHWND    uintptr
	closeToTrayEnabled bool
	titleBarSyncOn     bool

	// Title bar theme bookkeeping; guarded by activeMu. titleBarApplied lets
	// repeat requests collapse into a no-op, while titleBarPinned records that
	// the page reported its own scheme and OS theme changes must not win.
	titleBarDark    bool
	titleBarApplied bool
	titleBarPinned  bool
)

const (
	gwlpWndProc   = ^uint32(3) // -4 as GWLP_WNDPROC
	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
	swpFrameChg   = 0x0020
	swHide        = 0
	swShow        = 5
	swRestore     = 9
	wmClose       = 0x0010
	wmSetIcon     = 0x0080
	wmSettingChg  = 0x001A
	wmDwmColorChg = 0x0320
	iconSmall     = 0
	iconBig       = 1

	// DWMWA_USE_IMMERSIVE_DARK_MODE: 20 since Windows 10 2004 (build 19041),
	// 19 on earlier builds. Both are tried so old systems still switch.
	dwmwaImmersiveDarkMode        = 20
	dwmwaImmersiveDarkModePre2004 = 19
)

// HookCloseToTray subclasses the launcher window. It intercepts the native
// close button so that closing hides the window to the tray instead of
// destroying the WebView2 host window. When syncTitleBar is set it also
// re-applies the title bar theme as Windows reports colour changes.
func HookCloseToTray(hwnd uintptr, closeToTray, syncTitleBar bool) {
	if hwnd == 0 {
		return
	}
	closeToTrayHWND = hwnd
	closeToTrayEnabled = closeToTray
	titleBarSyncOn = syncTitleBar
	if !closeToTray && !syncTitleBar {
		// Neither feature needs the subclass; keep the stock window proc.
		return
	}
	if closeToTrayHook == 0 {
		closeToTrayHook = windows.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
			if h == closeToTrayHWND {
				switch msg {
				case wmClose:
					if closeToTrayEnabled {
						procShowWindow.Call(h, swHide)
						return 0
					}
				case wmSettingChg, wmDwmColorChg:
					// Only follow the OS while the page has not reported its
					// own resolved scheme; an explicit DSH preference wins.
					if titleBarSyncOn && !titleBarIsPinned() {
						applyTitleBarTheme(h, SystemUsesDarkTheme())
					}
				}
			}
			r, _, _ := procCallWindowProc.Call(previousWndProc, h, msg, wp, lp)
			return r
		})
	}
	previousWndProc, _, _ = procGetWindowLongPtr.Call(hwnd, uintptr(gwlpWndProc))
	procSetWindowLongPtr.Call(hwnd, uintptr(gwlpWndProc), closeToTrayHook)
}

func titleBarIsPinned() bool {
	activeMu.RLock()
	defer activeMu.RUnlock()
	return titleBarPinned
}

// SetTitleBarDark switches the native (non-client) title bar between the light
// and dark system rendering. DSH paints its own dark palette, so without this
// the window keeps a bright caption above a dark page.
//
// The call is recorded as the page-reported state, which stops the window
// procedure from overriding it on the next OS theme change.
func SetTitleBarDark(hwnd uintptr, dark bool) {
	if hwnd == 0 {
		return
	}
	activeMu.Lock()
	titleBarPinned = true
	activeMu.Unlock()
	applyTitleBarTheme(hwnd, dark)
}

// applyTitleBarTheme performs the DwmSetWindowAttribute call and repaints the
// frame. It is a no-op when the requested state is already applied.
func applyTitleBarTheme(hwnd uintptr, dark bool) {
	activeMu.Lock()
	if titleBarApplied && titleBarDark == dark {
		activeMu.Unlock()
		return
	}
	titleBarDark, titleBarApplied = dark, true
	activeMu.Unlock()

	var value int32
	if dark {
		value = 1
	}
	// Attribute 20 exists from Windows 10 2004; older builds only honour 19.
	for _, attr := range []uintptr{dwmwaImmersiveDarkMode, dwmwaImmersiveDarkModePre2004} {
		if r, _, _ := procDwmSetWindowAttribute.Call(
			hwnd, attr, uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value),
		); r == 0 {
			break
		}
	}
	// Some builds keep the old caption colour cached until the frame is
	// recalculated; SWP_FRAMECHANGED forces that without moving the window.
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChg)
}

// SystemUsesDarkTheme reports whether Windows is currently in dark app mode.
// It fails open (light) when the value is missing, which matches Windows'
// own default.
func SystemUsesDarkTheme() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	v, _, err := key.GetIntegerValue("AppsUseLightTheme")
	if err != nil {
		return false
	}
	return v == 0
}

// ApplySystemTitleBarTheme paints the title bar from the current Windows app
// theme without pinning it. The launcher calls this before the first paint so
// the frame never flashes light on a dark desktop; the page-reported scheme
// takes over as soon as the web app has resolved its own preference.
func ApplySystemTitleBarTheme(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	applyTitleBarTheme(hwnd, SystemUsesDarkTheme())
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

// SetActiveURL replaces the stored entry point. A service restart invalidates
// the launch token captured at startup, so the stored URL must be refreshed
// for later re-navigations that pass no explicit URL.
func SetActiveURL(url string) {
	activeMu.Lock()
	activeURL = url
	activeMu.Unlock()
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

// SetWindowTitle overrides the native caption of the launcher window. The page
// re-applies its own document title on the next navigation, so long-running
// tray actions use this to show progress and simply restore it afterwards.
func SetWindowTitle(title string) {
	activeMu.RLock()
	hwnd := activeHWND
	activeMu.RUnlock()
	if hwnd == 0 {
		return
	}
	t, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	procSetWindowText.Call(hwnd, uintptr(unsafe.Pointer(t)))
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
