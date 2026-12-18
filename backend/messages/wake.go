package messages

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"go.mau.fi/whatsmeow"
)

// After the Mac wakes, a WhatsApp socket that died during sleep still looks
// connected: nothing arrives on it, and whatsmeow only gives up after three
// minutes of failed keepalives, counted on a clock that stops during sleep.
// The wake monitor closes that gap. It notices that the process did not run
// for a while, asks WhatsApp for a reply, and reconnects if none comes. The
// server's offline queue then delivers the messages that were missed.

const (
	wakePollInterval = 3 * time.Second
	// wakePauseThreshold is how late a poll must be, beyond ordinary
	// scheduling delay, to count as a pause.
	wakePauseThreshold = 5 * time.Second
	// wakeProbeTimeout allows a few seconds for Wi-Fi to come back.
	wakeProbeTimeout  = 6 * time.Second
	wakeRetryInterval = 3 * time.Second
	// wakeRetryWindow is how long to retry before leaving it to the
	// connection watchdog, which tries once a minute.
	wakeRetryWindow = time.Minute
)

// pauseDetector measures how long the process was not running between polls.
type pauseDetector struct {
	// clock must keep counting while the machine sleeps, which Go's own
	// monotonic clock does not do on macOS or Linux.
	clock    func() time.Duration
	interval time.Duration
	last     time.Duration
}

func newPauseDetector(clock func() time.Duration, interval time.Duration) *pauseDetector {
	return &pauseDetector{clock: clock, interval: interval, last: clock()}
}

// poll returns how overdue this call is, or 0 if it is roughly on time.
func (d *pauseDetector) poll() time.Duration {
	now := d.clock()
	late := now - d.last - d.interval
	d.last = now
	if late < wakePauseThreshold {
		return 0
	}
	return late
}

// wakeConn is the part of the WhatsApp client the wake check needs.
type wakeConn interface {
	IsConnected() bool
	Connect() error
	// Probe reports whether the server answered a ping before ctx ended.
	Probe(ctx context.Context) bool
	// ResetConnection drops the socket and reconnects in the background.
	ResetConnection()
}

type whatsmeowWakeConn struct{ *whatsmeow.Client }

func (c whatsmeowWakeConn) Probe(ctx context.Context) bool {
	ok, _ := c.Client.DangerousInternals().SendKeepAlive(ctx)
	return ok
}

type wakeTiming struct {
	probeTimeout, retryInterval, retryWindow time.Duration
}

// recoverConnection makes sure conn works after a pause and returns what it
// did, for the log. wanted reports whether the session should still be online.
func recoverConnection(conn wakeConn, wanted func() bool, t wakeTiming) string {
	if conn.IsConnected() {
		ctx, cancel := context.WithTimeout(context.Background(), t.probeTimeout)
		alive := conn.Probe(ctx)
		cancel()
		if alive {
			return "still connected"
		}
		if !wanted() {
			return "no longer wanted"
		}
		conn.ResetConnection()
		// The reset reconnects by itself; only step in if that fails.
		time.Sleep(t.retryInterval)
	}
	// whatsmeow's own retry may be waiting out a long backoff that built up
	// while the network was away, so connect now instead of waiting for it.
	for deadline := time.Now().Add(t.retryWindow); ; time.Sleep(t.retryInterval) {
		if !wanted() {
			return "no longer wanted"
		}
		if conn.IsConnected() {
			return "reconnected"
		}
		err := conn.Connect()
		if err == nil || errors.Is(err, whatsmeow.ErrAlreadyConnected) {
			return "reconnected"
		}
		if time.Now().After(deadline) {
			return fmt.Sprintf("not reconnected yet, watchdog will retry: %v", err)
		}
	}
}

// wakeMonitor runs recoverConnection whenever the process resumes after the
// machine slept (or after macOS stopped scheduling it for a while).
func (sm *SessionManager) wakeMonitor() {
	detector := newPauseDetector(continuousClock, wakePollInterval)
	lastTick := time.Now()
	for range time.Tick(wakePollInterval) {
		// Go's clock stops during sleep, so a large value here means the
		// process was held back while the Mac was awake, as App Nap does.
		ranFor := time.Since(lastTick)
		lastTick = time.Now()
		paused := detector.poll()
		if paused == 0 {
			continue
		}
		wakeLog("checking connection after a %s gap (awake for %s of it)", paused.Round(time.Second), ranFor.Round(time.Second))
		c := sm.client
		wanted := func() bool {
			return sm.client == c && !sm.userDisconnected.Load()
		}
		if c == nil || c.Store == nil || c.Store.ID == nil || !wanted() {
			continue // not paired or deliberately offline
		}
		// A slow recovery makes the next poll late too, which triggers one more
		// check. That is wanted: the Mac may have slept again meanwhile.
		start := time.Now()
		result := recoverConnection(whatsmeowWakeConn{c}, wanted, wakeTiming{wakeProbeTimeout, wakeRetryInterval, wakeRetryWindow})
		wakeLog("%s (%d ms)", result, time.Since(start).Milliseconds())
	}
}

func wakeLog(format string, args ...any) {
	fmt.Fprintf(os.Stdout, "[wake] %s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}
