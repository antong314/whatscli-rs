//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>

static id whatscliActivityToken = nil;

// Take a process-wide activity assertion so macOS App Nap never throttles
// us. Without it the OS eventually stalls this (windowless, "idle") process's
// timers — whatsmeow's keepalive and auto-reconnect stop firing, the
// WhatsApp socket dies server-side, and the backend becomes a zombie that
// still accepts gRPC but never receives another message.
//
// The "AllowingIdleSystemSleep" variant matters: plain NSActivityUserInitiated
// also stops the Mac from ever going to sleep by itself. messages/wake.go
// repairs the connection after sleep. NSActivityLatencyCritical is left out
// because it is meant for audio and video recording, and nothing here needs
// better than one-second timers.
static void whatscliDisableAppNap(void) {
    @autoreleasepool {
        whatscliActivityToken = [[[NSProcessInfo processInfo]
            beginActivityWithOptions:NSActivityUserInitiatedAllowingIdleSystemSleep
                              reason:@"maintaining live WhatsApp connection"] retain];
    }
}
*/
import "C"

func disableAppNap() {
	C.whatscliDisableAppNap()
}
