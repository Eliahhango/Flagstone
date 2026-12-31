"use client";

import * as React from "react";
import Link from "next/link";

import { CheckCircle2, ClipboardList, Globe, Network, XCircle } from "lucide-react";

import { PageHeader } from "@/components/shared/page-header";
import { EmptyState, ErrorAlert, TableSkeleton } from "@/components/shared/states";
import { StatusBadge } from "@/components/shared/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { useAsyncData } from "@/hooks/use-async-data";
import { api, notifyRefresh, type RunApproval } from "@/lib/api";
import { fmtTime } from "@/lib/utils";

const TABS = [
  { value: "pending", label: "Pending" },
  { value: "approved", label: "Approved" },
  { value: "rejected", label: "Rejected" },
  { value: "cancelled", label: "Cancelled" },
  { value: "all", label: "All" },
];

interface ProbePayload {
  url?: string;
  method?: string;
  headers?: Record<string, string> | null;
  body?: string;
  host?: string;
  port?: number;
  data?: string;
  urls?: string[];
  framing?: string;
  exchanges?: unknown[];
  scope?: string[];
  outside_scope?: boolean;
  thought?: string;
  run_id?: number;
  ports?: string;
  ports_count?: number;
  paths?: number;
  path_preview?: string;
}

function parsePayload(raw: string): ProbePayload {
  try {
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed === "object") return parsed as ProbePayload;
  } catch {
    // Fall through to empty payload.
  }
  return {};
}

function actionLabel(action: string) {
  if (action === "network_probe" || action === "http_probe") return "HTTP network probe";
  if (action === "tcp_probe") return "TCP connection probe";
  if (action === "network_session") return "Network session";
  if (action === "http_session") return "HTTP session";
  if (action === "tcp_session") return "TCP session";
  if (action === "network_scan") return "TCP port scan";
  if (action === "network_fuzz") return "HTTP route fuzz";
  return action.replaceAll("_", " ");
}

function targetSummary(a: RunApproval): string {
  const p = parsePayload(a.payload);
  if (p.urls && p.urls.length > 0) {
    return `${(p.method || "GET").toUpperCase()} ${p.urls.length} request(s): ${p.urls.join(", ")}`;
  }
  if (p.ports) return `TCP scan ${p.host || "?"} ports ${p.ports}${p.ports_count ? ` (${p.ports_count})` : ""}`;
  if (p.path_preview !== undefined || p.paths !== undefined) {
    return `${(p.method || "GET").toUpperCase()} fuzz ${p.url || "?"} (${p.paths ?? 0} paths)`;
  }
  if (p.url) return `${(p.method || "GET").toUpperCase()} ${p.url}`;
  if (p.host) return `TCP ${p.host}:${p.port ?? "?"}${p.framing ? ` (${p.framing})` : ""}`;
  return a.payload || "—";
}

function scopeSummary(a: RunApproval): string {
  const p = parsePayload(a.payload);
  return p.scope && p.scope.length > 0 ? p.scope.join(", ") : "—";
}

