export interface ChallengeService {
  type: "compose" | "image" | "command" | string;
  compose_file?: string;
  image?: string;
  command?: string;
  ports?: number[];
}

export interface Challenge {
  id: number;
  title: string;
  category: string;
  difficulty: string;
  description: string;
  has_expected_flag: boolean;
  flag_regex: string;
  files: string[];
  status: string;
  platform_id?: number;
  platform_name?: string;
  remote_id?: string;
  source_url?: string;
  connection_info?: string;
  service?: ChallengeService;
  created_at: string;
  updated_at: string;
}

export interface Platform {
  id: number;
  name: string;
  kind: string;
  base_url: string;
  username: string;
  auth_mode: string;
  has_credential: boolean;
  has_session: boolean;
  status: string;
  status_error: string;
  auto_solve: boolean;
  auto_submit: boolean;
  flag_regex: string;
  config?: Record<string, unknown> | null;
  last_sync_at?: string;
  created_at: string;
  updated_at: string;
}

export interface PlatformFile {
  name: string;
  url: string;
}

export interface PlatformChallenge {
  id: number;
  platform_id: number;
  remote_id: string;
  title: string;
  category: string;
  difficulty: string;
  description: string;
  value: number;
  remote_url: string;
  connection_info: string;
  files: PlatformFile[];
  solved: boolean;
  imported_challenge_id?: number | null;
  fetched_at: string;
}

export interface PlatformPage {
  url: string;
  path: string;
  title: string;
  text: string;
  status: number;
  links: { text: string; path: string; url: string }[];
}

export interface PlatformInput {
  name: string;
  kind: string;
  base_url: string;
  username: string;
  auth_mode: string;
  password?: string;
  api_token?: string;
  auto_solve: boolean;
  auto_submit: boolean;
  flag_regex: string;
  config?: Record<string, unknown>;
  reconnect?: boolean;
}

export interface Finding {
  id: number;
  title: string;
  challenge_id?: number | null;
  run_id?: number | null;
  platform_id?: number | null;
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
  auto_generated: boolean;
  proof_level: string;
  report: string;
  created_at: string;
  updated_at: string;
}

export interface FindingInput {
  title: string;
  challenge_id?: number | null;
  run_id?: number | null;
  platform_id?: number | null;
  category?: string;
  severity?: string;
  status?: string;
  summary?: string;
  vulnerability?: string;
  impact?: string;
  reproduction?: string;
  remediation?: string;
  evidence?: string;
  poc_path?: string;
  poc_content?: string;
  flag_candidate?: string;
  writeup_path?: string;
  proof_level?: string;
  report?: string;
}

export interface PlatformCampaign {
  id: number;
  platform_id: number;
  status: string;
  max_steps: number;
  max_attempts: number;
  max_tokens: number;
  max_duration_minutes: number;
  total_tokens: number;
  total: number;
  solved: number;
  failed: number;
  skipped: number;
  current_remote_id: string;
  current_title: string;
  current_challenge_id?: number | null;
  current_run_id?: number | null;
  error: string;
  summary: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
  updated_at: string;
}

export interface Attachment {
  path: string;
  content: string;
  encoding?: "utf8" | "base64" | string;
}

export interface ChallengeInput {
  title: string;
  category: string;
  difficulty: string;
  description: string;
  expected_flag?: string;
  clear_expected_flag?: boolean;
  flag_regex: string;
  files?: Attachment[];
  service?: ChallengeService;
}

export interface SolverRun {
  id: number;
  challenge_id: number;
  challenge_title: string;
  challenge_category: string;
  instructions: string;
  status: string;
  max_steps: number;
  steps_used: number;
  model: string;
  profile_name: string;
  total_tokens: number;
  flag_candidate: string;
  flag_verified: boolean;
  writeup_path: string;
  summary: string;
  error: string;
  approval_id?: number;
  approved_scope?: ApprovedScopeEntry[];
  created_at: string;
  updated_at: string;
  started_at?: string;
  finished_at?: string;
}

export interface ApprovedScopeEntry {
  host: string;
  port: number;
  protocol: string;
}

export interface SolverStep {
  id: number;
  run_id: number;
  step_number: number;
  kind: string;
  thought: string;
  action: string;
  input: string;
  output: string;
  duration_ms: number;
  tokens: number;
  error: string;
  created_at: string;
}

