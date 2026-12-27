// SPDX-License-Identifier: MIT

package quicmini_test

import (
	"testing"

	"quicmini"
)

func TestBug3PacketNumberWrapAndAntiReplayDrift(t *testing.T) {
	key := []byte("quicmini-bug3-auth-key-422555")
	startPN := uint64(0xFFFFFFF0)

	tx := quicmini.NewPacketNumberProtector(key, startPN)
	rx := quicmini.NewPacketNumberProtector(key, startPN)
	rng := quicmini.NewSplitMix64(quicmini.DefaultSeed + 303)

	t.Run("Drop1000ForgedPacketsZeroBitmapDrift", func(t *testing.T) {
		initPN, initBitmap := rx.SnapshotState()

		for i := 0; i < 1000; i++ {
			// Exercise 500 non-wrapping advancing PNs (0xFFFFFFF1..0xFFFFFFFE) AND
			// 500 wrapping PNs (0x100000001..0x10000270F) so both MAC-before-replay
			// and 32-bit wrap invariants are stressed independently.
			var forgedPN uint64
			if i < 500 {
				forgedPN = startPN + uint64(1+rng.Intn(14))
			} else {
				forgedPN = startPN + uint64(16+rng.Intn(10000))
			}
			raw, err := tx.SignPacket(quicmini.Packet{
				Type:   quicmini.PacketData,
				FullPN: forgedPN,
				Epoch:  1,
				Stream: &quicmini.StreamFrame{
					StreamID: 1,
					Offset:   uint64(i * 16),
					Data:     []byte("forged-payload-data"),
				},
			})
			if err != nil {
				t.Fatalf("SignPacket failed: %v", err)
			}
			// Corrupt the trailing MAC bytes so authentication MUST fail.
			raw[len(raw)-1] ^= 0xFF
			if i%3 == 0 {
				raw[len(raw)-17] ^= 0x5A
			}

			if _, err := rx.DecodeAndVerify(raw); err != quicmini.ErrAuthFailed {
				t.Fatalf("forged packet %d (pn=0x%x): got err=%v want ErrAuthFailed", i, forgedPN, err)
			}
		}

		afterPN, afterBitmap := rx.SnapshotState()
		if afterPN != initPN || afterBitmap != initBitmap {
			t.Fatalf("unauthenticated replay-window drift: before=(0x%x, 0x%x) after=(0x%x, 0x%x)",
				initPN, initBitmap, afterPN, afterBitmap)
		}
	})

	t.Run("Accept100PercentValidWrappedPackets", func(t *testing.T) {
		// Verify direct ReconstructPacketNumber across the 32-bit wrap boundary.
		if got := quicmini.ReconstructPacketNumber(0xFFFFFFF0, 0x00000010); got != 0x100000010 {
			t.Fatalf("ReconstructPacketNumber wrap failed: got 0x%x want 0x100000010", got)
		}
		if got := quicmini.ReconstructPacketNumber(0x100000005, 0xFFFFFFFC); got != 0xFFFFFFFC {
			t.Fatalf("ReconstructPacketNumber backward straddle failed: got 0x%x want 0xFFFFFFFC", got)
		}

		// Build 64 valid packets crossing 0xFFFFFFF1 .. 0x100000030 with deliberate
		// out-of-order delivery across the wrap boundary.
		validPNs := make([]uint64, 0, 64)
		for delta := uint64(1); delta <= 64; delta++ {
			validPNs = append(validPNs, startPN+delta)
		}
		for i := 0; i+3 < len(validPNs); i += 4 {
			validPNs[i], validPNs[i+2] = validPNs[i+2], validPNs[i]
		}

		accepted := 0
		var savedForReplay [][]byte
		for idx, pn := range validPNs {
			raw, err := tx.SignPacket(quicmini.Packet{
				Type:   quicmini.PacketData,
				FullPN: pn,
				Epoch:  1,
				Stream: &quicmini.StreamFrame{
					StreamID: 2,
					Offset:   uint64(idx * 8),
					Data:     []byte("valid-pn"),
				},
			})
			if err != nil {
				t.Fatalf("SignPacket pn=0x%x failed: %v", pn, err)
			}
			pkt, err := rx.DecodeAndVerify(raw)
			if err != nil {
				t.Fatalf("valid wrapped packet pn=0x%x rejected: %v", pn, err)
			}
			if pkt.FullPN != pn {
				t.Fatalf("reconstructed PN mismatch: got 0x%x want 0x%x", pkt.FullPN, pn)
			}
			accepted++
			if idx%8 == 0 {
				savedForReplay = append(savedForReplay, raw)
			}
		}

		if accepted != len(validPNs) {
			t.Fatalf("accepted %d/%d valid wrapped packets", accepted, len(validPNs))
		}
		if got := rx.LargestVerifiedPN(); got != startPN+64 {
			t.Fatalf("LargestVerifiedPN=%x want %x", got, startPN+64)
		}

		// Replaying previously accepted authentic packets must return ErrReplayPacket or ErrPacketTooOld.
		for _, raw := range savedForReplay {
			if _, err := rx.DecodeAndVerify(raw); err != quicmini.ErrReplayPacket && err != quicmini.ErrPacketTooOld {
				t.Fatalf("expected replay/too-old error on duplicate packet, got %v", err)
			}
		}

		// Packet strictly older than 64-packet window must be rejected as ErrPacketTooOld.
		staleRaw, err := tx.SignPacket(quicmini.Packet{
			Type:   quicmini.PacketData,
			FullPN: startPN - 10,
			Epoch:  1,
		})
		if err != nil {
			t.Fatalf("SignPacket stale failed: %v", err)
		}
		if _, err := rx.DecodeAndVerify(staleRaw); err != quicmini.ErrPacketTooOld {
			t.Fatalf("expected ErrPacketTooOld for stale packet, got %v", err)
		}
	})
}
