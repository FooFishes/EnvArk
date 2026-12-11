//go:build !windows

package session

import "context"

// Supported is false: Linux and macOS keep secret files on a RAM disk and
// do not wipe them on screen lock.
const Supported = false

// Watch returns at once; there is nothing to watch.
func Watch(context.Context, func(Event)) error { return nil }
