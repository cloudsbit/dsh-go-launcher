package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Config is the launcher's on-disk configuration.
//
// SyncTitleBarTheme makes the native window frame follow the page's resolved
// colour scheme. Load starts from defaults(), so a config.json written by an
// older version (key absent) keeps the feature enabled.
type Config struct {
	WSLDistro             string       `json:"wsl_distro"`
	ServiceName           string       `json:"service_name"`
	URL                   string       `json:"url"`
	StartupTimeoutSeconds int          `json:"startup_timeout_seconds"`
	PollIntervalMS        int          `json:"poll_interval_ms"`
	Window                WindowConfig `json:"window"`
	StartWithWindows      bool         `json:"start_with_windows"`
	CloseToTray           bool         `json:"close_to_tray"`
	SyncTitleBarTheme     bool         `json:"sync_titlebar_theme"`
	Debug                 bool         `json:"debug"`
	LogLevel              string       `json:"log_level"`
}
type WindowConfig struct {
	Width    int  `json:"width"`
	Height   int  `json:"height"`
	X        int  `json:"x"`
	Y        int  `json:"y"`
	Remember bool `json:"remember"`
}

func defaults() Config {
	return Config{
		WSLDistro: "Ubuntu", ServiceName: "dsh-web.service",
		URL: "http://127.0.0.1:5080/", StartupTimeoutSeconds: 120,
		PollIntervalMS:   1500,
		Window:           WindowConfig{Width: 1440, Height: 900, X: -1, Y: -1, Remember: true},
		StartWithWindows: true, CloseToTray: true, SyncTitleBarTheme: true, Debug: true, LogLevel: "info",
	}
}

func Load() (Config, string, error) {
	exe, err := os.Executable()
	if err != nil {
		return Config{}, "", err
	}
	path := filepath.Join(filepath.Dir(exe), "config.json")
	c := defaults()
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			if err := Save(path, c); err != nil {
				return c, path, err
			}
			return c, path, nil
		}
		return c, path, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, path, err
	}
	if c.WSLDistro == "" {
		c.WSLDistro = "Ubuntu"
	}
	if c.ServiceName == "" {
		c.ServiceName = "dsh-web.service"
	}
	if c.URL == "" {
		c.URL = "http://127.0.0.1:5080/"
	}
	if c.StartupTimeoutSeconds <= 0 {
		c.StartupTimeoutSeconds = 120
	}
	if c.PollIntervalMS <= 0 {
		c.PollIntervalMS = 1500
	}
	if c.Window.Width < 640 {
		c.Window.Width = 1440
	}
	if c.Window.Height < 480 {
		c.Window.Height = 900
	}
	return c, path, nil
}

func Save(path string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
