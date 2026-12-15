# DSH local fork note

This directory is a local copy of `github.com/getlantern/systray` v1.2.2
(Apache 2.0; see LICENSE). The main module uses it via a `replace` directive in
`../../go.mod`.

Local changes from upstream v1.2.2:

In `systray_windows.go`, `winTray.showMenu()`:

1. `TrackPopupMenu` now uses `TPM_BOTTOMALIGN|TPM_RIGHTALIGN|TPM_RIGHTBUTTON`
   (the upstream flag constant had the wrong value — 0x0008 is
   `TPM_RIGHTALIGN`, `TPM_RIGHTBUTTON` is 0x0002), and the call is guarded
   against re-entry, reads `menus[0]` under `muMenus`, and checks/logs
   `GetCursorPos`/`TrackPopupMenu` failures.
2. After `TrackPopupMenu` succeeds, the hidden systray window is "tickled"
   with `PostMessage(hWnd, WM_NULL, 0, 0)`. This is the fix documented in
   Microsoft KB135788: without it, a notification-icon menu can appear and
   immediately vanish the second time it is shown.

In `systray.go`, `Run()`:

3. `Run()` now calls `runtime.LockOSThread()` for its own goroutine and
   defers `UnlockOSThread()`. Upstream v1.2.2 only locks the main goroutine in
   `init()`; when `Run()` is invoked from a child goroutine (as the DSH
   launcher does, because WebView2 owns the main goroutine), Windows ties the
   tray window's message queue to the thread that created it, so the Go
   scheduler must not migrate that goroutine between the `CreateWindowEx` in
   `registerSystray()` and the `GetMessage` loop in `nativeLoop()`. Without
   this pin, `WM_RBUTTONUP` can be delivered to the creating thread's queue
   while `GetMessage` drains another thread's queue, so the context menu
   intermittently never appears. This is the primary root cause of the
   "right click sometimes does nothing" reports.

4. `showMenu()` now checks the `SetForegroundWindow` result and falls back to
   attaching the tray thread to the foreground thread's input queue so the
   menu gets focus and dismisses on outside clicks. `PostMessage(WM_NULL)` is
   always sent after `TrackPopupMenu`, success or failure.
5. `wndProc` now decodes the notification callback with
   `uint32(lParam & 0xFFFF)`, logs `showMenu` errors, and also handles
   `WM_CONTEXTMENU` (keyboard menu invocation).
6. `MenuItem.ClickedCh` is buffered (cap 1) so a click arriving while the
   consumer goroutine is busy is not dropped by the non-blocking send.
7. `onReady` runs synchronously on the Windows tray thread (`readyCallback`
   in `systray_windows.go`), so menu items are created for the window owned
   by that thread instead of racing from another goroutine; other platforms
   keep the upstream separate-goroutine behavior.
8. `SetErrorOutput(io.Writer)` exposes golog's outputs so the launcher can
   route systray diagnostics into its log file (GUI builds have no console).

Changes 1-2 fix a menu that flashes and disappears; change 3 fixes a menu
that never shows up at all. 4-8 harden the path and make failures visible.
All are required for a reliable tray menu.

Everything else is kept verbatim from upstream v1.2.2. When upgrading this
fork, port these changes forward.
