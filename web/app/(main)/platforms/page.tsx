"use client";

import * as React from "react";
import Link from "next/link";

import {
  Activity,
  ArrowLeft,
  ArrowRight,
  Globe,
  LogIn,
  Pause,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  Search,
  Square,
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
import { Textarea } from "@/components/ui/textarea";
import { useAsyncData } from "@/hooks/use-async-data";
import {
  api,
  notifyRefresh,
  type Platform,
  type PlatformCampaign,
  type PlatformChallenge,
  type PlatformPage,
} from "@/lib/api";
import { cn, fmtTime } from "@/lib/utils";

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
  config: string;
  reconnect: boolean;
}

const CUSTOM_TEMPLATES: Record<string, { label: string; authMode: string; config: Record<string, unknown> }> = {
  form: {
    label: "Form login + JSON API",
    authMode: "password",
    config: {
      login_path: "/login",
      login_method: "form",
      username_field: "username",
      password_field: "password",
      challenges_path: "/api/challenges",
      id_field: "id",
      title_field: "title",
      category_field: "category",
      description_field: "description",
      files_field: "files",
      solved_field: "solved",
      challenge_detail_path: "/api/challenges/{id}",
      submit_path: "/api/challenges/{id}/submit",
      submit_method: "POST",
      submit_format: "json",
      submit_id_field: "challenge_id",
      submit_flag_field: "flag",
      submit_success_field: "success",
    },
  },
  json: {
    label: "JSON login + JSON API",
    authMode: "password",
    config: {
      login_path: "/api/login",
      login_method: "json",
      username_field: "username",
      password_field: "password",
      login_token_field: "token",
      challenges_path: "/api/challenges",
      items_path: "data.challenges",
      id_field: "id",
      title_field: "title",
      category_field: "category",
      description_field: "description",
      files_field: "files",
      solved_field: "solved",
      challenge_detail_path: "/api/challenges/{id}",
      submit_path: "/api/challenges/{id}/submit",
      submit_method: "POST",
      submit_format: "json",
      submit_id_field: "challenge_id",
      submit_flag_field: "flag",
      submit_success_field: "success",
    },
  },
  token: {
    label: "API token + JSON API",
    authMode: "token",
    config: {
      token_header: "Authorization",
      token_prefix: "Bearer ",
      challenges_path: "/api/challenges",
      id_field: "id",
      title_field: "title",
      category_field: "category",
      description_field: "description",
      files_field: "files",
      solved_field: "solved",
      challenge_detail_path: "/api/challenges/{id}",
      submit_path: "/api/challenges/{id}/submit",
      submit_method: "POST",
      submit_format: "json",
      submit_id_field: "challenge_id",
      submit_flag_field: "flag",
      submit_success_field: "success",
    },
  },
};

interface GuidedField {
  key: string;
  label: string;
  placeholder?: string;
  help?: string;
  options?: string[];
}

