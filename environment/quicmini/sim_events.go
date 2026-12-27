// SPDX-License-Identifier: MIT

package quicmini

import (
	"fmt"
	"time"
)

func (s *transferSim) pumpSendWindow() error {
	for s.cc.CanSend(s.cfg.MaxDatagram) {
		if len(s.retransmitQ) > 0 {
			idx := s.retransmitQ[0]
			s.retransmitQ = s.retransmitQ[1:]
			if s.deliveredChunk[idx] || s.inFlightByChunk[idx] {
				continue
			}
			if err := s.sendChunk(idx, true); err != nil {
				return err
			}
			s.now = s.now.Add(80 * time.Microsecond)
			continue
		}
		if s.nextNewChunk < len(s.chunks) {
			idx := s.nextNewChunk
			s.nextNewChunk++
			if err := s.sendChunk(idx, false); err != nil {
				return err
			}
			s.now = s.now.Add(80 * time.Microsecond)
			continue
		}
		break
	}
	return nil
}

func (s *transferSim) sendChunk(chunkIdx int, isRetx bool) error {
	s.nextPN++
	frame := s.chunks[chunkIdx]
	raw, err := s.txProt.SignPacket(Packet{
		Type:   PacketData,
		FullPN: s.nextPN,
		Epoch:  1,
		Stream: &frame,
	})
	if err != nil {
		return err
	}

	sentTimestamp := s.now
	if !isRetx {
		s.origSendTime[chunkIdx] = s.now
	} else if orig, ok := s.origSendTime[chunkIdx]; ok {
		sentTimestamp = orig
		s.retransmissions++
	}

	pktSize := s.cfg.MaxDatagram
	if len(frame.Data) > 0 && len(frame.Data) < s.cfg.MaxDatagram {
		pktSize = len(frame.Data)
	}
	sp := SentPacket{
		PacketNumber:  s.nextPN,
		SentAt:        sentTimestamp,
		Size:          pktSize,
		Retransmitted: isRetx,
		Frame:         frame,
	}
	s.cc.OnPacketSent(s.nextPN, sentTimestamp, pktSize, isRetx)
	s.packetsSent++

	dropProb := s.cfg.LossRate
	if s.prevDropped && s.cfg.BurstLossProb > 0 {
		dropProb = s.cfg.BurstLossProb
	}
	dropped := s.cfg.LossRate > 0 && s.rng.NextFloat64() < dropProb
	s.prevDropped = dropped
	if dropped {
		s.packetsLost++
	}

	jitter := time.Duration(s.rng.Intn(400)) * time.Microsecond
	if !dropped && s.cfg.ReorderProb > 0 && s.rng.NextFloat64() < s.cfg.ReorderProb {
		jitter += 3 * time.Millisecond
	}

	s.inFlight[s.nextPN] = &simInFlight{
		pkt:       sp,
		raw:       raw,
		txAt:      s.now,
		deliverAt: s.now.Add(s.oneWay + jitter),
		dropped:   dropped,
		chunkIdx:  chunkIdx,
	}
	s.inFlightByChunk[chunkIdx] = true
	return nil
}

func (s *transferSim) advanceClock() bool {
	nextEvent := s.now.Add(10 * time.Second)
	hasEvent := false

	pns := s.sortedInFlightPNs()
	rto := s.cc.RTO() << min(s.consecRTOs, 4)
	for _, pn := range pns {
		inf := s.inFlight[pn]
		if !inf.dropped && !inf.ackScheduled && inf.deliverAt.Before(nextEvent) {
			nextEvent = inf.deliverAt
			hasEvent = true
		}
		if exp := inf.txAt.Add(rto); exp.Before(nextEvent) {
			nextEvent = exp
			hasEvent = true
		}
	}
	for _, ae := range s.ackEvents {
		if ae.arriveAt.Before(nextEvent) {
			nextEvent = ae.arriveAt
			hasEvent = true
		}
	}
	if len(s.rxAckBatch) > 0 && !s.rxLastArrival.IsZero() {
		if flushAt := s.rxLastArrival.Add(2 * time.Millisecond); flushAt.Before(nextEvent) {
			nextEvent = flushAt
			hasEvent = true
		}
	}
	if !hasEvent {
		return false
	}
	if nextEvent.After(s.now) {
		s.now = nextEvent
	}
	return true
}

