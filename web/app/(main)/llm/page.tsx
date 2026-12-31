"use client";

import * as React from "react";

import {
  Brain,
  CheckCircle2,
  KeyRound,
  Pencil,
  PlayCircle,
  Plus,
  RefreshCw,
  ShieldAlert,
  Trash2,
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
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { useAsyncData } from "@/hooks/use-async-data";
import {
  api,
  notifyRefresh,
  type LLMFormat,
  type LLMProfile,
  type LLMProfileInput,
  type ProviderResult,
} from "@/lib/api";
import {
  defaultBaseURL,
  LLM_CONNECTION_PRESETS,
  LLM_FORMAT_HINTS,
  LLM_FORMAT_LABELS,
} from "@/lib/llm-presets";
import { fmtTime } from "@/lib/utils";

const FORMATS: LLMFormat[] = ["openai", "anthropic", "openai-responses", "ollama"];

function isLocalBaseURL(raw: string): boolean {
  try {
    const u = new URL(raw);
    const host = u.hostname.toLowerCase();
    return (
      host === "localhost" ||
      host === "127.0.0.1" ||
      host === "::1" ||
      host === "host.docker.internal" ||
      host === "ollama" ||
      host.endsWith(".local")
    );
  } catch {
    return false;
  }
}

function normalizeFormat(raw: string): LLMFormat {
  const value = raw.toLowerCase().trim();
  if (value === "anthropic") return "anthropic";
  if (value === "openai-responses") return "openai-responses";
  if (value === "ollama") return "ollama";
  return "openai";
}

function formatLabel(raw: string): string {
  return LLM_FORMAT_LABELS[normalizeFormat(raw)] ?? raw;
}

interface ConnectionForm {
  preset: string;
  name: string;
  format: LLMFormat;
  base_url: string;
  model: string;
  api_key: string;
  clear_api_key: boolean;
  max_tokens: number;
  activate: boolean;
}

function ConnectionDialog({
  open,
  profile,
  onOpenChange,
  onSaved,
}: {
  open: boolean;
  profile: LLMProfile | null;
  onOpenChange: (open: boolean) => void;
  onSaved: () => void;
}) {
  const [form, setForm] = React.useState<ConnectionForm>({
    preset: "",
    name: "",
    format: "openai",
    base_url: defaultBaseURL("openai"),
    model: "",
    api_key: "",
    clear_api_key: false,
    max_tokens: 4096,
    activate: true,
  });
  const [models, setModels] = React.useState<string[]>([]);
  const [modelsBusy, setModelsBusy] = React.useState(false);
  const [modelsMsg, setModelsMsg] = React.useState("");
  const [modelsError, setModelsError] = React.useState("");
  const [testBusy, setTestBusy] = React.useState(false);
  const [testError, setTestError] = React.useState("");
  const [testResult, setTestResult] = React.useState<ProviderResult | null>(null);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");

  React.useEffect(() => {
    if (!open) return;
    if (profile) {
      const fmt = normalizeFormat(profile.format);
      setForm({
        preset: "",
        name: profile.name,
        format: fmt,
        base_url: profile.base_url || defaultBaseURL(fmt),
        model: profile.model,
        api_key: "",
        clear_api_key: false,
        max_tokens: profile.max_tokens,
        activate: profile.is_active,
      });
    } else {
      setForm({
        preset: "",
        name: "",
        format: "openai",
        base_url: defaultBaseURL("openai"),
        model: "",
        api_key: "",
        clear_api_key: false,
        max_tokens: 4096,
        activate: true,
      });
    }
    setModels([]);
    setModelsMsg("");
    setModelsError("");
    setTestError("");
    setTestResult(null);
    setError("");
  }, [open, profile]);

  const keyOptional = form.format === "ollama" || isLocalBaseURL(form.base_url);
  const keyReady = keyOptional || !!form.api_key.trim() || (!!profile?.api_key_hint && !form.clear_api_key);

  function changeFormat(next: LLMFormat) {
    setForm((f) => {
      const previousDefault = defaultBaseURL(f.format);
      const base = f.base_url === "" || f.base_url === previousDefault ? defaultBaseURL(next) : f.base_url;
      const toLocal = next === "ollama";
      return {
        ...f,
        preset: "",
        format: next,
        base_url: base,
        api_key: toLocal ? "" : f.api_key,
        clear_api_key: toLocal && !!profile?.api_key_hint ? true : f.clear_api_key,
      };
    });
    setModels([]);
    setModelsMsg("");
    setModelsError("");
    setTestResult(null);
    setTestError("");
  }

  function applyPreset(id: string) {
    const preset = LLM_CONNECTION_PRESETS.find((p) => p.id === id);
    if (!preset) return;
    const toLocal = preset.format === "ollama";
    setForm((f) => ({
      ...f,
      preset: id,
      format: preset.format,
      base_url: preset.base_url || defaultBaseURL(preset.format),
      model: preset.model,
      api_key: toLocal ? "" : f.api_key,
      clear_api_key: toLocal && !!profile?.api_key_hint ? true : f.clear_api_key,
    }));
    setModels([]);
    setModelsMsg("");
    setModelsError("");
    setTestResult(null);
    setTestError("");
  }

  function connectionPayload() {
    return {
      profile_id: profile?.id,
      format: form.format,
      base_url: form.base_url,
      model: form.model,
      api_key: form.clear_api_key ? "" : form.api_key,
    };
  }

  async function fetchModels() {
    setModelsBusy(true);
    setModelsError("");
    setModelsMsg("");
    try {
      const res = await api.listLLMModels(connectionPayload());
      setModels(res.models);
      if (res.models.length === 0) {
        setModelsMsg("The provider returned an empty model list. Type the model name manually.");
      }
    } catch (err) {
      setModelsError(err instanceof Error ? err.message : "Could not fetch models.");
    } finally {
      setModelsBusy(false);
    }
  }

  async function testConnection() {
    setTestBusy(true);
    setTestError("");
    setTestResult(null);
    try {
      const res = await api.testLLMConnection({ ...connectionPayload(), prompt: "Reply with the single word OK." });
      setTestResult(res.result);
    } catch (err) {
      setTestError(err instanceof Error ? err.message : "Connection test failed.");
    } finally {
      setTestBusy(false);
    }
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const payload: LLMProfileInput = {
      name: form.name,
      format: form.format,
      base_url: form.base_url,
      model: form.model,
      api_key: form.api_key,
      clear_api_key: form.clear_api_key,
      max_tokens: form.max_tokens,
      activate: form.activate,
    };
    try {
      if (profile) {
        await api.updateLLMProfile(profile.id, payload);
      } else {
        await api.createLLMProfile(payload);
      }
      notifyRefresh();
      onSaved();
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Saving the connection failed.");
    } finally {
      setBusy(false);
    }
  }

  const hasStoredKey = !!profile?.api_key_hint;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[92vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{profile ? `Edit ${profile.name}` : "Add model connection"}</DialogTitle>
          <DialogDescription>
            Connect a real model provider. API keys are stored server-side and never returned by the API; only a short
            hint is shown.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="space-y-4">
          {!profile ? (
            <div className="space-y-1.5">
              <Label htmlFor="llm-preset">Provider template</Label>
              <Select value={form.preset} onValueChange={applyPreset}>
                <SelectTrigger id="llm-preset" className="w-full">
                  <SelectValue placeholder="Choose a template (optional)" />
                </SelectTrigger>
                <SelectContent>
                  {LLM_CONNECTION_PRESETS.map((p) => (
                    <SelectItem key={p.id} value={p.id}>
                      {p.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              {form.preset ? (
                <p className="text-muted-foreground text-xs">
                  {LLM_CONNECTION_PRESETS.find((p) => p.id === form.preset)?.description} Model can be fetched from the
                  provider or entered manually.
                </p>
              ) : (
                <p className="text-muted-foreground text-xs">
                  Templates only fill format and base URL. You can connect any compatible server.
                </p>
              )}
            </div>
          ) : null}

          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label htmlFor="llm-name">Connection name</Label>
              <Input
                id="llm-name"
                value={form.name}
                onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
                placeholder="e.g. local-ollama or work-claude"
                maxLength={80}
                required
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="llm-format">Format</Label>
              <Select value={form.format} onValueChange={(v) => changeFormat(v as LLMFormat)}>
                <SelectTrigger id="llm-format" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {FORMATS.map((f) => (
                    <SelectItem key={f} value={f}>
                      {LLM_FORMAT_LABELS[f]}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <p className="text-muted-foreground text-xs">{LLM_FORMAT_HINTS[form.format]}</p>
            </div>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="llm-base">Base URL</Label>
            <Input
              id="llm-base"
              value={form.base_url}
              onChange={(e) => setForm((f) => ({ ...f, base_url: e.target.value }))}
              placeholder={defaultBaseURL(form.format)}
              maxLength={500}
            />
            <p className="text-muted-foreground text-xs">
              Leave empty to use the provider default ({defaultBaseURL(form.format)}). Trailing slashes are normalized.
            </p>
          </div>

          <div className="space-y-1.5">
            <div className="flex flex-wrap items-end justify-between gap-2">
              <Label htmlFor="llm-model">Model</Label>
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={fetchModels}
                disabled={modelsBusy || !keyReady}
                title={!keyReady ? "Enter an API key or use a local endpoint first" : "Query the provider model list"}
              >
                {modelsBusy ? "Fetching…" : "Fetch models"}
              </Button>
            </div>
            <Input
              id="llm-model"
              value={form.model}
              onChange={(e) => setForm((f) => ({ ...f, model: e.target.value }))}
              placeholder="Type a model id or fetch the provider catalogue"
              maxLength={200}
              required
            />
            {models.length > 0 ? (
              <Select value={form.model} onValueChange={(v) => setForm((f) => ({ ...f, model: v }))}>
                <SelectTrigger className="w-full">
                  <SelectValue placeholder={`Pick from ${models.length} discovered model(s)`} />
                </SelectTrigger>
                <SelectContent>
                  {models.map((m) => (
                    <SelectItem key={m} value={m}>
                      {m}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : null}
            {modelsMsg ? <p className="text-muted-foreground text-xs">{modelsMsg}</p> : null}
            {modelsError ? <p className="text-destructive text-xs">{modelsError}</p> : null}
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="llm-key">API key</Label>
            <Input
              id="llm-key"
              type="password"
              autoComplete="new-password"
              value={form.api_key}
              onChange={(e) => setForm((f) => ({ ...f, api_key: e.target.value, clear_api_key: false }))}
              disabled={form.clear_api_key}
              placeholder={
                hasStoredKey
                  ? `Stored key ${profile?.api_key_hint} — leave blank to keep`
                  : keyOptional
                    ? "Optional for local endpoints"
                    : "Enter API key"
              }
              maxLength={2000}
            />
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="text-muted-foreground text-xs">
                {keyOptional
                  ? "This endpoint is local or Ollama; a key is optional and only sent if present."
                  : "Keys are stored in PostgreSQL and never serialized back to the browser."}
              </p>
              {hasStoredKey ? (
                <label className="flex items-center gap-2 text-xs">
                  <input
                    type="checkbox"
                    className="accent-primary"
                    checked={form.clear_api_key}
                    onChange={(e) =>
                      setForm((f) => ({
                        ...f,
                        clear_api_key: e.target.checked,
                        api_key: e.target.checked ? "" : f.api_key,
                      }))
                    }
                  />
                  Clear stored key
                </label>
              ) : null}
            </div>
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label htmlFor="llm-max">Max output tokens</Label>
              <Input
                id="llm-max"
                type="number"
                min={0}
                max={32768}
                step={64}
                value={form.max_tokens}
                onChange={(e) => setForm((f) => ({ ...f, max_tokens: Number(e.target.value) || 0 }))}
              />
              <p className="text-muted-foreground text-xs">0 uses the provider default; otherwise 64–32768.</p>
            </div>
            <div className="flex items-start gap-2 pt-6">
              <Switch
                id="llm-activate"
                checked={profile?.is_active ? true : form.activate}
                disabled={!!profile?.is_active}
                onCheckedChange={(v) => setForm((f) => ({ ...f, activate: v }))}
              />
              <div className="space-y-0.5">
                <Label htmlFor="llm-activate">
                  {profile?.is_active ? "Active connection (applied now)" : "Set as active connection"}
                </Label>
                <p className="text-muted-foreground text-xs">
                  Activating switches Flagstone to this model immediately without a restart.
                </p>
              </div>
            </div>
          </div>

          {testError ? <ErrorAlert message={testError} /> : null}
          {testResult ? (
            <Alert>
              <CheckCircle2 />
              <AlertTitle>Connection test passed · {testResult.model || form.model}</AlertTitle>
              <AlertDescription className="space-y-1">
                <pre className="whitespace-pre-wrap rounded-lg bg-muted p-2.5 font-mono text-xs text-foreground">
                  {testResult.content}
                </pre>
                <p className="text-xs">{testResult.total_tokens} tokens used in this test.</p>
              </AlertDescription>
            </Alert>
          ) : null}
          {error ? <ErrorAlert message={error} /> : null}

          <DialogFooter className="gap-2 sm:justify-between">
            <Button
              type="button"
              variant="outline"
              onClick={testConnection}
              disabled={testBusy || busy || !form.model.trim() || !keyReady}
            >
              <PlayCircle /> {testBusy ? "Testing…" : "Test connection"}
            </Button>
            <div className="flex flex-wrap gap-2">
              <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                Cancel
              </Button>
              <Button type="submit" disabled={busy || !form.name.trim() || !form.model.trim() || !keyReady}>
                {busy ? "Saving…" : profile ? "Save connection" : "Add connection"}
              </Button>
            </div>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export default function LLMPage() {
  const { data, loading, error, reload } = useAsyncData(async () => {
    const [provider, usage, profiles] = await Promise.all([
      api.providerStatus(),
      api.providerUsage(100),
      api.listLLMProfiles(),
    ]);
    return {
      provider,
      summary: usage.summary,
      usage: usage.usage,
      profiles: profiles.profiles,
      activeId: profiles.active_id,
    };
  });
  const [prompt, setPrompt] = React.useState("Reply with the single word OK.");
  const [busy, setBusy] = React.useState(false);
  const [testError, setTestError] = React.useState("");
  const [result, setResult] = React.useState<ProviderResult | null>(null);
  const [actionBusy, setActionBusy] = React.useState<string | null>(null);
  const [actionError, setActionError] = React.useState("");
  const [notice, setNotice] = React.useState("");
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<LLMProfile | null>(null);
  const [quickTests, setQuickTests] = React.useState<
    Record<number, { busy?: boolean; ok?: boolean; text?: string; error?: string }>
  >({});

  async function handleTest(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setTestError("");
    setResult(null);
    try {
      const res = await api.testProvider(prompt);
      setResult(res.result);
      await reload(true);
    } catch (err) {
      setTestError(err instanceof Error ? err.message : "Provider test failed.");
      await reload(true);
    } finally {
      setBusy(false);
    }
  }

  async function handleActivate(profile: LLMProfile) {
    setActionBusy(`activate-${profile.id}`);
    setActionError("");
    setNotice("");
    try {
      await api.activateLLMProfile(profile.id);
      notifyRefresh();
      await reload(true);
      setNotice(`Activated ${profile.name}. New model calls use this connection immediately.`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "Activation failed.");
    } finally {
      setActionBusy(null);
    }
  }

  async function handleDelete(profile: LLMProfile) {
    if (!window.confirm(`Delete saved connection "${profile.name}"? This cannot be undone.`)) return;
    setActionBusy(`delete-${profile.id}`);
    setActionError("");
    setNotice("");
    try {
      await api.deleteLLMProfile(profile.id);
      notifyRefresh();
      await reload(true);
      setNotice(`Deleted ${profile.name}.`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "Delete failed.");
    } finally {
      setActionBusy(null);
    }
  }

  async function handleQuickTest(profile: LLMProfile) {
    setQuickTests((t) => ({ ...t, [profile.id]: { busy: true } }));
    try {
      const res = await api.testLLMConnection({ profile_id: profile.id, prompt: "Reply with the single word OK." });
      setQuickTests((t) => ({
        ...t,
        [profile.id]: {
          ok: true,
          text: `${res.result.model || profile.model} replied: ${res.result.content.slice(0, 160)} (${res.result.total_tokens} tokens)`,
        },
      }));
      await reload(true);
    } catch (err) {
      setQuickTests((t) => ({
        ...t,
        [profile.id]: { ok: false, error: err instanceof Error ? err.message : "Test failed." },
      }));
    }
  }

  const provider = data?.provider;
  const summary = data?.summary;
  const records = data?.usage ?? [];
  const profiles = data?.profiles ?? [];

  // Real per-day token/call totals from persisted provider_usage records.
  const daily = React.useMemo(() => {
    const days: { label: string; calls: number; tokens: number; failed: number }[] = [];
    for (let i = 6; i >= 0; i--) {
      const d = new Date();
      d.setHours(0, 0, 0, 0);
      d.setDate(d.getDate() - i);
      days.push({ label: d.toLocaleDateString(undefined, { weekday: "short" }), calls: 0, tokens: 0, failed: 0 });
    }
    const start = new Date();
    start.setHours(0, 0, 0, 0);
    start.setDate(start.getDate() - 6);
    for (const r of records) {
      const ts = new Date(r.ts);
      if (Number.isNaN(ts.getTime()) || ts < start) continue;
      const idx = Math.floor((ts.getTime() - start.getTime()) / 86400000);
      if (idx >= 0 && idx < 7) {
        days[idx].calls += 1;
        days[idx].tokens += r.total_tokens;
        if (!r.ok) days[idx].failed += 1;
      }
    }
    return days;
  }, [records]);
  const maxTokens = Math.max(1, ...daily.map((d) => d.tokens));

  const sourceLabel =
    provider?.source === "profile"
      ? `saved connection${provider.profile_name ? ` · ${provider.profile_name}` : ""}`
      : provider?.source === "environment"
        ? "environment variables (FLAGSTONE_LLM_*)"
        : "none";

  return (
    <div className="space-y-6">
      <PageHeader
        title="Models & LLM"
        description="Connect the real model providers Flagstone uses for autonomous challenge solving. Connections apply immediately with no restart."
        actions={
          <>
            <Button
              size="sm"
              onClick={() => {
                setEditing(null);
                setDialogOpen(true);
              }}
            >
              <Plus /> Add connection
            </Button>
            <Button variant="outline" size="sm" onClick={() => reload()} disabled={loading}>
              <RefreshCw className={loading ? "animate-spin" : ""} /> Refresh
            </Button>
          </>
        }
      />

      {error ? <ErrorAlert message={error} onRetry={() => reload()} /> : null}
      {actionError ? <ErrorAlert message={actionError} /> : null}
      {notice ? (
        <Alert>
          <CheckCircle2 />
          <AlertTitle>Connection updated</AlertTitle>
          <AlertDescription>{notice}</AlertDescription>
        </Alert>
      ) : null}

      {loading && !data ? (
        <TableSkeleton rows={6} />
      ) : provider ? (
        <>
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <Card size="sm">
              <CardHeader>
                <CardDescription>Active status</CardDescription>
                <CardTitle className="flex items-center gap-2 text-base">
                  <Brain className="size-4" />
                  <Badge variant={provider.configured ? "default" : "outline"}>
                    {provider.configured ? "connected" : "not connected"}
                  </Badge>
                </CardTitle>
                <CardDescription className="text-xs">
                  Source: {sourceLabel}
                  {provider.fallbacks > 0 ? ` · ${provider.fallbacks} automatic fallback${provider.fallbacks === 1 ? "" : "s"}` : ""}
                </CardDescription>
              </CardHeader>
            </Card>
            <Card size="sm">
              <CardHeader>
                <CardDescription>Model</CardDescription>
                <CardTitle className="break-all font-mono text-sm">{provider.model || "—"}</CardTitle>
                <CardDescription className="text-xs">{provider.format || provider.provider}</CardDescription>
              </CardHeader>
            </Card>
            <Card size="sm">
              <CardHeader>
                <CardDescription>Authentication</CardDescription>
                <CardTitle className="text-base">
                  {provider.has_api_key ? "API key stored" : provider.key_optional ? "Key optional" : "Key missing"}
                </CardTitle>
                <CardDescription className="text-xs">
                  Keys stay server-side; each solver run gets its own bounded call and token budget.
                </CardDescription>
              </CardHeader>
            </Card>
            <Card size="sm">
              <CardHeader>
                <CardDescription>Persisted usage</CardDescription>
                <CardTitle className="text-base tabular-nums">
                  {summary?.calls ?? 0} calls · {summary?.total_tokens ?? 0} tokens
                </CardTitle>
                <CardDescription className="text-xs">{summary?.failed_calls ?? 0} failed calls</CardDescription>
              </CardHeader>
            </Card>
          </div>

          {!provider.configured ? (
            <Alert>
              <ShieldAlert />
              <AlertTitle>No model connection is active</AlertTitle>
              <AlertDescription>
                Add and activate a model connection below, or set FLAGSTONE_LLM_BASE_URL, FLAGSTONE_LLM_MODEL, and
                FLAGSTONE_LLM_API_KEY. Managing challenges and approvals still works without a model; solver runs
                and completion tests return HTTP 503 until a real connection is active.
              </AlertDescription>
            </Alert>
          ) : null}

          <Card>
            <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
              <div className="space-y-1.5">
                <CardTitle>Saved model connections</CardTitle>
                <CardDescription>
                  Persisted in PostgreSQL. Active connection switches immediately; keys never leave the server after
                  saving.
                </CardDescription>
              </div>
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setEditing(null);
                  setDialogOpen(true);
                }}
              >
                <Plus /> Add connection
              </Button>
            </CardHeader>
            <CardContent>
              {profiles.length === 0 ? (
                <EmptyState
                  icon={<KeyRound className="size-5" />}
                  title="No saved connections yet"
                  description={
                    provider.configured && provider.source === "environment"
                      ? "Environment variables are currently driving the model. Add a connection below to manage and switch providers from the UI."
                      : "Add your first connection — for example Ollama on this machine, an OpenAI-compatible endpoint, Anthropic, OpenRouter, or DeepSeek."
                  }
                  action={
                    <Button
                      size="sm"
                      onClick={() => {
                        setEditing(null);
                        setDialogOpen(true);
                      }}
                    >
                      <Plus /> Add connection
                    </Button>
                  }
                />
              ) : (
                <div className="space-y-3">
                  {profiles.map((p) => {
                    const qt = quickTests[p.id];
                    return (
                      <div key={p.id} className="rounded-xl border p-4">
                        <div className="flex flex-wrap items-start justify-between gap-3">
                          <div className="min-w-0 space-y-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="font-medium">{p.name}</span>
                              {p.is_active ? <Badge>active</Badge> : <Badge variant="outline">fallback</Badge>}
                              <Badge variant="outline">{formatLabel(p.format)}</Badge>
                            </div>
                            <p className="text-muted-foreground break-all font-mono text-xs">{p.base_url}</p>
                            {!p.is_active ? (
                              <p className="text-muted-foreground text-[11px]">Used automatically if the active connection fails.</p>
                            ) : null}
                          </div>
                          <div className="flex flex-wrap items-center gap-1.5">
                            {!p.is_active ? (
                              <Button
                                size="xs"
                                variant="outline"
                                onClick={() => handleActivate(p)}
                                disabled={actionBusy !== null}
                              >
                                {actionBusy === `activate-${p.id}` ? "Activating…" : "Activate"}
                              </Button>
                            ) : null}
                            <Button
                              size="xs"
                              variant="outline"
                              onClick={() => handleQuickTest(p)}
                              disabled={!!qt?.busy || actionBusy !== null}
                            >
                              <PlayCircle /> {qt?.busy ? "Testing…" : "Test"}
                            </Button>
                            <Button
                              size="xs"
                              variant="outline"
                              onClick={() => {
                                setEditing(p);
                                setDialogOpen(true);
                              }}
                              disabled={actionBusy !== null}
                            >
                              <Pencil /> Edit
                            </Button>
                            <Button
                              size="xs"
                              variant="outline"
                              onClick={() => handleDelete(p)}
                              disabled={p.is_active || actionBusy !== null}
                              title={p.is_active ? "Activate another connection before deleting the active one" : "Delete connection"}
                            >
                              <Trash2 /> Delete
                            </Button>
                          </div>
                        </div>
                        <div className="mt-3 grid gap-2 text-sm sm:grid-cols-2 lg:grid-cols-4">
                          <div>
                            <span className="text-muted-foreground text-xs">Model</span>
                            <p className="break-all font-mono text-xs">{p.model}</p>
                          </div>
                          <div>
                            <span className="text-muted-foreground text-xs">API key</span>
                            <p className="font-mono text-xs">
                              {p.api_key_hint
                                ? p.api_key_hint
                                : p.format === "ollama" || isLocalBaseURL(p.base_url)
                                  ? "not required (local)"
                                  : "not set"}
                            </p>
                          </div>
                          <div>
                            <span className="text-muted-foreground text-xs">Max output tokens</span>
                            <p className="text-xs">{p.max_tokens > 0 ? p.max_tokens : "provider default"}</p>
                          </div>
                          <div>
                            <span className="text-muted-foreground text-xs">Updated</span>
                            <p className="text-xs">{fmtTime(p.updated_at)}</p>
                          </div>
                        </div>
                        {qt && !qt.busy ? (
                          qt.ok ? (
                            <p className="mt-3 flex items-start gap-1.5 text-emerald-700 text-xs dark:text-emerald-300">
                              <CheckCircle2 className="mt-0.5 size-3.5 shrink-0" />
                              <span>{qt.text}</span>
                            </p>
                          ) : (
                            <p className="text-destructive mt-3 text-xs">Test failed: {qt.error}</p>
                          )
                        ) : null}
                      </div>
                    );
                  })}
                </div>
              )}
            </CardContent>
          </Card>

          <div className="grid gap-4 lg:grid-cols-3">
            <Card className="lg:col-span-2">
              <CardHeader>
                <CardTitle>Token usage — last 7 days</CardTitle>
                <CardDescription>Bars show real persisted provider tokens per day.</CardDescription>
              </CardHeader>
              <CardContent>
                <div className="flex h-44 items-end gap-3">
                  {daily.map((d) => (
                    <div key={d.label} className="flex min-w-0 flex-1 flex-col items-center gap-1.5">
                      <span className="text-muted-foreground text-[10px] tabular-nums">{d.tokens}</span>
                      <div className="flex h-28 w-full items-end rounded-md bg-muted/40">
                        <div
                          className={`w-full rounded-md ${d.failed > 0 ? "bg-amber-500/70" : "bg-primary/70"}`}
                          style={{ height: `${Math.max(3, (d.tokens / maxTokens) * 100)}%` }}
                          title={`${d.label}: ${d.calls} calls, ${d.tokens} tokens, ${d.failed} failed`}
                        />
                      </div>
                      <span className="text-muted-foreground text-xs">{d.label}</span>
                    </div>
                  ))}
                </div>
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>Active connection</CardTitle>
                <CardDescription>
                  {provider.source === "profile"
                    ? "Driven by a saved connection. Edit or switch it above."
                    : provider.source === "environment"
                      ? "Fallback to FLAGSTONE_LLM_* environment variables."
                      : "No model is configured yet."}
                </CardDescription>
              </CardHeader>
              <CardContent className="space-y-2 text-sm">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-muted-foreground">Format</span>
                  <span className="font-mono">{provider.format || provider.provider}</span>
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-muted-foreground">Model</span>
                  <span className="break-all font-mono text-xs">{provider.model || "—"}</span>
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-muted-foreground">Base URL</span>
                  <span className="break-all font-mono text-xs">{provider.base_url || "—"}</span>
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-muted-foreground">API key</span>
                  <span className="font-mono text-xs">
                    {provider.has_api_key ? "stored server-side" : provider.key_optional ? "not required" : "not set"}
                  </span>
                </div>
                {!provider.configured ? (
                  <Alert className="mt-3">
                    <ShieldAlert />
                    <AlertTitle>Provider not configured</AlertTitle>
                    <AlertDescription>
                      Solver runs and tests stay blocked until a connection is active.
                    </AlertDescription>
                  </Alert>
                ) : null}
              </CardContent>
            </Card>
          </div>

          <div className="grid gap-4 lg:grid-cols-2">
            <Card>
              <CardHeader>
                <CardTitle>Test active connection</CardTitle>
                <CardDescription>One bounded real request; every attempt is recorded in usage.</CardDescription>
              </CardHeader>
              <CardContent>
                <form onSubmit={handleTest} className="space-y-4">
                  <div className="space-y-1.5">
                    <Label htmlFor="provider-prompt">Prompt</Label>
                    <Textarea
                      id="provider-prompt"
                      value={prompt}
                      onChange={(e) => setPrompt(e.target.value)}
                      rows={3}
                      maxLength={500}
                    />
                  </div>
                  {testError ? <ErrorAlert message={testError} /> : null}
                  {result ? (
                    <Alert>
                      <CheckCircle2 />
                      <AlertTitle>Completion received</AlertTitle>
                      <AlertDescription className="space-y-1">
                        <pre className="whitespace-pre-wrap rounded-lg bg-muted p-2.5 font-mono text-xs text-foreground">
                          {result.content}
                        </pre>
                        <p className="text-xs">
                          model {result.model} · {result.total_tokens} tokens · {result.calls_used} calls used
                        </p>
                      </AlertDescription>
                    </Alert>
                  ) : null}
                  <Button type="submit" size="sm" disabled={busy || !prompt.trim() || !provider.configured}>
                    <PlayCircle /> {busy ? "Calling provider…" : "Run test completion"}
                  </Button>
                </form>
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>Recent usage records</CardTitle>
                <CardDescription>Persisted in PostgreSQL provider_usage.</CardDescription>
              </CardHeader>
              <CardContent>
                {records.length === 0 ? (
                  <p className="text-muted-foreground text-sm">No provider calls recorded yet.</p>
                ) : (
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Time</TableHead>
                        <TableHead>Model</TableHead>
                        <TableHead>Tokens</TableHead>
                        <TableHead>Result</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {records.slice(0, 8).map((r) => (
                        <TableRow key={r.id}>
                          <TableCell className="text-muted-foreground text-xs">{fmtTime(r.ts)}</TableCell>
                          <TableCell className="font-mono text-xs">{r.model || "—"}</TableCell>
                          <TableCell className="tabular-nums">{r.total_tokens}</TableCell>
                          <TableCell>
                            <StatusBadge value={r.ok ? "completed" : "failed"} />
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                )}
              </CardContent>
            </Card>
          </div>
        </>
      ) : null}

      <ConnectionDialog
        open={dialogOpen}
        profile={editing}
        onOpenChange={(v) => {
          setDialogOpen(v);
          if (!v) setEditing(null);
        }}
        onSaved={() => {
          void reload(true);
        }}
      />
    </div>
  );
}
