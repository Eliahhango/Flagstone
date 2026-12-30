# Flagstone

Flagstone is a self-hosted, autonomous capture-the-flag (CTF) challenge solver built with Go 1.26, PostgreSQL (pgx/v5), and an embedded Next.js 16 static UI. It keeps a Klen-style shell, auth, provider, audit, and approval architecture, focused on solving **authorized** CTF challenges quickly with reproducible proofs of concept and full writeups.

## What is real

- **Persisted challenges** — title, category, difficulty, description, optional expected flag, optional flag regex, and base64/text attachments stored inside a confined per-challenge workspace.
- **Autonomous solver runs** — a bounded, async model loop persisted in `solver_runs` and `solver_steps`. Each step records the model's JSON action plan and the real tool result.
- **Real confined tools**
  - `list_files`, `read_file`, `write_file`, and `search_files` (Go regex across UTF-8 workspace files, scoped to a confined file or subdirectory) are confined by `security.SafeJoin` (no absolute paths, traversal, or symlink escapes; UTF-8 text only with size caps).
  - `run_python` executes a `.py` file and `run_command` executes a bounded `sh -lc` pipeline inside **bubblewrap (`bwrap`)** with read-only system mounts, no network namespace (`--unshare-all`), only the challenge workspace writable, output capped at 128 KiB, and a bounded timeout (up to 600 s for shell/Python; 30 s for probes). This supports `file`, `strings`, `xxd`, `readelf`, `objdump`, `nm`, `unzip`, `tar`, Python crypto/analysis libraries, pwntools/tesseract/zbarimg when installed in the image, and one-shot pipelines. For ELF attachments Flagstone copies the host interpreter (`ld-linux-*.so.*`) and `libc.so.6` into the workspace for explicit pwntools invocation.
  - `add_note` / `read_notes` persist durable findings in workspace `notes.md` (via the confined text write path); the last ~4 KB of notes is injected into every prompt. `read_playbook` pages through `skills/<category>.md` (byte offset/limit, unknown categories fall back to `misc.md`). Prompts carry only a compact ~4 KB playbook index instead of the full playbook.
  - Before the first model call, a deterministic **artifact triage** pass records file type, size, SHA-256, first/last strings, entropy, archive listings, EXIF metadata, and OCR/barcode output when `tesseract`/`zbarimg` are available. It is stored as a non-budget `triage` step and injected under `## Pre-computed artifact triage`.
  - `http_probe` (GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS with optional headers and body) and `tcp_probe` (host, port, optional data) pause the run and create persisted approvals. No network request is made until a human approves the exact target; approval runs one bounded request/exchange, records `(host, port, protocol)` in the run's `approved_scope`, and rejection fails the run visibly.
  - `http_session` (shared cookie jar persisted to `.flagstone/session.json` across actions, scope-checked redirects, method/headers/body, up to 20 URLs with optional per-URL `{url, method, body, headers}` overrides) and `tcp_session` (up to 50 send/recv exchanges with `none`, `line`, pwntools-style `length4`, or `recv_until` literal/regex framing) run without per-request approval only for targets inside `approved_scope`; any target outside scope, including a redirect target, creates a new approval or fails visibly. The approval dialog shows the requested `host:port`/protocol scope.
  - Optional per-challenge **local service** (`compose`, `image`, or `command`): Flagstone starts it for a run, publishes loopback ports, automatically adds `127.0.0.1:<port>` to the run's approved scope, and stops it when the run ends. Compose/image require Docker and fail visibly when Docker is unavailable.
  - `submit` verifies the candidate flag server-side. With a stored expected flag, only an exact constant-time match is marked `solved`. With only a format regex (or no expected flag), a matching flag is saved honestly as `needs_verification` and never claims a solve.
