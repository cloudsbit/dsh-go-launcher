//go:build windows

package platform

import (
	"os"

	"golang.org/x/sys/windows/registry"
)

// SetAutoStart adds or removes the launcher's entry in the user's Run key,
// which starts it when the user logs in.
//
// It writes the Run entry alone, as earlier versions did, in place of mygo's
// App.SetOpenAtLogin: that also clears what Task Manager recorded when the
// user turned the entry off there, so the next launch would turn autostart
// back on against the user's choice.
func SetAutoStart(enable bool) error {
	key, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if !enable {
		if err := key.DeleteValue(AppName); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Quote the executable's path, which may contain spaces.
	return key.SetStringValue(AppName, `"`+exe+`"`)
}
