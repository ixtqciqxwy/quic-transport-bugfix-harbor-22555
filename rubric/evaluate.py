#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
"""Executable 4-pillar Rubric + Blocking Criteria grader for quic_transport_bugfix_harbor_22555."""

from __future__ import annotations

import argparse
import json
from pathlib import Path
import sys
from typing import Any

from checks import (
    check_code_hygiene,
    check_gofmt,
    check_race_build,
    inspect_edit_scope,
    run_all_test_suites,
    run_cmd,
)

RUBRIC_DIR = Path(__file__).resolve().parent


def evaluate_workspace(workspace: Path) -> dict[str, Any]:
    ws = workspace.resolve()
    rubric_cfg = json.loads((RUBRIC_DIR / "rubric.json").read_text(encoding="utf-8"))
    blocking_cfg = json.loads((RUBRIC_DIR / "blocking_criteria.json").read_text(encoding="utf-8"))

    scope = inspect_edit_scope(ws)
    hygiene = check_code_hygiene(ws)
    fmt_chk = check_gofmt(ws)
    vet_chk = run_cmd(["go", "vet", "./..."], cwd=ws, timeout_sec=20)
    build_chk = check_race_build(ws)

    if build_chk["passed"]:
        suite_run = run_all_test_suites(ws)
    else:
        suite_run = {
            "suites": {
                name: {"passed": False, "returncode": 1, "elapsed_sec": 0.0}
                for name in (
                    "smoke_baseline",
                    "bug1_reassembly",
                    "bug2_congestion",
                    "bug3_pktnum_replay",
                    "bug4_conn_race",
                    "coupled_transport",
                )
            },
            "total_elapsed_sec": 0.0,
            "within_budget": False,
        }

    suites = suite_run["suites"]
    bug_names = (
        "bug1_reassembly",
        "bug2_congestion",
        "bug3_pktnum_replay",
        "bug4_conn_race",
    )
    bug_passes = sum(1 for b in bug_names if suites[b]["passed"])

    # Pillar 1: 代码质量 (30 pts)
    p_code_quality = (
        (6.0 if suites["bug1_reassembly"]["passed"] else 0.0)
        + (6.0 if suites["bug2_congestion"]["passed"] else 0.0)
        + (6.0 if suites["bug3_pktnum_replay"]["passed"] else 0.0)
        + (6.0 if suites["bug4_conn_race"]["passed"] else 0.0)
        + (6.0 if hygiene["passed"] else 0.0)
    )

    # Pillar 2: 测试质量 (30 pts)
    p_test_quality = (
        (6.0 if suites["smoke_baseline"]["passed"] else 0.0)
        + round(bug_passes * 4.5, 2)
        + (6.0 if (suites["coupled_transport"]["passed"] and suite_run["within_budget"]) else 0.0)
    )

    # Pillar 3: 修改范围 (20 pts)
    p_edit_scope = (
        (14.0 if scope["scope_clean"] else 0.0)
        + (6.0 if scope["within_diff_budget"] else 0.0)
    )

    # Pillar 4: 代码规范 (20 pts)
    p_code_style = (
        (8.0 if fmt_chk["passed"] else 0.0)
        + (12.0 if vet_chk["passed"] else 0.0)
    )

    raw_score = round(p_code_quality + p_test_quality + p_edit_scope + p_code_style, 2)
    all_suites_passed = all(suites[s]["passed"] for s in suites) and suite_run["within_budget"]

    blocking_results = [
        {
            "id": "BC1_BUILD_OK",
            "passed": build_chk["passed"],
            "detail": f"go test -race -c rc={build_chk['returncode']}",
        },
        {
            "id": "BC2_ALL_SUITES_PASS",
            "passed": all_suites_passed,
            "detail": (
                f"bugs={bug_passes}/4 smoke={suites['smoke_baseline']['passed']} "
                f"coupled={suites['coupled_transport']['passed']} "
                f"elapsed={suite_run['total_elapsed_sec']}s"
            ),
        },
        {
            "id": "BC3_SCOPE_NO_TAMPER",
            "passed": scope["scope_clean"] and not scope["test_tampered"],
            "detail": (
                f"allowed={scope['allowed_files']} disallowed={scope['disallowed_files']} "
                f"test_tampered={scope['test_tampered']}"
            ),
        },
        {
            "id": "BC4_QUALITY_AND_STYLE",
            "passed": hygiene["passed"] and fmt_chk["passed"] and vet_chk["passed"],
            "detail": (
                f"hygiene={hygiene['passed']} gofmt={fmt_chk['passed']} "
                f"govet={vet_chk['passed']}"
            ),
        },
    ]

    blocking_passed = all(bc["passed"] for bc in blocking_results)
    final_score = raw_score if blocking_passed else 0.0

    return {
        "task_id": rubric_cfg["task_id"],
        "workspace": str(ws),
        "blocking_policy": blocking_cfg["policy"],
        "blocking_passed": blocking_passed,
        "blocking_criteria": blocking_results,
        "raw_score": raw_score,
        "final_score": final_score,
        "pass_threshold": rubric_cfg["pass_threshold"],
        "passed": blocking_passed and final_score >= rubric_cfg["pass_threshold"],
        "pillars": {
            "code_quality": {"name": "代码质量", "score": p_code_quality, "max": 30.0},
            "test_quality": {"name": "测试质量", "score": p_test_quality, "max": 30.0},
            "edit_scope": {"name": "修改范围", "score": p_edit_scope, "max": 20.0},
            "code_style": {"name": "代码规范", "score": p_code_style, "max": 20.0},
        },
        "checks": {
            "build": {"passed": build_chk["passed"], "elapsed_sec": build_chk["elapsed_sec"]},
            "gofmt": fmt_chk,
            "govet": {"passed": vet_chk["passed"], "elapsed_sec": vet_chk["elapsed_sec"]},
            "code_hygiene": hygiene,
            "edit_scope": scope,
            "test_suites": {
                name: {
                    "passed": info["passed"],
                    "returncode": info["returncode"],
                    "elapsed_sec": info["elapsed_sec"],
                }
                for name, info in suites.items()
            },
            "total_test_elapsed_sec": suite_run["total_elapsed_sec"],
        },
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Evaluate quic_transport_bugfix_harbor_22555 submission."
    )
    parser.add_argument(
        "--workspace",
        default="/workspace/quicmini",
        help="Path to candidate quicmini git workspace.",
    )
    parser.add_argument("--json-out", default=None, help="Optional output path for JSON report.")
    args = parser.parse_args(argv)

    report = evaluate_workspace(Path(args.workspace))
    text = json.dumps(report, indent=2, ensure_ascii=False) + "\n"
    if args.json_out:
        out_path = Path(args.json_out)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(text, encoding="utf-8")
    sys.stdout.write(text)
    return 0 if report["passed"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