- **PoC + writeup** — every successful/format-matching submission writes `writeup.md` (challenge, method, reproducible step transcript, workspace artifact SHA-256 hashes) into the workspace, alongside any PoC scripts written by the solver.
- **Playbooks / skills layer** — a router maps challenge category plus attachment signature to flat markdown playbooks under `skills/<category>.md` (web, pwn, rev, crypto, forensics, misc, ai-ml, malware, dfir, privesc, ad, osint, jail-sandbox). Playbooks are read from disk at prompt build time; prompts get a compact index of `## Source:` lines and technique headings, and the solver pages full sections with `read_playbook`. The **Skills** page in the web UI (and authenticated `GET/PUT /api/skills/{name}`) lists, reads, and edits these playbooks; saves are audit-logged (`skill.create` / `skill.update`) and take effect on the next solver prompt without a restart. Provenance and vendored source commits are in `skills/PROVENANCE.md`.
- **Human approval gate** — HTTP/TCP probes and out-of-scope sessions require explicit approval/rejection with reviewer note; approvals show requested scope, scope is persisted per run, and decisions are audited.
- **Bounded autonomy** — 1–64 solver steps per run by default (configurable ceiling), 40 model calls and 120k tokens per run by default, 4000 completion tokens per call by default (profile override, env-overridable), parse retries (up to 2) without consuming step budget, one transport retry on transient model errors, newest-first transcript compaction plus `FLAGSTONE_PROMPT_BUDGET` compaction (transcript, then notes, then playbook index), and 30 × 8 MB attachments.
- **Resume** — failed, exhausted, cancelled, and paused runs can be resumed via `POST /api/runs/{id}/resume` (Bearer auth + audit), reserving a configurable step delta (default +32).
- **Hash-chained audit log** — challenge create/update/delete/file, solver start/cancel/result, approval request/decision, auth, settings, and LLM profile changes.
- **Model connections** — persisted multi-format LLM profiles (`openai`, `anthropic`, `openai-responses`, `ollama`), active profile hot-switch, API keys never returned by the API, env fallback via `FLAGSTONE_LLM_*`, bounded per-run call/token budgets, persisted usage.
- **Connected CTF platforms + session browser** — add a CTFd, rCTF, or any other HTTP platform through the **custom adapter**. CTFd/rCTF use username + password, CTFd API token, or rCTF team token. The `custom` platform kind is driven by a validated `config` JSON object describing form or JSON login (including generic CSRF field/header extraction, `login_token_field`, `login_extra` fields, and success/failure matching), the JSON challenge list/detail endpoints and field mappings, attachment paths, and JSON or form flag submission (`POST`/`PUT`/`PATCH` with optional numeric IDs and success markers). Flagstone logs in from the server, stores the credential and session cookies encrypted at rest (AES-256-GCM, key derived from the server signing key), never returns them through the API, and lazily re-authenticates with the stored credential when a session is missing. The Platforms page includes a server-side **session browser** that fetches same-origin platform pages through your authenticated session (readable text + clickable links; no arbitrary host proxy, no cross-host redirects). One click syncs the remote challenge list, downloads descriptions and attachments into a confined local workspace, and can start the solver automatically (per-platform auto-solve, or bounded batch solve of up to 3 unsolved challenges). When remote verification is enabled on the platform, solver flag submissions are checked by the platform itself (CTFd `challenges/attempt`, rCTF `challs/{id}/submit`, custom submit endpoint) and only accepted flags mark the challenge solved.
- **Autonomous platform campaigns** — start a campaign for a connected platform and Flagstone takes over the remaining work: it syncs the remote challenge list, imports every unsolved challenge, runs the solver with bounded per-run steps and attempts, retries failed/exhausted challenges up to `max_attempts`, verifies every recovered flag on the platform, and records each solved/failed/skipped outcome plus a human-readable summary. One campaign runs per platform at a time; campaigns surface `waiting_approval` honestly when a network probe hits the approval gate, can be cancelled (which cancels the active solver run), and are marked `paused` on server restart instead of appearing to keep running.
- **Auto-generated finding reports** — every successful or format-verified flag submission automatically creates (or updates) a detailed `draft` finding linked to the challenge, solver run, and platform. Reports contain title/category/severity/status, executive summary, vulnerability details, impact, numbered reproduction steps reconstructed from recorded tool actions, remediation guidance, evidence with verification status and workspace artifact SHA-256 hashes, a generated or extracted PoC (`poc_content` + `poc_path`), flag candidate, and writeup path. Findings have full CRUD API, validation, status/severity filters, audit logging, and a dedicated report-writing UI with markdown preview and Markdown copy/download.
- **Recovery** — on startup, interrupted `queued`/`running`/`awaiting_approval` runs are marked `paused` (resumable through the resume endpoint) and pending approvals are cancelled, so nothing silently claims progress.
- **Hardening** — parse-before-count with strict streaming JSON decoding (trailing garbage rejected), full raw replies logged to logbuf on parse failure, approved probes executed with `context.WithoutCancel`, challenge `flag_regex` fully overrides the default format, non-blocking warning when a challenge has neither expected flag nor regex, and the bubblewrap sandbox masks `/home`, `/root`, `/var`, `/opt`, `/tmp`, Flagstone config/JWT/database paths, and the workspace root before binding only the challenge workspace, so host files and secrets are not readable from inside the sandbox. A per-run loopback egress proxy (`FLAGSTONE_EGRESS_PROXY`) restricts HTTP/CONNECT traffic to approved scope and logs its events; redirects are scope-checked. Login attempts are rate-limited per client address, responses carry no-sniff/frame-deny/referrer headers, platform base URLs reject embedded credentials and link-local/metadata targets, and a repeated-action detector nudges the model out of stuck loops.

