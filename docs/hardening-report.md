# Flagstone solver hardening report

Date: 2026-12-30
Repository: `/home/eliah/Desktop/Flagstone`
Go toolchain used: `go1.26.3` (module cache Linux toolchain)

This report records the implementation of the six-phase Gap-fix plan for the
solver loop, solver memory/triage, network sessions and local services, skills
playbooks, UI/API, and tests. Existing uncommitted work in the repository was
left intact. No commits or pushes were made.

## Phase status

| Phase | Status | Summary |
|---|---|---|
| 1 — Solver loop correctness | Complete | Parse-before-count with 2 retries, full raw reply logging, streaming JSON decoder rejecting trailing garbage, limits raised/configured (64 steps, 600 s shell/Python timeout, 4000 completion tokens, profile default + env override), `context.WithoutCancel` for approved probes, `flag_regex` full override, non-blocking challenge verification warning. |
| 2 — Solver memory + triage | Complete | `add_note`/`read_notes` persisted in `notes.md` + last ~4 KiB injected; deterministic `triage` step (type, size, sha256, strings, entropy, archive listings, exif, OCR/zbar when available) injected under `## Pre-computed artifact triage`; `POST /api/runs/{id}/resume` (auth + audit) for paused/failed/exhausted/cancelled with step-delta budget; startup recovery marks interrupted runs `paused`; OCR/tooling listed in prompt/tooling notes. |
| 3 — Network model + services | Complete with environment limitations | `approved_scope` migration and persistence on approved probes/sessions, `http_session` (cookie jar, redirects, method/headers/body, N URLs) and `tcp_session` (send/recv with `none`/`line`/`length4` framing), scope-gated without approval, outside scope still approves; approval payload/UI shows requested scope; optional challenge `service` (`compose`/`image`/`command`) started per run, loopback ports auto-added to scope, stopped at end; ELF attachment ld/libc copied into workspace; pwntools referenced in prompt/tooling. |
| 4 — Skills layer | Complete | `solver/skills.go` category + attachment-signature router, hot-loaded flat playbooks under `skills/<category>.md` injected as `## Playbook: <category>`; five requested repositories cloned, flattened to 13 category playbooks, provenance in `skills/PROVENANCE.md`; prompt routing rule added. |
| 5 — UI + API | Code complete (UI not built/viewed) | Web UI types/API updated for paused, resume button, approved scope badges/list, notes viewer, triage/session step labels, approval scope/session dialog, challenge local-service fields; README/docs API overview updated. Frontend could not be typechecked or rebuilt in this environment (no `npm`/installed `web/node_modules`). |
| 6 — Tests | Complete | New unit tests (parse retry, strict parse, notes, triage, flag regex override, scope-gated HTTP/TCP sessions, TCP framing, timeout) and PostgreSQL-backed fake-OpenAI integration tests (resume after exhausted, scoped session without second approval, parse retry not consuming step budget). Existing tests stay green. |

## Audit findings and fixes

- `runLoop` charged `StepsUsed` before parsing and dropped malformed replies
  after one step. Fixed with `requestValidPlan` (initial call + up to 2 retries,
  prompt appends `previous reply was invalid JSON: <err>`, full raw reply
  logged to logbuf, one step charged only on final failure or valid parse).
- `parsePlan` sliced `FirstIndex("{")..LastIndex("}")`, accepting trailing
  garbage inside braces. Replaced with a streaming `json.Decoder` from the
  first `{`, `DisallowUnknownFields` kept, and an explicit EOF check after the
  object.
- `http_probe`/`tcp_probe` approval execution used the caller request context.
  Now runs with `context.WithoutCancel(ctx)` for execution and persistence.
- `flag_regex` errors previously fell back to the default regex. Now an
  invalid stored regex fails honestly, and a valid `flag_regex` fully overrides
  the default. Challenge creation logs and audits a `verification_warning` when
  neither expected flag nor regex is set.
- `maxTokens`/limit handling was hard-coded (`1600` completion,
  `MaxStepsLimit=24`, timeout 30, no profile max output use). Added config/env
  fields, profile max-output default for completion tokens, and 600 s cap for
  shell/Python.
- No notes, triage, resume/recovery semantics, approved scope, sessions, local
  service runner, libc copy, or skills router existed; all added above.
