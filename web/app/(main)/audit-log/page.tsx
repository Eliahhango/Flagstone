"use client";

import { Link2, RefreshCw, ScrollText } from "lucide-react";

import { PageHeader } from "@/components/shared/page-header";
import { EmptyState, ErrorAlert, TableSkeleton } from "@/components/shared/states";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useAsyncData } from "@/hooks/use-async-data";
import { api } from "@/lib/api";
import { fmtTime } from "@/lib/utils";

export default function AuditLogPage() {
  const { data, loading, error, reload } = useAsyncData(() => api.listAudit(200));

  const entries = data?.entries ?? [];

  return (
    <div className="space-y-6">
      <PageHeader
        title="Audit log"
        description="Hash-chained record of auth, challenge, solver, approval, and settings events."
        actions={
          <Button variant="outline" size="sm" onClick={() => reload()} disabled={loading}>
            <RefreshCw className={loading ? "animate-spin" : ""} /> Refresh
          </Button>
        }
      />

      {error ? <ErrorAlert message={error} onRetry={() => reload()} /> : null}

      {loading && !data ? (
        <TableSkeleton rows={8} />
      ) : entries.length === 0 ? (
        <EmptyState
          icon={<ScrollText className="size-5" />}
          title="No audit entries"
          description="Events appear as you initialize auth, create challenges, run the solver, and decide approvals."
        />
      ) : (
        <div className="rounded-xl border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-16">ID</TableHead>
                <TableHead>Action</TableHead>
                <TableHead>Actor</TableHead>
                <TableHead>Target</TableHead>
                <TableHead className="hidden md:table-cell">Challenge</TableHead>
                <TableHead>Time</TableHead>
                <TableHead className="hidden lg:table-cell">Hash</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {entries.map((entry) => (
                <TableRow key={entry.id}>
                  <TableCell className="font-mono text-xs tabular-nums">#{entry.id}</TableCell>
                  <TableCell>
                    <Badge variant="outline" className="font-mono text-xs">
                      {entry.action}
                    </Badge>
                  </TableCell>
                  <TableCell>{entry.actor}</TableCell>
                  <TableCell className="max-w-xs truncate font-mono text-xs">{entry.target}</TableCell>
                  <TableCell className="hidden text-xs md:table-cell">
                    {entry.challenge_id ? `#${entry.challenge_id}` : "—"}
                  </TableCell>
                  <TableCell className="whitespace-nowrap text-muted-foreground text-xs">
                    {fmtTime(entry.ts)}
                  </TableCell>
                  <TableCell className="hidden max-w-40 lg:table-cell">
                    <span className="flex items-center gap-1 font-mono text-muted-foreground text-xs" title={entry.hash}>
                      <Link2 className="size-3 shrink-0" />
                      {entry.hash.slice(0, 12)}…
                    </span>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  );
}
