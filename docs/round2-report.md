# Round 2 hardening and power upgrades report

Date: 2026-12-30

This round keeps the honesty invariant: failed actions fail visibly, and no
step claims progress that did not happen.

## Phase 1 — Redirect scope enforcement

- `solver/net.go`: `checkRedirectScope` validates every redirect hop with
  `validateProbeURL` and checks the target against the run's approved scope
  (same host, port and protocol). Redirects outside scope fail with
  `redirect target ... is outside approved scope`.
- Both `http_probe` and `http_session` use the scoped redirect check.
- Out-of-scope redirect targets are recorded in the failed step output and are
  never contacted.

## Phase 2 — Sandbox secret masking

- `solver/sandbox.go` computes bwrap mask arguments for Flagstone state:
  base directory, config file, JWT key, database DSN socket/paths, and the
  workspace root, then re-binds only the challenge workspace.
- Dynamic masks are applied per run. `run_python`, `run_command`, and
  `command` challenge services use the same mask helper.
- The solver sandbox still cannot read host Flagstone state or credentials
  through the workspace mount.

## Phase 3 — Egress proxy

- `solver/egress.go` starts a per-run loopback HTTP/CONNECT proxy in
  `runLoop`. Proxy requests are allowed only for targets in the run's approved
  scope; out-of-scope requests receive HTTP 403 and a warning log.
- New `FLAGSTONE_EGRESS_PROXY` setting: `service-only` (default), `always`, or
  `never`. Proxy start/stop/failure events are audited
  (`solver.egress.proxy.start`, `.stop`, `.failed`).
- Proxy environment variables are injected into the solver sandbox.
- Residual limitation: neither `pasta` nor `slirp4netns` is installed in this
  environment. Without a network namespace helper, raw sockets inside bwrap
  can still bypass the proxy while a local challenge service shares the host
  network. The proxy logs this warning at startup. See
  `docs/SOLVER_CAPABILITIES.md`.

## Phase 4 — Cookie persistence

- `solver/session_state.go` persists `http_session` cookies to
  `.flagstone/session.json` in the challenge workspace, keyed per origin
  (`hosts` map). Later `http_session` actions reload and merge the jar.
- Redirect origins are tracked and persisted. Persistence is audited as
  `solver.session.persist`.
- The solver run UI shows session cookies per host from this file.

## Phase 5 — TCP `recv_until` framing

- `tcp_session` accepts framing `recv_until` (alias `until`) with an exchange
  `until` literal or `/regex/` terminator and `max_wait_ms`.
- `until` must be non-empty, at most 256 runes, and a valid regex when wrapped
  in slashes. `max_wait_ms` defaults to 1500 ms and clamps to 60000 ms.
- Reads return as soon as the terminator appears, on byte cap, or on deadline.
- Existing `none`, `line`, and `length4` framing behavior is unchanged.

## Phase 6 — Playbook index and `read_playbook`

- `solver/skills.go` builds a compact (~4000 byte) playbook index containing
  `## Source:` first lines and `##`/`###` headings. Prompts inject this index
  instead of the full ~50–60 KB playbook.
- New `read_playbook` action pages through `skills/<category>.md` by byte
  `offset` and `limit` (default 20000, cap 128 KiB). Categories must match
  `^[a-z0-9-]{1,40}$`; missing categories fall back to `misc.md` and report the
  fallback. Results include total bytes, returned bytes, and the next offset.
- Reads stay confined with `security.ReadFileWithin`.

## Phase 7 — Reliability, controls, and UI

- `requestValidPlan` retries one time on transient non-context transport errors
  after a 1 second backoff. Context cancellation, provider-not-configured, and
  budget-exceeded errors are never retried.
- `http_session` accepts plain URL strings (backward compatible) or per-URL
  objects `{url, method, body, headers}`. Top-level method/body/headers remain
  defaults and per-URL values override them.
- Prompt budget (`FLAGSTONE_PROMPT_BUDGET`): when the assembled prompt exceeds
  the configured character budget, compaction shrinks in order: transcript,
  then notes, then playbook index. Compaction fires are logged. Base system
  and challenge text are never cut.
- Solve-batch limit defaults to 3 (ceiling 10) via
  `FLAGSTONE_SOLVE_BATCH_LIMIT`. The effective limit is stored as the
  `solver.solve_batch_limit` setting (PUT `/api/settings`, audited as
  `settings.update`). Out-of-range requested limits return HTTP 400.
- Web UI: `read_playbook` step label, per-host session cookie viewer, and
  solve-batch limit controls in Settings and the Platform detail view.

## Phase 8 — Tests and verification

- Added `solver/round2_test.go` unit coverage for redirect scope, sandbox
  masking, egress proxy allow/deny and CONNECT deny, proxy modes, cookie
  persistence across actions, `recv_until` literal/regex/validation,
  `read_playbook` paging/fallback/charset, compact playbook index, per-URL
  session overrides with idempotent normalization, transport retry with
  cancellation handling, and prompt-budget compaction order.
- Added `server/round2_test.go` PostgreSQL-backed integration coverage for a
  bubblewrap command TCP service driven with `recv_until`, `length4`, and
  `submit`; an out-of-scope redirect recorded on the step with zero requests to
  the attacker; and solve-batch limit settings/validation.
- Verified with disposable PostgreSQL 18:
  - `go build ./...`
  - `go test ./logbuf ./provider ./security ./solver -count=1`
  - `go test ./server -run TestRound2 -count=1`
- Rebuilt the Next.js static export into `webui/dist` and rebuilt `./flagstone`
  with the embedded UI.

## Residual limitations

- Egress proxy bypass through raw sockets is possible without
  `pasta`/`slirp4netns`; the proxy start log states this. Use host firewall or
  network namespaces for strict egress control.
- Docker is not installed in this environment, so compose/image local services
  were not live-tested this round.
