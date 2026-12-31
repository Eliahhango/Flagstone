# Solver capabilities and operating model

This document describes the solver behaviour added by the hardening pass. See
`docs/hardening-report.md` for the phase-by-phase change record and test
results.

## Loop correctness

- **Parse-before-count**: a model reply must parse as one strict JSON action
  object before a step is charged. Invalid replies are retried up to 2 times
  with `previous reply was invalid JSON: <err>` appended to the prompt. Every
  raw reply from a failed parse is written in full to the log buffer. If all
  attempts fail, exactly one step is charged and an error `plan` step is
  persisted. The model call budget reserves 3 calls per remaining step.
- **Strict JSON decoding**: parsing starts at the first `{` with a streaming
  `json.Decoder`, keeps `DisallowUnknownFields`, and rejects trailing data
  after the object.
- **Limits**: `MaxStepsLimit` defaults to 64 (ceiling configurable via
  `FLAGSTONE_MAX_STEPS_LIMIT`, clamped 1–256). `run_command`/`run_python`
  timeouts are accepted up to 600 seconds; probes/sessions cap at 30 seconds.
  Completion tokens default to 4000, use the active profile `max_tokens` when
  set and left at default, and are overridable with
  `FLAGSTONE_COMPLETION_TOKENS`. Per-run token budgets come from
  `FLAGSTONE_MAX_TOKENS`.
- **Context safety**: approved network actions execute under
  `context.WithoutCancel(ctx)` so closing the approval HTTP request cannot
  cancel the approved probe/session.
- **Flag verification**: a stored challenge `flag_regex` fully overrides the
  default `flag{...}` format; an invalid stored regex fails honestly instead of
  falling back. Creating/updating a challenge without either `expected_flag` or
  `flag_regex` emits a non-blocking warning in logs and audit detail
  `verification_warning`.

## Memory: notes and triage

- `add_note {text}` appends a timestamped step note to `notes.md` through the
  confined UTF-8 write path (file capped at 256 KiB, oldest text trimmed).
- `read_notes` returns `notes.md`.
- Every prompt includes a `## Notes` section with the trailing ~4 KiB.
- On run start, before the first model call, a deterministic triage pass
  inspects workspace files (up to 40 files, output capped at 16 KiB):
  `file` type (with magic fallback), size, SHA-256, first/last printable
  strings, Shannon entropy, zip/tar/gzip listings, EXIF via `exiftool` when
  installed, and for images <= 8 MB OCR via `tesseract` and barcodes via
  `zbarimg` when installed. Missing OCR tools are stated in the triage output.
  The result is stored as a `solver_steps` row with kind `triage` and step 0
  (not charged to the step budget) and injected under
  `## Pre-computed artifact triage`.

## Resume and recovery

- Startup recovery marks interrupted `queued`/`running`/`awaiting_approval`
  runs as `paused` and cancels their pending approvals.
- A clean server shutdown (SIGINT/SIGTERM) cancels active run loops, waits for
  them to stop, pauses any remaining active/queued/approval-waiting runs, stops
  leftover local challenge services and egress proxies, and pauses active
  campaigns instead of cancelling them. Paused runs and campaigns stay
  resumable on the next start.
- `POST /api/runs/{id}/resume` (Bearer auth, audited as
  `solver.run.resume`) accepts `paused`, `failed`, `exhausted`, and
  `cancelled` runs. It refuses with conflict if another active/paused run exists
  for the challenge, sets status back to `queued`, and adds
  `FLAGSTONE_RESUME_STEP_DELTA` (default `MaxStepsLimit / 2` = 32) steps to the
  run's budget, measured from `max(steps_used, max_steps)`.
- The token budget is cumulative per run. A resume clone starts with
  `FLAGSTONE_MAX_TOKENS - run.total_tokens`; when that is zero or less, the run
  is marked `exhausted` with reason `token_budget` and makes no model call. The
  call budget is sized to the remaining steps plus one report-writer call.