Expected flags are never serialized in challenge API responses and are never included in model prompts; they are used only for server-side verification on submit.

## UI

Klen-style shell (Tailwind CSS v4 + Radix/shadcn components, Geist fonts, sidebar groups, split-screen auth, theme presets) with real end-to-end pages:

- **Dashboard** — live counts, provider status, recent runs/challenges/audit events.
- **Challenges** — create/edit/delete challenges, upload/view/download attachments, optional local challenge service definition (compose/image/command + loopback ports), start solver runs.
- **Solver runs** — live polling for active runs, `paused` status with Resume button, approved network scope badges, persisted step transcript including `triage` and `read_playbook`, notes/tool steps and model thoughts, workspace `notes.md` viewer, per-host session cookie viewer, file viewer for PoCs and `writeup.md`, cancel.
- **Approvals** — pending/approved/rejected/cancelled tabs, exact HTTP/TCP target and requested scope review dialog, session scope details, approve/reject.
- **Platforms** — connect CTFd/rCTF/custom HTTP platforms (with a custom adapter config JSON editor and example template), session browser with path bar and links, sync/import/solve remote challenges, remote flag verification, and autonomous campaign start/progress/cancel controls.
- **Findings** — split list/editor report-writing workspace with status/severity filters and search, sections for summary/vulnerability/impact/reproduction/remediation/evidence/PoC, linked challenge/run/platform navigation, live Markdown preview, Markdown copy and `.md` download, and save/delete controls. Auto-generated reports are badged and fully editable.
- **Models & LLM** — manage/test/activate/delete model connections and view usage.
- **Logs**, **System settings** (default max steps, solve-batch limit, password change), **Audit log**.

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
| `FLAGSTONE_MAX_TOKENS` | Per-run provider token budget, default `120000`. |
| `FLAGSTONE_MAX_STEPS_LIMIT` | Solver step ceiling (1–256), default `64`. |
| `FLAGSTONE_COMPLETION_TOKENS` | Completion max tokens per model call (64–32768), default `4000`; when left at default the active LLM profile's `max_tokens` is used if set. |
| `FLAGSTONE_RESUME_STEP_DELTA` | Steps added to a run's budget on resume, default `MaxStepsLimit / 2`. |
| `FLAGSTONE_SKILLS_DIR` | Directory of flat playbooks, default `<base_dir>/skills`. |
| `FLAGSTONE_EGRESS_PROXY` | Per-run egress proxy mode: `service-only` (default), `always`, or `never`. |
| `FLAGSTONE_SOLVE_BATCH_LIMIT` | Default/platform solve-batch ceiling (1–10), default `3`; persisted setting `solver.solve_batch_limit` overrides it. |
| `FLAGSTONE_PROMPT_BUDGET` | Optional character budget for assembled solver prompts; compaction shrinks transcript, notes, then playbook index. |

Building and running:

```bash
# Frontend (requires Node; static export copied into webui/dist)
cd web && NEXT_EXPORT=1 npx next build --webpack && rm -rf ../webui/dist && cp -R out ../webui/dist
# Backend (embeds webui/dist)
go build -o flagstone ./cmd/flagstone
FLAGSTONE_PG_DSN='postgres://user@/flagstone?host=/path/to/pg&port=5432&sslmode=disable' ./flagstone
```

`run_python` and `run_command` require `bwrap` (and `python3` for Python) on the host. Without them, they fail honestly rather than running unsandboxed. `tesseract`, `zbarimg`, `pwntools`, `exiftool`, `readelf`, and Docker are optional: triage/OCR and local services report honestly when a tool is unavailable. When a local challenge service is running, the bwrap sandbox shares the host network namespace so `127.0.0.1:<port>` is reachable; rootless bubblewrap cannot enforce loopback-only egress, so run Flagstone on a trusted host/network when using local services.

