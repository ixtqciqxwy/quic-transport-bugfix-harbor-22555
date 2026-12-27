// SPDX-License-Identifier: MIT

package quicmini

import (
	"sync"
	"sync/atomic"
	"time"
)

// Conn is a userspace reliable UDP connection state machine coupling packet authentication,
// stream reassembly, congestion control, and idle-timeout lifecycle management.
type Conn struct {
	ep           *SimEndpoint
	protector    *PacketNumberProtector
	reassembler  *StreamReassembler
	cc           *RenoController
	idleTimeout  time.Duration
	maxDatagram  int
	nextSendPN   atomic.Uint64
	doneCh       chan struct{}
	closed       bool
	state        ConnState
	closeErr     error
	lastActivity time.Time
	statsMu      sync.Mutex
	stats        ConnStats
}

// NewConn creates a new Conn bound to ep and starts background receive and idle watchdog loops.
func NewConn(ep *SimEndpoint, cfg ConnConfig) *Conn {
	maxDG := cfg.MaxDatagram
	if maxDG <= 0 {
		maxDG = MaxDatagramSize
	}
	c := &Conn{
		ep:           ep,
		protector:    NewPacketNumberProtector(cfg.Key, cfg.InitialPN),
		reassembler:  NewStreamReassembler(),
		cc:           NewRenoController(maxDG),
		idleTimeout:  cfg.IdleTimeout,
		maxDatagram:  maxDG,
		doneCh:       make(chan struct{}),
		state:        StateOpen,
		lastActivity: time.Now(),
	}
	c.nextSendPN.Store(cfg.InitialPN)

	go c.recvLoop()
	if c.idleTimeout > 0 {
		go c.idleLoop()
	}
	return c
}

// SendStream segments and transmits data on streamID using the connection's packet protector.
func (c *Conn) SendStream(streamID uint64, offset uint64, data []byte, fin bool) error {
	if c.closed || c.state != StateOpen {
		return ErrConnClosed
	}

	pn := c.nextSendPN.Add(1)
	pkt := Packet{
		Type:   PacketData,
		FullPN: pn,
		Epoch:  1,
		Stream: &StreamFrame{
			StreamID: streamID,
			Offset:   offset,
			Data:     data,
			Fin:      fin,
		},
	}

	raw, err := c.protector.SignPacket(pkt)
	if err != nil {
		return err
	}

	c.lastActivity = time.Now()
	c.cc.OnPacketSent(pn, time.Now(), len(raw), false)
	if err := c.ep.Send(raw); err != nil {
		return err
	}

	c.statsMu.Lock()
	c.stats.PacketsSent++
	c.statsMu.Unlock()
	return nil
}

// Close closes the connection and signals shutdown to callers.
func (c *Conn) Close() error {
	return c.closeWithReason(ErrConnClosed)
}

func (c *Conn) closeWithReason(reason error) error {
	if c.closed {
		return c.closeErr
	}
	c.state = StateClosing
	c.closed = true
	c.closeErr = reason
	c.state = StateClosed
	close(c.doneCh)
	return nil
}

func (c *Conn) recvLoop() {
	for {
		raw, ok := <-c.ep.RecvCh()
		if !ok {
			return
		}
		if c.closed {
			return
		}
		pkt, err := c.protector.DecodeAndVerify(raw)
		if err != nil {
			c.statsMu.Lock()
			c.stats.PacketsDropped++
			switch err {
			case ErrAuthFailed:
				c.stats.AuthFailures++
			case ErrReplayPacket, ErrPacketTooOld:
				c.stats.ReplayRejects++
			}
			c.statsMu.Unlock()
			continue
		}

		c.lastActivity = time.Now()
		c.statsMu.Lock()
		c.stats.PacketsReceived++
		c.statsMu.Unlock()

		if pkt.Type == PacketClose {
			_ = c.closeWithReason(ErrConnClosed)
			return
		}
		if pkt.Stream != nil {
			if err := c.reassembler.Push(*pkt.Stream); err == nil {
				c.statsMu.Lock()
				c.stats.BytesDelivered = c.reassembler.NextOffset()
				c.statsMu.Unlock()
			}
		}
	}
}

func (c *Conn) idleLoop() {
	interval := c.idleTimeout / 4
	if interval < time.Millisecond {
		interval = time.Millisecond
	}
	ticker := time.NewTicker(interval)
	for range ticker.C {
		if c.closed {
			return
		}
		if time.Since(c.lastActivity) >= c.idleTimeout {
			_ = c.closeWithReason(ErrIdleTimeout)
			return
		}
	}
}

// Done returns a channel that is closed once the connection enters StateClosed.
func (c *Conn) Done() <-chan struct{} {
	return c.doneCh
}

// State returns the current lifecycle state of the connection.
func (c *Conn) State() ConnState {
	return c.state
}

// CloseReason returns the error that caused the connection to close, or nil if open.
func (c *Conn) CloseReason() error {
	return c.closeErr
}

// Reassembler returns the connection's stream reassembler.
func (c *Conn) Reassembler() *StreamReassembler {
	return c.reassembler
}

// Protector returns the connection's packet number protector.
func (c *Conn) Protector() *PacketNumberProtector {
	return c.protector
}

// Controller returns the connection's Reno congestion controller.
func (c *Conn) Controller() *RenoController {
	return c.cc
}

// Stats returns a point-in-time snapshot of connection counters.
func (c *Conn) Stats() ConnStats {
	c.statsMu.Lock()
	defer c.statsMu.Unlock()
	st := c.stats
	st.BytesDelivered = c.reassembler.NextOffset()
	st.LossEpochs = c.cc.LossEpochs()
	return st
}
