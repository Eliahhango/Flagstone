"use client";

import * as React from "react";
import Link from "next/link";

import {
  Activity,
  ArrowRight,
  Brain,
  CheckCircle2,
  ClipboardList,
  Flag,
  RefreshCw,
  ShieldAlert,
  Terminal,
} from "lucide-react";

import { StatusBadge } from "@/components/shared/status-badge";
import { ErrorAlert, StatSkeleton, TableSkeleton } from "@/components/shared/states";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useAsyncData } from "@/hooks/use-async-data";
import { api } from "@/lib/api";
import { fmtTime } from "@/lib/utils";

export default function DashboardPage() {
  const { data, loading, error, reload } = useAsyncData(() => api.dashboard(), []);

  const stats = [
    {
      label: "Challenges",
      value: data?.stats.challenges ?? 0,
      hint: `${data?.stats.solved ?? 0} solved`,
      icon: Flag,
      href: "/challenges",
    },
    {
      label: "Active solver runs",
      value: data?.stats.active_runs ?? 0,
      hint: `${data?.stats.runs ?? 0} runs recorded`,
      icon: Terminal,
      href: "/solver",
    },
    {
      label: "Pending approvals",
      value: data?.pending_approvals ?? 0,
      hint: "Network probes await review",
      icon: ClipboardList,
      href: "/approvals",
    },
    {
      label: "Provider usage",
      value: data?.usage.calls ?? 0,
      hint: `${data?.usage.total_tokens ?? 0} tokens · ${data?.usage.failed_calls ?? 0} failed`,
      icon: Activity,
      href: "/llm",
    },
  ];

  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="font-heading text-xl font-semibold tracking-tight">Dashboard</h1>
          <p className="text-muted-foreground text-xs">
            Live state from the Flagstone backend: challenges, autonomous solver runs, approvals, audit events, and
            real provider usage.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => reload()} disabled={loading}>
            <RefreshCw className={loading && data ? "animate-spin" : ""} /> Refresh
          </Button>
          <Button size="sm" asChild>
            <Link href="/challenges">
              <Flag /> Challenges
            </Link>
          </Button>
        </div>
      </div>

      {error ? <ErrorAlert message={error} onRetry={() => reload()} /> : null}

      {!data && loading ? (
        <>
          <StatSkeleton />
          <TableSkeleton rows={5} />
        </>
      ) : data ? (
        <>
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
            {stats.map((s) => {
              const Icon = s.icon;
              return (
                <Link key={s.label} href={s.href} className="group">
                  <Card size="sm" className="h-full transition-colors group-hover:border-primary/40">
                    <CardHeader>
                      <div className="flex items-center justify-between">
                        <CardDescription>{s.label}</CardDescription>
                        <Icon className="size-4 text-muted-foreground" />
                      </div>
                      <CardTitle className="text-2xl tabular-nums">{s.value}</CardTitle>
                      <CardDescription className="text-xs">{s.hint}</CardDescription>
                    </CardHeader>
                  </Card>
                </Link>
              );
            })}
          </div>

          {!data.provider.configured ? (
            <Card size="sm" className="border-amber-500/40 bg-amber-500/5">
              <CardContent className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div className="flex items-start gap-3">
                  <ShieldAlert className="mt-0.5 size-5 text-amber-600" />
                  <div className="space-y-0.5">
                    <p className="font-medium text-sm">No model connection is active</p>
                    <p className="text-muted-foreground text-xs">
                      You can create and edit challenges and approvals, but starting a solver run requires a real model
                      connection (or FLAGSTONE_LLM_* environment variables).
                    </p>
                  </div>
                </div>
                <Button size="sm" variant="outline" asChild>
                  <Link href="/llm">
                    <Brain /> Configure model
                  </Link>
                </Button>
              </CardContent>
            </Card>
          ) : null}

          <div className="grid gap-4 lg:grid-cols-3">
            <Card className="lg:col-span-2">
              <CardHeader className="flex flex-row items-start justify-between gap-3">
                <div className="space-y-1">
                  <CardTitle>Recent solver runs</CardTitle>
                  <CardDescription>Every run persists real bounded model steps and tool output.</CardDescription>
                </div>
                <Button size="xs" variant="outline" asChild>
                  <Link href="/solver">
                    All runs <ArrowRight />
                  </Link>
                </Button>
              </CardHeader>
              <CardContent>
                {data.runs.length === 0 ? (
                  <div className="rounded-lg border border-dashed px-4 py-8 text-center text-muted-foreground text-sm">
                    No solver runs yet. Start one from a challenge.
                  </div>
                ) : (
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Run</TableHead>
                        <TableHead>Challenge</TableHead>
                        <TableHead>Status</TableHead>
                        <TableHead className="hidden sm:table-cell">Steps</TableHead>
                        <TableHead>Updated</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {data.runs.slice(0, 8).map((run) => (
                        <TableRow key={run.id}>
                          <TableCell className="font-mono text-xs">
                            <Link href={`/solver/?run=${run.id}`} className="hover:underline">
                              #{run.id}
                            </Link>
                          </TableCell>
                          <TableCell className="max-w-56 truncate">
                            <Link href={`/challenges/?id=${run.challenge_id}`} className="hover:underline">
                              {run.challenge_title || `#${run.challenge_id}`}
                            </Link>
                          </TableCell>
                          <TableCell>
                            <StatusBadge value={run.status} />
                          </TableCell>
                          <TableCell className="hidden text-xs tabular-nums sm:table-cell">
                            {run.steps_used}/{run.max_steps}
                          </TableCell>
                          <TableCell className="whitespace-nowrap text-muted-foreground text-xs">
                            {fmtTime(run.updated_at)}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>Model provider</CardTitle>
                <CardDescription>Real persisted active connection.</CardDescription>
              </CardHeader>
              <CardContent className="space-y-2 text-sm">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-muted-foreground">Status</span>
                  <Badge variant={data.provider.configured ? "default" : "outline"}>
                    {data.provider.configured ? "connected" : "not connected"}
                  </Badge>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <span className="text-muted-foreground">Model</span>
                  <span className="break-all font-mono text-xs">{data.provider.model || "—"}</span>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <span className="text-muted-foreground">Format</span>
                  <span className="font-mono text-xs">{data.provider.format || data.provider.provider || "—"}</span>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <span className="text-muted-foreground">Source</span>
                  <span className="font-mono text-xs">
                    {data.provider.source === "profile"
                      ? data.provider.profile_name || "saved connection"
                      : data.provider.source || "none"}
                  </span>
                </div>
                <Button size="sm" variant="outline" className="mt-2 w-full" asChild>
                  <Link href="/llm">
                    <Brain /> Manage connections
                  </Link>
                </Button>
              </CardContent>
            </Card>
          </div>

          <div className="grid gap-4 lg:grid-cols-2">
            <Card>
              <CardHeader className="flex flex-row items-start justify-between gap-3">
                <div className="space-y-1">
                  <CardTitle>Challenges</CardTitle>
                  <CardDescription>Latest CTF challenges and solve status.</CardDescription>
                </div>
                <Button size="xs" variant="outline" asChild>
                  <Link href="/challenges">
                    All challenges <ArrowRight />
                  </Link>
                </Button>
              </CardHeader>
              <CardContent>
                {data.challenges.length === 0 ? (
                  <div className="rounded-lg border border-dashed px-4 py-8 text-center text-muted-foreground text-sm">
                    No challenges yet. Create one with a description, attachments, and an optional expected flag.
                  </div>
                ) : (
                  <div className="space-y-2">
                    {data.challenges.slice(0, 6).map((ch) => (
                      <Link
                        key={ch.id}
                        href={`/challenges/?id=${ch.id}`}
                        className="flex items-center justify-between gap-3 rounded-lg border px-3 py-2.5 transition-colors hover:border-primary/40"
                      >
                        <div className="min-w-0">
                          <p className="truncate font-medium text-sm">{ch.title}</p>
                          <p className="text-muted-foreground text-xs">
                            {ch.category} · {ch.difficulty}
                            {ch.files.length > 0 ? ` · ${ch.files.length} file${ch.files.length === 1 ? "" : "s"}` : ""}
                          </p>
                        </div>
                        <div className="flex shrink-0 items-center gap-2">
                          {ch.has_expected_flag ? (
                            <Badge variant="outline" className="hidden text-[10px] sm:inline-flex">
                              verified flag set
                            </Badge>
                          ) : null}
                          <StatusBadge value={ch.status} />
                        </div>
                      </Link>
                    ))}
                  </div>
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="flex flex-row items-start justify-between gap-3">
                <div className="space-y-1">
                  <CardTitle>Recent audit events</CardTitle>
                  <CardDescription>Hash-chained record of challenge, solver, approval, and auth actions.</CardDescription>
                </div>
                <Button size="xs" variant="outline" asChild>
                  <Link href="/audit-log">
                    Full audit log <ArrowRight />
                  </Link>
                </Button>
              </CardHeader>
              <CardContent>
                {data.audit.length === 0 ? (
                  <div className="rounded-lg border border-dashed px-4 py-8 text-center text-muted-foreground text-sm">
                    No audit entries yet.
                  </div>
                ) : (
                  <div className="space-y-2">
                    {data.audit.slice(0, 6).map((entry) => (
                      <div key={entry.id} className="flex items-start justify-between gap-3 rounded-lg border px-3 py-2">
                        <div className="min-w-0">
                          <p className="truncate font-mono text-xs">{entry.action}</p>
                          <p className="truncate text-muted-foreground text-xs">
                            {entry.actor} · {entry.target || "—"}
                          </p>
                        </div>
                        <span className="shrink-0 text-muted-foreground text-xs">{fmtTime(entry.ts)}</span>
                      </div>
                    ))}
                  </div>
                )}
              </CardContent>
            </Card>
          </div>

          {data.stats.solved > 0 ? (
            <p className="flex items-center gap-1.5 text-muted-foreground text-xs">
              <CheckCircle2 className="size-3.5 text-emerald-600" />
              {data.stats.solved} challenge{data.stats.solved === 1 ? "" : "s"} verified as solved against a configured
              expected flag.
            </p>
          ) : null}
        </>
      ) : null}
    </div>
  );
}
