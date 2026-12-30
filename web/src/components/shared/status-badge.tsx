import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";

const TONES: Record<string, string> = {
  published: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  completed: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  approved: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  verified: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  solved: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  open: "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-300",
  needs_verification: "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  exhausted: "border-red-500/30 bg-red-500/10 text-red-700 dark:text-red-300",
  generated: "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-300",
  audited: "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-300",
  running: "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-300",
  queued: "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-300",
  cancelled: "border-zinc-500/30 bg-zinc-500/10 text-zinc-700 dark:text-zinc-300",
  paused: "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  awaiting_approval: "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  pending: "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  failed: "border-red-500/30 bg-red-500/10 text-red-700 dark:text-red-300",
  rejected: "border-red-500/30 bg-red-500/10 text-red-700 dark:text-red-300",
  critical: "border-red-500/30 bg-red-500/10 text-red-700 dark:text-red-300",
  high: "border-orange-500/30 bg-orange-500/10 text-orange-700 dark:text-orange-300",
  medium: "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  low: "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-300",
  info: "border-zinc-500/30 bg-zinc-500/10 text-zinc-700 dark:text-zinc-300",
  draft: "border-zinc-500/30 bg-zinc-500/10 text-zinc-700 dark:text-zinc-300",
  in_review: "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  confirmed: "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-300",
  reported: "border-violet-500/30 bg-violet-500/10 text-violet-700 dark:text-violet-300",
  accepted: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  resolved: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
};

export function StatusBadge({ value, className }: { value: string; className?: string }) {
  const label = value.replaceAll("_", " ");
  return (
    <Badge
      variant="outline"
      className={cn("capitalize", TONES[value] ?? "border-border bg-muted/50 text-muted-foreground", className)}
    >
      {label}
    </Badge>
  );
}