const GUIDED_GROUPS: { title: string; description: string; fields: GuidedField[] }[] = [
  {
    title: "Login",
    description: "How Flagstone signs in to the platform.",
    fields: [
      { key: "login_path", label: "Login path", placeholder: "/login" },
      { key: "login_method", label: "Login request type", options: ["form", "json"] },
      { key: "username_field", label: "Username field", placeholder: "username" },
      { key: "password_field", label: "Password field", placeholder: "password" },
      { key: "csrf_field", label: "CSRF field", placeholder: "csrf_token", help: "Hidden form field or meta name. Leave blank if not used." },
      { key: "login_token_field", label: "Token response field", placeholder: "token", help: "JSON path to the token in a JSON login response." },
      { key: "login_failure_contains", label: "Login failure text", placeholder: "invalid credentials", help: "Text that marks a failed login. Optional." },
    ],
  },
  {
    title: "Challenge list and details",
    description: "Where challenge JSON lives and which field names it uses.",
    fields: [
      { key: "challenges_path", label: "Challenge list path", placeholder: "/api/challenges" },
      { key: "items_path", label: "Challenge array path", placeholder: "data.challenges", help: "Leave blank to auto-detect common shapes." },
      { key: "id_field", label: "ID field", placeholder: "id" },
      { key: "title_field", label: "Title field", placeholder: "title" },
      { key: "category_field", label: "Category field", placeholder: "category" },
      { key: "description_field", label: "Description field", placeholder: "description" },
      { key: "files_field", label: "Files field", placeholder: "files" },
      { key: "solved_field", label: "Solved field", placeholder: "solved" },
      { key: "challenge_detail_path", label: "Challenge detail path", placeholder: "/api/challenges/{id}", help: "{id} becomes the challenge ID. Optional." },
    ],
  },
  {
    title: "Flag submission",
    description: "How Flagstone sends candidate flags for verification.",
    fields: [
      { key: "submit_path", label: "Submit path", placeholder: "/api/challenges/{id}/submit" },
      { key: "submit_method", label: "Submit method", options: ["POST", "PUT", "PATCH"] },
      { key: "submit_format", label: "Submit format", options: ["json", "form"] },
      { key: "submit_id_field", label: "Challenge ID field", placeholder: "challenge_id" },
      { key: "submit_flag_field", label: "Flag field", placeholder: "flag" },
      { key: "submit_success_field", label: "Success field", placeholder: "success", help: "JSON field that marks an accepted flag." },
      { key: "submit_success_value", label: "Success value", placeholder: "true", help: "Value that means the flag was accepted." },
      { key: "submit_success_contains", label: "Success text", placeholder: "correct", help: "Text that means accepted. Optional." },
      { key: "submit_failure_contains", label: "Failure text", placeholder: "incorrect", help: "Text that means rejected. Optional." },
    ],
  },
];

