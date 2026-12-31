"use client";

import * as React from "react";
import Link from "next/link";

import {
  Check,
  Copy,
  Download,
  ExternalLink,
  Eye,
  FileText,
  Plus,
  RefreshCw,
  Save,
  Search,
  Trash2,
} from "lucide-react";

import { MarkdownReport } from "@/components/shared/markdown-report";
import { PageHeader } from "@/components/shared/page-header";
import { EmptyState, ErrorAlert, TableSkeleton } from "@/components/shared/states";
import { StatusBadge } from "@/components/shared/status-badge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { useAsyncData } from "@/hooks/use-async-data";
import { api, notifyRefresh, type Finding } from "@/lib/api";
import { fmtTime } from "@/lib/utils";

const STATUSES = ["draft", "in_review", "confirmed", "reported", "accepted", "resolved", "rejected"];
const SEVERITIES = ["critical", "high", "medium", "low", "info"];
const PROOF_LEVELS = ["verified", "observed", "claimed"];

interface FindingForm {
  title: string;
  category: string;
  severity: string;
  status: string;
  summary: string;
  vulnerability: string;
  impact: string;
  reproduction: string;
  remediation: string;
  evidence: string;
  poc_path: string;
  poc_content: string;
  flag_candidate: string;
  writeup_path: string;
  proof_level: string;
  report: string;
}

const EMPTY_FORM: FindingForm = {
  title: "",
  category: "web",
  severity: "medium",
  status: "draft",
  summary: "",
  vulnerability: "",
  impact: "",
  reproduction: "",
  remediation: "",
  evidence: "",
  poc_path: "",
  poc_content: "",
  flag_candidate: "",
  writeup_path: "",
  proof_level: "claimed",
  report: "",
};

function toForm(f: Finding): FindingForm {
  return {
    title: f.title ?? "",
    category: f.category ?? "misc",
    severity: f.severity ?? "medium",
    status: f.status ?? "draft",
    summary: f.summary ?? "",
    vulnerability: f.vulnerability ?? "",
    impact: f.impact ?? "",
    reproduction: f.reproduction ?? "",
    remediation: f.remediation ?? "",
    evidence: f.evidence ?? "",
    poc_path: f.poc_path ?? "",
    poc_content: f.poc_content ?? "",
    flag_candidate: f.flag_candidate ?? "",
    writeup_path: f.writeup_path ?? "",
    proof_level: f.proof_level || "claimed",
    report: f.report ?? "",
  };
}

function humanize(value: string) {
  return value.replaceAll("_", " ");
}

function findingMarkdown(form: FindingForm, meta: Finding | null): string {
  const out: string[] = [];
  out.push(`# ${form.title.trim() || "Untitled finding"}`, "");
  out.push(`- **Severity:** ${form.severity || "medium"}`);
  out.push(`- **Status:** ${humanize(form.status || "draft")}`);
  out.push(`- **Proof level:** ${humanize(form.proof_level || "claimed")}`);
  out.push(`- **Category:** ${form.category || "misc"}`);
  if (meta?.id) out.push(`- **Finding ID:** #${meta.id}`);
  if (meta?.auto_generated) out.push("- **Origin:** auto-generated from a Flagstone solver run");
  if (meta?.platform_id) out.push(`- **Platform ID:** #${meta.platform_id}`);
  if (meta?.challenge_id) out.push(`- **Challenge ID:** #${meta.challenge_id}`);
  if (meta?.run_id) out.push(`- **Solver run:** #${meta.run_id}`);
  if (meta?.updated_at) out.push(`- **Last updated:** ${meta.updated_at}`);
  out.push("");

  const section = (title: string, body: string) => {
    const text = body.trim();
    if (!text) return;
    out.push(`## ${title}`, "", text, "");
  };
  const detailed = form.report.trim();
  if (detailed) {
    out.push(detailed, "");
  } else {
    section("Summary", form.summary);
    section("Vulnerability", form.vulnerability);
    section("Impact", form.impact);
    section("Reproduction", form.reproduction);
    section("Remediation", form.remediation);
    section("Evidence", form.evidence);
    if (form.poc_content.trim() || form.poc_path.trim()) {
      out.push("## Proof of Concept", "");
      if (form.poc_path.trim()) out.push(`PoC file: \`${form.poc_path.trim()}\``, "");
      if (form.poc_content.trim()) {
        let longest = 0;
        let current = 0;
        for (const ch of form.poc_content) {
          if (ch === "`") {
            current += 1;
            if (current > longest) longest = current;
          } else {
            current = 0;
          }
        }
        const fence = "`".repeat(Math.max(3, longest + 1));
        out.push(fence, form.poc_content.trim(), fence, "");
      }
    }
  }
  if (form.flag_candidate.trim()) out.push("## Flag Candidate", "", `\`${form.flag_candidate.trim()}\``, "");
  if (form.writeup_path.trim()) out.push("## Writeup Artifact", "", `\`${form.writeup_path.trim()}\``, "");
  return out.join("\n").trim() + "\n";
}

