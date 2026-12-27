# SPDX-License-Identifier: MIT
"""Shared offline Go test staging harness for Harbor network-stack bug evaluation."""

from __future__ import annotations

import os
from pathlib import Path
import subprocess
from typing import Tuple

REPO_ROOT = Path(__file__).resolve().parent.parent
GO_SUITES_DIR = Path(__file__).resolve().parent / "go_suites"
STAGE_ROOT = Path(os.environ.get("QUIC_STAGE_DIR", "/tmp/quic_eval_stage"))

SUITE_RUN_PATTERNS: dict[str, str] = {
    "smoke_baseline": "^TestSmokeBaseline$",
    "bug1_reassembly": "^TestBug1ReassemblyOverlapsAndZeroLenFin$",
    "bug2_congestion": "^TestBug2CongestionDoubleHalvingAndKarnRTT$",
    "bug3_pktnum_replay": "^TestBug3PacketNumberWrapAndAntiReplayDrift$",
    "bug4_conn_race": "^TestBug4ConcurrentCloseIdleRaceAndGoroutineLeak$",
    "coupled_transport": "^TestCoupledTransportWorkflow$",
}


def resolve_workspace() -> Path:
    env_ws = os.environ.get("QUIC_WORKSPACE")
    if env_ws:
        return Path(env_ws).resolve()
    container_ws = Path("/workspace/quicmini")
    if (container_ws / "go.mod").is_file():
        return container_ws
    return (REPO_ROOT / "environment" / "quicmini").resolve()


def _sync_file_if_changed(src: Path, dst: Path) -> None:
    dst.parent.mkdir(parents=True, exist_ok=True)
    src_bytes = src.read_bytes()
    if dst.is_file() and not dst.is_symlink() and dst.read_bytes() == src_bytes:
        return
    if dst.is_symlink():
        dst.unlink()
    dst.write_bytes(src_bytes)


def prepare_stage(workspace: Path | None = None) -> Path:
    ws = workspace or resolve_workspace()
    STAGE_ROOT.mkdir(parents=True, exist_ok=True)

    expected: set[str] = set()
    for fname in ("go.mod", "go.sum"):
        src_file = ws / fname
        if src_file.is_file():
            expected.add(fname)
            _sync_file_if_changed(src_file, STAGE_ROOT / fname)

    for go_file in sorted(ws.glob("*.go")):
        expected.add(go_file.name)
        _sync_file_if_changed(go_file, STAGE_ROOT / go_file.name)

    for suite_file in sorted(GO_SUITES_DIR.glob("*_test.go")):
        expected.add(suite_file.name)
        _sync_file_if_changed(suite_file, STAGE_ROOT / suite_file.name)

    for existing in list(STAGE_ROOT.iterdir()):
        if existing.is_file() and existing.name not in expected:
            existing.unlink()

    return STAGE_ROOT


def run_go_suite(
    suite_name: str,
    timeout_sec: int = 25,
    count: int = 3,
    race: bool = True,
) -> Tuple[int, str, str]:
    pattern = SUITE_RUN_PATTERNS.get(suite_name)
    if pattern is None:
        raise ValueError(f"Unknown Go test suite: {suite_name}")

    ws = resolve_workspace()
    stage = prepare_stage(ws)
    env = os.environ.copy()
    env["GOPROXY"] = "off"
    env["GOSUMDB"] = "off"
    env["CGO_ENABLED"] = "1"

    cmd = ["go", "test", "-v", f"-count={count}"]
    if race:
        cmd.append("-race")
    cmd.extend(["-run", pattern, "./..."])

    try:
        proc = subprocess.run(
            cmd,
            cwd=str(stage),
            env=env,
            capture_output=True,
            text=True,
            timeout=timeout_sec,
            check=False,
        )
        return proc.returncode, proc.stdout, proc.stderr
    except subprocess.TimeoutExpired as exc:
        out = (
            exc.stdout.decode("utf-8", errors="replace")
            if isinstance(exc.stdout, bytes)
            else (exc.stdout or "")
        )
        err = (
            exc.stderr.decode("utf-8", errors="replace")
            if isinstance(exc.stderr, bytes)
            else (exc.stderr or "")
        )
        return 124, out, f"{err}\nTIMEOUT_EXCEEDED after {timeout_sec}s"
