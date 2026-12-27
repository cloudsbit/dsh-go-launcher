//go:build !windows

package platform

// MessageBox and SetTitleBarDark are Windows only; these stubs keep the
// tree compiling where the launcher itself does not run.
func MessageBox(string, string)     {}
func SetTitleBarDark(uintptr, bool) {}