async function copyText(text: string) {
  if (navigator.clipboard && window.isSecureContext) {
    await navigator.clipboard.writeText(text);
    return;
  }
  const el = document.createElement("textarea");
  el.value = text;
  el.style.position = "fixed";
  el.style.opacity = "0";
  document.body.appendChild(el);
  el.select();
  document.execCommand("copy");
  document.body.removeChild(el);
}

function downloadText(filename: string, text: string) {
  const blob = new Blob([text], { type: "text/markdown;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  URL.revokeObjectURL(url);
}

function slugify(value: string) {
  const slug = value
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return slug || "finding";
}

export default function FindingsPage() {
  const [statusFilter, setStatusFilter] = React.useState("all");
  const [severityFilter, setSeverityFilter] = React.useState("all");
  const [search, setSearch] = React.useState("");
  const [query, setQuery] = React.useState("");
  const [sortBy, setSortBy] = React.useState("updated");

  React.useEffect(() => {
    const timer = window.setTimeout(() => setQuery(search.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [search]);

  const { data, loading, error, reload } = useAsyncData(
    () =>
      api.listFindings({
        status: statusFilter === "all" ? undefined : statusFilter,
        severity: severityFilter === "all" ? undefined : severityFilter,
        q: query || undefined,
      }),
    [statusFilter, severityFilter, query],
  );

  const findings = React.useMemo(() => data?.findings ?? [], [data]);
  const filtered = React.useMemo(() => {
    const list = [...findings];
    if (sortBy === "severity") {
      const rank: Record<string, number> = { critical: 0, high: 1, medium: 2, low: 3, info: 4 };
      list.sort(
        (a, b) =>
          (rank[a.severity] ?? 9) - (rank[b.severity] ?? 9) ||
          new Date(b.updated_at).getTime() - new Date(a.updated_at).getTime(),
      );
    }
    return list;
  }, [findings, sortBy]);

  function setUrlFinding(id: number | null) {
    if (typeof window === "undefined") return;
    const url = new URL(window.location.href);
    if (id === null) url.searchParams.delete("id");
    else url.searchParams.set("id", String(id));
    window.history.replaceState(null, "", url.toString());
  }

  const [selectedId, setSelectedId] = React.useState<number | null>(null);
  const requestedIdRef = React.useRef<number | null | undefined>(undefined);
  const [creating, setCreating] = React.useState(false);
  const [meta, setMeta] = React.useState<Finding | null>(null);
  const [form, setForm] = React.useState<FindingForm>(EMPTY_FORM);
  const [baseline, setBaseline] = React.useState(() => JSON.stringify(EMPTY_FORM));
  const [detailLoading, setDetailLoading] = React.useState(false);
  const [detailError, setDetailError] = React.useState("");
  const [editorTab, setEditorTab] = React.useState("write");

  const [saving, setSaving] = React.useState(false);
  const [saveError, setSaveError] = React.useState("");
  const [saveNote, setSaveNote] = React.useState("");
  const [copyNote, setCopyNote] = React.useState("");
  const [deleting, setDeleting] = React.useState(false);
  const [bundleBusy, setBundleBusy] = React.useState(false);
  const [reportBusy, setReportBusy] = React.useState(false);

  const dirty = JSON.stringify(form) !== baseline;

  React.useEffect(() => {
    if (!dirty) return;
    const handler = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = "";
    };
    window.addEventListener("beforeunload", handler);
    return () => window.removeEventListener("beforeunload", handler);
  }, [dirty]);

  React.useEffect(() => {
    if (selectedId !== null || creating) return;
    if (requestedIdRef.current === undefined) {
      const raw = new URLSearchParams(window.location.search).get("id");
      const id = raw ? Number(raw) : NaN;
      requestedIdRef.current = Number.isInteger(id) && id > 0 ? id : null;
    }
    const next = requestedIdRef.current ?? (filtered.length > 0 ? filtered[0].id : null);
    requestedIdRef.current = null;
    if (next !== null) {
      setSelectedId(next);
      setUrlFinding(next);
    }
  }, [filtered, selectedId, creating]);

  React.useEffect(() => {
    if (selectedId === null || creating) {
      if (!creating) {
        setMeta(null);
        setForm(EMPTY_FORM);
        setBaseline(JSON.stringify(EMPTY_FORM));
      }
      return;
    }
    let alive = true;
    setDetailLoading(true);
    setDetailError("");
    setSaveError("");
    setSaveNote("");
    api
      .getFinding(selectedId)
      .then((res) => {
        if (!alive) return;
        const f = res.finding;
        setMeta(f);
        const next = toForm(f);
        setForm(next);
        setBaseline(JSON.stringify(next));
      })
      .catch((err) => {
        if (alive) setDetailError(err instanceof Error ? err.message : "Failed to load finding.");
      })
      .finally(() => {
        if (alive) setDetailLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [selectedId, creating]);

  function selectFinding(id: number) {
    if (dirty && !window.confirm("Discard unsaved changes to this finding?")) return;
    setCreating(false);
    setSelectedId(id);
    setUrlFinding(id);
    setSaveError("");
    setSaveNote("");
    setEditorTab("write");
  }

  function startNew() {
    if (dirty && !window.confirm("Discard unsaved changes to this finding?")) return;
    setCreating(true);
    setSelectedId(null);
    setUrlFinding(null);
    setMeta(null);
    setForm(EMPTY_FORM);
    setBaseline(JSON.stringify(EMPTY_FORM));
    setSaveError("");
    setSaveNote("");
    setEditorTab("write");
  }

  function update<K extends keyof FindingForm>(key: K, value: FindingForm[K]) {
    setForm((prev) => ({ ...prev, [key]: value }));
    setSaveNote("");
  }

  async function save() {
    if (!form.title.trim()) {
      setSaveError("A title is required before saving.");
      return;
    }
    setSaving(true);
    setSaveError("");
    setSaveNote("");
    try {
      const payload = { ...form, title: form.title.trim(), category: form.category.trim() || "misc" };
      const res = creating || selectedId === null
        ? await api.createFinding(payload)
        : await api.updateFinding(selectedId, payload);
      const saved = res.finding;
      setMeta(saved);
      const next = toForm(saved);
      setForm(next);
      setBaseline(JSON.stringify(next));
      if (creating) {
        setCreating(false);
        setSelectedId(saved.id);
        setUrlFinding(saved.id);
      }
      setSaveNote(`Saved at ${fmtTime(saved.updated_at)}.`);
      notifyRefresh();
      await reload(true);
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : "Save failed.");
    } finally {
      setSaving(false);
    }
  }

  async function writeDetailedReport() {
    if (!meta || creating) return;
    if (dirty && !window.confirm("The report writer will replace the detailed report and discard unsaved changes. Continue?")) return;
    setReportBusy(true);
    setSaveError("");
    setSaveNote("");
    try {
      const res = await api.generateFindingReport(meta.id);
      const saved = res.finding;
      setMeta(saved);
      const next = toForm(saved);
      setForm(next);
      setBaseline(JSON.stringify(next));
      setEditorTab("preview");
      setSaveNote("Detailed report generated from recorded evidence.");
      notifyRefresh();
      await reload(true);
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : "Report generation failed.");
    } finally {
      setReportBusy(false);
    }
  }

  async function remove() {
    if (!meta || creating) return;
    if (!window.confirm(`Delete finding "${meta.title}"? This cannot be undone.`)) return;
    setDeleting(true);
    setSaveError("");
    try {
      await api.deleteFinding(meta.id);
      notifyRefresh();
      setSelectedId(null);
      setUrlFinding(null);
      setMeta(null);
      setForm(EMPTY_FORM);
      setBaseline(JSON.stringify(EMPTY_FORM));
      await reload(true);
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : "Delete failed.");
    } finally {
      setDeleting(false);
    }
  }

  const saveRef = React.useRef<() => void>(() => undefined);
  saveRef.current = () => {
    if (!saving && !deleting) void save();
  };
  React.useEffect(() => {
    const handler = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "s") {
        event.preventDefault();
        saveRef.current();
      }
    };
    window.addEventListener("keydown", handler);
    return () => window.removeEventListener("keydown", handler);
  }, []);

  async function copyMarkdown() {
    try {
      await copyText(findingMarkdown(form, meta));
      setCopyNote("Markdown copied to clipboard.");
      window.setTimeout(() => setCopyNote(""), 2500);
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : "Copy failed.");
    }
  }

  function downloadMarkdown() {
    downloadText(`${slugify(form.title)}.md`, findingMarkdown(form, meta));
  }

  async function downloadBundle() {
    if (!meta || creating) return;
    setBundleBusy(true);
    setSaveError("");
    try {
      const blob = await api.downloadFindingBundle(meta.id);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `${slugify(form.title)}-bundle.json`;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : "Bundle export failed.");
    } finally {
      setBundleBusy(false);
    }
  }

  const markdown = React.useMemo(() => findingMarkdown(form, meta), [form, meta]);
  const showEditor = creating || selectedId !== null;

  return (
    <div className="space-y-4">
      <PageHeader
        title="Findings"
        description="Write, review, and publish detailed vulnerability reports. Solver runs that recover a flag automatically draft a Klen-style detailed report from recorded evidence, with reproduction steps, evidence, PoC, root cause, and remediation. Refine it here and export it as Markdown."
        actions={
          <>
            <Button size="sm" onClick={startNew}>
              <Plus /> New finding
            </Button>
            <Button variant="outline" size="sm" onClick={() => reload()} disabled={loading}>
              <RefreshCw className={loading && data ? "animate-spin" : ""} /> Refresh
            </Button>
          </>
        }
      />

      {error ? <ErrorAlert message={error} onRetry={() => reload()} /> : null}

      <div className="flex flex-wrap items-end gap-3 rounded-xl border bg-card px-3 py-2.5">
        <div className="space-y-1">
          <Label className="text-xs text-muted-foreground">Status</Label>
          <Select value={statusFilter} onValueChange={setStatusFilter}>
            <SelectTrigger className="h-8 w-40">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All statuses</SelectItem>
              {STATUSES.map((s) => (
                <SelectItem key={s} value={s}>
                  {humanize(s)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="space-y-1">
          <Label className="text-xs text-muted-foreground">Severity</Label>
          <Select value={severityFilter} onValueChange={setSeverityFilter}>
            <SelectTrigger className="h-8 w-36">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All severities</SelectItem>
              {SEVERITIES.map((s) => (
                <SelectItem key={s} value={s}>
                  {s}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="min-w-[200px] flex-1 space-y-1">
          <Label className="text-xs text-muted-foreground">Search findings</Label>
          <div className="relative">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
            <Input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Title, category, description, evidence…"
              className="h-8 pl-8"
            />
          </div>
        </div>
        <div className="space-y-1">
          <Label className="text-xs text-muted-foreground">Sort</Label>
          <Select value={sortBy} onValueChange={setSortBy}>
            <SelectTrigger className="h-8 w-40">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="updated">Recently updated</SelectItem>
              <SelectItem value="severity">Severity</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <p className="pb-1.5 text-muted-foreground text-xs">
          {filtered.length} finding{filtered.length === 1 ? "" : "s"}
          {loading && data ? " · updating…" : ""}
        </p>
      </div>

      {!data && loading ? (
        <TableSkeleton rows={6} />
      ) : (
        <div className="grid gap-4 lg:grid-cols-12">
          <Card className="lg:col-span-4">
            <CardHeader>
              <CardTitle className="text-base">Findings</CardTitle>
              <CardDescription>
                Draft reports auto-generated by solver runs appear here alongside hand-written findings.
              </CardDescription>
            </CardHeader>
            <CardContent>
              {findings.length === 0 ? (
                <EmptyState
                  icon={<FileText className="size-5" />}
                  title="No findings yet"
                  description="Solve a challenge to auto-generate a draft report, or create a finding manually."
                  action={
                    <Button size="sm" onClick={startNew}>
                      <Plus /> New finding
                    </Button>
                  }
                />
              ) : filtered.length === 0 ? (
                <p className="rounded-lg border border-dashed px-3 py-6 text-center text-muted-foreground text-sm">
                  No finding matches the current filters.
                </p>
              ) : (
                <div className="max-h-[70vh] space-y-2 overflow-auto pr-1">
                  {filtered.map((f) => {
                    const active = !creating && f.id === selectedId;
                    return (
                      <button
                        key={f.id}
                        type="button"
                        onClick={() => selectFinding(f.id)}
                        className={`w-full rounded-lg border px-3 py-2.5 text-left transition-colors ${
                          active ? "border-primary bg-primary/5" : "hover:border-primary/40"
                        }`}
                      >
                        <div className="flex items-start justify-between gap-2">
                          <p className="line-clamp-2 font-medium text-sm">{f.title}</p>
                        </div>
                        <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                          <StatusBadge value={f.severity} />
                          <StatusBadge value={f.status} />
                          {f.proof_level ? (
                            <Badge variant="outline" className="text-[10px]">
                              {f.proof_level}
                            </Badge>
                          ) : null}
                          {f.auto_generated ? (
                            <Badge variant="outline" className="text-[10px]">
                              auto
                            </Badge>
                          ) : null}
                        </div>
                        <p className="mt-1.5 text-muted-foreground text-xs">
                          {f.category} · updated {fmtTime(f.updated_at)}
                        </p>
                        {f.summary ? (
                          <p className="mt-1 line-clamp-2 text-muted-foreground text-xs">{f.summary}</p>
                        ) : null}
                      </button>
                    );
                  })}
                </div>
              )}
            </CardContent>
          </Card>

          <div className="space-y-3 lg:col-span-8">
            {detailError ? <ErrorAlert message={detailError} onRetry={() => selectedId && selectFinding(selectedId)} /> : null}
            {saveError ? <ErrorAlert message={saveError} /> : null}
            {saveNote ? (
              <div className="rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-sm text-emerald-700 dark:text-emerald-300">
                {saveNote}
              </div>
            ) : null}

            {!showEditor ? (
              <Card>
                <CardContent className="pt-6">
                  <EmptyState
                    icon={<FileText className="size-5" />}
                    title="Select a finding or start a new report"
                    description="Findings include structured sections for summary, vulnerability, impact, reproduction, remediation, evidence, and a proof of concept."
                    action={
                      <Button size="sm" onClick={startNew}>
                        <Plus /> New finding
                      </Button>
                    }
                  />
                </CardContent>
              </Card>
            ) : detailLoading && !creating ? (
              <TableSkeleton rows={8} />
            ) : (
              <Card>
                <CardHeader className="gap-3">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <CardTitle className="text-lg">
                          {creating ? "New finding" : meta?.title || form.title || "Finding"}
                        </CardTitle>
                        {meta?.proof_level ? (
                          <Badge variant="outline" className="text-[10px]">
                            proof: {meta.proof_level}
                          </Badge>
                        ) : null}
                        {meta?.auto_generated ? (
                          <Badge variant="outline" className="text-[10px]">
                            auto-generated report
                          </Badge>
                        ) : null}
                        {dirty ? (
                          <Badge variant="outline" className="border-amber-500/40 text-[10px] text-amber-700 dark:text-amber-300">
                            unsaved changes
                          </Badge>
                        ) : null}
                      </div>
                      <CardDescription className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
                        {meta?.updated_at ? <span>Updated {fmtTime(meta.updated_at)}</span> : null}
                        {meta?.challenge_id ? (
                          <Link href={`/challenges/?id=${meta.challenge_id}`} className="text-primary inline-flex items-center gap-1 underline-offset-2 hover:underline">
                            Challenge #{meta.challenge_id} <ExternalLink className="size-3" />
                          </Link>
                        ) : null}
                        {meta?.run_id ? (
                          <Link href={`/solver/?run=${meta.run_id}`} className="text-primary inline-flex items-center gap-1 underline-offset-2 hover:underline">
                            Run #{meta.run_id} <ExternalLink className="size-3" />
                          </Link>
                        ) : null}
                        {meta?.platform_id ? (
                          <Link href="/platforms" className="text-primary inline-flex items-center gap-1 underline-offset-2 hover:underline">
                            Platform #{meta.platform_id} <ExternalLink className="size-3" />
                          </Link>
                        ) : null}
                      </CardDescription>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      <Button size="sm" variant="outline" onClick={copyMarkdown}>
                        {copyNote ? <Check /> : <Copy />} {copyNote ? "Copied" : "Copy Markdown"}
                      </Button>
                      <Button size="sm" variant="outline" onClick={downloadMarkdown}>
                        <Download /> Download .md
                      </Button>
                      {!creating && meta ? (
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => void writeDetailedReport()}
                          disabled={reportBusy || saving || deleting}
                          title="Ask the active model to write the detailed report from recorded evidence"
                        >
                          <FileText /> {reportBusy ? "Writing report…" : "Write detailed report"}
                        </Button>
                      ) : null}
                      {!creating && meta ? (
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={downloadBundle}
                          disabled={bundleBusy || dirty}
                          title={dirty ? "Save changes before exporting the evidence bundle" : "Export finding, traffic chain, artifact hashes and PoC as JSON"}
                        >
                          <Download /> {bundleBusy ? "Exporting…" : "Evidence bundle"}
                        </Button>
                      ) : null}
                      {!creating && meta ? (
                        <Button size="sm" variant="destructive" onClick={remove} disabled={deleting || saving}>
                          <Trash2 /> {deleting ? "Deleting…" : "Delete"}
                        </Button>
                      ) : null}
                      <Button
                        size="sm"
                        onClick={save}
                        disabled={saving || deleting || (!dirty && !creating)}
                        title="Save (Ctrl+S)"
                      >
                        <Save /> {saving ? "Saving…" : !dirty && !creating ? "Saved" : "Save finding"}
                      </Button>
                    </div>
                  </div>
                </CardHeader>
                <CardContent>
                  <Tabs value={editorTab} onValueChange={setEditorTab}>
                    <TabsList>
                      <TabsTrigger value="write">
                        <FileText className="size-3.5" /> Write
                      </TabsTrigger>
                      <TabsTrigger value="preview">
                        <Eye className="size-3.5" /> Preview
                      </TabsTrigger>
                    </TabsList>
                    <TabsContent value="write" className="space-y-4 pt-2">
                      <div className="space-y-1.5">
                        <Label htmlFor="finding-title">Title</Label>
                        <Input
                          id="finding-title"
                          value={form.title}
                          onChange={(e) => update("title", e.target.value)}
                          placeholder="e.g. Authenticated SQL injection in report export"
                          maxLength={200}
                        />
                      </div>
                      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                        <div className="space-y-1.5">
                          <Label htmlFor="finding-category">Category</Label>
                          <Input
                            id="finding-category"
                            value={form.category}
                            onChange={(e) => update("category", e.target.value)}
                            placeholder="web, pwn, crypto…"
                            maxLength={80}
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label>Severity</Label>
                          <Select value={form.severity} onValueChange={(v) => update("severity", v)}>
                            <SelectTrigger className="w-full">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              {SEVERITIES.map((s) => (
                                <SelectItem key={s} value={s}>
                                  {s}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </div>
                        <div className="space-y-1.5">
                          <Label>Status</Label>
                          <Select value={form.status} onValueChange={(v) => update("status", v)}>
                            <SelectTrigger className="w-full">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              {STATUSES.map((s) => (
                                <SelectItem key={s} value={s}>
                                  {humanize(s)}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </div>
                        <div className="space-y-1.5">
                          <Label>Proof level</Label>
                          <Select value={form.proof_level} onValueChange={(v) => update("proof_level", v)}>
                            <SelectTrigger className="w-full">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              {PROOF_LEVELS.map((s) => (
                                <SelectItem key={s} value={s}>
                                  {s}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </div>
                      </div>
                      <div className="space-y-1.5">
                        <Label htmlFor="finding-summary">Executive summary</Label>
                        <Textarea
                          id="finding-summary"
                          value={form.summary}
                          onChange={(e) => update("summary", e.target.value)}
                          placeholder="One or two sentences describing the vulnerability, affected target, and verification state."
                          className="min-h-[90px]"
                          maxLength={4000}
                        />
                      </div>
                      <div className="grid gap-4">
                        <div className="space-y-1.5">
                          <Label htmlFor="finding-report">Detailed report (Markdown)</Label>
                          <p className="text-muted-foreground text-xs">
                            Klen-style full report with Overview, Impact, Affected scope, Reproduction steps, Evidence, PoC, Root cause, and Remediation. Solver runs write this automatically from recorded evidence.
                          </p>
                          <Textarea
                            id="finding-report"
                            value={form.report}
                            onChange={(e) => update("report", e.target.value)}
                            placeholder={"## Overview\n...\n## Impact\n...\n## Affected scope\n...\n## Reproduction steps\n...\n## Evidence\n...\n## PoC\n...\n## Root cause\n...\n## Remediation\n..."}
                            className="min-h-[420px] font-mono text-xs"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="finding-vuln">Vulnerability details</Label>
                          <Textarea
                            id="finding-vuln"
                            value={form.vulnerability}
                            onChange={(e) => update("vulnerability", e.target.value)}
                            placeholder="Root cause, affected component, preconditions, and analysis."
                            className="min-h-[180px]"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="finding-impact">Impact</Label>
                          <Textarea
                            id="finding-impact"
                            value={form.impact}
                            onChange={(e) => update("impact", e.target.value)}
                            placeholder="What an attacker gains, whose data or systems are at risk, and the verified outcome."
                            className="min-h-[120px]"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="finding-repro">Reproduction steps</Label>
                          <Textarea
                            id="finding-repro"
                            value={form.reproduction}
                            onChange={(e) => update("reproduction", e.target.value)}
                            placeholder={"1. Prepare the target…\n2. Send the crafted request…\n3. Observe the result…"}
                            className="min-h-[200px] font-mono text-xs"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="finding-remediation">Remediation</Label>
                          <Textarea
                            id="finding-remediation"
                            value={form.remediation}
                            onChange={(e) => update("remediation", e.target.value)}
                            placeholder="Concrete fixes, hardening controls, and regression tests."
                            className="min-h-[120px]"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="finding-evidence">Evidence</Label>
                          <Textarea
                            id="finding-evidence"
                            value={form.evidence}
                            onChange={(e) => update("evidence", e.target.value)}
                            placeholder="Requests, responses, tool output, hashes, and screenshots/artifacts."
                            className="min-h-[200px] font-mono text-xs"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="finding-poc">Proof of Concept</Label>
                          <Textarea
                            id="finding-poc"
                            value={form.poc_content}
                            onChange={(e) => update("poc_content", e.target.value)}
                            placeholder="Exploit script, curl command, payload, or walkthrough that reproduces the issue."
                            className="min-h-[240px] font-mono text-xs"
                          />
                        </div>
                        <div className="grid gap-3 sm:grid-cols-3">
                          <div className="space-y-1.5">
                            <Label htmlFor="finding-poc-path">PoC artifact path</Label>
                            <Input
                              id="finding-poc-path"
                              value={form.poc_path}
                              onChange={(e) => update("poc_path", e.target.value)}
                              placeholder="poc.md or exploit.py"
                              maxLength={200}
                              className="font-mono text-xs"
                            />
                          </div>
                          <div className="space-y-1.5">
                            <Label htmlFor="finding-flag">Flag candidate</Label>
                            <Input
                              id="finding-flag"
                              value={form.flag_candidate}
                              onChange={(e) => update("flag_candidate", e.target.value)}
                              placeholder="flag{…}"
                              maxLength={400}
                              className="font-mono text-xs"
                            />
                          </div>
                          <div className="space-y-1.5">
                            <Label htmlFor="finding-writeup">Writeup path</Label>
                            <Input
                              id="finding-writeup"
                              value={form.writeup_path}
                              onChange={(e) => update("writeup_path", e.target.value)}
                              placeholder="writeup.md"
                              maxLength={200}
                              className="font-mono text-xs"
                            />
                          </div>
                        </div>
                      </div>
                    </TabsContent>
                    <TabsContent value="preview" className="pt-2">
                      <div className="max-h-[75vh] overflow-auto rounded-xl border bg-background p-5">
                        <MarkdownReport content={markdown} />
                      </div>
                    </TabsContent>
                  </Tabs>
                </CardContent>
              </Card>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