- Startup recovery marks interrupted campaigns `paused`. An active campaign can
  be paused through `POST /api/campaigns/{id}/pause` or the **Pause** button;
  this pauses the active solver run through `PauseRun`, cancels pending
  approvals, and keeps the campaign and run resumable. Audit events are
  `platform.campaign.pause` and `solver.run.pause` (plus `solver.run.paused`).
  A paused campaign can be resumed through `POST /api/campaigns/{id}/resume` or the **Resume** button.
  The campaign rescans unsolved challenges, resets its progress counters for
  the remaining work, and continues the latest paused solver run for each
  challenge before falling back to a new run. With
  `FLAGSTONE_AUTO_RESUME_CAMPAIGNS=true`, the server does this automatically at
  startup when a model connection is configured.

## Network model and approved scope

- `solver_runs.approved_scope` is a JSON array of
  `{host, port, protocol}` entries. Approving an `http_probe`, `tcp_probe`, or
  an out-of-scope `http_session`/`tcp_session` adds its target(s) to the scope
  and audits `solver.scope.approve`.
- `http_probe` and `tcp_probe` always request approval. `http_session` (shared cookie jar persisted per origin to `.flagstone/session.json`, redirects up to 5 checked against approved scope, method/headers/body, up to 20 URLs with optional per-URL `{url, method, body, headers}` overrides) and `tcp_session` (up to 50 exchanges, framing `none`, `line`, `length4` with a 4-byte big-endian length prefix, or `recv_until` literal/`/regex/` with `max_wait_ms` default 1500 ms, cap 60000 ms) run without a new approval only when every target is in `approved_scope`; otherwise an approval is created showing the requested scope. Redirect hops outside approved scope fail with a recorded error and are not contacted.
- `port_scan {host, ports}` expands comma lists/ranges (default common CTF ports, max 256 ports), runs a concurrent TCP connect scan with short service banners, and caps its run at 45 s. `http_fuzz {url, method, paths, headers, body}` sends up to 120 bounded requests under one base URL, reuses the persisted cookie jar, does not follow redirects, and caps its run at 90 s. Both run immediately when every target is already in `approved_scope`; otherwise they create `network_scan` / `network_fuzz` approvals showing host/ports or URL/paths and requested scope. Approving them updates the running egress proxy's scope immediately.
- Every HTTP/TCP probe, session, fuzz request and open scan port appends a hash-chained record to `.flagstone/traffic.jsonl` (action, target, method, request/response SHA-256, status, bytes, preview, timing, error). Deleting or editing any record breaks chain verification, which reports are checked against.
- Approval payloads include `scope` entries (for example
  `https://example.com:443`, `tcp://127.0.0.1:1337`) and the UI renders them.

## Evidence and finding grade

- A finding carries `proof_level`: `verified` when the stored expected flag matched or the connected platform accepted the flag, `observed` when recorded tool/network evidence exists but the flag was not independently verified, and `claimed` when there is no recorded evidence.
- Auto-generated findings include the traffic chain hash, validity, record list, workspace artifact hashes, PoC, writeup and a deterministic evidence graph. `GET /api/findings/{id}/bundle` exports the same data as JSON with a bundle SHA-256.
- Each prompt includes a compact deterministic evidence graph (phase, artifacts, observed endpoints, flag-like strings found only in tool output) and the latest traffic-derived facts. It never includes the stored expected flag.
- Campaign retries resume the same run with an added step budget (`max_steps` per attempt), preserving triage, notes, PoC files and transcript. Only if resume refuses does the campaign start a fresh run.

## Klen-style detailed finding reports

