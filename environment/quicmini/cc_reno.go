// SPDX-License-Identifier: MIT

package quicmini

import (
	"math"
	"sync"
	"time"
)

const (
	initialRTT = 100 * time.Millisecond
	minRTO     = 30 * time.Millisecond
	maxRTO     = 4 * time.Second
	granRTT    = 1 * time.Millisecond
)

// RenoController implements QUIC-style NewReno congestion control and RFC 6298/9002 RTT estimation.
type RenoController struct {
	mu                sync.Mutex
	maxDatagram       int
	minCwnd           int
	cwnd              int
	ssthresh          int
	bytesInFlight     int
	caAccumulator     int
	srtt              time.Duration
	rttvar            time.Duration
	minRTT            time.Duration
	latestRTT         time.Duration
	hasRTT            bool
	recoveryStartTime time.Time
	largestSentPN     uint64
	lossEpochs        int
}

// NewRenoController constructs a RenoController initialized to 10 * maxDatagram.
func NewRenoController(maxDatagram int) *RenoController {
	if maxDatagram <= 0 {
		maxDatagram = MaxDatagramSize
	}
	return &RenoController{
		maxDatagram: maxDatagram,
		minCwnd:     2 * maxDatagram,
		cwnd:        10 * maxDatagram,
		ssthresh:    math.MaxInt,
		srtt:        initialRTT,
		rttvar:      initialRTT / 2,
	}
}

// OnPacketSent records transmission of an in-flight packet.
func (c *RenoController) OnPacketSent(pn uint64, sentAt time.Time, size int, retransmitted bool) {
	_ = sentAt
	_ = retransmitted
	c.mu.Lock()
	defer c.mu.Unlock()
	if size > 0 {
		c.bytesInFlight += size
	}
	if pn > c.largestSentPN {
		c.largestSentPN = pn
	}
}

// OnAck processes newly acknowledged packets, updating RTT and growing cwnd.
func (c *RenoController) OnAck(
	acked []SentPacket,
	largestAcked uint64,
	ackDelay time.Duration,
	now time.Time,
) {
	_ = largestAcked
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, pkt := range acked {
		if pkt.Size > 0 {
			c.bytesInFlight = max(0, c.bytesInFlight-pkt.Size)
		}
		if sample := now.Sub(pkt.SentAt); sample > 0 {
			c.updateRTTLocked(sample, ackDelay)
		}
		c.growCwndLocked(pkt)
	}
}

// OnLoss processes packets declared lost and performs multiplicative decrease.
func (c *RenoController) OnLoss(lost []SentPacket, now time.Time) {
	if len(lost) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, pkt := range lost {
		if pkt.Size > 0 {
			c.bytesInFlight = max(0, c.bytesInFlight-pkt.Size)
		}
	}
	if c.recoveryStartTime.IsZero() || now.After(c.recoveryStartTime) {
		c.recoveryStartTime = now
		c.halveCwndLocked()
	}
}

func (c *RenoController) halveCwndLocked() {
	next := max(c.minCwnd, c.cwnd/2)
	c.cwnd = next
	c.ssthresh = next
	c.caAccumulator = 0
	c.lossEpochs++
}

func (c *RenoController) growCwndLocked(pkt SentPacket) {
	if !c.recoveryStartTime.IsZero() && !pkt.SentAt.After(c.recoveryStartTime) {
		return
	}
	if c.cwnd < c.ssthresh {
		c.cwnd += pkt.Size
		return
	}
	c.caAccumulator += c.maxDatagram * pkt.Size
	if c.cwnd > 0 && c.caAccumulator >= c.cwnd {
		c.cwnd += c.caAccumulator / c.cwnd
		c.caAccumulator %= c.cwnd
	}
}

func (c *RenoController) updateRTTLocked(latest, ackDelay time.Duration) {
	if latest <= 0 {
		return
	}
	c.latestRTT = latest
	if !c.hasRTT {
		c.minRTT, c.srtt, c.rttvar, c.hasRTT = latest, latest, latest/2, true
		return
	}
	if latest < c.minRTT {
		c.minRTT = latest
	}
	adjusted := latest
	if ackDelay > 0 && adjusted > c.minRTT+ackDelay {
		adjusted -= ackDelay
	}
	diff := c.srtt - adjusted
	if diff < 0 {
		diff = -diff
	}
	c.rttvar = (3*c.rttvar + diff) / 4
	c.srtt = (7*c.srtt + adjusted) / 8
}

// CongestionWindow returns the current cwnd in bytes.
func (c *RenoController) CongestionWindow() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cwnd
}

// SlowStartThreshold returns the current ssthresh in bytes.
func (c *RenoController) SlowStartThreshold() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ssthresh
}

// BytesInFlight returns the currently tracked bytes in flight.
func (c *RenoController) BytesInFlight() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytesInFlight
}

// CanSend reports whether adding packetSize bytes stays within cwnd.
func (c *RenoController) CanSend(packetSize int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytesInFlight+packetSize <= c.cwnd
}

// SmoothedRTT returns the current SRTT estimate.
func (c *RenoController) SmoothedRTT() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.srtt
}

// RTTVar returns the current RTT variance estimate.
func (c *RenoController) RTTVar() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rttvar
}

// MinRTT returns the minimum observed RTT sample.
func (c *RenoController) MinRTT() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.minRTT
}

// LossEpochs returns the number of congestion window halvings performed.
func (c *RenoController) LossEpochs() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lossEpochs
}

// RTO returns the RFC 6298 / RFC 9002 probe timeout derived from SRTT and RTTVar.
func (c *RenoController) RTO() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := max(granRTT, 4*c.rttvar)
	return min(maxRTO, max(minRTO, c.srtt+k))
}
