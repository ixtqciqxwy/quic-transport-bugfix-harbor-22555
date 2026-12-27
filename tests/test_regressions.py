# SPDX-License-Identifier: MIT
"""Baseline smoke tests and coupled end-to-end transport workflow tests."""

from __future__ import annotations

from harness import run_go_suite


def _assert_suite_passes(suite_name: str) -> None:
    rc, stdout, stderr = run_go_suite(suite_name, timeout_sec=25, count=3, race=True)
    assert rc == 0, (
        f"Go regression suite '{suite_name}' failed (exit={rc}).\n"
        f"--- STDOUT ---\n{stdout}\n--- STDERR ---\n{stderr}"
    )


def test_baseline_smoke_operations() -> None:
    """Core in-order reassembly, lossless slow start, low-PN auth/replay, single-threaded Conn."""
    _assert_suite_passes("smoke_baseline")


def test_coupled_transport_workflow() -> None:
    """End-to-end coupled workflow: 32-bit wrap, 3% loss, forged packets, overlaps, Close."""
    _assert_suite_passes("coupled_transport")