export default function ApprovalsPage() {
  const [tab, setTab] = React.useState("pending");
  const { data, loading, error, reload } = useAsyncData(
    () => api.listApprovals(tab === "all" ? undefined : tab),
    [tab],
  );
  const [target, setTarget] = React.useState<RunApproval | null>(null);
  const [note, setNote] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [actionError, setActionError] = React.useState("");
  const [notice, setNotice] = React.useState("");

  const approvals = data?.approvals ?? [];
  const pendingCount = data?.pending_count ?? 0;
  const targetPayload = target ? parsePayload(target.payload) : {};
  const isScan = target?.action === "network_scan" || !!targetPayload.ports;
  const isFuzz = target?.action === "network_fuzz" || targetPayload.path_preview !== undefined;
  const targetIsTCP =
    target?.action === "tcp_probe" ||
    target?.action === "tcp_session" ||
    (!!targetPayload.host && !!targetPayload.port);
  const isSession = target?.action === "network_session" || !!targetPayload.urls || !!targetPayload.exchanges;

  async function decide(approve: boolean) {
    if (!target) return;
    setBusy(true);
    setActionError("");
    setNotice("");
    try {
      await api.decideApproval(target.id, approve, note.trim());
      notifyRefresh();
      setNotice(
        approve
          ? `Approved approval #${target.id}. The approved ${targetIsTCP ? "TCP" : "HTTP"} action runs against the shown target(s), the scope is persisted on the run, and the solver resumes.`
          : `Rejected approval #${target.id}. The solver run stops without making any network request.`,
      );
      setTarget(null);
      setNote("");
      await reload(true);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "Decision failed.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="space-y-4">
      <PageHeader
        title="Approvals"
        description="Human gate for solver network probes. Nothing leaves the server until the exact HTTP target or TCP host/port and payload is approved, and every decision is recorded in the hash-chained audit log."
      />

      {error ? <ErrorAlert message={error} onRetry={() => reload()} /> : null}
      {notice ? (
        <Alert>
          <CheckCircle2 />
          <AlertTitle>Approval recorded</AlertTitle>
          <AlertDescription>{notice}</AlertDescription>
        </Alert>
      ) : null}

      <div className="flex flex-wrap items-center justify-between gap-3">
        <Tabs value={tab} onValueChange={setTab}>
          <TabsList>
            {TABS.map((t) => (
              <TabsTrigger key={t.value} value={t.value}>
                {t.label}
                {t.value === "pending" && pendingCount > 0 ? ` (${pendingCount})` : ""}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
        <Button variant="outline" size="sm" onClick={() => reload()} disabled={loading}>
          Refresh
        </Button>
      </div>

      {loading && !data ? (
        <TableSkeleton rows={5} />
      ) : approvals.length === 0 ? (
        <EmptyState
          icon={<ClipboardList className="size-5" />}
          title="No approvals in this view"
          description="When the autonomous solver wants to probe an HTTP service or TCP endpoint, it pauses here for an explicit human decision before making any network request."
        />
      ) : (
        <div className="rounded-xl border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-16">ID</TableHead>
                <TableHead>Action</TableHead>
                <TableHead>Target</TableHead>
                <TableHead className="hidden xl:table-cell">Requested scope</TableHead>
                <TableHead className="hidden md:table-cell">Challenge / Run</TableHead>
                <TableHead>Status</TableHead>
                <TableHead className="hidden lg:table-cell">Requested</TableHead>
                <TableHead className="text-right">Review</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {approvals.map((a) => (
                <TableRow key={a.id}>
                  <TableCell className="font-mono text-xs tabular-nums">#{a.id}</TableCell>
                  <TableCell className="whitespace-nowrap">{actionLabel(a.action)}</TableCell>
                  <TableCell className="max-w-xs truncate font-mono text-xs" title={targetSummary(a)}>
                    {targetSummary(a)}
                  </TableCell>
                  <TableCell className="hidden max-w-xs truncate font-mono text-xs xl:table-cell" title={scopeSummary(a)}>
                    {scopeSummary(a)}
                  </TableCell>
                  <TableCell className="hidden text-xs md:table-cell">
                    <Link href={`/challenges/?id=${a.challenge_id}`} className="hover:underline">
                      challenge #{a.challenge_id}
                    </Link>
                    {" · "}
                    <Link href={`/solver/?run=${a.run_id}`} className="hover:underline">
                      run #{a.run_id}
                    </Link>
                  </TableCell>
                  <TableCell>
                    <StatusBadge value={a.status} />
                  </TableCell>
                  <TableCell className="hidden whitespace-nowrap text-muted-foreground text-xs lg:table-cell">
                    {fmtTime(a.requested_at)}
                  </TableCell>
                  <TableCell className="text-right">
                    {a.status === "pending" ? (
                      <Button
                        size="xs"
                        variant="outline"
                        onClick={() => {
                          setTarget(a);
                          setNote("");
                          setActionError("");
                        }}
                      >
                        Review
                      </Button>
                    ) : (
                      <span className="text-muted-foreground text-xs">{a.note || "—"}</span>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      <Dialog open={target !== null} onOpenChange={(open) => (!open ? setTarget(null) : undefined)}>
        <DialogContent className="sm:max-w-xl">
          <DialogHeader>
            <div className="flex items-center gap-3">
              <div className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                {targetIsTCP ? <Network className="size-5" /> : <Globe className="size-5" />}
              </div>
              <div className="space-y-0.5">
                <DialogTitle>
                  {target ? actionLabel(target.action) : "Review approval"} #{target?.id}
                </DialogTitle>
                <DialogDescription>
                  {target
                    ? `Requested by run #${target.run_id} for challenge #${target.challenge_id} at ${fmtTime(target.requested_at)}`
                    : ""}
                </DialogDescription>
              </div>
            </div>
          </DialogHeader>
          <div className="space-y-3">
            {target ? (
              <div className="space-y-2 rounded-lg border bg-muted/40 p-3 text-sm">
                {targetPayload.scope && targetPayload.scope.length > 0 ? (
                  <div>
                    <span className="text-muted-foreground text-xs">Requested scope (host:port, protocol)</span>
                    <ul className="mt-1 space-y-0.5 font-mono text-xs">
                      {targetPayload.scope.map((s) => (
                        <li key={s}>{s}</li>
                      ))}
                    </ul>
                  </div>
                ) : null}
                {targetPayload.urls && targetPayload.urls.length > 0 ? (
                  <div>
                    <span className="text-muted-foreground text-xs">
                      HTTP session ({targetPayload.urls.length} request(s), shared cookie jar, redirects)
                    </span>
                    <pre className="mt-1 max-h-32 overflow-auto whitespace-pre-wrap rounded-md bg-background/60 p-2 font-mono text-[11px]">
                      {targetPayload.urls.join("\n")}
                    </pre>
                  </div>
                ) : null}
                {isScan ? (
                  <>
                    <div>
                      <span className="text-muted-foreground text-xs">TCP connect scan target</span>
                      <p className="break-all font-mono text-xs">
                        {targetPayload.host}:{targetPayload.ports}
                      </p>
                      <p className="text-muted-foreground text-xs">
                        Bounded TCP connect scan with short service banners. No exploit payload is sent.
                      </p>
                    </div>
                  </>
                ) : null}
                {isFuzz ? (
                  <>
                    <div>
                      <span className="text-muted-foreground text-xs">Fuzz target</span>
                      <p className="break-all font-mono text-xs">
                        {(targetPayload.method || "GET").toUpperCase()} {targetPayload.url}
                      </p>
                    </div>
                    <div>
                      <span className="text-muted-foreground text-xs">
                        Paths ({targetPayload.paths ?? 0})
                      </span>
                      <pre className="mt-1 max-h-32 overflow-auto whitespace-pre-wrap rounded-md bg-background/60 p-2 font-mono text-[11px]">
                        {targetPayload.path_preview || "(none)"}
                      </pre>
                      <p className="text-muted-foreground text-xs">
                        Bounded GET/POST requests under this base URL. Redirects are not followed; session cookies are reused.
                      </p>
                    </div>
                  </>
                ) : null}
                {!isSession && !isScan && !isFuzz ? (
                  targetIsTCP ? (
                  <>
                    <div>
                      <span className="text-muted-foreground text-xs">Exact target</span>
                      <p className="break-all font-mono text-xs">
                        {targetPayload.host}:{targetPayload.port}
                      </p>
                    </div>
                    <div>
                      <span className="text-muted-foreground text-xs">Data to send ({targetPayload.data?.length ?? 0} bytes)</span>
                      <pre className="mt-1 max-h-32 overflow-auto whitespace-pre-wrap rounded-md bg-background/60 p-2 font-mono text-xs">
                        {targetPayload.data || "(connect and read banner only)"}
                      </pre>
                    </div>
                  </>
                ) : (
                  <>
                    <div>
                      <span className="text-muted-foreground text-xs">Exact URL</span>
                      <p className="break-all font-mono text-xs">{targetPayload.url || "—"}</p>
                    </div>
                    <div className="flex flex-wrap gap-4 text-xs">
                      <div>
                        <span className="text-muted-foreground">Method</span>
                        <p className="font-mono">{(targetPayload.method || "GET").toUpperCase()}</p>
                      </div>
                      <div>
                        <span className="text-muted-foreground">Timeout</span>
                        <p className="font-mono">bounded single request</p>
                      </div>
                    </div>
                    {targetPayload.headers && Object.keys(targetPayload.headers).length > 0 ? (
                      <div>
                        <span className="text-muted-foreground text-xs">Headers</span>
                        <pre className="mt-1 max-h-28 overflow-auto whitespace-pre-wrap rounded-md bg-background/60 p-2 font-mono text-[11px]">
                          {Object.entries(targetPayload.headers)
                            .map(([k, v]) => `${k}: ${v}`)
                            .join("\n")}
                        </pre>
                      </div>
                    ) : null}
                    {targetPayload.body ? (
                      <div>
                        <span className="text-muted-foreground text-xs">Body ({targetPayload.body.length} bytes)</span>
                        <pre className="mt-1 max-h-28 overflow-auto whitespace-pre-wrap rounded-md bg-background/60 p-2 font-mono text-[11px]">
                          {targetPayload.body}
                        </pre>
                      </div>
                    ) : null}
                  </>
                  )
                ) : null}
                {targetPayload.framing || (targetPayload.exchanges && targetPayload.exchanges.length > 0) ? (
                  <div className="text-xs">
                    <span className="text-muted-foreground">TCP session framing:</span>{" "}
                    <span className="font-mono">{targetPayload.framing || "none"}</span>
                    <span className="text-muted-foreground"> · {targetPayload.exchanges?.length ?? 0} exchange(s)</span>
                  </div>
                ) : null}
                {targetPayload.thought ? (
                  <div>
                    <span className="text-muted-foreground text-xs">Model reasoning</span>
                    <p className="text-muted-foreground text-xs">{targetPayload.thought}</p>
                  </div>
                ) : null}
              </div>
            ) : null}
            <div className="rounded-lg border bg-muted/40 p-3 text-sm">
              <p className="font-medium">What happens on approve</p>
              <p className="mt-1 text-muted-foreground">
                Flagstone runs the approved bounded {targetIsTCP ? "TCP action" : "HTTP action"} against the target(s) shown above, records the scope entries on the run, records the response
                in the run transcript, and resumes the solver loop. Later sessions within that approved scope run without another approval; anything outside scope still asks for review.
              </p>
              <p className="mt-2 font-medium">What happens on reject</p>
              <p className="mt-1 text-muted-foreground">
                No network request is made. The solver run fails visibly with the rejection note.
              </p>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="decision-note">Reviewer note (optional)</Label>
              <Textarea
                id="decision-note"
                value={note}
                onChange={(e) => setNote(e.target.value)}
                placeholder="Reason for approving or rejecting"
                rows={3}
              />
            </div>
            {actionError ? <p className="text-destructive text-sm">{actionError}</p> : null}
          </div>
          <DialogFooter className="sm:justify-between">
            <Button type="button" variant="ghost" onClick={() => setTarget(null)} disabled={busy}>
              Cancel
            </Button>
            <div className="flex gap-2">
              <Button type="button" variant="destructive" onClick={() => decide(false)} disabled={busy}>
                <XCircle /> {busy ? "Working…" : "Reject"}
              </Button>
              <Button type="button" onClick={() => decide(true)} disabled={busy}>
                <CheckCircle2 /> {busy ? "Working…" : "Approve"}
              </Button>
            </div>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
