# DSH local fork note

This directory is a local copy of `github.com/getlantern/systray` v1.2.2
(Apache 2.0; see LICENSE). The main module uses it via a `replace` directive in
`../../go.mod`.

The only code change from upstream v1.2.2 is in `systray_windows.go`,
`winTray.showMenu()`:

1. `TrackPopupMenu` now uses the `TPM_RIGHTBUTTON` flag, so right-button
   tracking semantics are preserved for a notification-icon context menu.
2. After `TrackPopupMenu` succeeds, the hidden systray window is "tickled"
   with `PostMessage(hWnd, WM_NULL, 0, 0)`. This is the fix documented in
   Microsoft KB135788: without it, a notification-icon menu can appear and
   immediately vanish the second time it is shown, which caused intermittent
   "right click does nothing" reports in the DSH launcher.

Everything else is kept verbatim from upstream v1.2.2. When upgrading this
fork, port these two changes forward.
