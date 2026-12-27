// SPDX-License-Identifier: MIT

package quicmini

import "sync"

// SimEndpoint is one side of an in-memory bidirectional UDP link.
type SimEndpoint struct {
	mu     sync.RWMutex
	closed bool
	inCh   chan []byte
	peer   *SimEndpoint
}

// NewSimLinkPair creates a connected pair of in-memory UDP endpoints.
func NewSimLinkPair(bufSize int) (*SimEndpoint, *SimEndpoint) {
	if bufSize <= 0 {
		bufSize = 256
	}
	a := &SimEndpoint{inCh: make(chan []byte, bufSize)}
	b := &SimEndpoint{inCh: make(chan []byte, bufSize)}
	a.peer = b
	b.peer = a
	return a, b
}

// Send delivers a copy of raw to the peer endpoint's receive queue.
func (e *SimEndpoint) Send(raw []byte) error {
	e.mu.RLock()
	selfClosed := e.closed
	peer := e.peer
	e.mu.RUnlock()
	if selfClosed || peer == nil {
		return ErrConnClosed
	}

	cp := make([]byte, len(raw))
	copy(cp, raw)

	peer.mu.RLock()
	defer peer.mu.RUnlock()
	if peer.closed {
		return ErrConnClosed
	}
	select {
	case peer.inCh <- cp:
		return nil
	default:
		// Simulate UDP tail-drop when receive queue is saturated.
		return nil
	}
}

// RecvCh returns the endpoint's incoming datagram channel.
func (e *SimEndpoint) RecvCh() <-chan []byte {
	return e.inCh
}

// Close closes this endpoint idempotently and unblocks any receiver waiting on RecvCh.
func (e *SimEndpoint) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	close(e.inCh)
}
