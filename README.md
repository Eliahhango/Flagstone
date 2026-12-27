# Flagstone

Flagstone is a self-hosted, autonomous capture-the-flag (CTF) challenge solver built with Go 1.26, PostgreSQL (pgx/v5), and an embedded Next.js 16 static UI. It keeps a Klen-style shell, auth, provider, audit, and approval architecture, focused on solving **authorized** CTF challenges quickly with reproducible proofs of concept and full writeups.

## What is real

- **Persisted challenges** — title, category, difficulty, description, optional expected flag, optional flag regex, and base64/text attachments stored inside a confined per-challenge workspace.
- **Autonomous solver runs** — a bounded, async model loop persisted in `solver_runs` and `solver_steps`. Each step records the model's JSON action plan and the real tool result.
- **Real confined tools**
  - `list_files`, `read_file`, `write_file`, and `search_files` (Go regex across UTF-8 workspace files, scoped to a confined file or subdirectory) are confined by `security.SafeJoin` (no absolute paths, traversal, or symlink escapes; UTF-8 text only with size caps).
  - `run_python` executes a `.py` file and `run_command` executes a bounded `sh -lc` pipeline inside **bubblewrap (`bwrap`)** with read-only system mounts, no network namespace (`--unshare-all`), only the challenge workspace writable, output capped at 128 KiB, and a bounded timeout (up to 30 s). This supports `file`, `strings`, `xxd`, `readelf`, `objdump`, `nm`, `unzip`, `tar`, Python crypto/analysis libraries, and one-shot pipelines.
  - `http_probe` (GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS with optional headers and body) and `tcp_probe` (host, port, optional data) pause the run and create persisted approvals. No network request is made until a human approves the exact target; approval runs one bounded HTTP request or TCP exchange, rejection fails the run visibly.
  - `submit` verifies the candidate flag server-side. With a stored expected flag, only an exact constant-time match is marked `solved`. With only a format regex (or no expected flag), a matching flag is saved honestly as `needs_verification` and never claims a solve.
- **PoC + writeup** — every successful/format-matching submission writes `writeup.md` (challenge, method, reproducible step transcript, workspace artifact SHA-256 hashes) into the workspace, alongside any PoC scripts written by the solver.
- **Human approval gate** — HTTP and TCP probes require explicit approval/rejection with reviewer note; decisions are audited.
- **Bounded autonomy** — 1–24 solver steps per run, 40 model calls and 120k tokens per run by default, newest-first transcript compaction within a character budget, and 30 × 8 MB attachments.
- **Hash-chained audit log** — challenge create/update/delete/file, solver start/cancel/result, approval request/decision, auth, settings, and LLM profile changes.
- **Model connections** — persisted multi-format LLM profiles (`openai`, `anthropic`, `openai-responses`, `ollama`), active profile hot-switch, API keys never returned by the API, env fallback via `FLAGSTONE_LLM_*`, bounded per-run call/token budgets, persisted usage.
- **Recovery** — on startup, interrupted `queued`/`running`/`awaiting_approval` runs are marked `failed` ("interrupted by server restart") and pending approvals are cancelled, so nothing silently claims progress.

Expected flags are never serialized in challenge API responses and are never included in model prompts; they are used only for server-side verification on submit.

## UI

Klen-style shell (Tailwind CSS v4 + Radix/shadcn components, Geist fonts, sidebar groups, split-screen auth, theme presets) with real end-to-end pages:

- **Dashboard** — live counts, provider status, recent runs/challenges/audit events.
- **Challenges** — create/edit/delete challenges, upload/view/download attachments, start solver runs.
- **Solver runs** — live polling for active runs, persisted step transcript (model thoughts, tool inputs/outputs/errors), workspace file viewer for PoCs and `writeup.md`, cancel.
- **Approvals** — pending/approved/rejected/cancelled tabs, exact HTTP/TCP target review dialog, approve/reject.
- **Models & LLM** — manage/test/activate/delete model connections and view usage.
- **Logs**, **System settings** (default max steps, password change), **Audit log**.

## Configuration

Environment variables (`FLAGSTONE_CONFIG` points to a JSON config file; env overrides file values):

| Variable | Description |
| --- | --- |
| `FLAGSTONE_PG_DSN` | PostgreSQL DSN (required; no hidden fallback). |
| `FLAGSTONE_LISTEN_ADDR` | Listen address, default `127.0.0.1:8791`. |
| `FLAGSTONE_BASE_DIR` | Base directory for config/runtime files. |
| `FLAGSTONE_WORKSPACE_ROOT` | Challenge workspace root, default `<base_dir>/workspaces`. |
| `FLAGSTONE_JWT_KEY_PATH` | Persisted signing key path, default `<base_dir>/jwt.key`. |
| `FLAGSTONE_LLM_BASE_URL`, `FLAGSTONE_LLM_MODEL`, `FLAGSTONE_LLM_API_KEY` | Optional fallback model connection. |

Building and running:

```bash
# Frontend (requires Node; static export copied into webui/dist)
cd web && NEXT_EXPORT=1 npx next build --webpack && rm -rf ../webui/dist && cp -R out ../webui/dist
# Backend (embeds webui/dist)
go build -o flagstone ./cmd/flagstone
FLAGSTONE_PG_DSN='postgres://user@/flagstone?host=/path/to/pg&port=5432&sslmode=disable' ./flagstone
```

`run_python` and `run_command` require `bwrap` (and `python3` for Python) on the host. Without them, they fail honestly rather than running unsandboxed.

## API overview

All `/api/*` routes except `/api/health`, `/api/auth/status`, `/api/auth/init`, `/api/auth/login`, `/api/auth/logout` require Bearer auth.

- `POST /api/auth/init`, `POST /api/auth/login`, `POST /api/auth/logout`
- `GET /api/dashboard`
- `GET|POST /api/challenges`, `GET|PUT|DELETE /api/challenges/{id}`
- `GET|POST /api/challenges/{id}/files`, `GET /api/challenges/{id}/file?path=…`
- `POST /api/challenges/{id}/runs`
- `GET /api/runs?challenge_id=&limit=`, `GET /api/runs/{id}`, `POST /api/runs/{id}/cancel`
- `GET /api/runs/{id}/files`, `GET /api/runs/{id}/file?path=…`
- `GET /api/approvals?status=`, `POST /api/approvals/{id}/decide`
- `GET /api/audit-log`, `GET /api/logs`, `GET /api/logs/history`, `GET /api/logs/stream`
- `GET|PUT /api/settings`, `POST /api/settings/password`
- `GET /api/provider/status`, `GET /api/provider/usage`, `POST /api/provider/test`
- `GET|POST /api/llm/profiles`, `PUT|DELETE /api/llm/profiles/{id}`, `POST /api/llm/profiles/{id}/activate`
- `POST /api/llm/test`, `POST /api/llm/models`

## Tests

```bash
# Unit tests (sandbox requires bwrap + python3)
go test ./logbuf ./provider ./security ./solver -count=1

# Full suite against a disposable database (never point at live data)
FLAGSTONE_TEST_DSN='postgres://user@/flagstone_test?host=…' go test ./... -count=1
```

Server integration tests use a local fake OpenAI-compatible HTTP server to drive the real solver loop, real bubblewrap Python execution, approval gate, flag verification, writeup/PoC creation, and LLM profile lifecycle.

## Authorized use

Use Flagstone only for CTF challenges you own or are explicitly authorized to solve, and only probe systems you own or have written permission to test. You are responsible for complying with applicable law and competition rules.