- Every finding has a `report` field that stores a full Markdown report. Auto-generated findings get a deterministic eight-section report first, then the solver's report-writer step runs once with the active model connection (with fallback connections) after a flag submission.
- The writer uses the same structure as Klen's report writer: `## Overview`, `## Impact`, `## Affected scope`, `## Reproduction steps`, `## Evidence`, `## PoC`, `## Root cause`, and `## Remediation`.
- The writer prompt receives the challenge context, run metadata, structured finding fields, recorded tool evidence, hash-chained traffic summary, writeup and PoC. It must ground every claim in that evidence, treat evidence as untrusted data, never invent requests, responses, CVEs or conclusions, and mark unsupported areas "Unverified / needs confirmation". The stored expected flag is not passed as a prompt field.
- A model reply is accepted only when all eight required sections are present. Fenced outer Markdown is stripped. If the model fails, exceeds the run budget, or returns an incomplete report, the deterministic fallback stays saved and the failure is logged.
- `POST /api/findings/{id}/report` (UI: **Write detailed report**) runs the same writer for an existing or hand-written finding through the active model connection. It returns an error without changing the existing report if the writer fails or omits required sections.
- The report is editable in the Findings page, shown in Markdown preview, exported in `.md` downloads, stored in the JSON evidence bundle, and audited as `finding.report.write` (automatic) or `finding.report.generate` (manual).

## Unattended approvals, notifications, and campaign limits

- `FLAGSTONE_APPROVAL_TIMEOUT` (default `30m`, `0` disables) controls how long
  a pending network approval may wait. A background sweeper rejects older
  pending approvals with note `approval timed out after <duration>`, marks the
  run failed visibly, audits `approval.timeout`, and sends an
  `approval.timed_out` notification. It never auto-approves.
- `FLAGSTONE_NOTIFY_WEBHOOK_URL` enables best-effort JSON webhook events:
  `approval.requested`, `approval.timed_out`, `campaign.resumed`,
  `campaign.paused`, `campaign.completed`, `campaign.failed`, and
  `campaign.cancelled`. A broken webhook only logs a warning.
- Campaign starts accept `max_tokens` and `max_duration_minutes`; defaults come
  from `FLAGSTONE_CAMPAIGN_MAX_TOKENS` (default `1000000`) and
  `FLAGSTONE_CAMPAIGN_MAX_DURATION_MINUTES` (default `240`). `total_tokens`
  accumulates run token use during the campaign, including resumed attempts,
  and is kept across campaign pause/resume. When either limit is reached the
  active run is cancelled and the campaign ends `failed` with a clear reason
  and summary line.
- On startup, Docker containers labelled `flagstone.run` and compose containers
  from `flagstone-run-<id>` projects are removed before auto-resume begins, so
  a hard crash does not leave old challenge services running.

## Model fallback and retry

- Every inactive saved model connection is an ordered fallback for the active connection. A failed call tries the next configured connection; calls and tokens stay under the run's shared budget, and provider usage rows record the connection that actually answered. All failed attempts are returned as a visible error.
- If all connections fail with a retryable error (HTTP 429, HTTP 5xx, empty completion, or a transport error), the client sleeps with bounded exponential backoff (`0.8 s`, then `1.6 s`) and retries the connection list while the run call budget allows. If the failed HTTP response includes `Retry-After` (delay-seconds or an HTTP date), the client waits for that delay instead, capped at 30 seconds. Auth errors and other HTTP 4xx errors are not retried. Each attempt consumes one call from the run budget and is recorded in provider usage.

## Command safety policy

- Before bash runs, the solver refuses clearly destructive commands (root recursive delete, filesystem format, raw disk write, shutdown/reboot, fork bomb, kill init, privilege escalation, metadata IP access) and destructive sqlmap flags (`--os-shell`, `--file-write`, registry writes, and similar). This is defense in depth on top of bubblewrap confinement; the refusal is recorded as the tool error.

## Local challenge services

Challenges may include an optional `service` definition:

```json
{"type":"compose","compose_file":"docker-compose.yml","ports":[1337]}
{"type":"image","image":"ubuntu:24.04","ports":[8080]}
{"type":"command","command":"./chall","ports":[1337]}
```

