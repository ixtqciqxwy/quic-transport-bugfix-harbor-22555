// SPDX-License-Identifier: MIT

package quicmini_test

import (
	"runtime"
	"sync"
	"testing"
	"time"

	"quicmini"
)

func TestBug4ConcurrentCloseIdleRaceAndGoroutineLeak(t *testing.T) {
	// Let any prior test goroutines settle before recording baseline.
	runtime.GC()
	time.Sleep(10 * time.Millisecond)
	baseGoroutines := runtime.NumGoroutine()

	key := []byte("quicmini-bug4-race-auth-key-22555")
	const rounds = 20
	const closeWorkers = 32

	for round := 0; round < rounds; round++ {
		epA, epB := quicmini.NewSimLinkPair(64)
		idle := 5 * time.Millisecond
		connA := quicmini.NewConn(epA, quicmini.ConnConfig{Key: key, IdleTimeout: idle})
		connB := quicmini.NewConn(epB, quicmini.ConnConfig{Key: key, IdleTimeout: idle})

		// Exercise concurrent traffic right before simultaneous Close + idle expiry.
		var trafficWG sync.WaitGroup
		trafficWG.Add(2)
		go func() {
			defer trafficWG.Done()
			for i := 0; i < 6; i++ {
				_ = connA.SendStream(1, uint64(i*4), []byte("ping"), false)
				_ = connA.State()
			}
		}()
		go func() {
			defer trafficWG.Done()
			for i := 0; i < 6; i++ {
				_ = connB.SendStream(2, uint64(i*4), []byte("pong"), false)
				_ = connB.State()
			}
		}()

		// Align the 32-goroutine Close storm with the idle timer window on alternating rounds.
		if round%2 == 0 {
			time.Sleep(idle)
		} else {
			time.Sleep(idle / 2)
		}

		startBarrier := make(chan struct{})
		var closeWG sync.WaitGroup
		closeWG.Add(closeWorkers * 2)

		for w := 0; w < closeWorkers; w++ {
			go func() {
				defer closeWG.Done()
				<-startBarrier
				_ = connA.Close()
				_ = connA.State()
				_ = connA.CloseReason()
			}()
			go func() {
				defer closeWG.Done()
				<-startBarrier
				_ = connB.Close()
				_ = connB.State()
				_ = connB.CloseReason()
			}()
		}

		close(startBarrier)
		closeWG.Wait()
		trafficWG.Wait()

		for _, c := range []*quicmini.Conn{connA, connB} {
			select {
			case <-c.Done():
			case <-time.After(200 * time.Millisecond):
				t.Fatalf("round %d: Done() channel not closed after Close()", round)
			}
			if c.State() != quicmini.StateClosed {
				t.Fatalf("round %d: State=%v want StateClosed", round, c.State())
			}
			reason := c.CloseReason()
			if reason != quicmini.ErrConnClosed && reason != quicmini.ErrIdleTimeout {
				t.Fatalf("round %d: unexpected CloseReason=%v", round, reason)
			}
		}
	}

	// Verify zero goroutine leaks (idleLoop + recvLoop for all 40 Conns must have exited).
	deadline := time.Now().Add(300 * time.Millisecond)
	finalGoroutines := runtime.NumGoroutine()
	for finalGoroutines > baseGoroutines+2 && time.Now().Before(deadline) {
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
		finalGoroutines = runtime.NumGoroutine()
	}
	if finalGoroutines > baseGoroutines+2 {
		t.Fatalf("goroutine leak detected: baseline=%d after %d conn pairs=%d",
			baseGoroutines, rounds, finalGoroutines)
	}
}
