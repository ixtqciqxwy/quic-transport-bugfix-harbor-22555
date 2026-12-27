// SPDX-License-Identifier: MIT

package quicmini_test

import (
	"crypto/sha256"
	"runtime"
	"sync"
	"testing"
	"time"

	"quicmini"
)

func TestCoupledTransportWorkflow(t *testing.T) {
	// Phase 1: 3% loss virtual-time transfer crossing the 32-bit packet number wrap boundary.
	payload := makeDeterministicPayload(quicmini.DefaultSeed+505, 192*1024)
	wantHash := sha256.Sum256(payload)

	res, err := quicmini.RunReliableTransfer(quicmini.TransferSimConfig{
		Seed:              quicmini.DefaultSeed + 1,
		Payload:           payload,
		InitialPN:         0xFFFFFFE8,
		BaseRTT:           20 * time.Millisecond,
		LossRate:          0.03,
		BurstLossProb:     0.50,
		ReorderProb:       0.03,
		DelayedAckPackets: 2,
		MaxDatagram:       quicmini.MaxDatagramSize,
	})
	if err != nil {
		t.Fatalf("coupled RunReliableTransfer across 32-bit wrap failed: %v", err)
	}
	if !res.StreamComplete || res.StreamSHA256 != wantHash {
		t.Fatalf("coupled stream SHA-256 mismatch: complete=%v bytes=%d", res.StreamComplete, res.BytesDelivered)
	}
	if res.FinalSRTT > 32*time.Millisecond {
		t.Fatalf("coupled SRTT drifted: got %v want <= 32ms", res.FinalSRTT)
	}

	// Phase 2: Live Conn session starting at 0xFFFFFFF0 with forged packets, overlapping
	// out-of-order stream frames + zero-length FIN, and 32-goroutine concurrent Close.
	runtime.GC()
	time.Sleep(10 * time.Millisecond)
	baseGoroutines := runtime.NumGoroutine()

	key := []byte("quicmini-coupled-live-key-422555")
	epA, epB := quicmini.NewSimLinkPair(512)
	connA := quicmini.NewConn(epA, quicmini.ConnConfig{
		Key:         key,
		InitialPN:   0xFFFFFFF0,
		IdleTimeout: 40 * time.Millisecond,
	})
	connB := quicmini.NewConn(epB, quicmini.ConnConfig{
		Key:         key,
		InitialPN:   0xFFFFFFF0,
		IdleTimeout: 40 * time.Millisecond,
	})

	// Inject 200 forged packets directly onto the link before valid wrapped traffic.
	forgeSigner := quicmini.NewPacketNumberProtector(key, 0xFFFFFFF0)
	for i := 0; i < 200; i++ {
		raw, err := forgeSigner.SignPacket(quicmini.Packet{
			Type:   quicmini.PacketData,
			FullPN: 0xFFFFFFF0 + uint64(i+1),
			Epoch:  1,
			Stream: &quicmini.StreamFrame{StreamID: 1, Offset: 0, Data: []byte("bad")},
		})
		if err != nil {
			t.Fatalf("forge SignPacket failed: %v", err)
		}
		raw[len(raw)-1] ^= 0xAA
		_ = epA.Send(raw)
	}

	// Send overlapping out-of-order frames + early zero-length FIN crossing 0xFFFFFFFF -> 0x100000000.
	msg := makeDeterministicPayload(quicmini.DefaultSeed+707, 4096)
	wantMsgHash := sha256.Sum256(msg)

	// Send early zero-length FIN, then overlapping reverse chunks.
	if err := connA.SendStream(1, uint64(len(msg)), nil, true); err != nil {
		t.Fatalf("SendStream zero-len FIN failed: %v", err)
	}
	for off := len(msg) - 256; off >= 0; off -= 128 {
		end := off + 256
		if end > len(msg) {
			end = len(msg)
		}
		if err := connA.SendStream(1, uint64(off), msg[off:end], false); err != nil {
			t.Fatalf("SendStream off=%d failed: %v", off, err)
		}
	}

	deadline := time.Now().Add(800 * time.Millisecond)
	for !connB.Reassembler().IsComplete() && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	gotHash, complete := connB.Reassembler().StreamDigest()
	if !complete || gotHash != wantMsgHash {
		t.Fatalf("live Conn wrapped overlapping reassembly failed: complete=%v next=%d stats=%+v",
			complete, connB.Reassembler().NextOffset(), connB.Stats())
	}
	if connB.Stats().AuthFailures < 150 {
		t.Fatalf("expected forged packets rejected as AuthFailures, got stats=%+v", connB.Stats())
	}

	// 32 concurrent Close calls on both connections.
	var wg sync.WaitGroup
	wg.Add(64)
	for i := 0; i < 32; i++ {
		go func() {
			defer wg.Done()
			_ = connA.Close()
		}()
		go func() {
			defer wg.Done()
			_ = connB.Close()
		}()
	}
	wg.Wait()

	leakDeadline := time.Now().Add(300 * time.Millisecond)
	for runtime.NumGoroutine() > baseGoroutines+2 && time.Now().Before(leakDeadline) {
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}
	if runtime.NumGoroutine() > baseGoroutines+2 {
		t.Fatalf("coupled workflow leaked goroutines: base=%d now=%d", baseGoroutines, runtime.NumGoroutine())
	}
}