- Existing `db/schema.sql` uses idempotent `CREATE TABLE IF NOT EXISTS` plus
  `ALTER TABLE ... ADD COLUMN IF NOT EXISTS`; new state uses that mechanism.
- Repository has no `.opencode/` directory; the skills task was implemented as
  repo `skills/<category>.md` playbooks injected into solver prompts.
- Root `vendor/` is reserved by Go modules; cloning skill packs there broke
  `go build` with "inconsistent vendoring". Skill packs therefore live under
  `skills/vendor/<owner>-<repo>/` (documented in `skills/PROVENANCE.md` and
  `docs/SOLVER_CAPABILITIES.md`).

## Files touched

Backend/config:
- `config/config.go` — new config fields/env overrides/defaults (`MaxStepsLimit`, `CompletionTokens`, `ResumeStepDelta`, `SkillsDir`, `FLAGSTONE_MAX_TOKENS`).
- `provider/manager.go` — `MaxOutputTokens()` accessor for active profile.
- `solver/plan.go` — streaming parser/trailing-garbage rejection, timeout caps, notes/session actions and plan fields, prompt updates, notes/triage/playbook injection.
- `solver/engine.go` — retry helper, flags helper, context-safe approval execution, scope persistence/session actions, challenge service validation, resume, ELF support/triage hookup, service lifecycle hookup.
- `solver/net.go` — HTTP/TCP session normalizers/executors, scope helpers.
- `solver/workspace.go` — sandbox service network flag, ELF ld/libc copy.
- `solver/triage.go` (new) — notes helpers, deterministic artifact triage, OCR/exif/archive/strings/entropy.
- `solver/skills.go` (new) — category/attachment router and playbook loader.
- `solver/service.go` (new) — local challenge service runner/lifecycle/prompt section.
- `solver/solver_test.go` — updated timeout expectations to new limits.
- `solver/hardening_test.go` (new) — unit tests.
- `db/schema.sql` — idempotent migrations for `solver_runs.approved_scope` and `challenges.service`.
- `db/solver.go` — `ApprovedScopeEntry`, scan/update scope, recovery marks `paused`.
- `db/challenges.go` — `ChallengeService` type, service column read/write.
- `server/server.go` — config wiring/setters, resume route, recovery log wording, error mapping.
- `server/challenges.go` — resume handler and dashboard handling.
- `server/settings.go` — configurable step limit.
- `server/hardening_solver_test.go` (new) — PostgreSQL-backed integration tests.

Frontend/docs/skills:
- `web/src/lib/api.ts` — `ApprovedScopeEntry`, `resumeRun`, `ChallengeService`, challenge/run types.
- `web/app/(main)/solver/page.tsx` — paused/resume, approved scope badges, notes viewer, triage/session labels.
- `web/app/(main)/approvals/page.tsx` — requested scope column/dialog, session target details.
- `web/app/(main)/challenges/page.tsx` — optional local challenge service fields.
- `README.md`, `docs/PROGRESS.md`, `docs/SOLVER_CAPABILITIES.md` (new), `docs/hardening-report.md` (new).
- `scripts/build_skills.go` (new; ported from the now-removed `scripts/build_skills.py`), `skills/<category>.md` for web, pwn, rev, crypto, forensics, misc, ai-ml, malware, dfir, privesc, ad, osint, jail-sandbox, `skills/PROVENANCE.md`, `skills/vendor/<owner>-<repo>/` Markdown snapshots.

## Migrations

In `db/schema.sql` (idempotent, applied through `store.Migrate`):

```sql
ALTER TABLE challenges ADD COLUMN IF NOT EXISTS service jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE solver_runs ADD COLUMN IF NOT EXISTS approved_scope jsonb NOT NULL DEFAULT '[]'::jsonb;
```

No live data was hand-edited.

## New env/config variables

| Env var | Config JSON key | Default / notes |
|---|---|---|
| `FLAGSTONE_MAX_STEPS_LIMIT` | `max_steps_limit` | `64`, clamped 1–256 |
| `FLAGSTONE_MAX_TOKENS` | `max_tokens_per_run` | `120000`, env override |
| `FLAGSTONE_COMPLETION_TOKENS` | `completion_tokens` | `4000`, clamped 64–32768; at default the active profile `max_tokens` is used when >0 |
| `FLAGSTONE_RESUME_STEP_DELTA` | `resume_step_delta` | `MaxStepsLimit / 2` (32), minimum 1 |
| `FLAGSTONE_SKILLS_DIR` | `skills_dir` | `<base_dir>/skills` |