export interface RunDetail {
  run: SolverRun;
  steps: SolverStep[];
  files: string[];
  challenge: Challenge;
}

export interface ChallengeDetail {
  challenge: Challenge;
  files: string[];
  runs: SolverRun[];
}

export interface RunApproval {
  id: number;
  challenge_id: number;
  run_id: number;
  action: string;
  payload: string;
  status: string;
  note: string;
  requested_at: string;
  decided_at?: string;
}

export interface SkillInfo {
  name: string;
  file: string;
  bytes: number;
  updated_at: string;
}

export interface SkillDetail extends SkillInfo {
  content: string;
}

export interface AuditEntry {
  id: number;
  ts: string;
  actor: string;
  action: string;
  challenge_id?: number;
  target: string;
  detail: unknown;
  prev_hash: string;
  hash: string;
}

export interface ProviderUsageRecord {
  id: number;
  ts: string;
  provider: string;
  model: string;
  total_tokens: number;
  ok: boolean;
  error: string;
}

export interface ProviderUsageSummary {
  calls: number;
  total_tokens: number;
  failed_calls: number;
}

export interface ProviderStatus {
  configured: boolean;
  provider: string;
  format: string;
  model: string;
  base_url: string;
  max_calls: number;
  max_tokens: number;
  calls_used: number;
  tokens_used: number;
  has_api_key: boolean;
  key_optional: boolean;
  source: string;
  profile_name: string;
  fallbacks: number;
}

export interface DashboardData {
  challenges: Challenge[];
  runs: SolverRun[];
  pending_approvals: number;
  usage: ProviderUsageSummary;
  audit: AuditEntry[];
  stats: {
    challenges: number;
    solved: number;
    runs: number;
    active_runs: number;
  };
  provider: ProviderStatus;
}

export interface Settings {
  default_max_steps: number;
  max_steps_limit?: number;
  solve_batch_limit?: number;
  workspace_root: string;
  listen_addr: string;
  max_body_bytes: number;
  llm_configured: boolean;
  llm_model: string;
  llm_source: string;
  profile_name: string;
  auth_initialized: boolean;
}

export type LLMFormat = "openai" | "anthropic" | "openai-responses" | "ollama";

export interface LLMProfile {
  id: number;
  name: string;
  format: LLMFormat | string;
  base_url: string;
  model: string;
  api_key_hint: string;
  max_tokens: number;
  is_active: boolean;
  created_at: string;
  updated_at: string;
}

export interface LLMProfileInput {
  name: string;
  format: LLMFormat | string;
  base_url: string;
  model: string;
  api_key?: string;
  clear_api_key?: boolean;
  max_tokens: number;
  activate?: boolean;
}

export interface LLMConnectionInput {
  profile_id?: number;
  format?: string;
  base_url?: string;
  model?: string;
  api_key?: string;
  prompt?: string;
}

export interface ProviderResult {
  content: string;
  total_tokens: number;
  model: string;
  calls_used: number;
  tokens_used: number;
}

export interface LogLine {
  seq: number;
  ts: string;
  level: string;
  tag: string;
  text: string;
}

const TOKEN_KEY = "flagstone.token";

export class HTTPError extends Error {
  status: number;
  data: unknown;
  constructor(message: string, status: number, data: unknown) {
    super(message);
    this.name = "HTTPError";
    this.status = status;
    this.data = data;
  }
}

export const auth = {
  getToken(): string | null {
    if (typeof window === "undefined") return null;
    return localStorage.getItem(TOKEN_KEY);
  },
  setToken(token: string): void {
    if (typeof window === "undefined") return;
    localStorage.setItem(TOKEN_KEY, token);
  },
  clearToken(): void {
    if (typeof window === "undefined") return;
    localStorage.removeItem(TOKEN_KEY);
  },
  getCurrentUser() {
    return {
      id: "1",
      name: "Flagstone",
      username: "Flagstone",
      email: "",
      avatar: "",
      role: "operator",
    };
  },
};

