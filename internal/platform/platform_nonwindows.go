//go:build !windows
package platform
import (
 "errors"
 "log"
)
type Logger struct{ *log.Logger }
func NewLogger() (*Logger,error) { return nil, errors.New("Windows only") }
func (l *Logger) Close() {}
func LogPath() string { return "" }
func MessageBox(string,string) {}
func SetAutoStart(bool) error { return nil }
