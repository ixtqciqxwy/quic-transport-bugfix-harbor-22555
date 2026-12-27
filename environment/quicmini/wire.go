// SPDX-License-Identifier: MIT

package quicmini

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"time"
)

const (
	wireMagic0   byte = 'Q'
	wireMagic1   byte = 'M'
	wireHdrLen        = 12
	wireMACLen        = 32
	flagStream   byte = 1 << 0
	flagAck      byte = 1 << 1
	flagFin      byte = 1 << 2
	maxWireFrame      = 65536
)

// ComputePacketMAC computes HMAC-SHA256 over the full 64-bit packet number and wire body.
func ComputePacketMAC(fullPN uint64, authBody, key []byte) [32]byte {
	mac := hmac.New(sha256.New, key)
	var pnBuf [8]byte
	binary.BigEndian.PutUint64(pnBuf[:], fullPN)
	mac.Write(pnBuf[:])
	mac.Write(authBody)
	var out [32]byte
	copy(out[:], mac.Sum(nil))
	return out
}

// VerifyPacketMAC performs constant-time verification of a packet MAC.
func VerifyPacketMAC(fullPN uint64, authBody, key []byte, tag [32]byte) bool {
	expected := ComputePacketMAC(fullPN, authBody, key)
	return hmac.Equal(expected[:], tag[:])
}

// MarshalPacket encodes a Packet into canonical wire bytes carrying only the 32-bit WirePN.
func MarshalPacket(p Packet, key []byte) ([]byte, error) {
	if p.Type != PacketData && p.Type != PacketAck && p.Type != PacketClose {
		return nil, ErrInvalidFrame
	}
	flags := byte(0)
	if p.Stream != nil {
		if len(p.Stream.Data) > maxWireFrame {
			return nil, ErrInvalidFrame
		}
		flags |= flagStream
		if p.Stream.Fin {
			flags |= flagFin
		}
	}
	if p.Ack != nil {
		if len(p.Ack.AckedPackets) > 1024 {
			return nil, ErrInvalidFrame
		}
		flags |= flagAck
	}

	wirePN := uint32(p.FullPN)
	buf := make([]byte, wireHdrLen, wireHdrLen+64+wireMACLen)
	buf[0] = wireMagic0
	buf[1] = wireMagic1
	buf[2] = byte(p.Type)
	buf[3] = flags
	binary.BigEndian.PutUint32(buf[4:8], wirePN)
	binary.BigEndian.PutUint32(buf[8:12], p.Epoch)

	if p.Stream != nil {
		var sfHdr [20]byte
		binary.BigEndian.PutUint64(sfHdr[0:8], p.Stream.StreamID)
		binary.BigEndian.PutUint64(sfHdr[8:16], p.Stream.Offset)
		binary.BigEndian.PutUint32(sfHdr[16:20], uint32(len(p.Stream.Data)))
		buf = append(buf, sfHdr[:]...)
		buf = append(buf, p.Stream.Data...)
	}

	if p.Ack != nil {
		var ackHdr [14]byte
		binary.BigEndian.PutUint64(ackHdr[0:8], p.Ack.LargestAcked)
		delayUs := p.Ack.AckDelay.Microseconds()
		if delayUs < 0 {
			delayUs = 0
		}
		binary.BigEndian.PutUint32(ackHdr[8:12], uint32(delayUs))
		binary.BigEndian.PutUint16(ackHdr[12:14], uint16(len(p.Ack.AckedPackets)))
		buf = append(buf, ackHdr[:]...)
		var elem [8]byte
		for _, pn := range p.Ack.AckedPackets {
			binary.BigEndian.PutUint64(elem[:], pn)
			buf = append(buf, elem[:]...)
		}
	}

	tag := ComputePacketMAC(p.FullPN, buf, key)
	buf = append(buf, tag[:]...)
	return buf, nil
}

// UnmarshalPacket parses wire bytes without verifying the MAC or reconstructing FullPN.
// It returns the decoded Packet (with WirePN and MAC populated) and the authenticated body slice.
func UnmarshalPacket(raw []byte) (Packet, []byte, error) {
	if len(raw) < wireHdrLen+wireMACLen {
		return Packet{}, nil, ErrInvalidFrame
	}
	if raw[0] != wireMagic0 || raw[1] != wireMagic1 {
		return Packet{}, nil, ErrInvalidFrame
	}

	bodyLen := len(raw) - wireMACLen
	authBody := raw[:bodyLen]

	pkt := Packet{
		Type:   PacketType(raw[2]),
		WirePN: binary.BigEndian.Uint32(raw[4:8]),
		Epoch:  binary.BigEndian.Uint32(raw[8:12]),
	}
	copy(pkt.MAC[:], raw[bodyLen:])

	if pkt.Type != PacketData && pkt.Type != PacketAck && pkt.Type != PacketClose {
		return Packet{}, nil, ErrInvalidFrame
	}

	flags := raw[3]
	pos := wireHdrLen

	if flags&flagStream != 0 {
		if pos+20 > bodyLen {
			return Packet{}, nil, ErrInvalidFrame
		}
		sid := binary.BigEndian.Uint64(raw[pos : pos+8])
		off := binary.BigEndian.Uint64(raw[pos+8 : pos+16])
		dlen := int(binary.BigEndian.Uint32(raw[pos+16 : pos+20]))
		pos += 20
		if dlen > maxWireFrame || pos+dlen > bodyLen {
			return Packet{}, nil, ErrInvalidFrame
		}
		data := make([]byte, dlen)
		copy(data, raw[pos:pos+dlen])
		pos += dlen
		pkt.Stream = &StreamFrame{
			StreamID: sid,
			Offset:   off,
			Data:     data,
			Fin:      flags&flagFin != 0,
		}
	}

	if flags&flagAck != 0 {
		if pos+14 > bodyLen {
			return Packet{}, nil, ErrInvalidFrame
		}
		largest := binary.BigEndian.Uint64(raw[pos : pos+8])
		delayUs := binary.BigEndian.Uint32(raw[pos+8 : pos+12])
		cnt := int(binary.BigEndian.Uint16(raw[pos+12 : pos+14]))
		pos += 14
		if cnt > 1024 || pos+cnt*8 > bodyLen {
			return Packet{}, nil, ErrInvalidFrame
		}
		acked := make([]uint64, cnt)
		for i := 0; i < cnt; i++ {
			acked[i] = binary.BigEndian.Uint64(raw[pos : pos+8])
			pos += 8
		}
		pkt.Ack = &AckFrame{
			LargestAcked: largest,
			AckDelay:     time.Duration(delayUs) * time.Microsecond,
			AckedPackets: acked,
		}
	}

	if pos != bodyLen {
		return Packet{}, nil, ErrInvalidFrame
	}
	return pkt, authBody, nil
}
