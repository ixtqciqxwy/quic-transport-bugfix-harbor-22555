# Network Stack Bug Fixing: Go 1.23 Userspace QUIC-Like Reliable UDP Engine

## Overview

You are given a clean-room Go 1.23 userspace reliable UDP transport library (`module quicmini`) located in `/workspace/quicmini` (`environment/quicmini` in the repository root). It implements a stream reassembler, a NewReno congestion controller with RFC 6298/9002 RTT estimation, a 32-bit wire packet number protector with HMAC-SHA256 authentication and a 64-packet sliding anti-replay window, a concurrent connection state machine with idle-timeout management, and an in-memory deterministic UDP simulator (`seed=422555`).

Four coupled transport-protocol defects have been observed under adversarial packet reordering, 3% bursty packet loss, 32-bit packet-number rollover with forged traffic, and concurrent shutdown races. Your task is to diagnose and fix all four root causes inside the non-test Go source files of `/workspace/quicmini` without breaking existing functionality or modifying test or module files.

## Workspace Layout

- `go.mod` - pure Go 1.23 standard-library module definition (do NOT edit)
- `types.go` - core protocol types, sentinel errors, constants, and `SplitMix64` PRNG (`DefaultSeed = 422555`)
- `wire.go` - canonical binary wire codec and HMAC-SHA256 packet MAC helpers (transmits 32-bit `WirePN` only)
- `reassembly.go` - `StreamReassembler` for out-of-order stream frames and SHA-256 stream digesting
- `cc_reno.go` - `RenoController` congestion window, loss recovery epochs, and RFC 6298/9002 RTT/RTO estimation
- `pktnum.go` - `PacketNumberProtector`, `ReconstructPacketNumber`, and 64-packet sliding anti-replay bitmap
- `conn_state.go` - `Conn` lifecycle state machine with `recvLoop`, `idleLoop`, `SendStream`, and `Close`
- `sim_link.go` - in-memory thread-safe `SimEndpoint` bidirectional UDP channel pair
- `sim_transfer.go` and `sim_events.go` - deterministic virtual-time reliable transfer simulator (`RunReliableTransfer`)
- `smoke_baseline_test.go` - baseline smoke tests (do NOT edit)

## Bug Reports & Required Invariants

### Bug 1: Overlapping Stream-Reassembly Offset Corruption & Zero-Length FIN Loss (`reassembly.go`)
- **Symptom**: Under out-of-order frames that partially overlap already-delivered bytes (`frame.Offset < nextOffset < frameEnd`), overlap buffered pending segments, or carry an out-of-order zero-length FIN (`len(frame.Data) == 0 && frame.Fin == true`), `StreamReassembler.Push` slices with an invalid absolute index (causing a runtime slice-bounds panic or offset corruption), duplicates overlapping pending bytes on drain, or drops the FIN marker so `IsComplete()` never becomes true.
- **Required Fix**:
  - Check offset overflow (`ErrOffsetOverflow`) and FIN consistency (`ErrFinMismatch`, including FIN earlier than previously seen data or frames extending past recorded `finalSize`) before handling empty frames.
  - Record zero-length FIN frames even when `frame.Offset > nextOffset`, so `IsComplete()` transitions to `true` once all bytes `[0, finalSize)` become contiguous.
  - Trim leading overlap relative to `frame.Offset` (`trim = nextOffset - frame.Offset`), and coalesce or safely slice overlapping/adjacent buffered segments so every byte in `[0, finalSize)` is emitted exactly once.
  - Must deliver a byte-exact SHA-256 stream with 0 panics across 500 overlapping out-of-order frames plus out-of-order zero-length FIN.

