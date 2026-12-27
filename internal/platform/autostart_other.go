//go:build !windows

package platform

// SetAutoStart is Windows only; the stub keeps the tree compiling where the
// launcher itself does not run.
func SetAutoStart(bool) error { return nil }