function GuidedCustomConfig({
  config,
  disabled,
  onChange,
}: {
  config: Record<string, unknown>;
  disabled?: boolean;
  onChange: (key: string, value: string) => void;
}) {
  function stringValue(key: string) {
    const value = config[key];
    return typeof value === "string" ? value : value === undefined || value === null ? "" : String(value);
  }
  return (
    <div className="space-y-4">
      {GUIDED_GROUPS.map((group) => (
        <section key={group.title} className="space-y-2">
          <div>
            <h4 className="font-medium text-sm">{group.title}</h4>
            <p className="text-muted-foreground text-xs">{group.description}</p>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            {group.fields.map((field) => {
              const id = `pf-custom-${field.key}`;
              const value = stringValue(field.key);
              return (
                <div key={field.key} className="space-y-1">
                  <Label htmlFor={id} className="text-xs">
                    {field.label}
                  </Label>
                  {field.options ? (
                    <Select value={value || field.options[0]} onValueChange={(v) => onChange(field.key, v)} disabled={disabled}>
                      <SelectTrigger id={id} className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {field.options.map((option) => (
                          <SelectItem key={option} value={option}>
                            {option}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  ) : (
                    <Input
                      id={id}
                      value={value}
                      onChange={(e) => onChange(field.key, e.target.value)}
                      placeholder={field.placeholder}
                      className="h-8 font-mono text-xs"
                      disabled={disabled}
                    />
                  )}
                  {field.help ? <p className="text-muted-foreground text-[11px]">{field.help}</p> : null}
                </div>
              );
            })}
          </div>
        </section>
      ))}
    </div>
  );
}

const CAMPAIGN_ACTIVE = new Set(["queued", "running", "waiting_approval"]);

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
  config: "",
  reconnect: false,
};

export default function PlatformsPage() {
  const { data: listData, loading, error, reload } = useAsyncData(() => api.listPlatforms());

  const [selectedId, setSelectedId] = React.useState<number | null>(null);
  const [batchLimit, setBatchLimit] = React.useState("1");
  const [batchMax, setBatchMax] = React.useState(3);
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
  const [customMode, setCustomMode] = React.useState<"guided" | "advanced">("guided");
  const [templateKey, setTemplateKey] = React.useState("form");
  const [challengeSearch, setChallengeSearch] = React.useState("");
  const [onlyUnsolved, setOnlyUnsolved] = React.useState(false);

  const [campaigns, setCampaigns] = React.useState<PlatformCampaign[]>([]);
  const [campaignSteps, setCampaignSteps] = React.useState("12");
  const [campaignAttempts, setCampaignAttempts] = React.useState("2");
  const [campaignError, setCampaignError] = React.useState("");
  const [campaignLoading, setCampaignLoading] = React.useState(false);

  const platforms = listData?.platforms ?? [];
  const isTokenMode = form.kind === "rctf" || form.auth_mode === "token";
  const customConfigObject = React.useMemo<Record<string, unknown> | null>(() => {
    if (form.kind !== "custom") return {};
    const raw = form.config.trim();
    if (!raw) return {};
    try {
      const parsed: unknown = JSON.parse(raw);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
        return parsed as Record<string, unknown>;
      }
      return null;
    } catch {
      return null;
    }
  }, [form.kind, form.config]);
  const visibleChallenges = React.useMemo(() => {
    const q = challengeSearch.trim().toLowerCase();
    return challenges.filter((ch) => {
      if (onlyUnsolved && ch.solved) return false;
      if (!q) return true;
      return [ch.title, ch.remote_id, ch.category, ch.difficulty, ch.description, ch.connection_info].some((v) =>
        (v ?? "").toLowerCase().includes(q),
      );
    });
  }, [challenges, challengeSearch, onlyUnsolved]);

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
    setChallengeSearch("");
    setOnlyUnsolved(false);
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

  const loadCampaigns = React.useCallback(async (id: number, silent = false) => {
    if (!silent) setCampaignLoading(true);
    setCampaignError("");
    try {
      const res = await api.listCampaigns(id);
      setCampaigns(res.campaigns ?? []);
    } catch (err) {
      setCampaignError(err instanceof Error ? err.message : "Failed to load campaigns.");
    } finally {
      if (!silent) setCampaignLoading(false);
    }
  }, []);

  React.useEffect(() => {
    setCampaigns([]);
    setCampaignError("");
    if (selectedId !== null) void loadCampaigns(selectedId);
  }, [selectedId, loadCampaigns]);

  const hasActiveCampaign = campaigns.some((c) => CAMPAIGN_ACTIVE.has(c.status));

  React.useEffect(() => {
    if (selectedId === null || !hasActiveCampaign) return;
    const timer = window.setInterval(() => {
      void loadCampaigns(selectedId, true);
    }, 1500);
    return () => window.clearInterval(timer);
  }, [selectedId, hasActiveCampaign, loadCampaigns]);

  // Refresh platform challenge state when the active campaign reaches a final state.
  const prevCampaignActive = React.useRef(false);
  const prevCampaignPlatform = React.useRef<number | null>(null);
  React.useEffect(() => {
    if (prevCampaignPlatform.current !== selectedId) {
      prevCampaignPlatform.current = selectedId;
      prevCampaignActive.current = hasActiveCampaign;
      return;
    }
    if (prevCampaignActive.current && !hasActiveCampaign && selectedId !== null) {
      void loadDetail(selectedId, true);
      void reload(true);
    }
    prevCampaignActive.current = hasActiveCampaign;
  }, [campaigns, hasActiveCampaign, selectedId, loadDetail, reload]);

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
    if (selectedId !== null) {
      await loadDetail(selectedId, true);
      await loadCampaigns(selectedId, true);
    }
    await reload(true);
  }

  function openCreate() {
    setEditing(null);
    setForm(EMPTY_FORM);
    setFormError("");
    setCustomMode("guided");
    setTemplateKey("form");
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
      config: p.kind === "custom" && p.config ? JSON.stringify(p.config, null, 2) : "",
      reconnect: false,
    });
    setFormError("");
    setCustomMode("guided");
    setTemplateKey(p.kind === "custom" && p.auth_mode === "token" ? "token" : "form");
    setDialogOpen(true);
  }

  function applyCustomTemplate(key: string) {
    const template = CUSTOM_TEMPLATES[key];
    if (!template) return;
    setTemplateKey(key);
    setCustomMode("guided");
    setForm((prev) => ({
      ...prev,
      kind: "custom",
      auth_mode: template.authMode,
      config: JSON.stringify(template.config, null, 2),
    }));
  }

  function updateCustomConfig(key: string, value: string) {
    setForm((prev) => {
      let obj: Record<string, unknown> = {};
      try {
        const parsed: unknown = JSON.parse(prev.config);
        if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
          obj = parsed as Record<string, unknown>;
        } else {
          return prev;
        }
      } catch {
        return prev;
      }
      const trimmed = value.trim();
      if (trimmed === "") delete obj[key];
      else obj[key] = trimmed;
      return { ...prev, config: JSON.stringify(obj, null, 2) };
    });
  }

  async function submitForm(e: React.FormEvent) {
    e.preventDefault();
    setSaving(true);
    setFormError("");
    try {
      const kind = form.kind;
      const auth_mode = kind === "rctf" ? "token" : form.auth_mode;
      let config: Record<string, unknown> | undefined;
      if (kind === "custom") {
        const raw = form.config.trim();
        if (!raw) throw new Error("Custom platform adapter config JSON is required.");
        let parsed: unknown;
        try {
          parsed = JSON.parse(raw);
        } catch (err) {
          throw new Error(`Adapter config is not valid JSON: ${err instanceof Error ? err.message : "parse error"}`);
        }
        if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
          throw new Error("Adapter config must be a JSON object.");
        }
        config = parsed as Record<string, unknown>;
      }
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
        config,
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

  React.useEffect(() => {
    let alive = true;
    api
      .getSettings()
      .then((s) => {
        if (!alive) return;
        const max = Math.min(10, Math.max(1, s.solve_batch_limit ?? 3));
        setBatchMax(max);
        setBatchLimit((cur) => String(Math.min(max, Math.max(1, Number(cur) || 1))));
      })
      .catch(() => undefined);
    return () => {
      alive = false;
    };
  }, []);

  async function solveBatch(p: Platform) {
    const n = Number(batchLimit);
    if (!Number.isInteger(n) || n < 1 || n > batchMax) {
      setActionNote(`Batch limit must be 1-${batchMax}.`);
      return;
    }
    await runAction("batch", async () => {
      const res = await api.solvePlatformBatch(p.id, { limit: n, max_steps: 12 });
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

  async function startCampaign(p: Platform) {
    const steps = Number(campaignSteps);
    const attempts = Number(campaignAttempts);
    if (!Number.isInteger(steps) || steps < 1 || steps > 50) {
      setActionError("Campaign max steps must be an integer from 1 to 50.");
      return;
    }
    if (!Number.isInteger(attempts) || attempts < 1 || attempts > 5) {
      setActionError("Campaign max attempts must be an integer from 1 to 5.");
      return;
    }
    await runAction("campaign", async () => {
      const res = await api.startCampaign(p.id, { max_steps: steps, max_attempts: attempts });
      setCampaigns((prev) => [res.campaign, ...prev.filter((c) => c.id !== res.campaign.id)]);
      setActionNote(
        `Started autonomous campaign #${res.campaign.id}. It will import and work through unsolved challenges, verify flags on the platform, and draft a finding for every recovered flag.`,
      );
      await loadCampaigns(p.id, true);
    });
  }

  async function resumeCampaign(p: Platform, c: PlatformCampaign) {
    await runAction(`resume-campaign-${c.id}`, async () => {
      const res = await api.resumeCampaign(c.id);
      setCampaigns((prev) => prev.map((item) => (item.id === c.id ? { ...item, ...res.campaign } : item)));
      setActionNote(`Campaign #${c.id} resumed. It will continue with the remaining unsolved challenges.`);
      await loadCampaigns(p.id, true);
    });
  }

  async function pauseCampaign(p: Platform, c: PlatformCampaign) {
    await runAction(`pause-campaign-${c.id}`, async () => {
      const res = await api.pauseCampaign(c.id);
      setCampaigns((prev) => prev.map((item) => (item.id === c.id ? { ...item, ...res.campaign } : item)));
      setActionNote(`Campaign #${c.id} paused. Resume it later to continue the same challenge and run.`);
      await loadCampaigns(p.id, true);
    });
  }

  async function cancelCampaign(p: Platform, c: PlatformCampaign) {
    await runAction(`cancel-campaign-${c.id}`, async () => {
      const res = await api.cancelCampaign(c.id);
      setCampaigns((prev) => prev.map((item) => (item.id === c.id ? { ...item, ...res.campaign } : item)));
      setActionNote(`Campaign #${c.id} is ${res.campaign.status.replaceAll("_", " ")}.`);
      await loadCampaigns(p.id, true);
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
          description="Connect CTFd, rCTF, or any other HTTP platform through the configurable custom adapter. Flagstone logs in from the server, keeps the credential and session encrypted, and uses the session to list, import, and autonomously solve challenges."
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
                  <CardHeader className="gap-3">
                    <div className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
                      <div className="space-y-1">
                        <CardTitle className="flex items-center gap-2 text-base">
                          <Activity className="size-4" /> Autonomous campaign
                        </CardTitle>
                        <CardDescription>
                          Take control of this platform: sync every unsolved challenge, import it, run the solver until a
                          flag is recovered, verify the flag on the platform, and auto-draft a finding report. Retries
                          continue the same run with fresh steps so triage, notes, PoC files and the full transcript
                          stay in context. One campaign runs per platform at a time, and every result is shown
                          honestly below.{" "}
                          <Link href="/findings" className="text-primary underline-offset-2 hover:underline">
                            Open findings
                          </Link>
                        </CardDescription>
                      </div>
                      <div className="flex shrink-0 flex-wrap items-end gap-2">
                        <div className="space-y-1">
                          <Label htmlFor="campaign-steps" className="text-xs">
                            Max steps / run
                          </Label>
                          <Input
                            id="campaign-steps"
                            type="number"
                            min={1}
                            max={50}
                            value={campaignSteps}
                            onChange={(e) => setCampaignSteps(e.target.value)}
                            className="h-8 w-24"
                          />
                        </div>
                        <div className="space-y-1">
                          <Label htmlFor="campaign-attempts" className="text-xs">
                            Attempts
                          </Label>
                          <Input
                            id="campaign-attempts"
                            type="number"
                            min={1}
                            max={5}
                            value={campaignAttempts}
                            onChange={(e) => setCampaignAttempts(e.target.value)}
                            className="h-8 w-20"
                          />
                        </div>
                        <Button
                          size="sm"
                          onClick={() => startCampaign(platform)}
                          disabled={busyAction !== "" || hasActiveCampaign}
                          title={hasActiveCampaign ? "Finish or cancel the active campaign first" : undefined}
                        >
                          <Play /> {busyAction === "campaign" ? "Starting…" : "Start campaign"}
                        </Button>
                      </div>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-3">
                    {campaignError ? (
                      <ErrorAlert message={campaignError} onRetry={() => loadCampaigns(platform.id)} />
                    ) : null}
                    {campaigns.length === 0 ? (
                      <p className="rounded-lg border border-dashed px-3 py-4 text-muted-foreground text-sm">
                        {campaignLoading
                          ? "Loading campaigns…"
                          : "No campaign yet. Start one to autonomously solve all currently unsolved challenges on this platform."}
                      </p>
                    ) : (
                      <div className="space-y-2">
                        {campaigns.map((c) => {
                          const active = CAMPAIGN_ACTIVE.has(c.status);
                          return (
                            <div key={c.id} className="rounded-lg border px-3 py-2.5">
                              <div className="flex flex-wrap items-start justify-between gap-2">
                                <div className="min-w-0 space-y-1">
                                  <div className="flex flex-wrap items-center gap-2">
                                    <p className="font-medium text-sm">Campaign #{c.id}</p>
                                    <StatusBadge value={c.status} />
                                    <Badge variant="outline" className="text-[10px]">
                                      {c.solved}/{c.total} solved
                                    </Badge>
                                    {c.failed > 0 ? (
                                      <Badge variant="outline" className="border-red-500/30 text-[10px] text-red-700 dark:text-red-300">
                                        {c.failed} failed
                                      </Badge>
                                    ) : null}
                                    {c.skipped > 0 ? (
                                      <Badge variant="outline" className="text-[10px]">
                                        {c.skipped} skipped
                                      </Badge>
                                    ) : null}
                                  </div>
                                  <p className="text-muted-foreground text-xs">
                                    {c.max_steps} steps/run · {c.max_attempts} attempt{c.max_attempts === 1 ? "" : "s"} ·
                                    created {fmtTime(c.created_at)}
                                    {c.finished_at ? ` · finished ${fmtTime(c.finished_at)}` : ""}
                                  </p>
                                  {active && (c.current_title || c.current_remote_id) ? (
                                    <p className="text-xs">
                                      Current: <span className="font-medium">{c.current_title || c.current_remote_id}</span>
                                      {c.current_challenge_id ? (
                                        <Link
                                          href={`/challenges/?id=${c.current_challenge_id}`}
                                          className="text-primary ml-2 underline-offset-2 hover:underline"
                                        >
                                          challenge #{c.current_challenge_id}
                                        </Link>
                                      ) : null}
                                      {c.current_run_id ? (
                                        <Link
                                          href={`/solver/?run=${c.current_run_id}`}
                                          className="text-primary ml-2 underline-offset-2 hover:underline"
                                        >
                                          run #{c.current_run_id}
                                        </Link>
                                      ) : null}
                                    </p>
                                  ) : null}
                                  {c.error ? <p className="text-destructive text-xs">{c.error}</p> : null}
                                  {c.total > 0 ? (
                                    <div className="mt-2 max-w-md">
                                      <div className="mb-1 flex items-center justify-between gap-2 text-[11px] text-muted-foreground">
                                        <span>
                                          {c.solved + c.failed + c.skipped} of {c.total} processed
                                        </span>
                                        <span>
                                          {Math.min(
                                            100,
                                            Math.round(((c.solved + c.failed + c.skipped) / c.total) * 100),
                                          )}
                                          %
                                        </span>
                                      </div>
                                      <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                                        <div
                                          className={cn(
                                            "h-full rounded-full transition-all",
                                            c.status === "completed" ? "bg-emerald-500" : "bg-primary",
                                          )}
                                          style={{
                                            width: `${Math.min(
                                              100,
                                              Math.round(((c.solved + c.failed + c.skipped) / c.total) * 100),
                                            )}%`,
                                          }}
                                        />
                                      </div>
                                    </div>
                                  ) : null}
                                </div>
                                {active ? (
                                  <div className="flex items-center gap-1">
                                    <Button
                                      size="xs"
                                      variant="outline"
                                      onClick={() => pauseCampaign(platform, c)}
                                      disabled={busyAction !== ""}
                                    >
                                      <Pause /> {busyAction === `pause-campaign-${c.id}` ? "Pausing…" : "Pause"}
                                    </Button>
                                    <Button
                                      size="xs"
                                      variant="outline"
                                      onClick={() => cancelCampaign(platform, c)}
                                      disabled={busyAction !== ""}
                                    >
                                      <Square /> {busyAction === `cancel-campaign-${c.id}` ? "Cancelling…" : "Cancel"}
                                    </Button>
                                  </div>
                                ) : c.status === "paused" ? (
                                  <Button
                                    size="xs"
                                    variant="outline"
                                    onClick={() => resumeCampaign(platform, c)}
                                    disabled={busyAction !== ""}
                                  >
                                    <RotateCw /> {busyAction === `resume-campaign-${c.id}` ? "Resuming…" : "Resume"}
                                  </Button>
                                ) : null}
                              </div>
                              {c.summary ? (
                                <pre className="mt-2 max-h-40 overflow-auto whitespace-pre-wrap rounded-md bg-muted/40 p-2 font-mono text-[11px]">
                                  {c.summary}
                                </pre>
                              ) : null}
                            </div>
                          );
                        })}
                      </div>
                    )}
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
                    <div className="flex flex-wrap items-end gap-2">
                      <div className="space-y-1">
                        <Label htmlFor="batch-limit" className="text-xs">
                          Batch limit (1–{batchMax})
                        </Label>
                        <Input
                          id="batch-limit"
                          type="number"
                          min={1}
                          max={batchMax}
                          value={batchLimit}
                          onChange={(e) => setBatchLimit(e.target.value)}
                          className="h-8 w-20"
                        />
                      </div>
                      <Button size="sm" variant="outline" onClick={() => solveBatch(platform)} disabled={busyAction !== ""}>
                        <Play /> {busyAction === "batch" ? "Solving…" : "Solve next unsolved"}
                      </Button>
                    </div>
                  </CardHeader>
                  <CardContent>
                    {challenges.length === 0 ? (
                      <p className="text-muted-foreground text-sm">
                        No synced challenges yet. Press Sync challenges to load the list from {platform.name}.
                      </p>
                    ) : (
                      <div className="space-y-2">
                        <div className="flex flex-wrap items-center gap-2 pb-1">
                          <div className="relative min-w-[180px] flex-1">
                            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
                            <Input
                              value={challengeSearch}
                              onChange={(e) => setChallengeSearch(e.target.value)}
                              placeholder="Filter by title, category, or ID…"
                              className="h-8 pl-8"
                            />
                          </div>
                          <label className="flex items-center gap-2 text-xs">
                            <input
                              type="checkbox"
                              checked={onlyUnsolved}
                              onChange={(e) => setOnlyUnsolved(e.target.checked)}
                            />
                            Unsolved only
                          </label>
                          <span className="text-muted-foreground text-xs">
                            {visibleChallenges.length} of {challenges.length}
                          </span>
                        </div>
                        {visibleChallenges.length === 0 ? (
                          <p className="rounded-lg border border-dashed px-3 py-6 text-center text-muted-foreground text-sm">
                            No challenge matches this filter.
                          </p>
                        ) : null}
                        {visibleChallenges.map((ch) => {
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
        <DialogContent className="sm:max-w-3xl">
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
                  onValueChange={(v) => {
                    if (v === "custom") {
                      applyCustomTemplate(templateKey);
                      return;
                    }
                    setForm({
                      ...form,
                      kind: v,
                      auth_mode: v === "rctf" ? "token" : form.auth_mode,
                    });
                  }}
                >
                  <SelectTrigger id="pf-kind" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="ctfd">CTFd</SelectItem>
                    <SelectItem value="rctf">rCTF</SelectItem>
                    <SelectItem value="custom">Custom / other HTTP platform</SelectItem>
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
              {form.kind === "custom" ? (
                <div className="space-y-3 rounded-lg border bg-muted/20 p-3 sm:col-span-2">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="space-y-1">
                      <Label>Adapter settings</Label>
                      <p className="text-muted-foreground text-xs">
                        Enter your platform endpoints below, or switch to advanced JSON for extra fields. Paths are
                        relative to the base URL. The password or token is stored separately and stays encrypted.
                      </p>
                    </div>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Select value={templateKey} onValueChange={applyCustomTemplate}>
                        <SelectTrigger className="h-7 w-auto text-xs" aria-label="Adapter template">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {Object.entries(CUSTOM_TEMPLATES).map(([key, template]) => (
                            <SelectItem key={key} value={key}>
                              {template.label}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      <Button
                        type="button"
                        size="xs"
                        variant={customMode === "guided" ? "default" : "outline"}
                        onClick={() => setCustomMode("guided")}
                      >
                        Guided
                      </Button>
                      <Button
                        type="button"
                        size="xs"
                        variant={customMode === "advanced" ? "default" : "outline"}
                        onClick={() => setCustomMode("advanced")}
                      >
                        Advanced JSON
                      </Button>
                    </div>
                  </div>
                  {customMode === "guided" ? (
                    customConfigObject ? (
                      <GuidedCustomConfig config={customConfigObject} onChange={updateCustomConfig} />
                    ) : (
                      <div className="space-y-2">
                        <ErrorAlert message="Adapter config is not valid JSON. Switch to Advanced JSON to fix it." />
                        <Button type="button" size="xs" variant="outline" onClick={() => setCustomMode("advanced")}>
                          Open advanced editor
                        </Button>
                      </div>
                    )
                  ) : (
                    <div className="space-y-1.5">
                      <Label htmlFor="pf-config" className="text-xs">
                        Adapter config JSON
                      </Label>
                      <Textarea
                        id="pf-config"
                        value={form.config}
                        onChange={(e) => setForm({ ...form, config: e.target.value })}
                        placeholder={JSON.stringify(CUSTOM_TEMPLATES.form.config, null, 2)}
                        className="min-h-[260px] font-mono text-xs"
                        spellCheck={false}
                      />
                      {customConfigObject === null ? (
                        <ErrorAlert message="This is not valid JSON yet. Fix the syntax before saving." />
                      ) : (
                        <p className="text-muted-foreground text-xs">
                          Valid JSON. Extra options such as <code>login_extra</code>, <code>csrf_header</code>, and
                          field mappings are accepted here.
                        </p>
                      )}
                    </div>
                  )}
                </div>
              ) : null}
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
