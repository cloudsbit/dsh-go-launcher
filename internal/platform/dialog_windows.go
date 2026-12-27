//go:build windows

package platform

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                    = windows.NewLazySystemDLL("user32.dll")
	procMessageBox            = user32.NewProc("MessageBoxW")
	procSetWindowPos          = user32.NewProc("SetWindowPos")
	procDwmSetWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
)

const (
	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
	swpFrameChg   = 0x0020

	// DWMWA_USE_IMMERSIVE_DARK_MODE: 20 since Windows 10 2004 (build 19041),
	// 19 on earlier builds. Both are tried so old systems still switch.
	dwmwaImmersiveDarkMode        = 20
	dwmwaImmersiveDarkModePre2004 = 19
)

// MessageBox shows a modal error dialog without a running mygo app, for
// errors raised before or instead of the event loop. Errors raised while
// the app runs use mygo.Dialog, which keeps the main loop responsive.
func MessageBox(title, message string) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(message)
	procMessageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x10) // MB_ICONERROR
}

// SetTitleBarDark paints the native title bar of hwnd for a dark (or light)
// page with DWMWA_USE_IMMERSIVE_DARK_MODE and asks Windows to repaint the
// frame. mygo applies the system appearance to title bars, which is wrong
// for DSH: DSH owns its palette, so the launcher reports the scheme the page
// resolved and pins the frame to it.
func SetTitleBarDark(hwnd uintptr, dark bool) {
	if hwnd == 0 {
		return
	}
	var value int32
	if dark {
		value = 1
	}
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
