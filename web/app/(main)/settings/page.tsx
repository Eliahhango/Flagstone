"use client";

import * as React from "react";

import { KeyRound, RefreshCw, Save, Settings2, ShieldCheck } from "lucide-react";

import { PageHeader } from "@/components/shared/page-header";
import { ErrorAlert, TableSkeleton } from "@/components/shared/states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useAsyncData } from "@/hooks/use-async-data";
import { api, type Settings } from "@/lib/api";

export default function SettingsPage() {
  const { data, loading, error, reload } = useAsyncData(() => api.getSettings());
  const [maxSteps, setMaxSteps] = React.useState("6");
  const [solveBatchLimit, setSolveBatchLimit] = React.useState("3");
  const [saving, setSaving] = React.useState(false);
  const [saveError, setSaveError] = React.useState("");
  const [saved, setSaved] = React.useState(false);

  const [currentPassword, setCurrentPassword] = React.useState("");
  const [newPassword, setNewPassword] = React.useState("");
  const [confirmPassword, setConfirmPassword] = React.useState("");
  const [pwBusy, setPwBusy] = React.useState(false);
  const [pwError, setPwError] = React.useState("");
  const [pwDone, setPwDone] = React.useState(false);

  React.useEffect(() => {
    if (data) {
      setMaxSteps(String(data.default_max_steps));
      setSolveBatchLimit(String(data.solve_batch_limit ?? 3));
    }
  }, [data]);

  async function saveSettings(e: React.FormEvent) {
    e.preventDefault();
    setSaving(true);
    setSaveError("");
    setSaved(false);
    try {
      await api.updateSettings({ default_max_steps: Number(maxSteps), solve_batch_limit: Number(solveBatchLimit) });
      setSaved(true);
      await reload(true);
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : "Save failed.");
    } finally {
      setSaving(false);
    }
  }

  async function changePassword(e: React.FormEvent) {
    e.preventDefault();
    setPwError("");
    setPwDone(false);
    if (newPassword !== confirmPassword) {
      setPwError("New password and confirmation do not match.");
      return;
    }
    setPwBusy(true);
    try {
      await api.changePassword(currentPassword, newPassword);
      setPwDone(true);
      setCurrentPassword("");
      setNewPassword("");
      setConfirmPassword("");
    } catch (err) {
      setPwError(err instanceof Error ? err.message : "Password change failed.");
    } finally {
      setPwBusy(false);
    }
  }

  const settings: Settings | null = data ?? null;

  return (
    <div className="space-y-6">
      <PageHeader
        title="System settings"
        description="Real persisted settings that change server behavior, plus runtime and security status."
        actions={
          <Button variant="outline" size="sm" onClick={() => reload()} disabled={loading}>
            <RefreshCw /> Refresh
          </Button>
        }
      />

      {error ? <ErrorAlert message={error} onRetry={() => reload()} /> : null}

      {loading && !settings ? (
        <TableSkeleton rows={5} />
      ) : settings ? (
        <>
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <Card size="sm">
              <CardHeader>
                <CardDescription>Runtime</CardDescription>
                <CardTitle className="text-sm">Go server + embedded UI</CardTitle>
                <CardDescription className="break-all font-mono text-xs">{settings.listen_addr}</CardDescription>
              </CardHeader>
            </Card>
            <Card size="sm">
              <CardHeader>
                <CardDescription>Workspace root</CardDescription>
                <CardTitle className="break-all font-mono text-xs">{settings.workspace_root}</CardTitle>
              </CardHeader>
            </Card>
            <Card size="sm">
              <CardHeader>
                <CardDescription>LLM provider</CardDescription>
                <CardTitle className="text-base">
                  <Badge variant={settings.llm_configured ? "default" : "outline"}>
                    {settings.llm_configured ? "configured" : "not configured"}
                  </Badge>
                </CardTitle>
                <CardDescription className="break-all font-mono text-xs">
                  {settings.llm_model || "—"}
                  {settings.profile_name ? ` · ${settings.profile_name}` : settings.llm_source ? ` · ${settings.llm_source}` : ""}
                </CardDescription>
              </CardHeader>
            </Card>
            <Card size="sm">
              <CardHeader>
                <CardDescription>Authentication</CardDescription>
                <CardTitle className="text-base">
                  <Badge variant={settings.auth_initialized ? "default" : "outline"}>
                    {settings.auth_initialized ? "initialized" : "not initialized"}
                  </Badge>
                </CardTitle>
                <CardDescription className="text-xs">Max request body {settings.max_body_bytes} bytes</CardDescription>
              </CardHeader>
            </Card>
          </div>

          <div className="grid gap-4 lg:grid-cols-2">
            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <Settings2 className="size-4" /> Solver settings
                </CardTitle>
                <CardDescription>
                  Persisted in PostgreSQL settings and applied as the default step budget for new solver runs.
                </CardDescription>
              </CardHeader>
              <CardContent>
                <form onSubmit={saveSettings} className="space-y-4">
                  <div className="space-y-1.5">
                    <Label htmlFor="max-steps">Default max steps (1–24)</Label>
                    <Input
                      id="max-steps"
                      type="number"
                      min={1}
                      max={24}
                      value={maxSteps}
                      onChange={(e) => setMaxSteps(e.target.value)}
                      required
                    />
                    <p className="text-muted-foreground text-xs">
                      Stored as solver.max_steps. Existing runs keep their recorded step budget. Hard cap per run is 24
                      steps.
                    </p>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="solve-batch-limit">Solve batch limit (1–10)</Label>
                    <Input
                      id="solve-batch-limit"
                      type="number"
                      min={1}
                      max={10}
                      value={solveBatchLimit}
                      onChange={(e) => setSolveBatchLimit(e.target.value)}
                      required
                    />
                    <p className="text-muted-foreground text-xs">
                      Stored as solver.solve_batch_limit. Caps how many unsolved platform challenges one solve-batch
                      request may start.
                    </p>
                  </div>
                  {saveError ? <ErrorAlert message={saveError} /> : null}
                  {saved ? (
                    <Alert>
                      <AlertTitle>Settings saved</AlertTitle>
                      <AlertDescription>Changes are persisted and have been applied.</AlertDescription>
                    </Alert>
                  ) : null}
                  <Button type="submit" size="sm" disabled={saving}>
                    <Save /> {saving ? "Saving…" : "Save settings"}
                  </Button>
                </form>
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <KeyRound className="size-4" /> Change password
                </CardTitle>
                <CardDescription>
                  Verifies the current bcrypt hash and stores a new bcrypt hash in settings. Never returns password
                  hashes through the API.
                </CardDescription>
              </CardHeader>
              <CardContent>
                <form onSubmit={changePassword} className="space-y-4">
                  <div className="space-y-1.5">
                    <Label htmlFor="current-password">Current password</Label>
                    <Input
                      id="current-password"
                      type="password"
                      autoComplete="current-password"
                      value={currentPassword}
                      onChange={(e) => setCurrentPassword(e.target.value)}
                      required
                    />
                  </div>
                  <div className="grid gap-4 sm:grid-cols-2">
                    <div className="space-y-1.5">
                      <Label htmlFor="new-password">New password</Label>
                      <Input
                        id="new-password"
                        type="password"
                        autoComplete="new-password"
                        value={newPassword}
                        onChange={(e) => setNewPassword(e.target.value)}
                        required
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="confirm-password">Confirm new password</Label>
                      <Input
                        id="confirm-password"
                        type="password"
                        autoComplete="new-password"
                        value={confirmPassword}
                        onChange={(e) => setConfirmPassword(e.target.value)}
                        required
                      />
                    </div>
                  </div>
                  {pwError ? <ErrorAlert message={pwError} /> : null}
                  {pwDone ? (
                    <Alert>
                      <AlertTitle>Password changed</AlertTitle>
                      <AlertDescription>Use the new password on next sign-in.</AlertDescription>
                    </Alert>
                  ) : null}
                  <Button type="submit" size="sm" disabled={pwBusy || !currentPassword || !newPassword}>
                    <ShieldCheck /> {pwBusy ? "Updating…" : "Change password"}
                  </Button>
                </form>
              </CardContent>
            </Card>
          </div>
        </>
      ) : null}
    </div>
  );
}
