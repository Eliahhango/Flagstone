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
- `POST /api/runs/{id}/resume` (Bearer auth, audited as
  `solver.run.resume`) accepts `paused`, `failed`, `exhausted`, and
  `cancelled` runs. It refuses with conflict if another active/paused run exists
  for the challenge, sets status back to `queued`, and adds
  `FLAGSTONE_RESUME_STEP_DELTA` (default `MaxStepsLimit / 2` = 32) steps to the
  run's budget, measured from `max(steps_used, max_steps)`.

## Network model and approved scope

- `solver_runs.approved_scope` is a JSON array of
  `{host, port, protocol}` entries. Approving an `http_probe`, `tcp_probe`, or
  an out-of-scope `http_session`/`tcp_session` adds its target(s) to the scope
  and audits `solver.scope.approve`.
- `http_probe` and `tcp_probe` always request approval. `http_session` (shared
  cookie jar, redirects up to 5, method/headers/body, up to 20 URLs) and
  `tcp_session` (up to 50 exchanges, framing `none`, `line`, or `length4` with
  a 4-byte big-endian length prefix) run without a new approval only when every
  target is in `approved_scope`; otherwise an approval is created showing the
  requested scope.
- Approval payloads include `scope` entries (for example
  `https://example.com:443`, `tcp://127.0.0.1:1337`) and the UI renders them.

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
reach `127.0.0.1:<port>`; external egress is not blocked by the sandbox in that
mode. Run Flagstone on a trusted host/network when using local services, or
add an external firewall. Without a service, the sandbox keeps `--unshare-all`
and has no network.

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
- `solver/skills.go` routes challenge category plus attachment signature to a
  playbook and loads it from disk on each prompt build (hot reload). The
  playbook is injected under `## Playbook: <category>`. The system prompt
  states the routing rule: playbook first for strategy, notes for memory,
  triage for facts, sessions for remote targets; never inline expected flags
  or bypass verification.
