# Python-to-Go conversion report

Date: 2026-12-30
Repository: `/home/eliah/Desktop/Flagstone`

## Summary

- Repository implementation Python found: **1 file** (`scripts/build_skills.py`).
  It is now a Go command (`scripts/build_skills.go`) with tests.
- Vendored upstream skill-pack Python found: **65 files** under `skills/vendor/`.
  These were third-party snapshots, not Flagstone runtime code. They were
  removed so that no disallowed Python files remain. Playbook generation reads
  only Markdown, so the removed files are not needed; upstream commit IDs stay
  in `skills/PROVENANCE.md`.
- Python runtime references that remain are only the allowed sandbox-tool
  category (solver `run_python` / `python3` / pwntools / PIL / tesseract) and
  solver-authored workspace `.py` artifacts.
- No Go behavior changed. `go.mod` was not modified and no dependency was added.

## Step 1 inventory and classification

### Category (a) — repository implementation code (converted)

| File | Classification | Go replacement |
|---|---|---|
| `scripts/build_skills.py` | Repo build tool that converts `skills/vendor/**/*.md` into flat `skills/<category>.md` playbooks and `skills/PROVENANCE.md`. | `scripts/build_skills.go` (`go run ./scripts/build_skills.go`) plus `scripts/build_skills_test.go`. Same categories, glob order, skip list, 12,000-rune per-file truncation, 60,000-rune category cap, output format, and provenance table. |

The Python file was deleted after the Go version produced byte-identical
outputs for all 13 category playbooks (verified with `sha256sum -c`). The only
changed output is the intentional script-name reference in
`skills/PROVENANCE.md` (`build_skills.py` → `build_skills.go`).

### Removed vendored upstream Python files (not Flagstone implementation)

These 65 files were inside cloned upstream skill packs under `skills/vendor/`.
They were not called by Flagstone code, tests, or build scripts. They were
deleted to satisfy the Go-only repository scope.

`skills/vendor/ljagiello-ctf-skills/` (29):
- `ctf-pwn/scripts/fmtstr_payload_suite.py`
- `ctf-pwn/scripts/ret2libc_two_stage.py`
- `ctf-pwn/scripts/seccomp_orw_generator.py`
- `ctf-pwn/scripts/shellcraft_asm.py`
- `ctf-pwn/scripts/srop_execve.py`
- `ctf-similar-search/search.py`
- `ctf-web/scripts/async_fuzz.py`
- `evals/fixtures/crypto-broadcast/chall.py`
- `evals/fixtures/reverse-vm/checker.py`
- `evals/fixtures/rules/misc-bidi-literal-negative/gate.py`
- `evals/fixtures/rules/misc-bidi-literal-positive/gate.py`
- `evals/fixtures-src/rules/forensics-pdf-revisions/gen.py`
- `evals/fixtures-src/rules/misc-bidi-literal/gen.py`
- `evals/fixtures-src/rules/reverse-head-truncation/gen.py`
- `scripts/generate_catalog.py`
- `scripts/skill_security_auditor.py`
- `scripts/verify_crypto_examples.py`
- `tests/test_cross_references.py`
- `tests/test_crypto_snippets.py`
- `tests/test_eval_coverage.py`
- `tests/test_install_names.py`
- `tests/test_misc_snippets.py`
- `tests/test_pwn_scripts.py`
- `tests/test_reverse_r2_snippets.py`
- `tests/test_skill_body_size.py`
- `tests/test_skill_discoverability.py`
- `tests/test_skill_frontmatter.py`
- `tests/test_skill_security_auditor.py`
- `tests/test_web_requests_snippets.py`

`skills/vendor/naravid19-claude-ctf-skills/` (34):
- `.agents/skills/verify-ctf-skills/verify.py`
- `scripts/generate_catalog.py`
- `scripts/port_evals.py`
- `scripts/skill_security_auditor.py`
- `scripts/sync_upstream.py`
- `scripts/upstream_manifest.py`
- `scripts/verify_crypto_examples.py`
- `skills/ctf-crypto/scripts/padding_oracle_suite.py`
- `skills/ctf-crypto/scripts/rsa_attack_suite.py`
- `skills/ctf-pwn/scripts/fmtstr_payload_suite.py`
- `skills/ctf-pwn/scripts/ret2libc_two_stage.py`
- `skills/ctf-pwn/scripts/seccomp_orw_generator.py`
- `skills/ctf-pwn/scripts/shellcraft_asm.py`
- `skills/ctf-pwn/scripts/srop_execve.py`
- `skills/ctf-reverse/scripts/unicorn_trace_emu.py`
- `skills/ctf-similar-search/scripts/search.py`
- `skills/ctf-web/scripts/async_fuzz.py`
- `tests/test_agents.py`
- `tests/test_catalog_links.py`
- `tests/test_cross_references.py`
- `tests/test_crypto_scripts.py`
- `tests/test_crypto_snippets.py`
- `tests/test_misc_snippets.py`
- `tests/test_plugin_manifests.py`
- `tests/test_pwn_scripts.py`
- `tests/test_reverse_r2_snippets.py`
- `tests/test_reverse_scripts.py`
- `tests/test_routing_eval.py`
- `tests/test_skill_discoverability.py`
- `tests/test_skill_frontmatter.py`
- `tests/test_skill_security_auditor.py`
- `tests/test_sync_upstream.py`
- `tests/test_upstream_parity.py`
- `tests/test_web_requests_snippets.py`

