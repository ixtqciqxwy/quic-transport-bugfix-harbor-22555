# SPDX-License-Identifier: MIT
"""Regression tests for the 4 coupled userspace QUIC transport bugs under go test -race -count=3."""

from __future__ import annotations

from harness import run_go_suite


def _assert_suite_passes(suite_name: str) -> None:
    rc, stdout, stderr = run_go_suite(suite_name, timeout_sec=25, count=3, race=True)
    assert rc == 0, (
        f"Go test suite '{suite_name}' failed (exit={rc}).\n"
        f"--- STDOUT ---\n{stdout}\n--- STDERR ---\n{stderr}"
    )


def test_bug1_overlapping_stream_reassembly() -> None:
    """Bug 1: 500 overlapping frames + zero-length FIN yield exact SHA-256 with 0 panics."""
    _assert_suite_passes("bug1_reassembly")


def test_bug2_double_cwnd_halving_and_karn_rtt() -> None:
    """Bug 2: 1 halving/epoch, Karn RTT, and >=2.5x goodput on 3% packet loss."""
    _assert_suite_passes("bug2_congestion")


def test_bug3_pktnum_wrap_and_anti_replay_drift() -> None:
    """Bug 3: 1000 forged packets cause 0 bitmap drift; 100% valid wrapped packets accepted."""
    _assert_suite_passes("bug3_pktnum_replay")


def test_bug4_close_idle_race_and_goroutine_leak() -> None:
    """Bug 4: 32 concurrent Close()/idle expiries pass go test -race -count=3 with 0 leaks."""
    _assert_suite_passes("bug4_conn_race")
