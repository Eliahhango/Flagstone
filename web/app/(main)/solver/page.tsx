"use client";

import * as React from "react";
import Link from "next/link";

import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  FileCode2,
  FileText,
  Flag,
  Play,
  RefreshCw,
  Square,
  Terminal,
} from "lucide-react";

import { PageHeader } from "@/components/shared/page-header";
import { EmptyState, ErrorAlert, TableSkeleton } from "@/components/shared/states";
import { StatusBadge } from "@/components/shared/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useAsyncData } from "@/hooks/use-async-data";
import { api, notifyRefresh, type RunDetail } from "@/lib/api";
import { fmtTime } from "@/lib/utils";

const ACTIVE_STATUSES = new Set(["queued", "running", "awaiting_approval"]);
const RESUMABLE_STATUSES = new Set(["paused", "failed", "exhausted", "cancelled"]);

function isActive(status?: string) {
  return !!status && ACTIVE_STATUSES.has(status);
}

function isResumable(status?: string) {
  return !!status && RESUMABLE_STATUSES.has(status);
}

const STEP_LABELS: Record<string, string> = {
  plan: "model plan",
  list_files: "list files",
  read_file: "read file",
  write_file: "write file",
  search_files: "search files",
  run_python: "python sandbox",
  run_command: "shell sandbox",
  http_probe: "HTTP probe",
  tcp_probe: "TCP probe",
  http_session: "HTTP session",
  tcp_session: "TCP session",
  add_note: "add note",
  read_notes: "read notes",
  read_playbook: "read playbook",
  triage: "artifact triage",
  approval: "approval",
  submit: "submit",
};

function stepKindLabel(kind: string) {
  return STEP_LABELS[kind] ?? kind.replaceAll("_", " ");
}

