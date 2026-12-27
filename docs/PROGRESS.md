# Flagstone progress

## Implemented

- Backend scaffold (Go 1.26 + pgx/v5): config/env, log buffer, provider manager (multi-format, budgeted calls, persisted usage), security path confinement, auth (bcrypt admin password, JWT), embedded Next.js static UI.
- Idempotent PostgreSQL schema: `settings`, `audit_log` (hash-chained), `provider_usage`, `llm_profiles`, `challenges`, `solver_runs`, `solver_steps`, `approvals`.
- Challenge management: validation, attachment upload (utf8/base64, size/count limits, confined workspace), edit/delete, file listing/reading with traversal rejection; expected flag hidden from responses and model prompts.
- Autonomous solver (`solver/`): strict JSON plan parsing, bounded step loop (1–24), real confined tools (`list_files`, `read_file`, `write_file`, `search_files`, bubblewrap-sandboxed `run_python` and `run_command` with read-only system and no network, approval-gated `http_probe` with method/headers/body and `tcp_probe`, `submit`), newest-first transcript compaction, 40 calls/120k tokens per run, persisted plan and tool steps, honest exhaustion/failure/cancellation, startup interruption recovery, writeup + PoC persistence with SHA-256 artifact manifest.
- Flag verification: exact constant-time expected flag comparison → `solved`; regex-format-only match → `needs_verification`; mismatches do not end the run.
- Approval gate: persisted network-probe approvals, approve/reject with note, bounded HTTP request (method/headers/body) or TCP exchange only after approval of the exact target, rejection fails run without network access, audited decisions.
- API/UI: Dashboard, Challenges, Solver runs (live polling, step transcript, file viewer), Approvals, Models & LLM, Logs, Settings, Audit log; all backed by real endpoints with honest empty/error states.
- Tests: plan/path/sandbox/probe URL unit tests; PostgreSQL-backed server tests covering validation, unconfigured-provider honesty, full autonomous solve with real sandboxed Python + PoC/writeup, approval approve/reject flows, LLM profile lifecycle and API-key secrecy.
- Live verification: `FLAGSTONE_TEST_DSN` full suite passing; frontend static export built (12 routes); binary embeds UI; live server on `127.0.0.1:8791`.

## Limitations

- `run_python` and `run_command` depend on host `bwrap` (and `python3` for Python); they do not run unsandboxed if unavailable.
- Flag verification for challenges without a stored expected flag is intentionally `needs_verification`, not `solved`.
- No cloud deployment or external challenge-platform integration; challenges are managed locally.