`skills/vendor/not-narleeek-ctf-skills/` (1):
- `scripts/validate-skills.py`

`skills/vendor/Salman0x01-ctf-ai-agent-skills/` (1):
- `router/route.py`

### Category (b) — runtime sandbox tool references (KEEP)

- `solver/workspace.go`: `exec.LookPath("python3")` and `run_python` execute a
  solver-authored `.py` file inside the bubblewrap sandbox (no network,
  read-only system, workspace writable). Python is an allowed sandbox runtime
  dependency. Existing comments document this.
- `solver/plan.go`: prompt text lists `run_python` and sandbox tools
  (`python3`, PIL, pwntools, tesseract, zbarimg).
- `solver/engine.go`: dispatches the `run_python` action to the sandbox.
- `solver/solver_test.go`, `server/solver_test.go`: test the sandbox with
  solver-style Python scripts and `python3 solve.py` (allowed runtime behavior).

### Category (c) — solver artifacts (KEEP)

- Solver-written challenge workspace `.py` files at runtime (under
  `workspaces/`), for example `solve.py`. None were present in this checkout.
- `skills/*.md` and `skills/vendor/**/*.md` contain embedded Python code blocks
  as playbook documentation/examples, not executable repository code.

### Other references checked

- `grep -rn 'exec.Command("python' --include="*.go" .` → no matches.
- `grep -rn "subprocess" --include="*.go" .` → no matches in Go code; only
  Markdown playbook examples (`skills/malware.md`, `skills/misc.md`).
- `Makefile`: no Python references.
- No `.github/workflows` or CI configs exist in this repo.
- `README.md` / `docs/`: Python mentions are sandbox dependency documentation
  (`run_python`, `python3`, pwntools, PIL, tesseract); no implementation-script
  references remain except the updated `build_skills.go` references.

## Files changed

- Added `scripts/build_skills.go`, `scripts/build_skills_test.go`.
- Deleted `scripts/build_skills.py`.
- Deleted 65 vendored `.py` files under `skills/vendor/`.
- Regenerated `skills/PROVENANCE.md` (script-name line only).
- Updated `docs/SOLVER_CAPABILITIES.md` and `docs/hardening-report.md` to
  reference `scripts/build_skills.go`.
- Added this report `docs/python-to-go-report.md`.

## Behaviour deviations

None. Ported generator behavior matches the Python implementation:

- Same 13 categories and pattern order.
- Same skipped filenames (`README.md`, `CHANGELOG.md`, `LICENSE.md`,
  `tools-mcp.md`) and duplicate-source deduplication.
- Same Unicode rune-based 12,000 truncation and 60,000 category cap.
- Same Markdown headers, source headers, omission/truncation notes, stdout
  lines, and provenance table format.
- Verified all 13 generated playbooks have identical SHA-256 hashes before and
  after the port. `skills/PROVENANCE.md` differs only by the intended script
  name change from `.py` to `.go`.

## Tests before / after

Before conversion (from the hardening pass, with `bwrap`/`python3` present):
- `go build ./...` — passed.
- `go test ./logbuf ./provider ./security ./solver -count=1` — passed.
- Full `go test ./... -count=1` with a disposable PostgreSQL database — passed.

After conversion:
- `go build ./...` — passed.
- `go vet ./...` — passed (no output).
- `go test ./scripts -count=1` — `ok github.com/Eliahhango/Flagstone/scripts 0.011s`.
- `go test ./logbuf ./provider ./security ./solver ./scripts -count=1`:
  - `logbuf` ok
  - `provider` ok
  - `security` ok
  - `solver` ok
  - `scripts` ok
- Full suite against a disposable PostgreSQL 18 database (`FLAGSTONE_TEST_DSN`
  set, `/tmp` database removed after the run):
  - `logbuf`, `platform`, `provider`, `scripts`, `security`, `server`, `solver`
    all ok (`server` ~3.6s, `solver` ~0.9s).
- `go run ./scripts/build_skills.go` — regenerated all playbooks; category
  SHA-256 checks matched the pre-port outputs.

## Final inventory

Command:

```bash
find . -name "*.py" -not -path "./workspaces/*" -not -path "./vendor/*" -not -path "./node_modules/*" | sort
```

Result: **0 files**. `git ls-files '*.py'` is also empty.

Only allowed references remain: sandbox `python3`/`run_python` code and tests,
solver workspace `.py` artifacts at runtime, and embedded Python examples in
Markdown playbooks/documentation.