export default function SolverPage() {
  const { data: runsData, loading: runsLoading, error: runsError, reload: reloadRuns } = useAsyncData(
    () => api.listRuns({ limit: 200 }),
    [],
  );

  const [selectedRunId, setSelectedRunId] = React.useState<number | null>(null);
  const [challengeFilter, setChallengeFilter] = React.useState<number | null>(null);
  const [detail, setDetail] = React.useState<RunDetail | null>(null);
  const [detailLoading, setDetailLoading] = React.useState(false);
  const [detailError, setDetailError] = React.useState("");
  const [cancelBusy, setCancelBusy] = React.useState(false);
  const [cancelError, setCancelError] = React.useState("");
  const [resumeBusy, setResumeBusy] = React.useState(false);
  const [resumeError, setResumeError] = React.useState("");
  const [notesText, setNotesText] = React.useState("");
  const [notesError, setNotesError] = React.useState("");
  const [sessionText, setSessionText] = React.useState("");
  const [sessionError, setSessionError] = React.useState("");

  const [previewPath, setPreviewPath] = React.useState("");
  const [previewContent, setPreviewContent] = React.useState("");
  const [previewError, setPreviewError] = React.useState("");
  const [previewOpen, setPreviewOpen] = React.useState(false);

  const allRuns = runsData?.runs ?? [];
  const runs = React.useMemo(
    () => (challengeFilter ? allRuns.filter((r) => r.challenge_id === challengeFilter) : allRuns),
    [allRuns, challengeFilter],
  );

  // Read deep-link params (?run= or ?challenge=) from the static page URL.
  React.useEffect(() => {
    if (typeof window === "undefined") return;
    const params = new URLSearchParams(window.location.search);
    const rawRun = params.get("run");
    if (rawRun) {
      const n = Number(rawRun);
      if (Number.isInteger(n) && n > 0) setSelectedRunId(n);
    }
    const rawCh = params.get("challenge");
    if (rawCh) {
      const n = Number(rawCh);
      if (Number.isInteger(n) && n > 0) setChallengeFilter(n);
    }
  }, []);

  React.useEffect(() => {
    if (selectedRunId === null && runs.length > 0) {
      setSelectedRunId(runs[0].id);
    }
  }, [runs, selectedRunId]);

  React.useEffect(() => {
    if (selectedRunId === null) {
      setDetail(null);
      return;
    }
    let alive = true;
    setDetailLoading(true);
    setDetailError("");
    setCancelError("");
    setResumeError("");
    api
      .getRun(selectedRunId)
      .then((d) => {
        if (alive) setDetail(d);
      })
      .catch((err) => {
        if (alive) setDetailError(err instanceof Error ? err.message : "Failed to load solver run.");
      })
      .finally(() => {
        if (alive) setDetailLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [selectedRunId]);

  // Notes viewer: load notes.md when the workspace has one.
  React.useEffect(() => {
    if (!selectedRunId || !detail || detail.run.id !== selectedRunId) return;
    if (!detail.files.includes("notes.md")) {
      setNotesText("");
      setNotesError("");
      return;
    }
    let alive = true;
    api
      .readRunFile(selectedRunId, "notes.md")
      .then((text) => {
        if (alive) {
          setNotesText(text);
          setNotesError("");
        }
      })
      .catch((err) => {
        if (alive) setNotesError(err instanceof Error ? err.message : "Could not load notes.md.");
      });
    return () => {
      alive = false;
    };
  }, [selectedRunId, detail]);

  // Session cookie viewer: load the persisted per-origin cookie jar when present.
  React.useEffect(() => {
    if (!selectedRunId || !detail || detail.run.id !== selectedRunId) return;
    const sessionRel = ".flagstone/session.json";
    if (!detail.files.includes(sessionRel)) {
      setSessionText("");
      setSessionError("");
      return;
    }
    let alive = true;
    api
      .readRunFile(selectedRunId, sessionRel)
      .then((text) => {
        if (alive) {
          setSessionText(text);
          setSessionError("");
        }
      })
      .catch((err) => {
        if (alive) setSessionError(err instanceof Error ? err.message : "Could not load .flagstone/session.json.");
      });
    return () => {
      alive = false;
    };
  }, [selectedRunId, detail]);

  const sessionHosts = React.useMemo(() => {
    if (!sessionText.trim()) return [];
    try {
      const parsed = JSON.parse(sessionText) as { hosts?: Record<string, unknown> };
      const hosts = parsed.hosts && typeof parsed.hosts === "object" ? parsed.hosts : {};
      return Object.entries(hosts).map(([host, value]) => ({
        host,
        cookies: Array.isArray(value) ? (value as Record<string, unknown>[]) : [],
      }));
    } catch {
      return null;
    }
  }, [sessionText]);

  // Live polling only while the selected run is active.
  const selectedStatus = detail?.run.status;
  React.useEffect(() => {
    if (!selectedRunId || !isActive(selectedStatus)) return;
    const timer = window.setInterval(async () => {
      try {
        const d = await api.getRun(selectedRunId);
        setDetail(d);
        if (!isActive(d.run.status)) {
          notifyRefresh();
          void reloadRuns(true);
        }
      } catch {
        // Transient poll failure: keep showing the last persisted state.
      }
    }, 1500);
    return () => window.clearInterval(timer);
  }, [selectedRunId, selectedStatus, reloadRuns]);

  function selectRun(id: number) {
    setSelectedRunId(id);
    setDetail(null);
    if (typeof window !== "undefined") {
      const url = new URL(window.location.href);
      url.searchParams.set("run", String(id));
      url.searchParams.delete("challenge");
      setChallengeFilter(null);
      window.history.replaceState(null, "", url.toString());
    }
  }

  async function refreshSelected() {
    if (!selectedRunId) return;
    setDetailError("");
    try {
      const d = await api.getRun(selectedRunId);
      setDetail(d);
      await reloadRuns(true);
    } catch (err) {
      setDetailError(err instanceof Error ? err.message : "Failed to refresh run.");
    }
  }

  async function cancelRun() {
    if (!selectedRunId) return;
    if (!window.confirm("Cancel this solver run? The active model call or tool step will stop.")) return;
    setCancelBusy(true);
    setCancelError("");
    try {
      await api.cancelRun(selectedRunId);
      notifyRefresh();
      await refreshSelected();
    } catch (err) {
      setCancelError(err instanceof Error ? err.message : "Cancel failed.");
    } finally {
      setCancelBusy(false);
    }
  }

  async function resumeRun() {
    if (!selectedRunId) return;
    setResumeBusy(true);
    setResumeError("");
    try {
      await api.resumeRun(selectedRunId);
      notifyRefresh();
      await refreshSelected();
    } catch (err) {
      setResumeError(err instanceof Error ? err.message : "Resume failed.");
    } finally {
      setResumeBusy(false);
    }
  }

  async function previewFile(path: string) {
    if (!detail) return;
    setPreviewPath(path);
    setPreviewContent("");
    setPreviewError("");
    setPreviewOpen(true);
    try {
      const content = await api.readRunFile(detail.run.id, path);
      setPreviewContent(content);
    } catch (err) {
      setPreviewError(err instanceof Error ? err.message : "Could not read file.");
    }
  }

  const run = detail?.run;
  const steps = detail?.steps ?? [];
  const files = detail?.files ?? [];
  const challenge = detail?.challenge;

  return (
    <div className="space-y-4">
      <PageHeader
        title="Solver runs"
        description="Live persisted run state, bounded model plans, real tool output, approval pauses, verified flags, and generated PoCs/writeups."
        actions={
          <>
            <Button size="sm" asChild>
              <Link href="/challenges">
                <Flag /> Challenges
              </Link>
            </Button>
            <Button size="sm" variant="outline" onClick={() => reloadRuns()} disabled={runsLoading}>
              <RefreshCw className={runsLoading && runsData ? "animate-spin" : ""} /> Refresh
            </Button>
          </>
        }
      />

      {runsError ? <ErrorAlert message={runsError} onRetry={() => reloadRuns()} /> : null}

      {!runsData && runsLoading ? (
        <TableSkeleton rows={6} />
      ) : allRuns.length === 0 ? (
        <EmptyState
          icon={<Terminal className="size-5" />}
          title="No solver runs yet"
          description="Open a challenge and start the autonomous solver. Each run records every model decision and real tool result, and stops within its step budget."
          action={
            <Button size="sm" asChild>
              <Link href="/challenges">
                <Flag /> Go to challenges
              </Link>
            </Button>
          }
        />
      ) : (
        <div className="grid gap-4 lg:grid-cols-12">
          <Card className="lg:col-span-4">
            <CardHeader>
              <div className="flex items-start justify-between gap-2">
                <div className="space-y-1">
                  <CardTitle className="text-base">Run history</CardTitle>
                  <CardDescription>
                    {runs.length} run{runs.length === 1 ? "" : "s"}
                    {challengeFilter ? ` for challenge #${challengeFilter}` : " total"}
                  </CardDescription>
                </div>
                {challengeFilter ? (
                  <Button
                    size="xs"
                    variant="outline"
                    onClick={() => {
                      setChallengeFilter(null);
                      if (typeof window !== "undefined") {
                        const url = new URL(window.location.href);
                        url.searchParams.delete("challenge");
                        window.history.replaceState(null, "", url.toString());
                      }
                    }}
                  >
                    Show all
                  </Button>
                ) : null}
              </div>
            </CardHeader>
            <CardContent>
              {runs.length === 0 ? (
                <div className="rounded-lg border border-dashed px-3 py-6 text-center">
                  <p className="text-muted-foreground text-sm">No runs for this challenge filter.</p>
                  <Button
                    size="xs"
                    variant="outline"
                    className="mt-2"
                    onClick={() => setChallengeFilter(null)}
                  >
                    Show all runs
                  </Button>
                </div>
              ) : (
                <div className="space-y-2">
                  {runs.map((r) => {
                    const active = r.id === selectedRunId;
                    return (
                      <button
                        key={r.id}
                        type="button"
                        onClick={() => selectRun(r.id)}
                        className={`w-full rounded-lg border px-3 py-2.5 text-left transition-colors ${
                          active ? "border-primary bg-primary/5" : "hover:border-primary/40"
                        }`}
                      >
                        <div className="flex items-start justify-between gap-2">
                          <div className="min-w-0">
                            <p className="truncate font-medium text-sm">{r.challenge_title || `Challenge #${r.challenge_id}`}</p>
                            <p className="font-mono text-muted-foreground text-xs">
                              Run #{r.id} · {r.challenge_category || "misc"}
                            </p>
                          </div>
                          <StatusBadge value={r.status} />
                        </div>
                        <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-muted-foreground text-[11px]">
                          <span className="tabular-nums">
                            {r.steps_used}/{r.max_steps} steps
                          </span>
                          <span>·</span>
                          <span className="tabular-nums">{r.total_tokens} tokens</span>
                          {r.flag_verified ? (
                            <>
                              <span>·</span>
                              <span className="text-emerald-600 dark:text-emerald-400">verified</span>
                            </>
                          ) : null}
                        </div>
                        <p className="mt-1 text-muted-foreground text-[11px]">{fmtTime(r.updated_at)}</p>
                      </button>
                    );
                  })}
                </div>
              )}
            </CardContent>
          </Card>

          <div className="space-y-4 lg:col-span-8">
            {detailError ? <ErrorAlert message={detailError} onRetry={() => refreshSelected()} /> : null}
            {cancelError ? <ErrorAlert message={cancelError} /> : null}
            {resumeError ? <ErrorAlert message={resumeError} /> : null}
            {detailLoading && !detail ? (
              <TableSkeleton rows={8} />
            ) : run ? (
              <>
                <Card>
                  <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0 space-y-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <CardTitle className="text-lg">
                          Run #{run.id} · {run.challenge_title || `Challenge #${run.challenge_id}`}
                        </CardTitle>
                        <StatusBadge value={run.status} />
                        {isActive(run.status) ? (
                          <Badge variant="outline" className="gap-1 text-[10px]">
                            <Activity className="size-3 animate-pulse" /> live
                          </Badge>
                        ) : null}
                      </div>
                      <CardDescription>
                        {run.challenge_category || "misc"} · {run.model || "model not recorded"}
                        {run.profile_name ? ` · ${run.profile_name}` : ""} · started {fmtTime(run.started_at || run.created_at)}
                        {run.finished_at ? ` · finished ${fmtTime(run.finished_at)}` : ""}
                      </CardDescription>
                    </div>
                    <div className="flex flex-wrap gap-2">
                      <Button size="sm" variant="outline" onClick={() => refreshSelected()}>
                        <RefreshCw /> Refresh
                      </Button>
                      {isActive(run.status) ? (
                        <Button size="sm" variant="destructive" onClick={cancelRun} disabled={cancelBusy}>
                          <Square /> {cancelBusy ? "Cancelling…" : "Cancel run"}
                        </Button>
                      ) : null}
                      {isResumable(run.status) ? (
                        <Button size="sm" variant="outline" onClick={resumeRun} disabled={resumeBusy}>
                          <Play /> {resumeBusy ? "Resuming…" : "Resume run"}
                        </Button>
                      ) : null}
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-4">
                    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                      <div className="rounded-lg border px-3 py-2">
                        <p className="text-muted-foreground text-xs">Steps</p>
                        <p className="font-medium text-sm tabular-nums">
                          {run.steps_used}/{run.max_steps}
                        </p>
                      </div>
                      <div className="rounded-lg border px-3 py-2">
                        <p className="text-muted-foreground text-xs">Tokens</p>
                        <p className="font-medium text-sm tabular-nums">{run.total_tokens}</p>
                      </div>
                      <div className="rounded-lg border px-3 py-2">
                        <p className="text-muted-foreground text-xs">Flag</p>
                        <p className="font-mono text-xs break-all">{run.flag_candidate || "—"}</p>
                      </div>
                      <div className="rounded-lg border px-3 py-2">
                        <p className="text-muted-foreground text-xs">Verification</p>
                        <p className="text-sm">
                          {run.flag_verified ? (
                            <span className="inline-flex items-center gap-1 text-emerald-600 dark:text-emerald-400">
                              <CheckCircle2 className="size-3.5" /> verified
                            </span>
                          ) : run.flag_candidate ? (
                            <span className="inline-flex items-center gap-1 text-amber-600 dark:text-amber-400">
                              <AlertTriangle className="size-3.5" /> needs verification
                            </span>
                          ) : (
                            <span className="text-muted-foreground">not submitted</span>
                          )}
                        </p>
                      </div>
                    </div>

                    {run.approved_scope && run.approved_scope.length > 0 ? (
                      <div>
                        <p className="text-muted-foreground mb-1 font-medium text-xs uppercase tracking-wide">
                          Approved network scope
                        </p>
                        <div className="flex flex-wrap gap-1.5">
                          {run.approved_scope.map((s) => (
                            <Badge key={`${s.protocol}://${s.host}:${s.port}`} variant="outline" className="font-mono text-[10px]">
                              {s.protocol}://{s.host}:{s.port}
                            </Badge>
                          ))}
                        </div>
                      </div>
                    ) : null}

                    {run.instructions ? (
                      <div>
                        <p className="text-muted-foreground mb-1 font-medium text-xs uppercase tracking-wide">
                          Operator instructions
                        </p>
                        <div className="whitespace-pre-wrap rounded-lg border bg-muted/30 p-3 text-sm">
                          {run.instructions}
                        </div>
                      </div>
                    ) : null}

                    {run.summary ? (
                      <Alert>
                        <CheckCircle2 />
                        <AlertTitle>Run summary</AlertTitle>
                        <AlertDescription>{run.summary}</AlertDescription>
                      </Alert>
                    ) : null}

                    {run.status === "awaiting_approval" ? (
                      <Alert className="border-amber-500/40 bg-amber-500/5">
                        <AlertTriangle />
                        <AlertTitle>Waiting for human approval</AlertTitle>
                        <AlertDescription className="space-y-2">
                          <p>
                            The solver requested a network action
                            {run.approval_id ? ` (approval #${run.approval_id})` : ""}. Targets outside the approved scope
                            wait for a human decision.
                          </p>
                          <Button size="xs" variant="outline" asChild>
                            <Link href="/approvals">Review pending approvals</Link>
                          </Button>
                        </AlertDescription>
                      </Alert>
                    ) : null}

                    {run.error ? (
                      <Alert variant="destructive">
                        <AlertTriangle />
                        <AlertTitle>Run did not complete</AlertTitle>
                        <AlertDescription>{run.error}</AlertDescription>
                      </Alert>
                    ) : null}

                    {run.writeup_path ? (
                      <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/30 px-3 py-2">
                        <FileText className="size-4 text-muted-foreground" />
                        <span className="text-sm">
                          Proof artifact saved: <code className="font-mono text-xs">{run.writeup_path}</code>
                        </span>
                        <Button size="xs" variant="outline" onClick={() => previewFile(run.writeup_path)}>
                          View writeup
                        </Button>
                        <Button size="xs" variant="outline" asChild>
                          <Link href={`/challenges/?id=${run.challenge_id}`}>
                            Open challenge{challenge ? `: ${challenge.title}` : ""}
                          </Link>
                        </Button>
                      </div>
                    ) : null}
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle className="text-base">Agent notes</CardTitle>
                    <CardDescription>Durable notes persisted in workspace notes.md and injected (last ~4KB) into every prompt.</CardDescription>
                  </CardHeader>
                  <CardContent>
                    {notesError ? (
                      <ErrorAlert message={notesError} />
                    ) : notesText ? (
                      <pre className="max-h-72 overflow-auto whitespace-pre-wrap rounded-md bg-muted/40 p-2 font-mono text-xs">
                        {notesText}
                      </pre>
                    ) : (
                      <p className="text-muted-foreground text-sm">No notes recorded yet.</p>
                    )}
                  </CardContent>
                </Card>

                {files.includes(".flagstone/session.json") ? (
                  <Card>
                    <CardHeader>
                      <CardTitle className="text-base">Session cookies</CardTitle>
                      <CardDescription>
                        Persisted per-origin cookie jar from .flagstone/session.json, reloaded by later http_session
                        actions in this run.
                      </CardDescription>
                    </CardHeader>
                    <CardContent>
                      {sessionError ? (
                        <ErrorAlert message={sessionError} />
                      ) : sessionHosts === null ? (
                        <p className="text-muted-foreground text-sm">Session file is not valid JSON.</p>
                      ) : sessionHosts.length === 0 ? (
                        <p className="text-muted-foreground text-sm">No persisted cookies for this run yet.</p>
                      ) : (
                        <div className="space-y-3">
                          {sessionHosts.map((entry) => (
                            <div key={entry.host} className="rounded-lg border px-3 py-2">
                              <p className="font-mono text-xs font-medium">{entry.host}</p>
                              {entry.cookies.length === 0 ? (
                                <p className="text-muted-foreground mt-1 text-xs">No cookies.</p>
                              ) : (
                                <div className="mt-1.5 space-y-1">
                                  {entry.cookies.map((c, idx) => (
                                    <div key={`${entry.host}-${String(c.name)}-${idx}`} className="flex flex-wrap items-center gap-1.5 text-xs">
                                      <Badge variant="outline" className="font-mono text-[10px]">
                                        {String(c.name ?? "")}
                                      </Badge>
                                      <span className="break-all font-mono text-muted-foreground">
                                        {String(c.value ?? "")}
                                      </span>
                                      {c.path ? <span className="text-[10px] text-muted-foreground">path={String(c.path)}</span> : null}
                                      {c.expires ? (
                                        <span className="text-[10px] text-muted-foreground">expires={String(c.expires)}</span>
                                      ) : null}
                                    </div>
                                  ))}
                                </div>
                              )}
                            </div>
                          ))}
                        </div>
                      )}
                    </CardContent>
                  </Card>
                ) : null}

                <Card>
                  <CardHeader>
                    <CardTitle className="text-base">Workspace files</CardTitle>
                    <CardDescription>
                      Real files in this challenge workspace after the solver's tool actions.
                    </CardDescription>
                  </CardHeader>
                  <CardContent>
                    {files.length === 0 ? (
                      <p className="text-muted-foreground text-sm">No files in the workspace yet.</p>
                    ) : (
                      <div className="space-y-2">
                        {files.map((f) => (
                          <div key={f} className="flex items-center justify-between gap-3 rounded-lg border px-3 py-2">
                            <span className="flex min-w-0 items-center gap-2 font-mono text-xs">
                              {f.endsWith(".py") ? (
                                <FileCode2 className="size-3.5 shrink-0 text-muted-foreground" />
                              ) : (
                                <FileText className="size-3.5 shrink-0 text-muted-foreground" />
                              )}
                              <span className="truncate">{f}</span>
                            </span>
                            <div className="flex shrink-0 items-center gap-1.5">
                              {f.endsWith(".py") ? (
                                <Badge variant="outline" className="text-[10px]">
                                  PoC
                                </Badge>
                              ) : null}
                              {f === "writeup.md" ? (
                                <Badge variant="outline" className="text-[10px]">
                                  writeup
                                </Badge>
                              ) : null}
                              <Button size="xs" variant="outline" onClick={() => previewFile(f)}>
                                View
                              </Button>
                            </div>
                          </div>
                        ))}
                      </div>
                    )}
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle className="text-base">Step transcript</CardTitle>
                    <CardDescription>
                      Every model plan and real tool execution, persisted in order. Times and token counts come from
                      the actual run.
                    </CardDescription>
                  </CardHeader>
                  <CardContent>
                    {steps.length === 0 ? (
                      <p className="text-muted-foreground text-sm">
                        {isActive(run.status) ? "Waiting for the first step…" : "No steps were recorded."}
                      </p>
                    ) : (
                      <div className="space-y-3">
                        {steps.map((st) => (
                          <div key={st.id} className="rounded-xl border p-3">
                            <div className="flex flex-wrap items-center justify-between gap-2">
                              <div className="flex flex-wrap items-center gap-2">
                                <Badge variant="outline" className="font-mono text-[10px]">
                                  step {st.step_number}
                                </Badge>
                                <Badge variant={st.kind === "plan" ? "secondary" : "outline"} className="text-[10px]">
                                  {stepKindLabel(st.kind)}
                                </Badge>
                                {st.action && st.kind !== "plan" ? (
                                  <span className="font-mono text-xs">{st.action}</span>
                                ) : null}
                                {st.error ? (
                                  <Badge variant="destructive" className="text-[10px]">
                                    error
                                  </Badge>
                                ) : null}
                              </div>
                              <span className="text-muted-foreground text-[11px] tabular-nums">
                                {fmtTime(st.created_at)}
                                {st.duration_ms > 0 ? ` · ${st.duration_ms} ms` : ""}
                                {st.tokens > 0 ? ` · ${st.tokens} tokens` : ""}
                              </span>
                            </div>
                            {st.thought ? (
                              <p className="mt-2 whitespace-pre-wrap text-muted-foreground text-sm">{st.thought}</p>
                            ) : null}
                            {st.kind === "plan" && st.action ? (
                              <p className="mt-1 font-mono text-xs">
                                chosen action: <span className="font-semibold">{st.action}</span>
                                {st.input ? ` · ${st.input}` : ""}
                              </p>
                            ) : null}
                            {st.kind !== "plan" && st.input ? (
                              <div className="mt-2">
                                <p className="text-muted-foreground mb-0.5 text-[11px] font-medium uppercase tracking-wide">
                                  input
                                </p>
                                <pre className="max-h-40 overflow-auto whitespace-pre-wrap rounded-md bg-muted/40 p-2 font-mono text-xs">
                                  {st.input}
                                </pre>
                              </div>
                            ) : null}
                            {st.output ? (
                              <div className="mt-2">
                                <p className="text-muted-foreground mb-0.5 text-[11px] font-medium uppercase tracking-wide">
                                  output
                                </p>
                                <pre className="max-h-72 overflow-auto whitespace-pre-wrap rounded-md bg-muted/40 p-2 font-mono text-xs">
                                  {st.output}
                                </pre>
                              </div>
                            ) : null}
                            {st.error ? (
                              <p className="mt-2 text-destructive text-xs">Error: {st.error}</p>
                            ) : null}
                          </div>
                        ))}
                      </div>
                    )}
                  </CardContent>
                </Card>
              </>
            ) : !detailLoading ? (
              <EmptyState
                icon={<Play className="size-5" />}
                title="Select a run"
                description="Choose a persisted solver run from the list to inspect its live steps and artifacts."
              />
            ) : null}
          </div>
        </div>
      )}

      <Dialog open={previewOpen} onOpenChange={setPreviewOpen}>
        <DialogContent className="sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle className="break-all font-mono text-sm">{previewPath}</DialogTitle>
            <DialogDescription>Read directly from this run's confined challenge workspace.</DialogDescription>
          </DialogHeader>
          {previewError ? (
            <ErrorAlert message={previewError} />
          ) : (
            <pre className="max-h-[60vh] overflow-auto whitespace-pre-wrap rounded-lg border bg-muted/40 p-3 font-mono text-xs">
              {previewContent || "Loading…"}
            </pre>
          )}
          <DialogFooter>
            {run ? (
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  api
                    .readRunFile(run.id, previewPath)
                    .then((text) => {
                      const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
                      const a = document.createElement("a");
                      a.href = url;
                      a.download = previewPath.split("/").pop() || "file.txt";
                      a.click();
                      URL.revokeObjectURL(url);
                    })
                    .catch(() => undefined);
                }}
              >
                Download
              </Button>
            ) : null}
            <Button size="sm" onClick={() => setPreviewOpen(false)}>
              Close
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
