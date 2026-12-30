"use client";

import * as React from "react";
import Link from "next/link";

import {
  ArrowRight,
  CheckCircle2,
  FileText,
  Flag,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Trash2,
  Upload,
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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useAsyncData } from "@/hooks/use-async-data";
import { api, notifyRefresh, type Attachment, type Challenge, type ChallengeDetail } from "@/lib/api";
import { fmtTime } from "@/lib/utils";

const DIFFICULTIES = ["easy", "medium", "hard", "insane"];

function readFileBase64(file: File): Promise<Attachment> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new Error(`Could not read ${file.name}`));
    reader.onload = () => {
      const result = String(reader.result ?? "");
      const idx = result.indexOf(",");
      const content = idx >= 0 ? result.slice(idx + 1) : result;
      resolve({ path: file.name, content, encoding: "base64" });
    };
    reader.readAsDataURL(file);
  });
}

interface ChallengeForm {
  title: string;
  category: string;
  difficulty: string;
  description: string;
  expected_flag: string;
  clear_expected_flag: boolean;
  flag_regex: string;
  service_type: string;
  service_compose_file: string;
  service_image: string;
  service_command: string;
  service_ports: string;
}

const EMPTY_FORM: ChallengeForm = {
  title: "",
  category: "misc",
  difficulty: "easy",
  description: "",
  expected_flag: "",
  clear_expected_flag: false,
  flag_regex: "",
  service_type: "",
  service_compose_file: "",
  service_image: "",
  service_command: "",
  service_ports: "",
};

function buildServiceInput(form: ChallengeForm) {
  const type = form.service_type.trim().toLowerCase();
  if (!type) return { type: "" };
  const ports = form.service_ports
    .split(/[,\s]+/)
    .map((v) => Number(v))
    .filter((n) => Number.isInteger(n) && n > 0);
  return {
    type,
    compose_file: type === "compose" ? form.service_compose_file.trim() : undefined,
    image: type === "image" ? form.service_image.trim() : undefined,
    command: type === "command" ? form.service_command.trim() : undefined,
    ports,
  };
}

