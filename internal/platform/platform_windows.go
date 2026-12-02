//go:build windows

package platform

import (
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
	user32                 = windows.NewLazySystemDLL("user32.dll")
	procGetWindowLongPtr   = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtr   = user32.NewProc("SetWindowLongPtrW")
	procSetWindowPos       = user32.NewProc("SetWindowPos")
	procShowWindow         = user32.NewProc("ShowWindow")
	procIsZoomed           = user32.NewProc("IsZoomed")
	procReleaseCapture     = user32.NewProc("ReleaseCapture")
	procSendMessage        = user32.NewProc("SendMessageW")
	procGetWindowRect      = user32.NewProc("GetWindowRect")
	procMessageBox         = user32.NewProc("MessageBoxW")
	procGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
	procGetWindowPlacement = user32.NewProc("GetWindowPlacement")
	procSetWindowPlacement = user32.NewProc("SetWindowPlacement")
	activeMu               sync.RWMutex
	activeView             webview2.WebView
	activeHWND             uintptr
	activeLog              *Logger
	activeURL              string
	fullscreen             bool
	savedPlacement         windowPlacement
)

const (
	gwlStyle        = ^uint32(15) // -16 as GWL_STYLE (0xFFFFFFF0)
	wsCaption       = 0x00C00000
	wsThickFrame    = 0x00040000
	wsMinimizeBox   = 0x00020000
	wsMaximizeBox   = 0x00010000
	wsSysMenu       = 0x00080000
	swpFrameChanged = 0x0020
	swpNoMove       = 0x0002
	swpNoSize       = 0x0001
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swHide          = 0
	swShow          = 5
	swMinimize      = 6
	swRestore       = 9
	wmNCLButtonDown = 0x00A1
	htCaption       = 2
)

func ApplyFrameless(hwnd uintptr) {
	styleIndex := uintptr(uint32(gwlStyle))
	style, _, _ := procGetWindowLongPtr.Call(hwnd, styleIndex)
	newStyle := (style &^ wsCaption) | wsThickFrame | wsMinimizeBox | wsMaximizeBox | wsSysMenu
	procSetWindowLongPtr.Call(hwnd, styleIndex, newStyle)
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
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

func Minimize(hwnd uintptr)   { procShowWindow.Call(hwnd, swMinimize) }
func HideWindow(hwnd uintptr) { procShowWindow.Call(hwnd, swHide) }
func ShowWindow(hwnd uintptr) {
	procShowWindow.Call(hwnd, swShow)
	procShowWindow.Call(hwnd, swRestore)
}

func ToggleMaximize(hwnd uintptr) {
	zoomed, _, _ := procIsZoomed.Call(hwnd)
	if zoomed != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else {
		procShowWindow.Call(hwnd, 3)
	}
}

func BeginDrag(hwnd uintptr) {
	procReleaseCapture.Call()
	procSendMessage.Call(hwnd, wmNCLButtonDown, htCaption, 0)
}

type point struct{ X, Y int32 }
type rectNative struct{ Left, Top, Right, Bottom int32 }
type windowPlacement struct {
	Length         uint32
	Flags          uint32
	ShowCmd        uint32
	MinPosition    point
	MaxPosition    point
	NormalPosition rectNative
}

func ToggleFullscreen(hwnd uintptr) bool {
	if !fullscreen {
		savedPlacement = windowPlacement{Length: uint32(unsafe.Sizeof(windowPlacement{}))}
		procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&savedPlacement)))
		// Remove frame and maximize to the monitor work area.
		procSetWindowLongPtr.Call(hwnd, uintptr(uint32(gwlStyle)), wsThickFrame|wsMinimizeBox|wsMaximizeBox|wsSysMenu)
		procShowWindow.Call(hwnd, 3)
		fullscreen = true
	} else {
		procSetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&savedPlacement)))
		ApplyFrameless(hwnd)
		procShowWindow.Call(hwnd, swRestore)
		fullscreen = false
	}
	return fullscreen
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

func TitlebarInjection(debug bool) string {
	devtools := "e.preventDefault();"
	if debug {
		devtools = "/* WebView2 handles F12 / Ctrl+Shift+I when DevTools are enabled. */"
	}
	return `(function(){
const add=()=>{if(document.getElementById('__dsh_shell_bar'))return;
const s=document.createElement('style');
s.textContent = "#__dsh_shell_bar{height:38px;position:fixed;z-index:2147483647;left:0;right:0;top:0;display:flex;align-items:center;justify-content:space-between;background:#171b24;color:#e8edf5;font:13px Segoe UI,Arial;user-select:none;border-bottom:1px solid #303846}#__dsh_shell_bar .left{display:flex;align-items:center;gap:10px;padding-left:14px;cursor:default;flex:1;height:100%}#__dsh_shell_bar .brand{font-weight:600}#__dsh_shell_bar .hint{opacity:.55;font-size:11px}#__dsh_shell_bar .buttons{display:flex;height:100%}#__dsh_shell_bar button{width:46px;border:0;background:transparent;color:#e8edf5;font-size:14px;cursor:pointer}#__dsh_shell_bar button:hover{background:#303846}#__dsh_shell_bar button.close:hover{background:#c42b1c}html{padding-top:38px!important}";
document.documentElement.appendChild(s);
const bar=document.createElement('div');bar.id='__dsh_shell_bar';
bar.innerHTML='<div class="left"><span>◆</span><span class="brand">DeepSeek Harness</span><span class="hint">WSL · WebView2</span></div><div class="buttons"><button id="__dsh_min">─</button><button id="__dsh_max">□</button><button class="close" id="__dsh_close">×</button></div>';
document.documentElement.appendChild(bar);
bar.querySelector('.left').addEventListener('dblclick',()=>window.dshMaximize());
bar.querySelector('.left').addEventListener('mousedown',e=>{if(e.button===0)window.dshDrag()});
document.getElementById('__dsh_min').onclick=()=>window.dshMinimize();
document.getElementById('__dsh_max').onclick=()=>window.dshMaximize();
document.getElementById('__dsh_close').onclick=()=>window.dshClose();
document.addEventListener('keydown',e=>{
 if(e.key==='F11'){e.preventDefault();window.dshFullscreen();}
 if(e.key==='F12'||(e.ctrlKey&&e.shiftKey&&e.key.toLowerCase()==='i')){` + devtools + `}
});
};
if(document.readyState==='loading')document.addEventListener('DOMContentLoaded',add);else add();
new MutationObserver(()=>{if(!document.getElementById('__dsh_shell_bar'))add()}).observe(document.documentElement,{childList:true,subtree:true});
})();`
}
