// SPDX-License-Identifier: MIT

package quicmini

import "sync"

const (
	pnWindow32 uint64 = 1 << 32
	pnMask32   uint64 = pnWindow32 - 1
)

// PacketNumberProtector authenticates incoming packets, reconstructs 64-bit packet
// numbers from 32-bit wire fields, and enforces a 64-packet sliding anti-replay window.
type PacketNumberProtector struct {
	mu          sync.Mutex
	key         []byte
	initialized bool
	largestPN   uint64
	bitmap      uint64
}

// NewPacketNumberProtector initializes a protector with the given MAC key and initial
// largest verified packet number. If initialLargestPN > 0, the replay window is seeded
// as having already verified initialLargestPN (bitmap = 1).
func NewPacketNumberProtector(key []byte, initialLargestPN uint64) *PacketNumberProtector {
	k := make([]byte, len(key))
	copy(k, key)
	p := &PacketNumberProtector{
		key: k,
	}
	if initialLargestPN > 0 {
		p.initialized = true
		p.largestPN = initialLargestPN
		p.bitmap = 1
	}
	return p
}

// ReconstructPacketNumber expands a 32-bit wire packet number to a 64-bit packet number
// relative to the largest authenticated packet number received so far.
func ReconstructPacketNumber(largestPN uint64, truncatedPN uint32) uint64 {
	return (largestPN &^ pnMask32) | uint64(truncatedPN)
}

// SignPacket serializes p with its truncated 32-bit WirePN and HMAC-SHA256 tag.
func (p *PacketNumberProtector) SignPacket(pkt Packet) ([]byte, error) {
	pkt.WirePN = uint32(pkt.FullPN)
	return MarshalPacket(pkt, p.key)
}

// DecodeAndVerify parses raw wire bytes, reconstructs FullPN, verifies packet MAC,
// and updates the 64-packet anti-replay bitmap window.
func (p *PacketNumberProtector) DecodeAndVerify(raw []byte) (Packet, error) {
	pkt, authBody, err := UnmarshalPacket(raw)
	if err != nil {
		return Packet{}, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	var candidatePN uint64
	if !p.initialized {
		candidatePN = uint64(pkt.WirePN)
	} else {
		candidatePN = ReconstructPacketNumber(p.largestPN, pkt.WirePN)
	}

	if err := p.checkAndUpdateReplayLocked(candidatePN); err != nil {
		return Packet{}, err
	}

	if !VerifyPacketMAC(candidatePN, authBody, p.key, pkt.MAC) {
		return Packet{}, ErrAuthFailed
	}

	pkt.FullPN = candidatePN
	return pkt, nil
}

func (p *PacketNumberProtector) checkAndUpdateReplayLocked(pn uint64) error {
	if !p.initialized {
		p.initialized = true
		p.largestPN = pn
		p.bitmap = 1
		return nil
	}

	if pn > p.largestPN {
		shift := pn - p.largestPN
		if shift >= ReplayWindowBits {
			p.bitmap = 1
		} else {
			p.bitmap = (p.bitmap << shift) | 1
		}
		p.largestPN = pn
		return nil
	}

	diff := p.largestPN - pn
	if diff >= ReplayWindowBits {
		return ErrPacketTooOld
	}
	mask := uint64(1) << diff
	if p.bitmap&mask != 0 {
		return ErrReplayPacket
	}
	p.bitmap |= mask
	return nil
}

// LargestVerifiedPN returns the highest authenticated packet number accepted so far.
func (p *PacketNumberProtector) LargestVerifiedPN() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.largestPN
}

// ReplayBitmap returns the current 64-bit sliding anti-replay bitmap.
func (p *PacketNumberProtector) ReplayBitmap() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.bitmap
}

// SnapshotState returns both largestPN and replay bitmap atomically.
func (p *PacketNumberProtector) SnapshotState() (largestPN uint64, bitmap uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.largestPN, p.bitmap
}
