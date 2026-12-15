# DSH local fork note

This directory is a local copy of `github.com/getlantern/systray` v1.2.2
(Apache 2.0; see LICENSE). The main module uses it via a `replace` directive in
`../../go.mod`.

There are two kinds of code changes from upstream v1.2.2.

In `systray_windows.go`, `winTray.showMenu()`:

1. `TrackPopupMenu` now uses the `TPM_RIGHTBUTTON` flag, so right-button
   tracking semantics are preserved for a notification-icon context menu.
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

Changes 1-2 fix a menu that flashes and disappears; change 3 fixes a menu
that never shows up at all. All three are required for a reliable tray menu.

Everything else is kept verbatim from upstream v1.2.2. When upgrading this
fork, port these three changes forward.
