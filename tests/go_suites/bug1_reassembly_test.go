// SPDX-License-Identifier: MIT

package quicmini_test

import (
	"bytes"
	"crypto/sha256"
	"math"
	"testing"

	"quicmini"
)

func makeDeterministicPayload(seed uint64, size int) []byte {
	rng := quicmini.NewSplitMix64(seed)
	buf := make([]byte, size)
	for i := 0; i < size; i += 8 {
		v := rng.NextUint64()
		for b := 0; b < 8 && i+b < size; b++ {
			buf[i+b] = byte(v >> (8 * b))
		}
	}
	return buf
}

func TestBug1ReassemblyOverlapsAndZeroLenFin(t *testing.T) {
	payload := makeDeterministicPayload(quicmini.DefaultSeed, 32*1024)
	wantHash := sha256.Sum256(payload)
	rng := quicmini.NewSplitMix64(quicmini.DefaultSeed + 101)

	// Build 500 overlapping, duplicate, and spanning frames covering the entire payload
	// plus an out-of-order zero-length FIN frame at the exact stream end.
	frames := make([]quicmini.StreamFrame, 0, 560)

	// Base covering chunks with deliberate overlaps (step 96, length 160).
	for off := 0; off < len(payload); off += 96 {
		end := off + 160
		if end > len(payload) {
			end = len(payload)
		}
		chunk := append([]byte(nil), payload[off:end]...)
		frames = append(frames, quicmini.StreamFrame{
			StreamID: 7,
			Offset:   uint64(off),
			Data:     chunk,
			Fin:      false,
		})
	}

	// Extra randomized overlapping & partial-nextOffset frames so total >= 500 frames.
	for len(frames) < 500 {
		off := rng.Intn(len(payload) - 1)
		length := 1 + rng.Intn(512)
		if off+length > len(payload) {
			length = len(payload) - off
		}
		chunk := append([]byte(nil), payload[off:off+length]...)
		frames = append(frames, quicmini.StreamFrame{
			StreamID: 7,
			Offset:   uint64(off),
			Data:     chunk,
			Fin:      false,
		})
	}

	// Shuffle deterministically (Fisher-Yates).
	for i := len(frames) - 1; i > 0; i-- {
		j := rng.Intn(i + 1)
		frames[i], frames[j] = frames[j], frames[i]
	}

	// Insert an out-of-order zero-length FIN early in the sequence (at index 12)
	// before the tail bytes have arrived.
	finFrame := quicmini.StreamFrame{
		StreamID: 7,
		Offset:   uint64(len(payload)),
		Data:     nil,
		Fin:      true,
	}
	frames = append(frames[:12], append([]quicmini.StreamFrame{finFrame}, frames[12:]...)...)

	r := quicmini.NewStreamReassembler()
	var assembled bytes.Buffer

	for idx, f := range frames {
		if err := r.Push(f); err != nil {
			t.Fatalf("frame %d (off=%d len=%d fin=%v) Push failed: %v",
				idx, f.Offset, len(f.Data), f.Fin, err)
		}
		if avail := r.ReadAvailable(); len(avail) > 0 {
			assembled.Write(avail)
		}
	}

	if !r.IsComplete() {
		finOff, hasFin := r.FinalSize()
		t.Fatalf("stream not complete: nextOffset=%d finalSize=%d hasFin=%v pending=%d",
			r.NextOffset(), finOff, hasFin, r.PendingSegments())
	}
	if assembled.Len() != len(payload) {
		t.Fatalf("assembled length mismatch: got %d want %d", assembled.Len(), len(payload))
	}
	if !bytes.Equal(assembled.Bytes(), payload) {
		t.Fatal("assembled bytes differ from original deterministic payload")
	}
	gotHash, complete := r.StreamDigest()
	if !complete || gotHash != wantHash {
		t.Fatalf("SHA-256 mismatch: complete=%v got=%x want=%x", complete, gotHash, wantHash)
	}

	// Verify explicit partial overlap across nextOffset when nextOffset > len(frame.Data).
	r2 := quicmini.NewStreamReassembler()
	if err := r2.Push(quicmini.StreamFrame{StreamID: 9, Offset: 0, Data: []byte("0123456789ABCDEF")}); err != nil {
		t.Fatalf("initial push failed: %v", err)
	}
	if err := r2.Push(quicmini.StreamFrame{StreamID: 9, Offset: 14, Data: []byte("EFGHIJ"), Fin: true}); err != nil {
		t.Fatalf("partial-overlap push failed: %v", err)
	}
	if got := string(r2.ReadAvailable()); got != "0123456789ABCDEFGHIJ" {
		t.Fatalf("partial-overlap stream corrupted: got %q", got)
	}
	if !r2.IsComplete() {
		t.Fatal("r2 expected complete")
	}

	// Verify FIN mismatch and offset overflow rejection.
	if err := r2.Push(quicmini.StreamFrame{StreamID: 9, Offset: 25, Data: []byte("x")}); err != quicmini.ErrFinMismatch {
		t.Fatalf("expected ErrFinMismatch past FIN, got %v", err)
	}
	r3 := quicmini.NewStreamReassembler()
	if err := r3.Push(quicmini.StreamFrame{StreamID: 10, Offset: math.MaxUint64 - 2, Data: []byte("abcd")}); err != quicmini.ErrOffsetOverflow {
		t.Fatalf("expected ErrOffsetOverflow, got %v", err)
	}
	if err := r3.Push(quicmini.StreamFrame{StreamID: 10, Offset: 10, Data: []byte("hello")}); err != nil {
		t.Fatalf("push failed: %v", err)
	}
	if err := r3.Push(quicmini.StreamFrame{StreamID: 10, Offset: 12, Data: nil, Fin: true}); err != quicmini.ErrFinMismatch {
		t.Fatalf("expected ErrFinMismatch for FIN before highest seen offset, got %v", err)
	}
}