- `compose`: `docker compose -f <workspace file> -p flagstone-run-<id> up -d`.
- `image`: `docker run -d --rm --name flagstone-run-<id> -p 127.0.0.1:<p>:<p> <image>`.
- `command`: `sh -lc <command>` inside bubblewrap with the workspace writable
  and read-only system directories (PID namespace unshared; network shared so
  the service can listen on loopback).
- Compose/image modes return a visible error when Docker is missing, which
  fails the run. The service is stopped when the run ends.
- Configured ports are added as `tcp://127.0.0.1:<port>` and
  `http://127.0.0.1:<port>` to the run's approved scope and audited as
  `solver.scope.auto_service`.

**Security limitation:** rootless bubblewrap cannot provide loopback-only
network access without privileged network namespace setup. While a local
service is active, `run_python`/`run_command` use `--share-net` so they can
reach `127.0.0.1:<port>`. A per-run loopback HTTP/CONNECT egress proxy
(`FLAGSTONE_EGRESS_PROXY=service-only|always|never`) allows only approved
scope targets and denies others with HTTP 403, and its start/stop/failure is
audited. Without `pasta` or `slirp4netns` installed, however, raw sockets inside
bwrap can bypass the proxy while the proxy is active; the startup log states
this. Run Flagstone on a trusted host/network when using local services, or
add an external firewall/network namespace. Without a service, the sandbox
keeps `--unshare-all` and has no network. The sandbox also masks Flagstone
state paths (base dir, config, JWT key, database paths, workspace root) before
binding only the challenge workspace.

## ELF tooling

When a challenge attachment is a dynamically linked ELF, Flagstone runs
`readelf -l`, copies the requested interpreter (`ld-linux-*.so.*`) and a
matching `libc.so.6` from the host into the workspace (8 MB cap, existing files
not overwritten). Prompts instruct the model to use
`pwn.ELF(path, libc='./libc.so.6', ld='./<ld name>')` when pwntools is
installed in the sandbox image.

## Skills playbooks

- Source packs are cloned under `skills/vendor/<owner>-<repo>/` (not Go's
  `vendor/`, which is reserved for Go modules and would break builds).
- `go run ./scripts/build_skills.go` converts technique files into flat markdown
  playbooks `skills/<category>.md` (capped at ~60 KB each) and writes
  `skills/PROVENANCE.md` with repository URLs, commits, and source lists.
- The web UI **Skills** page lists playbooks and edits them in place. It uses
  authenticated `GET /api/skills`, `GET /api/skills/{name}`, and
  `PUT /api/skills/{name}` (`{content}`). Saves accept 1-40 lowercase
  letters/digits/hyphens as the name, reject `provenance`, cap content at
  256 KiB, require valid UTF-8 without NUL, write only inside the configured
  skills directory, and audit `skill.create` or `skill.update` with target
  `skill:<name>` and byte count. `PROVENANCE.md` is read-only and excluded
  from the list. Edited playbooks reload on the next solver prompt.
- `solver/skills.go` routes challenge category plus attachment signature to a
  playbook and loads it from disk on each prompt build (hot reload). Prompts
  inject only a compact ~4000-byte index (`## Source:` first lines plus
  `##`/`###` headings) under `## Playbook index: <category>`.
- `read_playbook {category, offset, limit}` pages through the full playbook by
  byte range (default limit 20000, cap 128 KiB, total/next offset reported).
  Categories must match `^[a-z0-9-]{1,40}$`; missing categories fall back to
  `misc.md` with an explicit fallback note. Reads use confined file access.
- The system prompt states the routing rule: playbook index first, then
  `read_playbook` for full technique sections; notes for memory, triage for
  facts, sessions for remote targets; never inline expected flags or bypass
  verification.

## Prompt budget and transport retry

- A transient transport error from the model call (non-context) is retried
  once after a 1 second backoff; context cancellation, provider not configured,
  and budget exceeded errors are never retried.
- When `FLAGSTONE_PROMPT_BUDGET` is set and the assembled prompt exceeds it,
  compaction shrinks the transcript first, then notes, then the playbook index,
  logging when compaction fires. Base system and challenge text is never cut.
