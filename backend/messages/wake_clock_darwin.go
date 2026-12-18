package messages

import (
	"time"

	"golang.org/x/sys/unix"
)

// continuousClock counts time including sleep.
func continuousClock() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC_RAW, &ts); err != nil {
		return 0
	}
	return time.Duration(ts.Nano())
}