func (s *transferSim) processReceiverArrivals() error {
	for _, pn := range s.sortedInFlightPNs() {
		inf := s.inFlight[pn]
		if inf.dropped || inf.ackScheduled || inf.deliverAt.After(s.now) {
			continue
		}
		inf.ackScheduled = true
		if !inf.delivered {
			inf.delivered = true
			rxPkt, err := s.rxProt.DecodeAndVerify(inf.raw)
			if err != nil {
				return fmt.Errorf("receiver verify failed at pn=%d: %w", pn, err)
			}
			if rxPkt.Stream != nil {
				if err := s.reasm.Push(*rxPkt.Stream); err != nil {
					return fmt.Errorf("reassembler push failed at pn=%d: %w", pn, err)
				}
			}
		}
		s.rxAckBatch = append(s.rxAckBatch, pn)
		if pn > s.rxLargest {
			s.rxLargest = pn
		}
		s.rxLastArrival = s.now
		if len(s.rxAckBatch) >= s.cfg.DelayedAckPackets {
			s.flushAckBatch(500 * time.Microsecond)
		}
	}
	if len(s.rxAckBatch) > 0 && !s.rxLastArrival.IsZero() && !s.rxLastArrival.Add(2*time.Millisecond).After(s.now) {
		s.flushAckBatch(2 * time.Millisecond)
	}
	return nil
}

func (s *transferSim) flushAckBatch(delay time.Duration) {
	batch := append([]uint64(nil), s.rxAckBatch...)
	s.ackEvents = append(s.ackEvents, simPendingAck{
		arriveAt:     s.now.Add(s.oneWay),
		ackedPNs:     batch,
		largestAcked: s.rxLargest,
		ackDelay:     delay,
	})
	s.rxAckBatch = s.rxAckBatch[:0]
}

func (s *transferSim) processSenderAcks() {
	remaining := s.ackEvents[:0]
	for _, ae := range s.ackEvents {
		if ae.arriveAt.After(s.now) {
			remaining = append(remaining, ae)
			continue
		}
		var acked []SentPacket
		for _, pn := range ae.ackedPNs {
			if inf, ok := s.inFlight[pn]; ok {
				acked = append(acked, inf.pkt)
				s.deliveredChunk[inf.chunkIdx] = true
				delete(s.inFlightByChunk, inf.chunkIdx)
				delete(s.inFlight, pn)
			}
		}
		if len(acked) > 0 {
			s.consecRTOs = 0
			s.cc.OnAck(acked, ae.largestAcked, ae.ackDelay, s.now)
		}
		var lost []SentPacket
		for _, pn := range s.sortedInFlightPNs() {
			inf := s.inFlight[pn]
			if pn+3 <= ae.largestAcked {
				lost = append(lost, inf.pkt)
				delete(s.inFlightByChunk, inf.chunkIdx)
				delete(s.inFlight, pn)
				if !s.deliveredChunk[inf.chunkIdx] {
					s.retransmitQ = append(s.retransmitQ, inf.chunkIdx)
				}
			}
		}
		if len(lost) > 0 {
			s.cc.OnLoss(lost, s.now)
		}
	}
	s.ackEvents = remaining
}

func (s *transferSim) processRTOs() {
	var rtoLost []SentPacket
	curRTO := s.cc.RTO() << min(s.consecRTOs, 4)
	for _, pn := range s.sortedInFlightPNs() {
		inf := s.inFlight[pn]
		if !inf.txAt.Add(curRTO).After(s.now) {
			rtoLost = append(rtoLost, inf.pkt)
			delete(s.inFlightByChunk, inf.chunkIdx)
			delete(s.inFlight, pn)
			if !s.deliveredChunk[inf.chunkIdx] {
				s.retransmitQ = append(s.retransmitQ, inf.chunkIdx)
			}
		}
	}
	if len(rtoLost) > 0 {
		s.consecRTOs++
		s.cc.OnLoss(rtoLost, s.now)
	}
}
