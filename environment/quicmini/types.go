// SPDX-License-Identifier: MIT

package quicmini

import (
	"errors"
	"time"
)

const (
	// DefaultSeed is the canonical deterministic PRNG seed for this benchmark.
	DefaultSeed uint64 = 422555

	// MaxDatagramSize is the default QUIC-like payload MTU in bytes.
	MaxDatagramSize = 1200

	// DefaultInitialCwnd is the RFC 9002 initial congestion window (10 * MSS).
	DefaultInitialCwnd = 10 * MaxDatagramSize

	// MinCwnd is the RFC 9002 minimum congestion window (2 * MSS).
	MinCwnd = 2 * MaxDatagramSize

	// ReplayWindowBits is the 64-packet anti-replay sliding bitmap width.
	ReplayWindowBits = 64

	// DefaultIdleTimeout is the default connection idle expiry timeout.
	DefaultIdleTimeout = 40 * time.Millisecond
)

var (
	ErrConnClosed     = errors.New("quicmini: connection closed")
	ErrIdleTimeout    = errors.New("quicmini: connection idle timeout")
	ErrAuthFailed     = errors.New("quicmini: packet authentication failed")
	ErrReplayPacket   = errors.New("quicmini: replayed packet number")
	ErrPacketTooOld   = errors.New("quicmini: packet number outside replay window")
	ErrInvalidFrame   = errors.New("quicmini: invalid wire packet or frame")
	ErrFinMismatch    = errors.New("quicmini: inconsistent stream final offset")
	ErrOffsetOverflow = errors.New("quicmini: stream offset overflow")
)

// PacketType identifies the top-level transport packet class.
type PacketType uint8

const (
	PacketData  PacketType = 1
	PacketAck   PacketType = 2
	PacketClose PacketType = 3
)

// ConnState represents the lifecycle state of a Conn.
type ConnState int32

const (
	StateOpen    ConnState = 0
	StateClosing ConnState = 1
	StateClosed  ConnState = 2
)

func (s ConnState) String() string {
	switch s {
	case StateOpen:
		return "open"
	case StateClosing:
		return "closing"
	case StateClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// StreamFrame carries an ordered byte slice belonging to a stream.
type StreamFrame struct {
	StreamID uint64
	Offset   uint64
	Data     []byte
	Fin      bool
}

// AckFrame acknowledges one or more received 64-bit packet numbers.
type AckFrame struct {
	LargestAcked uint64
	AckDelay     time.Duration
	AckedPackets []uint64
}

// Packet is a userspace reliable UDP datagram.
// On the wire, only WirePN (32 bits) is transmitted; FullPN is reconstructed by the receiver.
type Packet struct {
	Type   PacketType
	WirePN uint32
	FullPN uint64
	Epoch  uint32
	Stream *StreamFrame
	Ack    *AckFrame
	MAC    [32]byte
}

// SentPacket tracks metadata for an in-flight packet used by congestion control.
type SentPacket struct {
	PacketNumber  uint64
	SentAt        time.Time
	Size          int
	Retransmitted bool
	Frame         StreamFrame
}

// ConnConfig configures a Conn instance.
type ConnConfig struct {
	Key         []byte
	InitialPN   uint64
	IdleTimeout time.Duration
	MaxDatagram int
}

// ConnStats snapshots observable transport counters for a Conn.
type ConnStats struct {
	PacketsSent     uint64
	PacketsReceived uint64
	PacketsDropped  uint64
	AuthFailures    uint64
	ReplayRejects   uint64
	BytesDelivered  uint64
	LossEpochs      int
}

// SplitMix64 is a deterministic, fast PRNG used by the offline UDP simulator and fixtures.
type SplitMix64 struct {
	state uint64
}

// NewSplitMix64 returns a seeded SplitMix64 generator.
func NewSplitMix64(seed uint64) *SplitMix64 {
	return &SplitMix64{state: seed}
}

// NextUint64 advances the generator and returns the next 64-bit value.
func (s *SplitMix64) NextUint64() uint64 {
	s.state += 0x9e3779b97f4a7c15
	z := s.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// NextFloat64 returns a deterministic value in [0.0, 1.0).
func (s *SplitMix64) NextFloat64() float64 {
	return float64(s.NextUint64()>>11) / float64(uint64(1)<<53)
}

// Intn returns a deterministic integer in [0, n).
func (s *SplitMix64) Intn(n int) int {
	if n <= 0 {
		return 0
	}
	return int(s.NextUint64() % uint64(n))
}
