// SPDX-License-Identifier: MIT

package quicmini_test

import (
	"bytes"
	"crypto/sha256"
	"testing"
	"time"

	"quicmini"
)

func TestSmokeBaseline(t *testing.T) {
	t.Run("InOrderStreamReassembly", func(t *testing.T) {
		r := quicmini.NewStreamReassembler()
		payload := []byte("alpha-bravo-charlie-delta-echo-foxtrot")
		parts := []quicmini.StreamFrame{
			{StreamID: 1, Offset: 0, Data: payload[:12], Fin: false},
			{StreamID: 1, Offset: 12, Data: payload[12:24], Fin: false},
			{StreamID: 1, Offset: 24, Data: payload[24:], Fin: true},
		}
		for _, f := range parts {
			if err := r.Push(f); err != nil {
				t.Fatalf("Push failed: %v", err)
			}
		}
		got := r.ReadAvailable()
		if !bytes.Equal(got, payload) {
			t.Fatalf("payload mismatch: got %q want %q", got, payload)
		}
		digest, complete := r.StreamDigest()
		if !complete {
			t.Fatal("expected stream complete")
		}
		if digest != sha256.Sum256(payload) {
			t.Fatalf("digest mismatch: got %x", digest)
		}
	})

	t.Run("LosslessRenoSlowStart", func(t *testing.T) {
		cc := quicmini.NewRenoController(quicmini.MaxDatagramSize)
		t0 := time.Unix(1700000000, 0)
		initCwnd := cc.CongestionWindow()
		for pn := uint64(1); pn <= 4; pn++ {
			cc.OnPacketSent(pn, t0, quicmini.MaxDatagramSize, false)
		}
		acked := []quicmini.SentPacket{
			{PacketNumber: 1, SentAt: t0, Size: quicmini.MaxDatagramSize},
			{PacketNumber: 2, SentAt: t0, Size: quicmini.MaxDatagramSize},
		}
		cc.OnAck(acked, 2, time.Millisecond, t0.Add(20*time.Millisecond))
		if cc.CongestionWindow() <= initCwnd {
			t.Fatalf("expected cwnd growth in slow start: got %d <= %d", cc.CongestionWindow(), initCwnd)
		}
		if cc.SmoothedRTT() <= 0 || cc.SmoothedRTT() > 25*time.Millisecond {
			t.Fatalf("unexpected SRTT: %v", cc.SmoothedRTT())
		}
	})

	t.Run("LowPacketNumberAuthAndReplay", func(t *testing.T) {
		key := []byte("smoke-baseline-auth-key-22555")
		tx := quicmini.NewPacketNumberProtector(key, 0)
		rx := quicmini.NewPacketNumberProtector(key, 0)

		raw1, err := tx.SignPacket(quicmini.Packet{
			Type:   quicmini.PacketData,
			FullPN: 1,
			Epoch:  1,
			Stream: &quicmini.StreamFrame{StreamID: 1, Offset: 0, Data: []byte("hello"), Fin: true},
		})
		if err != nil {
			t.Fatalf("SignPacket failed: %v", err)
		}
		pkt, err := rx.DecodeAndVerify(raw1)
		if err != nil {
			t.Fatalf("DecodeAndVerify failed: %v", err)
		}
		if pkt.FullPN != 1 || pkt.Stream == nil || string(pkt.Stream.Data) != "hello" {
			t.Fatalf("unexpected decoded packet: %+v", pkt)
		}
		if _, err := rx.DecodeAndVerify(raw1); err != quicmini.ErrReplayPacket {
			t.Fatalf("expected ErrReplayPacket on duplicate, got %v", err)
		}
	})

	t.Run("SingleThreadedConnSendRecv", func(t *testing.T) {
		epA, epB := quicmini.NewSimLinkPair(16)
		key := []byte("smoke-conn-auth-key-22555")
		connA := quicmini.NewConn(epA, quicmini.ConnConfig{Key: key, IdleTimeout: 0})
		connB := quicmini.NewConn(epB, quicmini.ConnConfig{Key: key, IdleTimeout: 0})

		msg := []byte("smoke-reliable-datagram")
		if err := connA.SendStream(1, 0, msg, true); err != nil {
			t.Fatalf("SendStream failed: %v", err)
		}
		deadline := time.Now().Add(500 * time.Millisecond)
		for !connB.Reassembler().IsComplete() && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
		}
		if !connB.Reassembler().IsComplete() {
			t.Fatal("receiver did not assemble smoke message")
		}
		if got := connB.Reassembler().ReadAvailable(); !bytes.Equal(got, msg) {
			t.Fatalf("received %q want %q", got, msg)
		}
		epA.Close()
		epB.Close()
		_ = connA.Close()
		_ = connB.Close()
	})
}
