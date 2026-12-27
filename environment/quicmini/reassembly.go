// SPDX-License-Identifier: MIT

package quicmini

import (
	"crypto/sha256"
	"hash"
	"math"
	"sort"
	"sync"
)

type streamSegment struct {
	offset uint64
	data   []byte
}

// StreamReassembler reassembles potentially out-of-order and overlapping stream frames
// into a contiguous, byte-exact byte stream.
type StreamReassembler struct {
	mu             sync.Mutex
	nextOffset     uint64
	highestEnd     uint64
	hasFin         bool
	finalSize      uint64
	ready          []byte
	hasher         hash.Hash
	deliveredBytes uint64
	pending        []streamSegment
}

// NewStreamReassembler returns an empty StreamReassembler ready at offset 0.
func NewStreamReassembler() *StreamReassembler {
	return &StreamReassembler{
		hasher: sha256.New(),
	}
}

// Push inserts a StreamFrame into the reassembler and advances contiguous stream bytes.
func (r *StreamReassembler) Push(frame StreamFrame) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	dataLen := uint64(len(frame.Data))
	if frame.Offset > math.MaxUint64-dataLen {
		return ErrOffsetOverflow
	}
	frameEnd := frame.Offset + dataLen

	if r.hasFin {
		if frame.Fin && frameEnd != r.finalSize {
			return ErrFinMismatch
		}
		if frameEnd > r.finalSize {
			return ErrFinMismatch
		}
	}

	// Handle zero-length frames.
	if dataLen == 0 {
		if frame.Fin && frame.Offset == r.nextOffset {
			r.hasFin = true
			r.finalSize = frameEnd
		}
		return nil
	}

	if frameEnd > r.highestEnd {
		r.highestEnd = frameEnd
	}
	if frame.Fin {
		r.hasFin = true
		r.finalSize = frameEnd
	}

	offset := frame.Offset
	data := frame.Data

	if offset < r.nextOffset {
		if frameEnd <= r.nextOffset {
			return nil
		}
		data = data[r.nextOffset:]
		offset = r.nextOffset
	}

	if offset == r.nextOffset {
		r.appendContiguousLocked(data)
		r.drainContiguousLocked()
		return nil
	}

	cp := make([]byte, len(data))
	copy(cp, data)
	r.pending = append(r.pending, streamSegment{offset: offset, data: cp})
	sort.Slice(r.pending, func(i, j int) bool {
		if r.pending[i].offset == r.pending[j].offset {
			return len(r.pending[i].data) > len(r.pending[j].data)
		}
		return r.pending[i].offset < r.pending[j].offset
	})
	r.drainContiguousLocked()
	return nil
}

func (r *StreamReassembler) appendContiguousLocked(data []byte) {
	if len(data) == 0 {
		return
	}
	r.ready = append(r.ready, data...)
	_, _ = r.hasher.Write(data)
	r.nextOffset += uint64(len(data))
	r.deliveredBytes += uint64(len(data))
}

func (r *StreamReassembler) drainContiguousLocked() {
	for len(r.pending) > 0 && r.pending[0].offset <= r.nextOffset {
		seg := r.pending[0]
		r.pending = r.pending[1:]
		r.appendContiguousLocked(seg.data)
	}
}

// ReadAvailable drains and returns all newly contiguous stream bytes.
func (r *StreamReassembler) ReadAvailable() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.ready) == 0 {
		return nil
	}
	out := make([]byte, len(r.ready))
	copy(out, r.ready)
	r.ready = r.ready[:0]
	return out
}

// NextOffset returns the current contiguous assembled byte offset.
func (r *StreamReassembler) NextOffset() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.nextOffset
}

// FinalSize returns the recorded stream final offset and whether FIN has been received.
func (r *StreamReassembler) FinalSize() (uint64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.finalSize, r.hasFin
}

// IsComplete reports whether FIN has been observed and all bytes [0, finalSize) are contiguous.
func (r *StreamReassembler) IsComplete() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hasFin && r.nextOffset == r.finalSize
}

// PendingSegments returns the count of buffered out-of-order segments.
func (r *StreamReassembler) PendingSegments() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pending)
}

// StreamDigest returns the SHA-256 digest of all contiguous bytes assembled so far
// and whether the stream is complete.
func (r *StreamReassembler) StreamDigest() ([32]byte, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var sum [32]byte
	copy(sum[:], r.hasher.Sum(nil))
	return sum, r.hasFin && r.nextOffset == r.finalSize
}
