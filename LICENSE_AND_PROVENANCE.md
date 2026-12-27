# License and Provenance Statement

## Task Identification

| Field | Value |
| --- | --- |
| Task ID | `quic_transport_bugfix_harbor_22555` |
| Track / Category | `B6 Network Stack Bug Fixing (Expert)` |
| Repository | `quic_transport_bugfix_harbor_22555` |
| Delivery Date (UTC) | `2026-12-27` |
| Contributor | `SaffronCode` |
| Deterministic Seed | `422555` |

## Originality and Provenance

All task specifications, Go 1.23 userspace reliable UDP transport modules (`environment/quicmini`), reference and alternative solution patches, negative control patches, race-enabled regression and coupled transport tests, executable 4-pillar rubric and blocking criteria graders, synthetic packet traces (generated deterministically via `SplitMix64`, `seed=422555`), isolated model trial artifacts, and audit scripts in this repository were authored clean-room by the contributor specifically for this delivery.

This delivery was not created by stripping code from an existing third-party repository or re-packaging confidential employer, client, or proprietary source code. Zero real packet captures (`pcap`), real network hosts, live sockets, or external traffic datasets are included. All stream payloads, packet numbers, MAC keys, loss sequences, and timing traces are purely synthetic and generated deterministically for offline testing and evaluation.

## License Grant and AI Training / Evaluation Rights

All original materials in this repository are licensed under the MIT License (full text below and in `LICENSE`).

In addition to the permissions in the MIT License, the contributor grants the commissioning party, the platform, and their designated licensees a perpetual, irrevocable, worldwide, non-exclusive, royalty-free, transferable, and sublicensable license to use, copy, store, distribute, publicly display, modify, adapt, translate, reformat, and create derivative works from all original materials in this repository for:

- Training, pre-training, post-training, fine-tuning, reinforcement learning, and distillation of artificial intelligence and machine learning models.
- Automated and human benchmark evaluation, scoring, calibration, and safety or integrity auditing.
- Redaction, re-packaging, synthetic augmentation, and incorporation into internal or commercial benchmark datasets.

## Data Hygiene and Compliance Attestation

Before delivery, the repository was scanned with automated SPDX license policy, sensitive token regex, and PII checks (`audit/compliance_scan.txt` and `audit/spdx_inventory.json`). The contributor attests that this repository contains:

- No real production data, customer records, real packet captures, or internal corporate logs.
- No live auth tokens, API keys, cloud access keys, GitHub personal access tokens, or private cryptographic keys.
- No real personal identifying information (including real phone numbers, national ID numbers, physical addresses, or private emails).
- No unauthorized third-party proprietary code, paid assets without redistribution rights, or copyleft application/test/lint dependencies (zero GPL, AGPL, SSPL, weak-copyleft, or unknown licenses). Specifically, to keep the offline image 100% copyleft-free, `golangci-lint` (GPL-3.0) is intentionally excluded and replaced by Go 1.23 standard-library `gofmt -l .`, `go vet ./...`, `go test -race -count=3 ./...`, and zero-copyleft AST hygiene gates in `rubric/checks.py`.

## Third-Party Dependencies and Assets

The Go 1.23 transport module (`environment/quicmini/go.mod`) uses zero external third-party Go modules (100% Go 1.23 standard library, `GOPROXY=off`). All offline Python wheels used by the grading harness are permissive and documented below. See `audit/spdx_inventory.json` for the machine-readable SPDX inventory.

| Component | Version | Ecosystem | SPDX License | Source URL | Usage Scope |
| --- | --- | --- | --- | --- | --- |
| `quicmini` | `go1.23` | Go (pure stdlib) | `MIT` | Original clean-room module | Task workspace under `environment/quicmini` |
| `pytest` | `8.3.4` | Python (offline wheel) | `MIT` | `https://github.com/pytest-dev/pytest` | Offline test runner for `tests/*.py` |
| `ruff` | `0.8.4` | Python (offline wheel) | `MIT` | `https://github.com/astral-sh/ruff` | Offline static linter for Python tests and rubric |
| `pluggy` | `1.7.0` | Python (offline wheel) | `MIT` | `https://github.com/pytest-dev/pluggy` | Transitive dependency of `pytest` |
| `iniconfig` | `2.3.1` | Python (offline wheel) | `MIT` | `https://github.com/pytest-dev/iniconfig` | Transitive dependency of `pytest` |
| `packaging` | `26.4` | Python (offline wheel) | `Apache-2.0 OR BSD-2-Clause` | `https://github.com/pypa/packaging` | Transitive dependency of `pytest` |

Base container images used during Docker build:
- `golang:1.23-bookworm` (`go1.23.12 linux/amd64`; Go toolchain and standard library licensed `BSD-3-Clause`).
- `python:3.12-slim-bookworm` (`Python 3.12.16`; Python runtime under `PSF-2.0`).

## Verification Artifacts

- `audit/repro_hashes.txt`: 2x cold `docker build --no-cache` build timings, image IDs, and deterministic workspace SHA-256 digests.
- `audit/nop_result.txt`: offline pytest output verifying baseline fails all 4 protocol bug PoCs and coupled workflow while passing baseline smoke tests.
- `audit/oracle_result.txt`: offline `solve.sh` + pytest output verifying reference patch passes 6/6 suites under `go test -race -count=3` in under 25s.
- `audit/alt_impl_result.txt`: offline verification of the second distinct implementation (`solution/alt_impl.patch`).
- `audit/rubric_calibration.json` and `audit/neg_patches_result.txt`: 6-profile calibration of `rubric/evaluate.py` across oracle, alt_impl, and 4 negative controls (`neg_empty`, `neg_partial_2bug`, `neg_sleep_hack`, `neg_test_tamper`).
- `trial/`: isolated strong-model trial bundle (`model_run.jsonl`, `candidate.diff`, `grader_output.txt`, `rubric_score.json`).
- `audit/compliance_scan.txt` and `audit/spdx_inventory.json`: automated SPDX license, sensitive token, and PII compliance reports.
- `audit/SHA256SUMS`: deterministic SHA-256 integrity manifest covering repository files.

## MIT License

Copyright (c) 2026 SaffronCode

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
