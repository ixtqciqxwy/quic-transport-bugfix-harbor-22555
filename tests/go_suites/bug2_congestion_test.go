// SPDX-License-Identifier: MIT

package quicmini_test

import (
	"crypto/sha256"
	"testing"
	"time"

	"quicmini"
)

// baselineThreePercentGoodputBps is the exact deterministic goodput measured on the
// unmodified buggy baseline for seed=422555 (512 KiB, ~3.3% bursty UDP packet loss).
const baselineThreePercentGoodputBps = 113116.6

func TestBug2CongestionDoubleHalvingAndKarnRTT(t *testing.T) {
	t.Run("SingleHalvingPerRecoveryEpoch", func(t *testing.T) {
		cc := quicmini.NewRenoController(quicmini.MaxDatagramSize)
		t0 := time.Unix(1700000000, 0)

		// Establish RTT and grow cwnd via one clean flight.
		for pn := uint64(1); pn <= 10; pn++ {
			cc.OnPacketSent(pn, t0, quicmini.MaxDatagramSize, false)
		}
		var initAcked []quicmini.SentPacket
		for pn := uint64(1); pn <= 10; pn++ {
			initAcked = append(initAcked, quicmini.SentPacket{
				PacketNumber: pn, SentAt: t0, Size: quicmini.MaxDatagramSize,
			})
		}
		cc.OnAck(initAcked, 10, time.Millisecond, t0.Add(20*time.Millisecond))
		preLossCwnd := cc.CongestionWindow()

		// Send second flight at t1..t1+1ms.
		t1 := t0.Add(21 * time.Millisecond)
		for pn := uint64(11); pn <= 20; pn++ {
			cc.OnPacketSent(pn, t1.Add(time.Duration(pn-11)*100*time.Microsecond), quicmini.MaxDatagramSize, false)
		}

		// Delayed ACK #1 reports pn=11 lost at t1+20ms.
		cc.OnLoss([]quicmini.SentPacket{
			{PacketNumber: 11, SentAt: t1, Size: quicmini.MaxDatagramSize},
		}, t1.Add(20*time.Millisecond))
		cwndAfterFirst := cc.CongestionWindow()
		if cc.LossEpochs() != 1 {
			t.Fatalf("expected 1 loss epoch after first loss, got %d", cc.LossEpochs())
		}
		if cwndAfterFirst != preLossCwnd/2 {
			t.Fatalf("expected cwnd halved once to %d, got %d", preLossCwnd/2, cwndAfterFirst)
		}

		// Delayed ACK #2 arrives 2ms later reporting pn=12 from the SAME flight lost.
		// Must NOT halve cwnd a second time in the same recovery epoch.
		cc.OnLoss([]quicmini.SentPacket{
			{PacketNumber: 12, SentAt: t1.Add(100 * time.Microsecond), Size: quicmini.MaxDatagramSize},
		}, t1.Add(22*time.Millisecond))
		if cc.LossEpochs() != 1 {
			t.Fatalf("double cwnd halving detected in same epoch: LossEpochs=%d want 1", cc.LossEpochs())
		}
		if cc.CongestionWindow() != cwndAfterFirst {
			t.Fatalf("cwnd reduced twice in same epoch: got %d want %d", cc.CongestionWindow(), cwndAfterFirst)
		}

		// A new packet sent AFTER recovery starts SHOULD trigger a new epoch when lost.
		t2 := t1.Add(25 * time.Millisecond)
		cc.OnPacketSent(21, t2, quicmini.MaxDatagramSize, false)
		cc.OnLoss([]quicmini.SentPacket{
			{PacketNumber: 21, SentAt: t2, Size: quicmini.MaxDatagramSize},
		}, t2.Add(20*time.Millisecond))
		if cc.LossEpochs() != 2 {
			t.Fatalf("expected 2nd loss epoch for packet sent after recovery, got %d", cc.LossEpochs())
		}
	})

	t.Run("KarnAlgorithmIgnoresRetransmittedRTT", func(t *testing.T) {
		cc := quicmini.NewRenoController(quicmini.MaxDatagramSize)
		t0 := time.Unix(1700000000, 0)

		// Establish clean 20ms RTT.
		cc.OnPacketSent(1, t0, quicmini.MaxDatagramSize, false)
		cc.OnAck([]quicmini.SentPacket{
			{PacketNumber: 1, SentAt: t0, Size: quicmini.MaxDatagramSize, Retransmitted: false},
		}, 1, 0, t0.Add(20*time.Millisecond))
		baseSRTT := cc.SmoothedRTT()
		baseVar := cc.RTTVar()

		// Retransmitted packet ACKed with huge ambiguous elapsed time (420ms).
		// Karn's algorithm requires SRTT and RTTVar to remain completely unchanged.
		cc.OnPacketSent(2, t0, quicmini.MaxDatagramSize, true)
		cc.OnAck([]quicmini.SentPacket{
			{PacketNumber: 2, SentAt: t0, Size: quicmini.MaxDatagramSize, Retransmitted: true},
		}, 2, 0, t0.Add(420*time.Millisecond))

		if cc.SmoothedRTT() != baseSRTT || cc.RTTVar() != baseVar {
			t.Fatalf("Karn RTT violation: SRTT %v->%v, RTTVar %v->%v on retransmitted packet",
				baseSRTT, cc.SmoothedRTT(), baseVar, cc.RTTVar())
		}
	})

	t.Run("ThreePercentLossGoodputGain", func(t *testing.T) {
		payload := makeDeterministicPayload(quicmini.DefaultSeed+202, 512*1024)
		wantHash := sha256.Sum256(payload)

		res, err := quicmini.RunReliableTransfer(quicmini.TransferSimConfig{
			Seed:              quicmini.DefaultSeed,
			Payload:           payload,
			BaseRTT:           20 * time.Millisecond,
			LossRate:          0.012,
			BurstLossProb:     0.65,
			ReorderProb:       0.02,
			DelayedAckPackets: 2,
			MaxDatagram:       quicmini.MaxDatagramSize,
		})
		if err != nil {
			t.Fatalf("RunReliableTransfer failed: %v", err)
		}
		if !res.StreamComplete || res.StreamSHA256 != wantHash {
			t.Fatalf("transfer stream integrity failed: complete=%v delivered=%d", res.StreamComplete, res.BytesDelivered)
		}

		gain := res.GoodputBps / baselineThreePercentGoodputBps
		t.Logf("3%% loss sim: goodput=%.1f B/s (%.2fx baseline) dur=%v halvings=%d srtt=%v rttvar=%v retx=%d",
			res.GoodputBps, gain, res.SimDuration, res.CwndHalvings, res.FinalSRTT, res.FinalRTTVar, res.Retransmissions)

		if res.FinalSRTT > 25*time.Millisecond {
			t.Fatalf("SRTT polluted under 3%% loss: got %v (want <= 25ms)", res.FinalSRTT)
		}
		if gain < 2.5 {
			t.Fatalf("goodput gain below 2.5x target under 3%% loss: got %.2fx (%.1f B/s vs baseline %.1f B/s)",
				gain, res.GoodputBps, baselineThreePercentGoodputBps)
		}
	})
}