async function request<T>(
  path: string,
  init?: RequestInit,
  options: { skipAuthRedirect?: boolean } = {},
): Promise<T> {
  const token = auth.getToken();
  const r = await fetch(`/api${path}`, {
    ...init,
    credentials: "same-origin",
    headers: {
      ...(init?.body ? { "Content-Type": "application/json" } : {}),
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(init?.headers as Record<string, string> | undefined),
    },
  });

  let payload: any = null;
  try {
    payload = await r.json();
  } catch {
    payload = null;
  }

  if (!r.ok) {
    const message =
      payload && typeof payload.error === "string" && payload.error.trim()
        ? payload.error.trim()
        : `${init?.method ?? "GET"} ${path} failed (HTTP ${r.status})`;
    if (r.status === 401 && !options.skipAuthRedirect) {
      auth.clearToken();
      if (typeof window !== "undefined" && !window.location.pathname.startsWith("/login")) {
        window.location.href = "/login";
      }
    }
    throw new HTTPError(message, r.status, payload);
  }
  if (r.status === 204) return undefined as T;
  return payload as T;
}

async function requestFile(path: string, options: { skipAuthRedirect?: boolean } = {}): Promise<Response> {
  const token = auth.getToken();
  const r = await fetch(`/api${path}`, {
    credentials: "same-origin",
    headers: token ? { Authorization: `Bearer ${token}` } : undefined,
  });
  if (!r.ok) {
    let payload: any = null;
    try {
      payload = await r.json();
    } catch {
      payload = null;
    }
    const message =
      payload && typeof payload.error === "string" && payload.error.trim()
        ? payload.error.trim()
        : `GET ${path} failed (HTTP ${r.status})`;
    if (r.status === 401 && !options.skipAuthRedirect) {
      auth.clearToken();
      if (typeof window !== "undefined" && !window.location.pathname.startsWith("/login")) {
        window.location.href = "/login";
      }
    }
    throw new HTTPError(message, r.status, payload);
  }
  return r;
}

function jsonBody(body: unknown): string {
  return JSON.stringify(body ?? {});
}

