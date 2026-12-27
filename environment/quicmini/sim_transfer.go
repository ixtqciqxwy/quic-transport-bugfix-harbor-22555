// SPDX-License-Identifier: MIT

package quicmini

import (
	"sort"
	"time"
)

// TransferSimConfig configures a deterministic virtual-time reliable transfer over a lossy link.
type TransferSimConfig struct {
	Seed              uint64
	Payload           []byte
	Key               []byte
	InitialPN         uint64
	BaseRTT           time.Duration
	LossRate          float64
	BurstLossProb     float64
	ReorderProb       float64
	DelayedAckPackets int
	MaxDatagram       int
}

// TransferSimResult captures verifiable transfer throughput, RTT, loss, and integrity metrics.
type TransferSimResult struct {
	BytesDelivered  uint64
	SimDuration     time.Duration
	GoodputBps      float64
	PacketsSent     int
	PacketsLost     int
	Retransmissions int
	CwndHalvings    int
	FinalSRTT       time.Duration
	FinalRTTVar     time.Duration
	StreamSHA256    [32]byte
	StreamComplete  bool
}

type simInFlight struct {
	pkt          SentPacket
	raw          []byte
	txAt         time.Time
	deliverAt    time.Time
	dropped      bool
	delivered    bool
	ackScheduled bool
	chunkIdx     int
}

type simPendingAck struct {
	arriveAt     time.Time
	ackedPNs     []uint64
	largestAcked uint64
	ackDelay     time.Duration
}

type transferSim struct {
	cfg             TransferSimConfig
	rng             *SplitMix64
	cc              *RenoController
	txProt          *PacketNumberProtector
	rxProt          *PacketNumberProtector
	reasm           *StreamReassembler
	chunks          []StreamFrame
	deliveredChunk  []bool
	retransmitQ     []int
	nextNewChunk    int
	now             time.Time
	oneWay          time.Duration
	nextPN          uint64
	inFlight        map[uint64]*simInFlight
	inFlightByChunk map[int]bool
	origSendTime    map[int]time.Time
	ackEvents       []simPendingAck
	rxAckBatch      []uint64
	rxLargest       uint64
	rxLastArrival   time.Time
	packetsSent     int
	packetsLost     int
	retransmissions int
	prevDropped     bool
	consecRTOs      int
}

// RunReliableTransfer executes a deterministic discrete-event transfer coupling
// RenoController, PacketNumberProtector, and StreamReassembler under configurable UDP loss.
func RunReliableTransfer(cfg TransferSimConfig) (TransferSimResult, error) {
	if cfg.MaxDatagram <= 0 {
		cfg.MaxDatagram = MaxDatagramSize
	}
	if cfg.BaseRTT <= 0 {
		cfg.BaseRTT = 20 * time.Millisecond
	}
	if cfg.DelayedAckPackets <= 0 {
		cfg.DelayedAckPackets = 2
	}
	if cfg.Seed == 0 {
		cfg.Seed = DefaultSeed
	}
	if len(cfg.Key) == 0 {
		cfg.Key = []byte("quicmini-deterministic-sim-key-22555")
	}

	t0 := time.Unix(1700000000, 0)
	chunks := splitStreamFrames(cfg.Payload, cfg.MaxDatagram)
	s := &transferSim{
		cfg:             cfg,
		rng:             NewSplitMix64(cfg.Seed),
		cc:              NewRenoController(cfg.MaxDatagram),
		txProt:          NewPacketNumberProtector(cfg.Key, cfg.InitialPN),
		rxProt:          NewPacketNumberProtector(cfg.Key, cfg.InitialPN),
		reasm:           NewStreamReassembler(),
		chunks:          chunks,
		deliveredChunk:  make([]bool, len(chunks)),
		retransmitQ:     make([]int, 0, 64),
		now:             t0,
		oneWay:          cfg.BaseRTT / 2,
		nextPN:          cfg.InitialPN,
		inFlight:        make(map[uint64]*simInFlight),
		inFlightByChunk: make(map[int]bool),
		origSendTime:    make(map[int]time.Time),
	}

	maxSteps := len(chunks)*40 + 4000
	for step := 0; step < maxSteps; step++ {
		if err := s.pumpSendWindow(); err != nil {
			return TransferSimResult{}, err
		}
		if s.isDone() {
			break
		}
		if !s.advanceClock() {
			break
		}
		if err := s.processReceiverArrivals(); err != nil {
			return TransferSimResult{}, err
		}
		s.processSenderAcks()
		s.processRTOs()
	}

	elapsed := s.now.Sub(t0)
	if elapsed <= 0 {
		elapsed = time.Millisecond
	}
	digest, complete := s.reasm.StreamDigest()
	delivered := s.reasm.NextOffset()

	return TransferSimResult{
		BytesDelivered:  delivered,
		SimDuration:     elapsed,
		GoodputBps:      float64(delivered) / elapsed.Seconds(),
		PacketsSent:     s.packetsSent,
		PacketsLost:     s.packetsLost,
		Retransmissions: s.retransmissions,
		CwndHalvings:    s.cc.LossEpochs(),
		FinalSRTT:       s.cc.SmoothedRTT(),
		FinalRTTVar:     s.cc.RTTVar(),
		StreamSHA256:    digest,
		StreamComplete:  complete,
	}, nil
}

func (s *transferSim) isDone() bool {
	return s.reasm.IsComplete() &&
		len(s.inFlight) == 0 &&
		len(s.retransmitQ) == 0 &&
		s.nextNewChunk >= len(s.chunks)
}

func (s *transferSim) sortedInFlightPNs() []uint64 {
	pns := make([]uint64, 0, len(s.inFlight))
	for pn := range s.inFlight {
		pns = append(pns, pn)
	}
	sort.Slice(pns, func(i, j int) bool { return pns[i] < pns[j] })
	return pns
}

func splitStreamFrames(payload []byte, maxChunk int) []StreamFrame {
	if len(payload) == 0 {
		return []StreamFrame{{StreamID: 1, Offset: 0, Data: nil, Fin: true}}
	}
	var frames []StreamFrame
	for off := 0; off < len(payload); off += maxChunk {
		end := off + maxChunk
		if end > len(payload) {
			end = len(payload)
		}
		chunk := make([]byte, end-off)
		copy(chunk, payload[off:end])
		frames = append(frames, StreamFrame{
			StreamID: 1,
			Offset:   uint64(off),
			Data:     chunk,
			Fin:      end == len(payload),
		})
	}
	return frames
}
