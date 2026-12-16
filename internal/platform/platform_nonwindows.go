//go:build !windows

package platform

import (
	"errors"
	"log"
)

type Logger struct{ *log.Logger }

func NewLogger(string) (*Logger, error) { return nil, errors.New("Windows only") }
func (l *Logger) Close()                {}
func (l *Logger) Printf(string, ...any) {}
func (l *Logger) Debugf(string, ...any) {}
func (l *Logger) Warnf(string, ...any)  {}
func (l *Logger) Errorf(string, ...any) {}
func LogPath() string                   { return "" }
func MessageBox(string, string)         {}
func SetWindowTitle(string)             {}
func SetAutoStart(bool) error           { return nil }
func SetTitleBarDark(uintptr, bool)     {}
func SystemUsesDarkTheme() bool         { return false }
