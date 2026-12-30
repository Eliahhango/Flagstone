"use client";

import * as React from "react";
import Link from "next/link";

import {
  ArrowLeft,
  ArrowRight,
  Globe,
  LogIn,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  Trash2,
} from "lucide-react";

import { PageHeader } from "@/components/shared/page-header";
import { EmptyState, ErrorAlert, TableSkeleton } from "@/components/shared/states";
import { StatusBadge } from "@/components/shared/status-badge";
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
import { useAsyncData } from "@/hooks/use-async-data";
import {
  api,
  notifyRefresh,
  type Platform,
  type PlatformChallenge,
  type PlatformPage,
} from "@/lib/api";
import { fmtTime } from "@/lib/utils";

interface PlatformForm {
  name: string;
  kind: string;
  base_url: string;
  username: string;
  auth_mode: string;
  password: string;
  api_token: string;
  auto_solve: boolean;
  auto_submit: boolean;
  flag_regex: string;
  reconnect: boolean;
}

const EMPTY_FORM: PlatformForm = {
  name: "",
  kind: "ctfd",
  base_url: "",
  username: "",
  auth_mode: "password",
  password: "",
  api_token: "",
  auto_solve: false,
  auto_submit: true,
  flag_regex: "",
  reconnect: false,
};

export default function PlatformsPage() {
  const { data: listData, loading, error, reload } = useAsyncData(() => api.listPlatforms());

  const [selectedId, setSelectedId] = React.useState<number | null>(null);
  const [platform, setPlatform] = React.useState<Platform | null>(null);
  const [challenges, setChallenges] = React.useState<PlatformChallenge[]>([]);
  const [detailLoading, setDetailLoading] = React.useState(false);
  const [detailError, setDetailError] = React.useState("");
  const [actionError, setActionError] = React.useState("");
  const [actionNote, setActionNote] = React.useState("");
  const [busyAction, setBusyAction] = React.useState("");

  const [browsePath, setBrowsePath] = React.useState("/challenges");
  const [page, setPage] = React.useState<PlatformPage | null>(null);
  const [browseLoading, setBrowseLoading] = React.useState(false);
  const [browseError, setBrowseError] = React.useState("");

  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<Platform | null>(null);
  const [form, setForm] = React.useState<PlatformForm>(EMPTY_FORM);
  const [formError, setFormError] = React.useState("");
  const [saving, setSaving] = React.useState(false);

  const platforms = listData?.platforms ?? [];
  const isTokenMode = form.kind === "rctf" || form.auth_mode === "token";

  React.useEffect(() => {
    if (selectedId === null && platforms.length > 0) {
      setSelectedId(platforms[0].id);
    }
  }, [platforms, selectedId]);

  const loadDetail = React.useCallback(async (id: number, silent = false) => {
    if (!silent) setDetailLoading(true);
    setDetailError("");
    try {
      const res = await api.getPlatform(id);
      setPlatform(res.platform);
      setChallenges(res.challenges ?? []);
    } catch (err) {
      setDetailError(err instanceof Error ? err.message : "Failed to load platform.");
    } finally {
      setDetailLoading(false);
    }
  }, []);

  React.useEffect(() => {
    if (selectedId === null) {
      setPlatform(null);
      setChallenges([]);
      setPage(null);
      return;
    }
    setPage(null);
    setBrowsePath("/challenges");
    setActionError("");
    setActionNote("");
    void loadDetail(selectedId);
  }, [selectedId, loadDetail]);

  const loadPage = React.useCallback(async (id: number, path: string) => {
    setBrowseLoading(true);
    setBrowseError("");
    try {
      const res = await api.browsePlatform(id, path);
      setPage(res);
      setBrowsePath(res.path || path);
    } catch (err) {
      setBrowseError(err instanceof Error ? err.message : "Could not load page.");
    } finally {
      setBrowseLoading(false);
    }
  }, []);

  React.useEffect(() => {
    if (selectedId !== null && platform && platform.has_session) {
      void loadPage(selectedId, "/challenges");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedId, platform?.has_session]);

  function selectPlatform(id: number) {
    setSelectedId(id);
  }

  async function refreshAll() {
    if (selectedId !== null) await loadDetail(selectedId, true);
    await reload(true);
  }

  function openCreate() {
    setEditing(null);
    setForm(EMPTY_FORM);
    setFormError("");
    setDialogOpen(true);
  }

  function openEdit(p: Platform) {
    setEditing(p);
    setForm({
      name: p.name,
      kind: p.kind,
      base_url: p.base_url,
      username: p.username,
      auth_mode: p.kind === "rctf" ? "token" : p.auth_mode,
      password: "",
      api_token: "",
      auto_solve: p.auto_solve,
      auto_submit: p.auto_submit,
      flag_regex: p.flag_regex,
      reconnect: false,
    });
    setFormError("");
    setDialogOpen(true);
  }

  async function submitForm(e: React.FormEvent) {
    e.preventDefault();
    setSaving(true);
    setFormError("");
    try {
      const kind = form.kind;
      const auth_mode = kind === "rctf" ? "token" : form.auth_mode;
      const payload = {
        name: form.name,
        kind,
        base_url: form.base_url,
        username: form.username,
        auth_mode,
        password: form.password,
        api_token: form.api_token,
        auto_solve: form.auto_solve,
        auto_submit: form.auto_submit,
        flag_regex: form.flag_regex,
        reconnect: editing ? form.reconnect || Boolean(form.password || form.api_token) : false,
      };
      let targetId: number | null = editing ? editing.id : null;
			if (editing) {
				await api.updatePlatform(editing.id, payload);
			} else {
				const res = await api.createPlatform(payload);
				targetId = res.platform.id;
				setSelectedId(targetId);
			}
			notifyRefresh();
			await reload(true);
			if (targetId !== null) {
				await loadDetail(targetId, true);
			}
			setDialogOpen(false);
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "Save failed.");
    } finally {
      setSaving(false);
    }
  }

  async function runAction(name: string, fn: () => Promise<void>) {
    setBusyAction(name);
    setActionError("");
    setActionNote("");
    try {
      await fn();
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "Action failed.");
    } finally {
      setBusyAction("");
    }
  }

  async function reconnect(p: Platform) {
    await runAction("connect", async () => {
      await api.connectPlatform(p.id);
      await refreshAll();
      setActionNote("Reconnected and refreshed the platform session.");
    });
  }

  async function sync(p: Platform) {
    await runAction("sync", async () => {
      const res = await api.syncPlatform(p.id);
      await refreshAll();
      setActionNote(`Synced ${res.synced} challenge${res.synced === 1 ? "" : "s"}.`);
      if (p.has_session) await loadPage(p.id, browsePath || "/challenges");
    });
  }

  async function remove(p: Platform) {
    if (!window.confirm(`Delete platform "${p.name}" and its stored session? Imported challenges stay.`)) return;
    await runAction("delete", async () => {
      await api.deletePlatform(p.id);
      setSelectedId(null);
      setPlatform(null);
      await reload(true);
    });
  }

  async function importChallenge(remote: PlatformChallenge, startRun: boolean) {
    if (!platform) return;
    await runAction(`import-${remote.remote_id}`, async () => {
      const res = await api.importPlatformChallenge(platform.id, remote.remote_id, {
        start_run: startRun,
        max_steps: 12,
      });
      await refreshAll();
      if (res.already_imported) {
        setActionNote(`Challenge "${res.challenge.title}" was already imported as #${res.challenge.id}.`);
      } else if (res.run) {
        setActionNote(
          `Imported "${res.challenge.title}" as challenge #${res.challenge.id} and started solver run #${res.run.id}.`,
        );
      } else {
        const runErr = res.run_error ? ` Solver not started: ${res.run_error}` : "";
        setActionNote(`Imported "${res.challenge.title}" as challenge #${res.challenge.id}.${runErr}`);
      }
    });
  }

  async function solveBatch(p: Platform) {
    await runAction("batch", async () => {
      const res = await api.solvePlatformBatch(p.id, { limit: 1, max_steps: 12 });
      await refreshAll();
      if (res.started === 0) {
        setActionNote("No unsolved, not-yet-imported challenge was found. Sync and inspect the list.");
      } else {
        const first = res.results.find((r) => r.challenge_id);
        setActionNote(
          first
            ? `Imported "${first.title}" as challenge #${first.challenge_id}${first.run ? ` and started run #${first.run.id}` : ""}.`
            : "Batch import finished; inspect the results.",
        );
      }
    });
  }

  return (
    <div className="space-y-4">
      <PageHeader
        title="Platforms"
        description="Connect your own CTF platform account, browse platform pages with that session, then import and auto-solve challenges without uploading files by hand. Credentials and session cookies stay encrypted on the server and are never returned by the API."
        actions={
          <>
            <Button size="sm" onClick={openCreate}>
              <Plus /> Connect platform
            </Button>
            <Button variant="outline" size="sm" onClick={() => reload()} disabled={loading}>
              <RefreshCw className={loading && listData ? "animate-spin" : ""} /> Refresh
            </Button>
          </>
        }
      />

      {error ? <ErrorAlert message={error} onRetry={() => reload()} /> : null}

      {!listData && loading ? (
        <TableSkeleton rows={5} />
      ) : platforms.length === 0 ? (
        <EmptyState
          icon={<Globe className="size-5" />}
          title="No CTF platforms connected"
          description="Add a CTFd or rCTF platform with your username/password, API token, or team token. Flagstone logs in from the server, keeps the session encrypted, and uses it to list and import challenges."
          action={
            <Button size="sm" onClick={openCreate}>
              <Plus /> Connect platform
            </Button>
          }
        />
      ) : (
        <div className="grid gap-4 lg:grid-cols-12">
          <Card className="lg:col-span-4">
            <CardHeader>
              <CardTitle className="text-base">Connected platforms</CardTitle>
              <CardDescription>{platforms.length} platform connection{platforms.length === 1 ? "" : "s"}</CardDescription>
            </CardHeader>
            <CardContent>
              <div className="space-y-2">
                {platforms.map((p) => {
                  const active = p.id === selectedId;
                  return (
                    <button
                      key={p.id}
                      type="button"
                      onClick={() => selectPlatform(p.id)}
                      className={`w-full rounded-lg border px-3 py-2.5 text-left transition-colors ${
                        active ? "border-primary bg-primary/5" : "hover:border-primary/40"
                      }`}
                    >
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <p className="truncate font-medium text-sm">{p.name}</p>
                          <p className="truncate text-muted-foreground text-xs">{p.base_url}</p>
                        </div>
                        <StatusBadge value={p.status} />
                      </div>
                      <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                        <Badge variant="outline" className="text-[10px] uppercase">
                          {p.kind}
                        </Badge>
                        <Badge variant="outline" className="text-[10px]">
                          {p.auth_mode === "token" ? "token" : "password"} login
                        </Badge>
                        {p.auto_submit ? (
                          <Badge variant="outline" className="text-[10px]">
                            remote verify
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
            {detailError ? <ErrorAlert message={detailError} onRetry={() => selectedId && loadDetail(selectedId)} /> : null}
            {actionError ? <ErrorAlert message={actionError} /> : null}
            {actionNote ? (
              <div className="rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-sm text-emerald-700 dark:text-emerald-300">
                {actionNote}
              </div>
            ) : null}
            {detailLoading && !platform ? (
              <TableSkeleton rows={6} />
            ) : platform ? (
              <>
                <Card>
                  <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0 space-y-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <CardTitle className="text-lg">{platform.name}</CardTitle>
                        <StatusBadge value={platform.status} />
                        <Badge variant="outline" className="text-[10px] uppercase">
                          {platform.kind}
                        </Badge>
                      </div>
                      <CardDescription className="break-all">
                        {platform.base_url}
                        {platform.username ? ` · user ${platform.username}` : ""}
                        {platform.last_sync_at ? ` · last sync ${fmtTime(platform.last_sync_at)}` : ""}
                      </CardDescription>
                      {platform.status_error ? (
                        <p className="text-destructive text-xs">{platform.status_error}</p>
                      ) : null}
                    </div>
                    <div className="flex flex-wrap gap-2">
                      <Button size="sm" variant="outline" onClick={() => reconnect(platform)} disabled={busyAction !== ""}>
                        <LogIn /> {busyAction === "connect" ? "Connecting…" : "Reconnect"}
                      </Button>
                      <Button size="sm" variant="outline" onClick={() => sync(platform)} disabled={busyAction !== ""}>
                        <RefreshCw className={busyAction === "sync" ? "animate-spin" : ""} /> Sync challenges
                      </Button>
                      <Button size="sm" variant="outline" onClick={() => openEdit(platform)}>
                        <Pencil /> Edit
                      </Button>
                      <Button size="sm" variant="destructive" onClick={() => remove(platform)} disabled={busyAction !== ""}>
                        <Trash2 /> Delete
                      </Button>
                    </div>
                  </CardHeader>
                  <CardContent className="flex flex-wrap items-center gap-2 text-xs">
                    <Badge variant="outline">
                      {platform.has_credential ? "credential stored (encrypted)" : "no credential stored"}
                    </Badge>
                    <Badge variant="outline">{platform.has_session ? "session stored (encrypted)" : "no session"}</Badge>
                    {platform.auto_solve ? <Badge variant="outline">auto-solve on import</Badge> : null}
                    <Badge variant="outline">
                      {platform.auto_submit ? "flags verified on the platform" : "flags need manual verification"}
                    </Badge>
                    {platform.flag_regex ? (
                      <Badge variant="outline" className="font-mono">
                        regex: {platform.flag_regex}
                      </Badge>
                    ) : null}
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle className="text-base">Session browser</CardTitle>
                    <CardDescription>
                      Pages load on the server through your encrypted platform session. The browser stays on the
                      platform host and shows readable text plus same-origin links.
                    </CardDescription>
                  </CardHeader>
                  <CardContent className="space-y-3">
                    <form
                      className="flex flex-wrap items-center gap-2"
                      onSubmit={(e) => {
                        e.preventDefault();
                        void loadPage(platform.id, browsePath);
                      }}
                    >
                      <Button
                        type="button"
                        size="icon"
                        variant="outline"
                        onClick={() => page && loadPage(platform.id, "/")}
                        title="Open platform root"
                      >
                        <ArrowLeft />
                      </Button>
                      <Input
                        value={browsePath}
                        onChange={(e) => setBrowsePath(e.target.value)}
                        placeholder="/challenges"
                        className="min-w-0 flex-1 font-mono text-xs"
                      />
                      <Button type="submit" size="sm" variant="outline" disabled={browseLoading}>
                        <ArrowRight /> Go
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() => loadPage(platform.id, browsePath)}
                        disabled={browseLoading}
                      >
                        <RotateCw className={browseLoading ? "animate-spin" : ""} /> Reload
                      </Button>
                    </form>
                    <div className="flex flex-wrap gap-1.5">
                      {["/", "/challenges", "/scoreboard"].map((p) => (
                        <Button
                          key={p}
                          size="xs"
                          variant="outline"
                          onClick={() => {
                            setBrowsePath(p);
                            void loadPage(platform.id, p);
                          }}
                        >
                          {p}
                        </Button>
                      ))}
                    </div>
                    {browseError ? <ErrorAlert message={browseError} /> : null}
                    {page ? (
                      <div className="space-y-3">
                        <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                          <span className="font-medium">{page.title || "(untitled page)"}</span>
                          <span className="break-all font-mono text-muted-foreground">{page.url}</span>
                        </div>
                        {page.links.length > 0 ? (
                          <div className="flex max-h-40 flex-wrap gap-1.5 overflow-auto rounded-lg border bg-muted/20 p-2">
                            {page.links.map((l) => (
                              <Button
                                key={l.path + l.url}
                                size="xs"
                                variant="outline"
                                onClick={() => {
                                  setBrowsePath(l.path);
                                  void loadPage(platform.id, l.path);
                                }}
                              >
                                {l.text || l.path}
                              </Button>
                            ))}
                          </div>
                        ) : null}
                        <pre className="max-h-[50vh] overflow-auto whitespace-pre-wrap rounded-lg border bg-muted/30 p-3 font-mono text-xs">
                          {page.text || "(empty page)"}
                        </pre>
                      </div>
                    ) : browseLoading ? (
                      <p className="text-muted-foreground text-sm">Loading platform page…</p>
                    ) : (
                      <p className="text-muted-foreground text-sm">
                        {platform.has_session
                          ? "Enter a path and press Go to load the page through your session."
                          : "Reconnect the platform to create a session before browsing."}
                      </p>
                    )}
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
                    <div className="space-y-1">
                      <CardTitle className="text-base">Platform challenges</CardTitle>
                      <CardDescription>
                        Synced list from the platform. Import downloads the description and attachments into a local
                        workspace; Solve also starts the solver. Unsolved remote challenges can be verified on the
                        platform when remote verification is enabled.
                      </CardDescription>
                    </div>
                    <Button size="sm" variant="outline" onClick={() => solveBatch(platform)} disabled={busyAction !== ""}>
                      <Play /> {busyAction === "batch" ? "Solving…" : "Solve next unsolved"}
                    </Button>
                  </CardHeader>
                  <CardContent>
                    {challenges.length === 0 ? (
                      <p className="text-muted-foreground text-sm">
                        No synced challenges yet. Press Sync challenges to load the list from {platform.name}.
                      </p>
                    ) : (
                      <div className="space-y-2">
                        {challenges.map((ch) => {
                          const importing = busyAction === `import-${ch.remote_id}`;
                          return (
                            <div key={ch.remote_id} className="rounded-lg border px-3 py-2.5">
                              <div className="flex flex-wrap items-start justify-between gap-2">
                                <div className="min-w-0">
                                  <div className="flex flex-wrap items-center gap-2">
                                    <p className="font-medium text-sm">{ch.title || `Challenge ${ch.remote_id}`}</p>
                                    {ch.solved ? (
                                      <Badge variant="outline" className="text-[10px]">
                                        solved remotely
                                      </Badge>
                                    ) : null}
                                    {ch.imported_challenge_id ? (
                                      <Link
                                        href={`/challenges/?id=${ch.imported_challenge_id}`}
                                        className="text-primary text-xs underline-offset-2 hover:underline"
                                      >
                                        local #{ch.imported_challenge_id}
                                      </Link>
                                    ) : null}
                                  </div>
                                  <p className="text-muted-foreground text-xs">
                                    {ch.category} · {ch.value} pts
                                    {ch.files.length > 0 ? ` · ${ch.files.length} file${ch.files.length === 1 ? "" : "s"}` : ""}
                                    {ch.connection_info ? ` · ${ch.connection_info}` : ""}
                                  </p>
                                  {ch.description ? (
                                    <p className="mt-1 line-clamp-2 text-muted-foreground text-xs">{ch.description}</p>
                                  ) : null}
                                </div>
                                <div className="flex shrink-0 flex-wrap gap-2">
                                  <Button
                                    size="xs"
                                    variant="outline"
                                    onClick={() => importChallenge(ch, false)}
                                    disabled={busyAction !== ""}
                                  >
                                    {importing ? "Working…" : ch.imported_challenge_id ? "Open import" : "Import"}
                                  </Button>
                                  <Button
                                    size="xs"
                                    onClick={() => importChallenge(ch, true)}
                                    disabled={busyAction !== ""}
                                  >
                                    <Play /> Solve now
                                  </Button>
                                </div>
                              </div>
                            </div>
                          );
                        })}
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
            <DialogTitle>{editing ? "Edit platform" : "Connect CTF platform"}</DialogTitle>
            <DialogDescription>
              Flagstone logs in to the platform from the server and stores the credential and session cookies encrypted.
              Use this only with accounts and challenges you are authorized to access.
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={submitForm} className="space-y-4">
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="pf-name">Name</Label>
                <Input
                  id="pf-name"
                  value={form.name}
                  onChange={(e) => setForm({ ...form, name: e.target.value })}
                  placeholder="e.g. Spring CTF"
                  maxLength={80}
                  required
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="pf-kind">Platform type</Label>
                <Select
                  value={form.kind}
                  onValueChange={(v) =>
                    setForm({ ...form, kind: v, auth_mode: v === "rctf" ? "token" : form.auth_mode })
                  }
                >
                  <SelectTrigger id="pf-kind" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="ctfd">CTFd</SelectItem>
                    <SelectItem value="rctf">rCTF</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5 sm:col-span-2">
                <Label htmlFor="pf-url">Base URL</Label>
                <Input
                  id="pf-url"
                  value={form.base_url}
                  onChange={(e) => setForm({ ...form, base_url: e.target.value })}
                  placeholder="https://ctf.example.com"
                  maxLength={500}
                  required
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="pf-auth">Login method</Label>
                <Select
                  value={isTokenMode ? "token" : "password"}
                  onValueChange={(v) => setForm({ ...form, auth_mode: v })}
                  disabled={form.kind === "rctf"}
                >
                  <SelectTrigger id="pf-auth" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="password">Username + password</SelectItem>
                    <SelectItem value="token">API token / team token</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="pf-user">Username {isTokenMode ? "(optional)" : ""}</Label>
                <Input
                  id="pf-user"
                  value={form.username}
                  onChange={(e) => setForm({ ...form, username: e.target.value })}
                  placeholder="player"
                  maxLength={120}
                  autoComplete="off"
                />
              </div>
              {isTokenMode ? (
                <div className="space-y-1.5 sm:col-span-2">
                  <Label htmlFor="pf-token">
                    {form.kind === "rctf" ? "Team token" : "API token"}
                    {editing ? " (leave blank to keep stored token)" : ""}
                  </Label>
                  <Input
                    id="pf-token"
                    type="password"
                    value={form.api_token}
                    onChange={(e) => setForm({ ...form, api_token: e.target.value })}
                    placeholder={editing ? "••••••••" : "token"}
                    maxLength={2000}
                    autoComplete="new-password"
                    required={!editing}
                  />
                </div>
              ) : (
                <div className="space-y-1.5 sm:col-span-2">
                  <Label htmlFor="pf-pass">
                    Password {editing ? "(leave blank to keep stored password)" : ""}
                  </Label>
                  <Input
                    id="pf-pass"
                    type="password"
                    value={form.password}
                    onChange={(e) => setForm({ ...form, password: e.target.value })}
                    placeholder={editing ? "••••••••" : "password"}
                    maxLength={2000}
                    autoComplete="new-password"
                    required={!editing}
                  />
                </div>
              )}
              <div className="space-y-1.5 sm:col-span-2">
                <Label htmlFor="pf-regex">Flag format regex (optional)</Label>
                <Input
                  id="pf-regex"
                  value={form.flag_regex}
                  onChange={(e) => setForm({ ...form, flag_regex: e.target.value })}
                  placeholder={"^flag\\{[a-zA-Z0-9_]+\\}$"}
                  maxLength={300}
                  className="font-mono text-xs"
                />
                <p className="text-muted-foreground text-xs">
                  Applied to imported challenges. With remote verification enabled, accepted flags are confirmed by the
                  platform itself.
                </p>
              </div>
            </div>
            <div className="flex flex-wrap gap-4 text-sm">
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={form.auto_solve}
                  onChange={(e) => setForm({ ...form, auto_solve: e.target.checked })}
                />
                Auto-solve after import
              </label>
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={form.auto_submit}
                  onChange={(e) => setForm({ ...form, auto_submit: e.target.checked })}
                />
                Verify flags on the platform
              </label>
              {editing ? (
                <label className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.reconnect}
                    onChange={(e) => setForm({ ...form, reconnect: e.target.checked })}
                  />
                  Reconnect with stored credential
                </label>
              ) : null}
            </div>
            {formError ? <ErrorAlert message={formError} /> : null}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setDialogOpen(false)} disabled={saving}>
                Cancel
              </Button>
              <Button type="submit" disabled={saving}>
                {saving ? "Connecting…" : editing ? "Save changes" : "Connect platform"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
