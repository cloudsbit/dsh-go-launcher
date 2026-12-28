package platform

import "path/filepath"
import "os"

// themeFile remembers the colour scheme the page pinned last run, one of
// "dark" and "light", so the launcher starts in it before the page can
// report again. It sits next to the log, under %APPDATA%\DSHLauncher.
func themeFile() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, AppName, "titlebar-theme"), nil
}

// LoadTitleBarTheme reports the scheme the page pinned last run, and whether
// there is one.
func LoadTitleBarTheme() (dark, ok bool) {
	path, err := themeFile()
	if err != nil {
		return false, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false, false
	}
	switch string(b) {
	case "dark":
		return true, true
	case "light":
		return false, true
	}
	return false, false
}

// SaveTitleBarTheme remembers the scheme the page resolved, for the next
// launch.
func SaveTitleBarTheme(dark bool) error {
	path, err := themeFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	theme := "light"
	if dark {
		theme = "dark"
	}
	return os.WriteFile(path, []byte(theme), 0600)
}
