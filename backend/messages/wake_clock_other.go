//go:build !darwin && !linux

package messages

import "time"

var clockStart = time.Now()

// continuousClock may miss sleep here; the connection watchdog still applies.
func continuousClock() time.Duration { return time.Since(clockStart) }