No new runtime dependency was added to `go.mod`. Python packages/tools
(`tesseract`, `zbarimg`, `exiftool`, `pwntools`, `docker`) are optional and
reported honestly when absent.

## Test results

Environment: Linux, `bwrap` + `python3` present; `docker`, `tesseract`,
`zbarimg`, `pwntools`, `npm` absent. PostgreSQL 18 binaries were used to start
a disposable database under `/tmp`, then stopped and removed after the run.

Required phase check:

```
go build ./...
go test ./logbuf ./provider ./security ./solver -count=1
ok  github.com/Eliahhango/Flagstone/logbuf   0.002s
ok  github.com/Eliahhango/Flagstone/provider 0.014s
ok  github.com/Eliahhango/Flagstone/security 0.006s
ok  github.com/Eliahhango/Flagstone/solver   0.973s
```

Full suite with disposable PostgreSQL (`FLAGSTONE_TEST_DSN` set):

```
go test ./... -count=1
ok  github.com/Eliahhango/Flagstone/logbuf   0.002s
ok  github.com/Eliahhango/Flagstone/platform 0.008s
ok  github.com/Eliahhango/Flagstone/provider 0.006s
ok  github.com/Eliahhango/Flagstone/security 0.003s
ok  github.com/Eliahhango/Flagstone/server   3.614s
ok  github.com/Eliahhango/Flagstone/solver   0.928s
```

New integration tests verified individually (with fake OpenAI server):

- `TestResumeAfterExhausted` — PASS (resume from exhausted to solved, budget 1 → 33, audit `solver.run.resume`).
- `TestSessionWithinApprovedScopeNeedsNoSecondApproval` — PASS (1 approved probe + 2 session requests = 3 hits, no second approval, scope persisted, session output recorded).
- `TestParseRetryDoesNotConsumeStepBudget` — PASS (invalid reply retried; valid `list_files` executed; `steps_used=1` for a 1-step budget; no error plan step).

New unit tests in `solver/hardening_test.go`:
`TestParsePlanTrailingGarbageRejected`, `TestRequestValidPlanParseRetry`,
`TestRequestValidPlanExhaustsRetries`, `TestNotesPersistAndPromptInjection`,
`TestNotesActions`, `TestTriageDeterministicFacts`,
`TestFlagRegexOverridesDefault`, `TestHTTPSessionScopeAndCookieJar`,
`TestTCPSessionFraming`, `TestTCPSessionLength4Framing`,
`TestRunCommandTimeoutHonored` — all pass in `go test ./solver`.

## Unverified / limitations

- **Frontend build/typecheck and visual review did not run.** `web/node_modules`
  and `npm` are absent; only a standalone Node binary exists. The UI edits
  (paused/resume, scope column/dialog, notes viewer, service form) were not
  compiled or viewed. Build the frontend in an environment with Node/npm and
  inspect the pages before release.
- **Docker service modes were not live-tested.** `docker` is not installed;
  compose/image paths return a visible error when unavailable and fail the run.
- **Local service sandbox access uses `--share-net`** so loopback ports are
  reachable; rootless bubblewrap cannot enforce loopback-only egress in that
  mode. Without a service, `--unshare-all` keeps the sandbox networkless.
  Documented in README and `docs/SOLVER_CAPABILITIES.md`.
- **OCR/exif/pwntools paths** were not exercised because `tesseract`,
  `zbarimg`, `exiftool`, and Python `pwn` are not installed; triage reports
  missing OCR tooling honestly. `unzip`/`tar`/`readelf`/`file` behaviour used
  host tools/Go fallbacks that are present.
- Skill packs were cloned into `skills/vendor/` rather than root `vendor/`
  because root `vendor/` is Go's module vendor directory and breaks builds when
  populated without `modules.txt`. Provenance records the exact commits.
- Skill playbook files are generated flat markdown capped at ~60 KB each from
  the first prioritized source files per category; full source packs remain in
  `skills/vendor/` and `skills/PROVENANCE.md` lists included sources.