## API overview

All `/api/*` routes except `/api/health`, `/api/auth/status`, `/api/auth/init`, `/api/auth/login`, `/api/auth/logout` require Bearer auth.

- `POST /api/auth/init`, `POST /api/auth/login`, `POST /api/auth/logout`
- `GET /api/dashboard`
- `GET|POST /api/challenges`, `GET|PUT|DELETE /api/challenges/{id}`
- `GET|POST /api/challenges/{id}/files`, `GET /api/challenges/{id}/file?path=…`
- `POST /api/challenges/{id}/runs`
- `GET /api/runs?challenge_id=&limit=`, `GET /api/runs/{id}`, `POST /api/runs/{id}/cancel`, `POST /api/runs/{id}/resume`
- Challenge create/update accepts optional `service: {type:"compose|image|command", compose_file, image, command, ports[]}`; run responses include `approved_scope`.
- `GET /api/runs/{id}/files`, `GET /api/runs/{id}/file?path=…`
- `GET /api/approvals?status=`, `POST /api/approvals/{id}/decide`
- `GET /api/skills` (list playbooks), `GET /api/skills/{name}`, `PUT /api/skills/{name}` with `{content}` (create/update `skills/<name>.md`, max 256 KiB, audit-logged)
- `GET /api/audit-log`, `GET /api/logs`, `GET /api/logs/history`, `GET /api/logs/stream`
- `GET|PUT /api/settings`, `POST /api/settings/password`
- `GET /api/provider/status`, `GET /api/provider/usage`, `POST /api/provider/test`
- `GET|POST /api/llm/profiles`, `PUT|DELETE /api/llm/profiles/{id}`, `POST /api/llm/profiles/{id}/activate`
- `POST /api/llm/test`, `POST /api/llm/models`
- `GET|POST /api/platforms`, `GET|PUT|DELETE /api/platforms/{id}`
- `POST /api/platforms/{id}/connect`, `POST /api/platforms/{id}/sync`
- `GET /api/platforms/{id}/browse?path=…` (same-origin session browser)
- `GET /api/platforms/{id}/challenges`, `GET /api/platforms/{id}/challenges/{remoteId}`
- `POST /api/platforms/{id}/challenges/{remoteId}/import` (optional `start_run`)
- `POST /api/platforms/{id}/solve-batch` (limit 1 to effective solve-batch ceiling, default 3, max 10)
- `GET|POST /api/platforms/{id}/campaigns` (list / start an autonomous campaign with `{max_steps, max_attempts}`)
- `GET /api/campaigns/{id}`, `POST /api/campaigns/{id}/cancel`
- `GET|POST /api/findings`, `GET|PUT|DELETE /api/findings/{id}` (`?status=&severity=&limit=` on list)

## Tests

```bash
# Unit tests (sandbox requires bwrap + python3)
go test ./logbuf ./provider ./security ./solver -count=1

# Full suite against a disposable database (never point at live data)
FLAGSTONE_TEST_DSN='postgres://user@/flagstone_test?host=…' go test ./... -count=1
```

Server integration tests use a local fake OpenAI-compatible HTTP server to drive the real solver loop, real bubblewrap Python execution, approval gate, flag verification, writeup/PoC creation, LLM profile lifecycle, resume after exhaustion, scoped sessions without a second approval, parse retries that do not consume the step budget, a bubblewrap command TCP service with `recv_until`/`length4`, out-of-scope redirect blocking, and solve-batch limit validation. Round 3 tests cover the custom adapter (form and JSON login, auto CSRF, extra fields, token auth, file download, JSON/form submit, detail ID fallback, config validation), an end-to-end autonomous platform campaign that solves a challenge, verifies the flag remotely, and auto-generates/edits a finding, plus campaign approval-wait/conflict/cancel behavior and finding CRUD/filtering. Unit tests cover parse retry, notes, triage, flag-regex override, scope-gated HTTP/TCP sessions, redirect scope, sandbox masking, egress proxy modes, cookie persistence, `recv_until`, `read_playbook` paging, per-URL overrides, transport retry, prompt-budget compaction, and timeouts.

## Authorized use

Use Flagstone only for CTF challenges you own or are explicitly authorized to solve, and only probe systems you own or have written permission to test. You are responsible for complying with applicable law and competition rules.
