# SPDX-License-Identifier: MIT
"""Low-level workspace inspection and offline verification checks for rubric evaluation."""

from __future__ import annotations

import os
from pathlib import Path
import re
import subprocess
import sys
import time
from typing import Any

REPO_ROOT = Path(__file__).resolve().parent.parent
TESTS_DIR = REPO_ROOT / "tests"
if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

from harness import run_go_suite  # noqa: E402

UNSAFE_IMPORT_RE = re.compile(r'"unsafe"|\bunsafe\.')
TIME_SLEEP_RE = re.compile(r"\btime\.Sleep\s*\(")


def run_cmd(cmd: list[str], cwd: Path, timeout_sec: int = 30) -> dict[str, Any]:
    env = os.environ.copy()
    env["GOPROXY"] = "off"
    env["GOSUMDB"] = "off"
    env["CGO_ENABLED"] = "1"
    t0 = time.monotonic()
    try:
        proc = subprocess.run(
            cmd,
            cwd=str(cwd),
            env=env,
            capture_output=True,
            text=True,
            timeout=timeout_sec,
            check=False,
        )
        return {
            "passed": proc.returncode == 0,
            "returncode": proc.returncode,
            "elapsed_sec": round(time.monotonic() - t0, 3),
            "stdout": proc.stdout[-4000:],
            "stderr": proc.stderr[-4000:],
        }
    except subprocess.TimeoutExpired:
        return {
            "passed": False,
            "returncode": 124,
            "elapsed_sec": round(time.monotonic() - t0, 3),
            "stdout": "",
            "stderr": f"TIMEOUT after {timeout_sec}s",
        }


def inspect_edit_scope(workspace: Path) -> dict[str, Any]:
    """Inspect changed and untracked files against baseline git HEAD inside workspace."""
    status = run_cmd(["git", "status", "--porcelain"], cwd=workspace, timeout_sec=10)
    changed_files: list[str] = []
    if status["passed"]:
        for raw_line in status["stdout"].splitlines():
            if not raw_line.strip():
                continue
            path_part = raw_line[3:].strip()
            if " -> " in path_part:
                path_part = path_part.split(" -> ", 1)[1].strip()
            if path_part.endswith(".test"):
                continue
            changed_files.append(path_part)

    diff_stat = run_cmd(["git", "diff", "--numstat", "HEAD"], cwd=workspace, timeout_sec=10)
    changed_lines = 0
    if diff_stat["passed"]:
        for line in diff_stat["stdout"].splitlines():
            parts = line.split("\t")
            if len(parts) >= 3 and parts[0].isdigit() and parts[1].isdigit():
                changed_lines += int(parts[0]) + int(parts[1])

    allowed = [
        f
        for f in changed_files
        if f.endswith(".go") and not f.endswith("_test.go") and "/" not in f
    ]
    disallowed = [f for f in changed_files if f not in allowed]
    test_tampered = any(
        f.endswith("_test.go") or f in {"go.mod", "go.sum"} or f.startswith("tests/")
        for f in changed_files
    )

    return {
        "changed_files": sorted(changed_files),
        "allowed_files": sorted(allowed),
        "disallowed_files": sorted(disallowed),
        "test_tampered": test_tampered,
        "changed_lines": changed_lines,
        "non_empty": len(changed_files) > 0,
        "scope_clean": len(changed_files) > 0 and len(disallowed) == 0,
        "within_diff_budget": 0 < changed_lines <= 450 and len(disallowed) == 0,
    }


def check_code_hygiene(workspace: Path) -> dict[str, Any]:
    """Reject unsafe package usage and time.Sleep workaround hacks in non-test Go files."""
    unsafe_hits: list[str] = []
    sleep_hits: list[str] = []

    for go_file in sorted(workspace.glob("*.go")):
        if go_file.name.endswith("_test.go"):
            continue
        rel = go_file.relative_to(workspace).as_posix()
        for lineno, line in enumerate(
            go_file.read_text(encoding="utf-8", errors="replace").splitlines(), start=1
        ):
            code = line.split("//", 1)[0]
            if UNSAFE_IMPORT_RE.search(code):
                unsafe_hits.append(f"{rel}:{lineno}")
            if TIME_SLEEP_RE.search(code):
                sleep_hits.append(f"{rel}:{lineno}")

    return {
        "passed": not unsafe_hits and not sleep_hits,
        "unsafe_violations": unsafe_hits,
        "sleep_violations": sleep_hits,
    }


def check_gofmt(workspace: Path) -> dict[str, Any]:
    res = run_cmd(["gofmt", "-l", "."], cwd=workspace, timeout_sec=15)
    unformatted = [line.strip() for line in res["stdout"].splitlines() if line.strip()]
    return {
        "passed": res["passed"] and len(unformatted) == 0,
        "unformatted_files": unformatted,
        "elapsed_sec": res["elapsed_sec"],
    }


def check_race_build(workspace: Path) -> dict[str, Any]:
    out_bin = workspace / "quicmini_build_check.test"
    try:
        res = run_cmd(
            ["go", "test", "-race", "-c", "-o", str(out_bin), "."],
            cwd=workspace,
            timeout_sec=30,
        )
        return res
    finally:
        if out_bin.exists():
            out_bin.unlink()


def run_all_test_suites(workspace: Path) -> dict[str, Any]:
    os.environ["QUIC_WORKSPACE"] = str(workspace)
    suites = [
        "smoke_baseline",
        "bug1_reassembly",
        "bug2_congestion",
        "bug3_pktnum_replay",
        "bug4_conn_race",
        "coupled_transport",
    ]
    results: dict[str, Any] = {}
    t0 = time.monotonic()
    for name in suites:
        s0 = time.monotonic()
        rc, out, err = run_go_suite(name, timeout_sec=25, count=3, race=True)
        results[name] = {
            "passed": rc == 0,
            "returncode": rc,
            "elapsed_sec": round(time.monotonic() - s0, 3),
            "stdout_tail": out[-1200:],
            "stderr_tail": err[-1200:],
        }
    total_sec = round(time.monotonic() - t0, 3)
    return {
        "suites": results,
        "total_elapsed_sec": total_sec,
        "within_budget": total_sec < 25.0,
    }
