"use client";

import * as React from "react";

import { ArrowDownToLine, Pause, Play, ScrollText, Trash2 } from "lucide-react";

import { PageHeader } from "@/components/shared/page-header";
import { ErrorAlert, TableSkeleton } from "@/components/shared/states";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { api, auth, type LogLine } from "@/lib/api";
import { cn } from "@/lib/utils";

function levelClass(level: string) {
  if (level === "error") return "text-red-500";
  if (level === "warn") return "text-amber-500";
  return "text-sky-500";
}

function fmtClock(ts: string) {
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return ts;
  return d.toLocaleTimeString(undefined, { hour12: false }) + "." + String(d.getMilliseconds()).padStart(3, "0");
}

export default function LogsPage() {
  const [lines, setLines] = React.useState<LogLine[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");
  const [live, setLive] = React.useState(true);
  const [connected, setConnected] = React.useState(false);
  const [level, setLevel] = React.useState("all");
  const [tag, setTag] = React.useState("all");
  const [query, setQuery] = React.useState("");
  const [hasMore, setHasMore] = React.useState(false);
  const [loadingMore, setLoadingMore] = React.useState(false);
  const [autoScroll, setAutoScroll] = React.useState(true);
  const lastSeqRef = React.useRef(0);
  const bottomRef = React.useRef<HTMLDivElement | null>(null);

  const merge = React.useCallback((incoming: LogLine[]) => {
    setLines((prev) => {
      const seen = new Set(prev.map((l) => l.seq));
      const next = [...prev];
      for (const l of incoming) {
        if (!seen.has(l.seq)) {
          next.push(l);
          seen.add(l.seq);
          if (l.seq > lastSeqRef.current) lastSeqRef.current = l.seq;
        }
      }
      next.sort((a, b) => a.seq - b.seq);
      return next.length > 3000 ? next.slice(next.length - 3000) : next;
    });
  }, []);

  // Initial load.
  React.useEffect(() => {
    let alive = true;
    api
      .logsHistory(0, 500)
      .then((res) => {
        if (!alive) return;
        const items = res.items ?? [];
        setLines(items);
        setHasMore(res.has_more);
        for (const l of items) if (l.seq > lastSeqRef.current) lastSeqRef.current = l.seq;
      })
      .catch((err) => {
        if (alive) setError(err instanceof Error ? err.message : "Failed to load logs.");
      })
      .finally(() => {
        if (alive) setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, []);

  // Live stream via fetch SSE (supports Authorization header) with polling fallback.
  React.useEffect(() => {
    if (!live) {
      setConnected(false);
      return;
    }
    let stopped = false;
    const controller = new AbortController();

    async function streamOnce() {
      const token = auth.getToken();
      const since = lastSeqRef.current;
      const res = await fetch(`/api/logs/stream?since=${since}`, {
        headers: token ? { Authorization: `Bearer ${token}` } : {},
        credentials: "same-origin",
        signal: controller.signal,
      });
      if (!res.ok || !res.body) {
        throw new Error(`log stream failed (HTTP ${res.status})`);
      }
      setConnected(true);
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buf = "";
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        buf += decoder.decode(value, { stream: true });
        let idx = buf.indexOf("\n\n");
        while (idx >= 0) {
          const chunk = buf.slice(0, idx);
          buf = buf.slice(idx + 2);
          const dataLines = chunk
            .split("\n")
            .filter((l) => l.startsWith("data:"))
            .map((l) => l.slice(5).trim());
          for (const data of dataLines) {
            if (!data) continue;
            try {
              const line = JSON.parse(data) as LogLine;
              if (typeof line.seq === "number") merge([line]);
            } catch {
              /* ignore malformed frame */
            }
          }
          idx = buf.indexOf("\n\n");
        }
      }
    }

    let pollTimer: number | undefined;
    async function pollOnce() {
      try {
        const res = await api.listLogs(1000);
        merge(res.lines ?? []);
        setError("");
      } catch {
        /* keep previous lines; stream reconnect or next poll retries */
      }
    }

    async function loop() {
      while (!stopped) {
        try {
          await streamOnce();
        } catch {
          if (stopped) return;
          setConnected(false);
          // Fallback poll so logs still update even if streaming is unavailable.
          await pollOnce();
        }
        if (stopped) return;
        await new Promise((r) => window.setTimeout(r, 1500));
      }
    }

    void loop();
    // Polling always runs as a safety net; merge() dedupes by sequence number.
    pollTimer = window.setInterval(() => {
      void pollOnce();
    }, 5000);

    return () => {
      stopped = true;
      controller.abort();
      if (pollTimer) window.clearInterval(pollTimer);
      setConnected(false);
    };
  }, [live, merge]);

  const tags = React.useMemo(() => {
    const set = new Set<string>();
    for (const l of lines) set.add(l.tag);
    return [...set].sort();
  }, [lines]);

  const filtered = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return lines.filter((l) => {
      if (level !== "all" && l.level !== level) return false;
      if (tag !== "all" && l.tag !== tag) return false;
      if (q && !`${l.tag} ${l.text}`.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [lines, level, tag, query]);

  React.useEffect(() => {
    if (autoScroll) bottomRef.current?.scrollIntoView({ block: "end" });
  }, [filtered.length, autoScroll]);

  async function loadOlder() {
    const oldest = lines[0]?.seq;
    if (!oldest) return;
    setLoadingMore(true);
    try {
      const res = await api.logsHistory(oldest, 300);
      setLines((prev) => {
        const seen = new Set(prev.map((l) => l.seq));
        const older = (res.items ?? []).filter((l) => !seen.has(l.seq));
        return [...older, ...prev];
      });
      setHasMore(res.has_more);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load older logs.");
    } finally {
      setLoadingMore(false);
    }
  }

  return (
    <div className="space-y-4">
      <PageHeader
        title="Logs"
        description="Live in-memory system logs emitted by the real Flagstone server: HTTP API requests, challenge actions, solver steps, approvals, and settings."
        actions={
          <>
            <Badge variant={connected ? "default" : "outline"} className="h-7 px-2.5">
              {connected ? "live stream connected" : live ? "connecting…" : "paused"}
            </Badge>
            <Button size="sm" variant="outline" onClick={() => setLive((v) => !v)}>
              {live ? <Pause /> : <Play />} {live ? "Pause" : "Resume"}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                setLines([]);
                setHasMore(false);
                lastSeqRef.current = lastSeqRef.current;
              }}
            >
              <Trash2 /> Clear view
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                const blob = new Blob([filtered.map((l) => `${l.ts} [${l.level.toUpperCase()}] [${l.tag}] ${l.text}`).join("\n")], {
                  type: "text/plain",
                });
                const url = URL.createObjectURL(blob);
                const a = document.createElement("a");
                a.href = url;
                a.download = "flagstone-logs.txt";
                a.click();
                URL.revokeObjectURL(url);
              }}
            >
              <ArrowDownToLine /> Download
            </Button>
          </>
        }
      />

      {error ? <ErrorAlert message={error} /> : null}

      <Card size="sm">
        <CardContent className="flex flex-col gap-3 sm:flex-row sm:items-center">
          <Select value={level} onValueChange={setLevel}>
            <SelectTrigger className="w-full sm:w-36">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All levels</SelectItem>
              <SelectItem value="info">Info</SelectItem>
              <SelectItem value="warn">Warn</SelectItem>
              <SelectItem value="error">Error</SelectItem>
            </SelectContent>
          </Select>
          <Select value={tag} onValueChange={setTag}>
            <SelectTrigger className="w-full sm:w-40">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All tags</SelectItem>
              {tags.map((t) => (
                <SelectItem key={t} value={t}>
                  {t}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Filter log text…"
            className="sm:flex-1"
          />
          <label className="flex items-center gap-1.5 text-muted-foreground text-xs">
            <input
              type="checkbox"
              checked={autoScroll}
              onChange={(e) => setAutoScroll(e.target.checked)}
              className="size-3.5"
            />
            Follow tail
          </label>
          <span className="text-muted-foreground text-xs tabular-nums">
            {filtered.length}/{lines.length} lines
          </span>
        </CardContent>
      </Card>

      {loading ? (
        <TableSkeleton rows={8} />
      ) : (
        <div className="rounded-xl border bg-card">
          <div className="h-[62vh] overflow-y-auto p-3 font-mono text-xs leading-relaxed">
            {hasMore ? (
              <div className="pb-3 text-center">
                <Button size="xs" variant="outline" onClick={loadOlder} disabled={loadingMore}>
                  {loadingMore ? "Loading…" : "Load older lines"}
                </Button>
              </div>
            ) : null}
            {filtered.length === 0 ? (
              <p className="flex items-center justify-center gap-2 py-16 text-muted-foreground text-sm">
                <ScrollText className="size-4" /> No log lines match the current filters.
              </p>
            ) : (
              filtered.map((l) => (
                <div key={l.seq} className="flex gap-2 border-b border-border/40 py-1 last:border-0">
                  <span className="shrink-0 text-muted-foreground tabular-nums">{fmtClock(l.ts)}</span>
                  <span className={cn("w-10 shrink-0 font-semibold uppercase", levelClass(l.level))}>{l.level}</span>
                  <span className="w-20 shrink-0 truncate text-violet-500">[{l.tag}]</span>
                  <span className="min-w-0 whitespace-pre-wrap break-words">{l.text}</span>
                </div>
              ))
            )}
            <div ref={bottomRef} />
          </div>
        </div>
      )}
    </div>
  );
}