export const api = {
  health: () => request<{ ok: boolean; service: string; db: string }>("/health", undefined, { skipAuthRedirect: true }),

  authStatus: () =>
    request<{ initialized: boolean }>("/auth/status", undefined, { skipAuthRedirect: true }),

  initPassword: (password: string) =>
    request<{ ok: boolean }>("/auth/init", { method: "POST", body: jsonBody({ password }) }, { skipAuthRedirect: true }),

  login: (password: string) =>
    request<{ token: string; expires_in: number }>(
      "/auth/login",
      { method: "POST", body: jsonBody({ password }) },
      { skipAuthRedirect: true },
    ),

  logout: () => request<{ ok: boolean }>("/auth/logout", { method: "POST", body: jsonBody({}) }, { skipAuthRedirect: true }),

  dashboard: () => request<DashboardData>("/dashboard"),

  listChallenges: () => request<{ challenges: Challenge[]; runs: SolverRun[] }>("/challenges"),
  createChallenge: (input: ChallengeInput) =>
    request<{ challenge: Challenge }>("/challenges", { method: "POST", body: jsonBody(input) }),
  getChallenge: (id: number) => request<ChallengeDetail>(`/challenges/${id}`),
  updateChallenge: (id: number, input: ChallengeInput) =>
    request<{ challenge: Challenge }>(`/challenges/${id}`, { method: "PUT", body: jsonBody(input) }),
  deleteChallenge: (id: number) =>
    request<{ ok: boolean }>(`/challenges/${id}`, { method: "DELETE" }),
  addChallengeFile: (id: number, attachment: Attachment) =>
    request<{ challenge: Challenge; files: string[] }>(`/challenges/${id}/files`, {
      method: "POST",
      body: jsonBody(attachment),
    }),
  readChallengeFile: async (id: number, path: string) => {
    const r = await requestFile(`/challenges/${id}/file?path=${encodeURIComponent(path)}`);
    return r.text();
  },
  startRun: (challengeId: number, input: { max_steps: number; instructions: string }) =>
    request<{ run: SolverRun }>(`/challenges/${challengeId}/runs`, {
      method: "POST",
      body: jsonBody(input),
    }),

  listRuns: (params?: { challenge_id?: number; limit?: number }) => {
    const qs = new URLSearchParams();
    if (params?.challenge_id) qs.set("challenge_id", String(params.challenge_id));
    if (params?.limit) qs.set("limit", String(params.limit));
    const q = qs.toString();
    return request<{ runs: SolverRun[] }>(`/runs${q ? `?${q}` : ""}`);
  },
  getRun: (id: number) => request<RunDetail>(`/runs/${id}`),
  cancelRun: (id: number) => request<{ run: SolverRun }>(`/runs/${id}/cancel`, { method: "POST", body: jsonBody({}) }),
  resumeRun: (id: number) => request<{ run: SolverRun }>(`/runs/${id}/resume`, { method: "POST", body: jsonBody({}) }),
  listRunFiles: (id: number) => request<{ files: string[] }>(`/runs/${id}/files`),
  readRunFile: async (id: number, path: string) => {
    const r = await requestFile(`/runs/${id}/file?path=${encodeURIComponent(path)}`);
    return r.text();
  },

  listApprovals: (status?: string) =>
    request<{ approvals: RunApproval[]; pending_count: number }>(
      `/approvals${status ? `?status=${encodeURIComponent(status)}` : ""}`,
    ),
  decideApproval: (id: number, approve: boolean, note: string) =>
    request<{ approval: RunApproval }>(`/approvals/${id}/decide`, {
      method: "POST",
      body: jsonBody({ approve, note }),
    }),

  listSkills: () => request<{ skills: SkillInfo[]; skills_dir: string }>("/skills"),
  getSkill: (name: string) => request<{ skill: SkillDetail }>(`/skills/${encodeURIComponent(name)}`),
  saveSkill: (name: string, content: string) =>
    request<{ skill: SkillDetail }>(`/skills/${encodeURIComponent(name)}`, {
      method: "PUT",
      body: jsonBody({ content }),
    }),

  listAudit: (limit = 200) => request<{ entries: AuditEntry[] }>(`/audit-log?limit=${limit}`),

  listLogs: (limit = 500) => request<{ lines: LogLine[]; latest_seq: number }>(`/logs?limit=${limit}`),
  logsHistory: (before: number, limit = 200) =>
    request<{ items: LogLine[]; has_more: boolean }>(`/logs/history?before=${before}&limit=${limit}`),

  getSettings: () => request<Settings>("/settings"),
  updateSettings: (input: { default_max_steps?: number; solve_batch_limit?: number }) =>
    request<Settings>("/settings", { method: "PUT", body: jsonBody(input) }),
  changePassword: (current_password: string, new_password: string) =>
    request<{ ok: boolean }>("/settings/password", {
      method: "POST",
      body: jsonBody({ current_password, new_password }),
    }),

  providerStatus: () => request<ProviderStatus>("/provider/status"),
  providerUsage: (limit = 100) =>
    request<{ usage: ProviderUsageRecord[]; summary: ProviderUsageSummary }>(`/provider/usage?limit=${limit}`),
  testProvider: (prompt: string) =>
    request<{ result: ProviderResult }>("/provider/test", { method: "POST", body: jsonBody({ prompt }) }),

  listLLMProfiles: () =>
    request<{ profiles: LLMProfile[]; active_id: number; provider: ProviderStatus }>("/llm/profiles"),
  createLLMProfile: (input: LLMProfileInput) =>
    request<{ profile: LLMProfile; provider: ProviderStatus }>("/llm/profiles", {
      method: "POST",
      body: jsonBody(input),
    }),
  updateLLMProfile: (id: number, input: LLMProfileInput) =>
    request<{ profile: LLMProfile; provider: ProviderStatus }>(`/llm/profiles/${id}`, {
      method: "PUT",
      body: jsonBody(input),
    }),
  deleteLLMProfile: (id: number) =>
    request<{ ok: boolean }>(`/llm/profiles/${id}`, { method: "DELETE" }),
  activateLLMProfile: (id: number) =>
    request<{ profile: LLMProfile; provider: ProviderStatus }>(`/llm/profiles/${id}/activate`, {
      method: "POST",
      body: jsonBody({}),
    }),
  testLLMConnection: (input: LLMConnectionInput) =>
    request<{ result: ProviderResult }>("/llm/test", { method: "POST", body: jsonBody(input) }),
  listLLMModels: (input: LLMConnectionInput) =>
    request<{ models: string[] }>("/llm/models", { method: "POST", body: jsonBody(input) }),

  listPlatforms: () => request<{ platforms: Platform[] }>("/platforms"),
  createPlatform: (input: PlatformInput) =>
    request<{ platform: Platform }>("/platforms", { method: "POST", body: jsonBody(input) }),
  getPlatform: (id: number) =>
    request<{ platform: Platform; challenges: PlatformChallenge[] }>(`/platforms/${id}`),
  updatePlatform: (id: number, input: PlatformInput) =>
    request<{ platform: Platform }>(`/platforms/${id}`, { method: "PUT", body: jsonBody(input) }),
  deletePlatform: (id: number) => request<{ ok: boolean }>(`/platforms/${id}`, { method: "DELETE" }),
  connectPlatform: (id: number) =>
    request<{ platform: Platform }>(`/platforms/${id}/connect`, { method: "POST", body: jsonBody({}) }),
  syncPlatform: (id: number) =>
    request<{ challenges: PlatformChallenge[]; synced: number; last_sync_at: string }>(
      `/platforms/${id}/sync`,
      { method: "POST", body: jsonBody({}) },
    ),
  browsePlatform: (id: number, path: string) =>
    request<PlatformPage>(`/platforms/${id}/browse?path=${encodeURIComponent(path)}`),
  importPlatformChallenge: (id: number, remoteId: string, input: { start_run: boolean; max_steps?: number; instructions?: string }) =>
    request<{
      challenge: Challenge;
      run?: SolverRun;
      run_error?: string;
      already_imported?: boolean;
      skipped_files?: string[];
    }>(`/platforms/${id}/challenges/${encodeURIComponent(remoteId)}/import`, {
      method: "POST",
      body: jsonBody(input),
    }),
  solvePlatformBatch: (id: number, input: { limit?: number; max_steps?: number }) =>
    request<{ started: number; results: { remote_id: string; title: string; challenge_id?: number; error?: string; run?: SolverRun; run_error?: string }[] }>(
      `/platforms/${id}/solve-batch`,
      { method: "POST", body: jsonBody(input) },
    ),

  listCampaigns: (platformId: number) =>
    request<{ campaigns: PlatformCampaign[] }>(`/platforms/${platformId}/campaigns`),
  startCampaign: (platformId: number, input: { max_steps?: number; max_attempts?: number; max_tokens?: number; max_duration_minutes?: number }) =>
    request<{ campaign: PlatformCampaign }>(`/platforms/${platformId}/campaigns`, {
      method: "POST",
      body: jsonBody(input),
    }),
  getCampaign: (id: number) =>
    request<{ campaign: PlatformCampaign; current_run?: SolverRun }>(`/campaigns/${id}`),
  resumeCampaign: (id: number) =>
    request<{ campaign: PlatformCampaign }>(`/campaigns/${id}/resume`, { method: "POST", body: jsonBody({}) }),
  pauseCampaign: (id: number) =>
    request<{ campaign: PlatformCampaign }>(`/campaigns/${id}/pause`, { method: "POST", body: jsonBody({}) }),
  cancelCampaign: (id: number) =>
    request<{ campaign: PlatformCampaign }>(`/campaigns/${id}/cancel`, { method: "POST", body: jsonBody({}) }),

  listFindings: (params?: { status?: string; severity?: string; q?: string; limit?: number }) => {
    const qs = new URLSearchParams();
    if (params?.status) qs.set("status", params.status);
    if (params?.severity) qs.set("severity", params.severity);
    if (params?.q) qs.set("q", params.q);
    if (params?.limit) qs.set("limit", String(params.limit));
    const q = qs.toString();
    return request<{ findings: Finding[] }>(`/findings${q ? `?${q}` : ""}`);
  },
  getFinding: (id: number) => request<{ finding: Finding }>(`/findings/${id}`),
  createFinding: (input: FindingInput) =>
    request<{ finding: Finding }>("/findings", { method: "POST", body: jsonBody(input) }),
  updateFinding: (id: number, input: Partial<FindingInput>) =>
    request<{ finding: Finding }>(`/findings/${id}`, { method: "PUT", body: jsonBody(input) }),
  deleteFinding: (id: number) =>
    request<{ ok: boolean }>(`/findings/${id}`, { method: "DELETE" }),
  generateFindingReport: (id: number) =>
    request<{ finding: Finding }>(`/findings/${id}/report`, { method: "POST", body: jsonBody({}) }),
  downloadFindingBundle: async (id: number) => {
    const r = await requestFile(`/findings/${id}/bundle`);
    return r.blob();
  },
};

export function notifyRefresh() {
  if (typeof window !== "undefined") {
    window.dispatchEvent(new Event("flagstone:refresh"));
  }
}
