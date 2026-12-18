package messages

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPauseDetectorReportsSleepOnce(t *testing.T) {
	var now time.Duration
	d := newPauseDetector(func() time.Duration { return now }, 3*time.Second)
	for _, step := range []struct {
		advance, want time.Duration
	}{
		{3 * time.Second, 0},
		{4 * time.Second, 0}, // ordinary scheduling delay
		{13 * time.Minute, 13*time.Minute - 3*time.Second}, // the Mac slept
		{3 * time.Second, 0},
	} {
		now += step.advance
		if got := d.poll(); got != step.want {
			t.Errorf("poll after %s = %s, want %s", step.advance, got, step.want)
		}
	}
}

func TestContinuousClockAdvances(t *testing.T) {
	start := continuousClock()
	time.Sleep(20 * time.Millisecond)
	if got := continuousClock() - start; got < 15*time.Millisecond || got > 5*time.Second {
		t.Fatalf("clock advanced %s over a 20ms sleep", got)
	}
}

type fakeWakeConn struct {
	connected   bool
	alive       bool
	resetWorks  bool
	connectErrs []error
	onConnect   func()
	resets      int
	connects    int
}

func (c *fakeWakeConn) IsConnected() bool          { return c.connected }
func (c *fakeWakeConn) Probe(context.Context) bool { return c.alive }
func (c *fakeWakeConn) ResetConnection() {
	c.resets++
	c.connected = c.resetWorks
}
func (c *fakeWakeConn) Connect() error {
	c.connects++
	if c.onConnect != nil {
		c.onConnect()
	}
	if len(c.connectErrs) > 0 {
		err := c.connectErrs[0]
		c.connectErrs = c.connectErrs[1:]
		return err
	}
	c.connected = true
	return nil
}

func TestRecoverConnection(t *testing.T) {
	offline := errors.New("network is down")
	timing := wakeTiming{time.Millisecond, time.Millisecond, time.Second}
	for name, tc := range map[string]struct {
		conn             fakeWakeConn
		resets, connects int
	}{
		"live socket is left alone":          {fakeWakeConn{connected: true, alive: true}, 0, 0},
		"dead socket is reset":               {fakeWakeConn{connected: true, resetWorks: true}, 1, 0},
		"connects itself when reset fails":   {fakeWakeConn{connected: true}, 1, 1},
		"dropped socket connects right away": {fakeWakeConn{}, 0, 1},
		"retries until the network is back":  {fakeWakeConn{connectErrs: []error{offline, offline}}, 0, 3},
	} {
		t.Run(name, func(t *testing.T) {
			conn := tc.conn
			recoverConnection(&conn, func() bool { return true }, timing)
			if !conn.connected || conn.resets != tc.resets || conn.connects != tc.connects {
				t.Fatalf("connected=%v resets=%d connects=%d, want true/%d/%d",
					conn.connected, conn.resets, conn.connects, tc.resets, tc.connects)
			}
		})
	}
}

func TestRecoverConnectionGivesUpAfterWindow(t *testing.T) {
	conn := &fakeWakeConn{}
	conn.onConnect = func() { conn.connectErrs = []error{errors.New("network is down")} }
	done := make(chan struct{})
	go func() {
		recoverConnection(conn, func() bool { return true }, wakeTiming{time.Millisecond, time.Millisecond, 20 * time.Millisecond})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("never handed over to the watchdog")
	}
}

func TestRecoverConnectionRespectsDisconnect(t *testing.T) {
	wanted := true
	conn := &fakeWakeConn{connectErrs: []error{errors.New("network is down")}}
	conn.onConnect = func() { wanted = false } // user disconnects mid-retry
	recoverConnection(conn, func() bool { return wanted }, wakeTiming{time.Millisecond, time.Millisecond, time.Second})
	if conn.connected || conn.connects != 1 {
		t.Fatalf("connected=%v connects=%d after the user disconnected", conn.connected, conn.connects)
	}
}
