# quic_transport_bugfix_harbor_22555

B6 Expert Network Stack Bug Fixing Harbor Benchmark Task in Go 1.23 (`seed=422555`, MIT License).

## Overview

This offline Harbor benchmark evaluates root-cause diagnosis and surgical repair of four coupled transport-protocol defects inside a clean-room Go 1.23 userspace reliable UDP state machine (`environment/quicmini`, pure Go standard library, `GOPROXY=off`):

1. **Stream reassembly (`reassembly.go`)**: out-of-order overlapping frames and zero-length FIN markers corrupt offsets, panic on invalid slice bounds, or drop FIN completion.
2. **Congestion control and RTT (`cc_reno.go`)**: delayed ACKs trigger double cwnd halving in the same recovery epoch and violate Karn's algorithm on retransmitted packets, crushing goodput under 3% packet loss.
3. **Packet number wrap and anti-replay (`pktnum.go`)**: 32-bit rollover (`0xFFFFFFF0 -> 0x00000010`) misdecodes and mutates the 64-bit replay bitmap prior to HMAC-SHA256 verification.
4. **Connection shutdown race (`conn_state.go`)**: 32 concurrent `Close()` calls racing with idle-timer expiry cause data races, double-close channel panics, and goroutine leaks.

## Repository Layout

- `task.yaml`, `task.toml`, `instruction.md`: Harbor task metadata and problem specification
- `Dockerfile`, `.dockerignore`: single offline `golang:1.23-bookworm` + Python 3.12 container (`GOPROXY=off`, pre-baked Python wheels)
- `environment/quicmini/`: pure-stdlib Go 1.23 baseline workspace with 4 coupled transport bugs and baseline smoke test
- `solution/`: `solve.sh`, `reference.patch` (oracle), `alt_impl.patch` (2nd distinct valid implementation), and 4 negative control patches (`neg_empty.patch`, `neg_partial_2bug.patch`, `neg_sleep_hack.patch`, `neg_test_tamper.patch`)
- `tests/`: decoupled pytest + Go `-race -count=3` evaluation harness (`test_protocol_bugs.py`, `test_regressions.py`, `harness.py`, `go_suites/*.go`)
- `rubric/`: executable 4-pillar Rubric + Blocking Criteria grader (`rubric.json`, `blocking_criteria.json`, `checks.py`, `evaluate.py`, `calibrate.py`)
- `trial/`: isolated strong-model trial bundle (`model_run.jsonl`, `candidate.diff`, `grader_output.txt`, `rubric_score.json`)
- `audit/`: `verify_all.sh` and generated Pass-2 offline verification logs, SPDX compliance scan, and `SHA256SUMS`
- `LICENSE`, `LICENSE_AND_PROVENANCE.md`: MIT license, AI training/evaluation grant, and complete SPDX inventory

## Verification

### Lightweight Integrity Check (No Docker Required)

```bash
sha256sum -c audit/SHA256SUMS
git -C environment/quicmini apply --check ../../solution/reference.patch || python3 -c "import json, pathlib; print(json.loads(pathlib.Path('audit/rubric_calibration.json').read_text())['all_calibrations_passed'])"
```

### Full Offline Docker Verification (AC1-AC4)

```bash
bash audit/verify_all.sh
```