export default function ChallengesPage() {
  const { data: listData, loading, error, reload } = useAsyncData(() => api.listChallenges());

  const [selectedId, setSelectedId] = React.useState<number | null>(null);
  const [detail, setDetail] = React.useState<ChallengeDetail | null>(null);
  const [detailLoading, setDetailLoading] = React.useState(false);
  const [detailError, setDetailError] = React.useState("");

  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<Challenge | null>(null);
  const [form, setForm] = React.useState<ChallengeForm>(EMPTY_FORM);
  const [pendingFiles, setPendingFiles] = React.useState<Attachment[]>([]);
  const [formError, setFormError] = React.useState("");
  const [saving, setSaving] = React.useState(false);

  const [runSteps, setRunSteps] = React.useState("10");
  const [runInstructions, setRunInstructions] = React.useState("");
  const [runBusy, setRunBusy] = React.useState(false);
  const [runError, setRunError] = React.useState("");

  const [fileBusy, setFileBusy] = React.useState(false);
  const [fileError, setFileError] = React.useState("");
  const [previewPath, setPreviewPath] = React.useState("");
  const [previewContent, setPreviewContent] = React.useState("");
  const [previewError, setPreviewError] = React.useState("");
  const [previewOpen, setPreviewOpen] = React.useState(false);

  const challenges = listData?.challenges ?? [];

  React.useEffect(() => {
    if (typeof window === "undefined") return;
    const params = new URLSearchParams(window.location.search);
    const raw = params.get("id");
    if (raw) {
      const n = Number(raw);
      if (Number.isInteger(n) && n > 0) setSelectedId(n);
    }
  }, []);

  React.useEffect(() => {
    if (selectedId === null && challenges.length > 0) {
      setSelectedId(challenges[0].id);
    }
  }, [challenges, selectedId]);

  React.useEffect(() => {
    if (selectedId === null) {
      setDetail(null);
      return;
    }
    let alive = true;
    setDetailLoading(true);
    setDetailError("");
    api
      .getChallenge(selectedId)
      .then((d) => {
        if (!alive) return;
        setDetail(d);
        setRunError("");
      })
      .catch((err) => {
        if (alive) setDetailError(err instanceof Error ? err.message : "Failed to load challenge.");
      })
      .finally(() => {
        if (alive) setDetailLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [selectedId]);

  function selectChallenge(id: number) {
    setSelectedId(id);
    if (typeof window !== "undefined") {
      const url = new URL(window.location.href);
      url.searchParams.set("id", String(id));
      window.history.replaceState(null, "", url.toString());
    }
  }

  async function reloadDetail() {
    if (selectedId === null) return;
    setDetailError("");
    try {
      const d = await api.getChallenge(selectedId);
      setDetail(d);
    } catch (err) {
      setDetailError(err instanceof Error ? err.message : "Failed to load challenge.");
    }
  }

  function openCreate() {
    setEditing(null);
    setForm(EMPTY_FORM);
    setPendingFiles([]);
    setFormError("");
    setDialogOpen(true);
  }

  function openEdit(ch: Challenge) {
    setEditing(ch);
    setForm({
      title: ch.title,
      category: ch.category,
      difficulty: ch.difficulty,
      description: ch.description,
      expected_flag: "",
      clear_expected_flag: false,
      flag_regex: ch.flag_regex,
      service_type: ch.service?.type ?? "",
      service_compose_file: ch.service?.compose_file ?? "",
      service_image: ch.service?.image ?? "",
      service_command: ch.service?.command ?? "",
      service_ports: (ch.service?.ports ?? []).join(", "),
    });
    setPendingFiles([]);
    setFormError("");
    setDialogOpen(true);
  }

  async function onPickFiles(e: React.ChangeEvent<HTMLInputElement>) {
    const files = Array.from(e.target.files ?? []);
    e.target.value = "";
    if (files.length === 0) return;
    setFormError("");
    try {
      const atts = await Promise.all(files.map(readFileBase64));
      for (const att of atts) {
        if (att.content.length > 11_000_000) {
          throw new Error(`${att.path} is larger than 8 MB after encoding`);
        }
      }
      setPendingFiles((prev) => [...prev, ...atts]);
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "Could not read selected files.");
    }
  }

  async function submitForm(e: React.FormEvent) {
    e.preventDefault();
    setSaving(true);
    setFormError("");
    try {
      if (editing) {
        await api.updateChallenge(editing.id, {
          title: form.title,
          category: form.category,
          difficulty: form.difficulty,
          description: form.description,
          expected_flag: form.expected_flag,
          clear_expected_flag: form.clear_expected_flag,
          flag_regex: form.flag_regex,
          service: buildServiceInput(form),
        });
      } else {
        const res = await api.createChallenge({
          title: form.title,
          category: form.category,
          difficulty: form.difficulty,
          description: form.description,
          expected_flag: form.expected_flag,
          flag_regex: form.flag_regex,
          files: pendingFiles,
          service: buildServiceInput(form),
        });
        selectChallenge(res.challenge.id);
      }
      notifyRefresh();
      await reload(true);
      setDialogOpen(false);
      await reloadDetail();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "Save failed.");
    } finally {
      setSaving(false);
    }
  }

  async function uploadMoreFiles(e: React.ChangeEvent<HTMLInputElement>) {
    if (!detail) return;
    const files = Array.from(e.target.files ?? []);
    e.target.value = "";
    if (files.length === 0) return;
    setFileBusy(true);
    setFileError("");
    try {
      const atts = await Promise.all(files.map(readFileBase64));
      for (const att of atts) {
        await api.addChallengeFile(detail.challenge.id, att);
      }
      notifyRefresh();
      await reload(true);
      await reloadDetail();
    } catch (err) {
      setFileError(err instanceof Error ? err.message : "Upload failed.");
    } finally {
      setFileBusy(false);
    }
  }

  async function deleteChallenge(ch: Challenge) {
    if (!window.confirm(`Delete challenge "${ch.title}" and its workspace? This cannot be undone.`)) return;
    try {
      await api.deleteChallenge(ch.id);
      notifyRefresh();
      setSelectedId(null);
      setDetail(null);
      await reload(true);
    } catch (err) {
      setDetailError(err instanceof Error ? err.message : "Delete failed.");
    }
  }

  async function previewFile(path: string) {
    if (!detail) return;
    setPreviewPath(path);
    setPreviewContent("");
    setPreviewError("");
    setPreviewOpen(true);
    try {
      const content = await api.readChallengeFile(detail.challenge.id, path);
      setPreviewContent(content);
    } catch (err) {
      setPreviewError(err instanceof Error ? err.message : "Could not read file.");
    }
  }

  async function startRun(e: React.FormEvent) {
    e.preventDefault();
    if (!detail) return;
    setRunBusy(true);
    setRunError("");
    try {
      const res = await api.startRun(detail.challenge.id, {
        max_steps: Number(runSteps) || 10,
        instructions: runInstructions,
      });
      notifyRefresh();
      window.location.href = `/solver/?run=${res.run.id}`;
    } catch (err) {
      setRunError(err instanceof Error ? err.message : "Could not start solver run.");
    } finally {
      setRunBusy(false);
    }
  }

  const selectedChallenge = detail?.challenge ?? challenges.find((c) => c.id === selectedId) ?? null;
  const workspaceFiles = detail?.files ?? selectedChallenge?.files ?? [];

  return (
    <div className="space-y-4">
      <PageHeader
        title="Challenges"
        description="Create authorized CTF challenges with attachments, optional expected flags or flag regex, and start the autonomous solver."
        actions={
          <>
            <Button size="sm" onClick={openCreate}>
              <Plus /> New challenge
            </Button>
            <Button variant="outline" size="sm" onClick={() => reload()} disabled={loading}>
              <RefreshCw className={loading && listData ? "animate-spin" : ""} /> Refresh
            </Button>
          </>
        }
      />

      {error ? <ErrorAlert message={error} onRetry={() => reload()} /> : null}

      {!listData && loading ? (
        <TableSkeleton rows={6} />
      ) : challenges.length === 0 ? (
        <EmptyState
          icon={<Flag className="size-5" />}
          title="No challenges yet"
          description="Add a challenge description, optional attachments, and either an expected flag for exact server-side verification or a flag format regex. The expected flag is never sent to the model."
          action={
            <Button size="sm" onClick={openCreate}>
              <Plus /> New challenge
            </Button>
          }
        />
      ) : (
        <div className="grid gap-4 lg:grid-cols-12">
          <Card className="lg:col-span-4">
            <CardHeader>
              <CardTitle className="text-base">Saved challenges</CardTitle>
              <CardDescription>
                {challenges.length} challenge{challenges.length === 1 ? "" : "s"} in PostgreSQL
              </CardDescription>
            </CardHeader>
            <CardContent>
              <div className="space-y-2">
                {challenges.map((ch) => {
                  const active = ch.id === selectedId;
                  const runs = (listData?.runs ?? []).filter((r) => r.challenge_id === ch.id);
                  return (
                    <button
                      key={ch.id}
                      type="button"
                      onClick={() => selectChallenge(ch.id)}
                      className={`w-full rounded-lg border px-3 py-2.5 text-left transition-colors ${
                        active ? "border-primary bg-primary/5" : "hover:border-primary/40"
                      }`}
                    >
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <p className="truncate font-medium text-sm">{ch.title}</p>
                          <p className="text-muted-foreground text-xs">
                            #{ch.id} · {ch.category} · {ch.difficulty}
                          </p>
                        </div>
                        <StatusBadge value={ch.status} />
                      </div>
                      <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                        {ch.has_expected_flag ? (
                          <Badge variant="outline" className="text-[10px]">
                            expected flag stored
                          </Badge>
                        ) : (
                          <Badge variant="outline" className="text-[10px]">
                            format only
                          </Badge>
                        )}
                        {ch.files.length > 0 ? (
                          <Badge variant="outline" className="text-[10px]">
                            {ch.files.length} file{ch.files.length === 1 ? "" : "s"}
                          </Badge>
                        ) : null}
                        {runs.length > 0 ? (
                          <Badge variant="outline" className="text-[10px]">
                            {runs.length} run{runs.length === 1 ? "" : "s"}
                          </Badge>
                        ) : null}
                      </div>
                    </button>
                  );
                })}
              </div>
            </CardContent>
          </Card>

          <div className="space-y-4 lg:col-span-8">
            {detailError ? <ErrorAlert message={detailError} onRetry={() => reloadDetail()} /> : null}
            {detailLoading && !detail ? (
              <TableSkeleton rows={6} />
            ) : selectedChallenge ? (
              <>
                <Card>
                  <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
                    <div className="space-y-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <CardTitle className="text-lg">{selectedChallenge.title}</CardTitle>
                        <StatusBadge value={selectedChallenge.status} />
                      </div>
                      <CardDescription>
                        #{selectedChallenge.id} · {selectedChallenge.category} · {selectedChallenge.difficulty} ·
                        updated {fmtTime(selectedChallenge.updated_at)}
                      </CardDescription>
                    </div>
                    <div className="flex flex-wrap gap-2">
                      <Button size="sm" variant="outline" onClick={() => openEdit(selectedChallenge)}>
                        <Pencil /> Edit
                      </Button>
                      <Button size="sm" variant="destructive" onClick={() => deleteChallenge(selectedChallenge)}>
                        <Trash2 /> Delete
                      </Button>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-4">
                    {selectedChallenge.description ? (
                      <div>
                        <p className="text-muted-foreground mb-1 font-medium text-xs uppercase tracking-wide">
                          Description
                        </p>
                        <div className="whitespace-pre-wrap rounded-lg border bg-muted/30 p-3 text-sm">
                          {selectedChallenge.description}
                        </div>
                      </div>
                    ) : (
                      <p className="text-muted-foreground text-sm">No description provided.</p>
                    )}
                    <div className="flex flex-wrap gap-2 text-xs">
                      {selectedChallenge.has_expected_flag ? (
                        <Badge variant="outline" className="gap-1">
                          <CheckCircle2 className="size-3" /> expected flag stored (server-side only)
                        </Badge>
                      ) : (
                        <Badge variant="outline">no expected flag — submissions need manual verification</Badge>
                      )}
                      {selectedChallenge.flag_regex ? (
                        <Badge variant="outline" className="font-mono">
                          regex: {selectedChallenge.flag_regex}
                        </Badge>
                      ) : null}
                    </div>
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
                    <div className="space-y-1">
                      <CardTitle className="text-base">Workspace files</CardTitle>
                      <CardDescription>
                        Attachments are stored inside the challenge workspace. Solver tools and sandboxed Python share
                        this directory.
                      </CardDescription>
                    </div>
                    <label className="inline-flex">
                      <input type="file" multiple className="hidden" onChange={uploadMoreFiles} disabled={fileBusy} />
                      <Button size="sm" variant="outline" asChild>
                        <span>
                          <Upload /> {fileBusy ? "Uploading…" : "Upload files"}
                        </span>
                      </Button>
                    </label>
                  </CardHeader>
                  <CardContent>
                    {fileError ? <ErrorAlert message={fileError} /> : null}
                    {workspaceFiles.length === 0 ? (
                      <p className="text-muted-foreground text-sm">No files in this workspace yet.</p>
                    ) : (
                      <div className="space-y-2">
                        {workspaceFiles.map((f) => (
                          <div key={f} className="flex items-center justify-between gap-3 rounded-lg border px-3 py-2">
                            <span className="flex min-w-0 items-center gap-2 font-mono text-xs">
                              <FileText className="size-3.5 shrink-0 text-muted-foreground" />
                              <span className="truncate">{f}</span>
                            </span>
                            <Button size="xs" variant="outline" onClick={() => previewFile(f)}>
                              View
                            </Button>
                          </div>
                        ))}
                      </div>
                    )}
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle className="text-base">Start autonomous solver run</CardTitle>
                    <CardDescription>
                      The connected model runs a bounded loop of real confined tools: filesystem read/write/search,
                      bubblewrap-sandboxed Python and shell commands (no network, read-only system), plus approval-gated
                      HTTP and TCP probes. Every step is persisted.
                    </CardDescription>
                  </CardHeader>
                  <CardContent>
                    <form onSubmit={startRun} className="space-y-4">
                      <div className="grid gap-4 sm:grid-cols-3">
                        <div className="space-y-1.5">
                          <Label htmlFor="run-steps">Max steps (1–24)</Label>
                          <Input
                            id="run-steps"
                            type="number"
                            min={1}
                            max={24}
                            value={runSteps}
                            onChange={(e) => setRunSteps(e.target.value)}
                            required
                          />
                        </div>
                        <div className="space-y-1.5 sm:col-span-2">
                          <Label htmlFor="run-instructions">Operator instructions (optional)</Label>
                          <Input
                            id="run-instructions"
                            value={runInstructions}
                            onChange={(e) => setRunInstructions(e.target.value)}
                            placeholder="Hints, flag format details, or constraints"
                            maxLength={2000}
                          />
                        </div>
                      </div>
                      {runError ? <ErrorAlert message={runError} /> : null}
                      <div className="flex flex-wrap items-center gap-2">
                        <Button type="submit" size="sm" disabled={runBusy}>
                          <Play /> {runBusy ? "Starting…" : "Start solver"}
                        </Button>
                        <Button size="sm" variant="outline" asChild>
                          <Link href={`/solver/?challenge=${selectedChallenge.id}`}>
                            View runs for this challenge <ArrowRight />
                          </Link>
                        </Button>
                      </div>
                    </form>
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle className="text-base">Runs for this challenge</CardTitle>
                    <CardDescription>Persisted solver history, newest first.</CardDescription>
                  </CardHeader>
                  <CardContent>
                    {(detail?.runs ?? []).length === 0 ? (
                      <p className="text-muted-foreground text-sm">No solver runs recorded for this challenge yet.</p>
                    ) : (
                      <div className="space-y-2">
                        {(detail?.runs ?? []).map((run) => (
                          <Link
                            key={run.id}
                            href={`/solver/?run=${run.id}`}
                            className="flex items-center justify-between gap-3 rounded-lg border px-3 py-2.5 transition-colors hover:border-primary/40"
                          >
                            <div className="min-w-0">
                              <p className="font-mono text-xs">
                                Run #{run.id} · {run.steps_used}/{run.max_steps} steps · {run.total_tokens} tokens
                              </p>
                              <p className="truncate text-muted-foreground text-xs">
                                {run.summary || run.error || fmtTime(run.created_at)}
                              </p>
                            </div>
                            <div className="flex shrink-0 items-center gap-2">
                              {run.flag_verified ? (
                                <Badge variant="outline" className="text-[10px]">
                                  verified
                                </Badge>
                              ) : null}
                              <StatusBadge value={run.status} />
                            </div>
                          </Link>
                        ))}
                      </div>
                    )}
                  </CardContent>
                </Card>
              </>
            ) : null}
          </div>
        </div>
      )}

      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>{editing ? "Edit challenge" : "New challenge"}</DialogTitle>
            <DialogDescription>
              {editing
                ? "The expected flag stays hidden from API responses and model prompts. Leave it blank to keep the stored value."
                : "The expected flag is used only for server-side verification on submit and is never sent to the model."}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={submitForm} className="space-y-4">
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5 sm:col-span-2">
                <Label htmlFor="ch-title">Title</Label>
                <Input
                  id="ch-title"
                  value={form.title}
                  onChange={(e) => setForm({ ...form, title: e.target.value })}
                  placeholder="e.g. Easy RSA warmup"
                  maxLength={120}
                  required
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="ch-category">Category</Label>
                <Input
                  id="ch-category"
                  value={form.category}
                  onChange={(e) => setForm({ ...form, category: e.target.value })}
                  placeholder="misc, crypto, web, pwn, rev, forensics"
                  maxLength={40}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="ch-difficulty">Difficulty</Label>
                <Select value={form.difficulty} onValueChange={(v) => setForm({ ...form, difficulty: v })}>
                  <SelectTrigger id="ch-difficulty" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {DIFFICULTIES.map((d) => (
                      <SelectItem key={d} value={d}>
                        {d}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="ch-description">Description</Label>
              <Textarea
                id="ch-description"
                value={form.description}
                onChange={(e) => setForm({ ...form, description: e.target.value })}
                rows={5}
                maxLength={8000}
                placeholder="Challenge statement, hints, and the expected flag format."
              />
            </div>
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="ch-flag">
                  Expected flag {editing ? "(leave blank to keep current)" : "(optional)"}
                </Label>
                <Input
                  id="ch-flag"
                  value={form.expected_flag}
                  onChange={(e) => setForm({ ...form, expected_flag: e.target.value, clear_expected_flag: false })}
                  placeholder="flag{...}"
                  maxLength={300}
                  autoComplete="off"
                />
                {editing ? (
                  <label className="flex items-center gap-2 pt-1 text-muted-foreground text-xs">
                    <input
                      type="checkbox"
                      checked={form.clear_expected_flag}
                      onChange={(e) => setForm({ ...form, clear_expected_flag: e.target.checked })}
                    />
                    Clear stored expected flag
                  </label>
                ) : null}
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="ch-regex">Flag format regex (optional)</Label>
                <Input
                  id="ch-regex"
                  value={form.flag_regex}
                  onChange={(e) => setForm({ ...form, flag_regex: e.target.value })}
                  placeholder={"^flag\\{[a-zA-Z0-9_]+\\}$"}
                  maxLength={300}
                  className="font-mono text-xs"
                />
                <p className="text-muted-foreground text-xs">
                  Used when no expected flag is stored; matches are saved as needs_verification.
                </p>
              </div>
            </div>
            <div className="space-y-2 rounded-lg border p-3">
              <Label htmlFor="ch-service-type">Local challenge service (optional)</Label>
              <Input
                id="ch-service-type"
                value={form.service_type}
                onChange={(e) => setForm({ ...form, service_type: e.target.value })}
                placeholder="none, compose, image, or command"
                className="font-mono text-xs"
              />
              {form.service_type.trim().toLowerCase() === "compose" ? (
                <Input
                  value={form.service_compose_file}
                  onChange={(e) => setForm({ ...form, service_compose_file: e.target.value })}
                  placeholder="compose file path inside workspace, e.g. docker-compose.yml"
                  className="font-mono text-xs"
                />
              ) : null}
              {form.service_type.trim().toLowerCase() === "image" ? (
                <Input
                  value={form.service_image}
                  onChange={(e) => setForm({ ...form, service_image: e.target.value })}
                  placeholder="container image, e.g. ubuntu:24.04"
                  className="font-mono text-xs"
                />
              ) : null}
              {form.service_type.trim().toLowerCase() === "command" ? (
                <Input
                  value={form.service_command}
                  onChange={(e) => setForm({ ...form, service_command: e.target.value })}
                  placeholder="start command run in bubblewrap inside the workspace"
                  className="font-mono text-xs"
                />
              ) : null}
              {form.service_type.trim() !== "" ? (
                <Input
                  value={form.service_ports}
                  onChange={(e) => setForm({ ...form, service_ports: e.target.value })}
                  placeholder="loopback ports published for the solver, e.g. 1337, 8080"
                  className="font-mono text-xs"
                />
              ) : null}
              <p className="text-muted-foreground text-xs">
                Flagstone starts the service for each run, adds 127.0.0.1 ports to the approved scope, and stops it
                when the run ends. compose/image require Docker; unavailable runtimes fail visibly.
              </p>
            </div>
            {!editing ? (
              <div className="space-y-1.5">
                <Label htmlFor="ch-files">Attachments (optional, up to 30 × 8 MB)</Label>
                <Input id="ch-files" type="file" multiple onChange={onPickFiles} />
                {pendingFiles.length > 0 ? (
                  <div className="flex flex-wrap gap-1.5 pt-1">
                    {pendingFiles.map((f, i) => (
                      <Badge key={`${f.path}-${i}`} variant="outline" className="gap-1 font-mono text-[10px]">
                        {f.path}
                        <button
                          type="button"
                          className="ml-1 text-muted-foreground hover:text-destructive"
                          onClick={() => setPendingFiles((prev) => prev.filter((_, idx) => idx !== i))}
                        >
                          ×
                        </button>
                      </Badge>
                    ))}
                  </div>
                ) : null}
              </div>
            ) : null}
            {formError ? <ErrorAlert message={formError} /> : null}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setDialogOpen(false)} disabled={saving}>
                Cancel
              </Button>
              <Button type="submit" disabled={saving || !form.title.trim()}>
                {saving ? "Saving…" : editing ? "Save changes" : "Create challenge"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={previewOpen} onOpenChange={setPreviewOpen}>
        <DialogContent className="sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle className="break-all font-mono text-sm">{previewPath}</DialogTitle>
            <DialogDescription>Read directly from the confined challenge workspace.</DialogDescription>
          </DialogHeader>
          {previewError ? (
            <ErrorAlert message={previewError} />
          ) : (
            <pre className="max-h-[60vh] overflow-auto whitespace-pre-wrap rounded-lg border bg-muted/40 p-3 font-mono text-xs">
              {previewContent || "Loading…"}
            </pre>
          )}
          <DialogFooter>
            {detail ? (
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  api
                    .readChallengeFile(detail.challenge.id, previewPath)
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