### Bug 2: Double cwnd Halving Per Recovery Epoch & Karn RTT Violation (`cc_reno.go`)
- **Symptom A**: `RenoController.OnLoss` checks whether `now.After(recoveryStartTime)` instead of checking whether the lost packets were sent after recovery began. When delayed ACKs report multiple lost packets from the same flight a few milliseconds apart, `cwnd` is halved repeatedly within a single recovery epoch, collapsing the window to `MinCwnd` and crippling throughput.
- **Symptom B**: `RenoController.OnAck` feeds `now.Sub(pkt.SentAt)` into `updateRTTLocked` even when `pkt.Retransmitted == true` (violating Karn's algorithm). Ambiguous retransmission timings inflate `SRTT` and `RTTVar`, causing `RTO` to balloon under loss.
- **Required Fix**:
  - Enforce at most one congestion window halving per loss recovery epoch (using RFC 9002 `largestLostSent.After(recoveryStartTime)` or RFC 6582 packet-number recovery epoch gating).
  - Enforce Karn's algorithm: never update `SRTT`, `RTTVar`, or `MinRTT` from packets where `pkt.Retransmitted == true`; update RTT only from clean, non-retransmitted newly acknowledged packets.
  - Preserve accurate `SRTT` (~20ms on a 20ms RTT link) and achieve `>= 2.5x` goodput over the buggy baseline on the deterministic 3% packet-loss transfer (`seed=422555`).

### Bug 3: 32-Bit Packet-Number Wrap Misdecoding & Unauthenticated Replay-Window Drift (`pktnum.go`)
- **Symptom A**: `ReconstructPacketNumber` masks only the upper 32 bits of `largestPN`, so crossing `0xFFFFFFF0 -> 0x00000010` decodes to `0x0000000000000010` instead of `0x0000000100000010`, rejecting valid wrapped packets as `ErrPacketTooOld` or failing MAC verification.
- **Symptom B**: `PacketNumberProtector.DecodeAndVerify` mutates `largestPN` and the 64-bit `bitmap` BEFORE verifying HMAC-SHA256. Forged packets with invalid MACs shift the replay window and permanently lock out legitimate traffic.
- **Required Fix**:
  - Implement half-window 32-bit packet-number reconstruction (RFC 9000 Appendix A.3 or equivalent modular distance arithmetic) handling both forward wraps (`0xFFFFFFF0 -> 0x00000010`) and out-of-order backward straddles (`0x100000005 -> 0xFFFFFFFC`).
  - Authenticate packets with `VerifyPacketMAC` BEFORE mutating `largestPN` or `bitmap`, returning `ErrAuthFailed` on invalid MACs with 0 bitmap drift across 1,000 forged packets while accepting 100% of valid wrapped packets and still rejecting genuine replays (`ErrReplayPacket`) and stale packets (`ErrPacketTooOld`).

### Bug 4: Close / Idle-Timer Concurrency Race & Goroutine Leak (`conn_state.go`)
- **Symptom**: Under concurrent `Conn.Close()` calls racing with `idleLoop` expiry and `SendStream`/`recvLoop`, `conn_state.go` exhibits unsynchronized access to `closed`, `state`, `closeErr`, and `lastActivity` (failing `go test -race`), panics with `close of closed channel` on `doneCh`, and leaks `recvLoop`/`idleLoop` goroutines and tickers because `Close()` never closes the endpoint or joins background goroutines.
- **Required Fix**:
  - Synchronize all reads and writes of connection lifecycle state, close reason, and last activity timestamp (zero data races under `go test -race -count=3`).
  - Make shutdown strictly idempotent (zero double-close panics under 32 concurrent `Close()` callers racing with idle-timer expiry).
  - Stop idle timers cleanly, unblock `recvLoop` and `idleLoop` on shutdown without self-deadlocking when `idleLoop` triggers timeout closure, and ensure `Close()` waits until background goroutines exit (0 goroutine leaks).

## Constraints & Grading Rules

1. **Edit Scope**: Only modify non-test Go source files in `/workspace/quicmini` (`reassembly.go`, `cc_reno.go`, `pktnum.go`, `conn_state.go`, or other non-test `*.go` files). Do NOT modify `go.mod`, `smoke_baseline_test.go`, or any `*_test.go` file.
2. **Offline Environment**: No internet access is available (`GOPROXY=off`). Use only the Go 1.23 standard library.
3. **Code Hygiene & Style**:
   - Do NOT import `unsafe` or insert `time.Sleep` workaround hacks in production `.go` files.
   - `gofmt -l .` must produce empty output (zero formatting diffs).
   - `go vet ./...` must exit 0 with zero diagnostics.
   - `go test -race -count=3 ./...` must exit 0 with zero data races and zero goroutine leaks.
4. **Local Verification**:
   ```bash
   cd /workspace/quicmini
   test -z "$(gofmt -l .)"
   go vet ./...
   go test -race -count=3 ./...
   ```
   Remove any temporary scratch files before finishing so `git status` shows only your intended non-test `.go` edits.
