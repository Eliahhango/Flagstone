"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";

import { AlertTriangle, ShieldCheck } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api, auth } from "@/lib/api";

export default function LoginPage() {
  const router = useRouter();
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [checking, setChecking] = useState(true);
  const [agreed, setAgreed] = useState(false);
  const [noticeOpen, setNoticeOpen] = useState(false);

  useEffect(() => {
    if (auth.getToken()) {
      window.location.replace("/dashboard");
      return;
    }
    api
      .authStatus()
      .then(({ initialized }) => {
        if (!initialized) router.replace("/setup");
      })
      .catch(() => setError("Unable to reach the Flagstone server. Check that the backend is running."))
      .finally(() => setChecking(false));
  }, [router]);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!agreed) {
      setError("Confirm you are authorized to use this instance before signing in.");
      return;
    }
    setLoading(true);
    setError("");
    try {
      const { token } = await api.login(password);
      auth.setToken(token);
      window.location.replace("/dashboard");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Sign in failed.");
    } finally {
      setLoading(false);
    }
  }

  if (checking) {
    return (
      <div role="status" className="flex min-h-dvh items-center justify-center text-muted-foreground">
        Checking server state…
      </div>
    );
  }

  return (
    <div className="relative flex min-h-dvh">
      {/* Left panel — brand visual */}
      <div className="relative hidden items-center justify-center overflow-hidden bg-primary p-12 text-center lg:flex lg:w-1/3">
        {/* eslint-disable-next-line @next/next/no-img-element */}
        <img src="/flagstone-login.svg" alt="" aria-hidden className="absolute inset-0 size-full object-cover" />
        <div className="absolute inset-0 bg-gradient-to-b from-black/40 via-black/10 to-black/60" />
        <div className="relative flex flex-col items-center gap-4">
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img
            src="/flagstone-login-top.svg"
            alt="Flagstone"
            width={144}
            height={144}
            className="relative drop-shadow-[0_0_28px_rgba(255,255,255,0.35)]"
          />
          <p className="relative text-2xl font-semibold tracking-tight text-white drop-shadow">Flagstone</p>
          <p className="relative max-w-xs text-sm text-white/70">
            Solve authorized CTF challenges with confined tools, approval-gated probes, and verified proofs.
          </p>
        </div>
      </div>

      {/* Right panel */}
      <div className="flex w-full items-center justify-center bg-background p-8 lg:w-2/3">
        <div className="w-full max-w-md space-y-10 py-24 lg:py-32">
          <div className="space-y-4 text-center">
            <h2 className="text-2xl font-medium tracking-tight">Welcome back to Flagstone</h2>
            <p className="mx-auto max-w-xl text-muted-foreground">
              Sign in to your self-hosted CTF solver workspace.
            </p>
          </div>
          <form onSubmit={handleSubmit} className="flex flex-col gap-4">
            <div className="space-y-1.5">
              <Label htmlFor="username">Username</Label>
              <Input id="username" value="admin" readOnly className="bg-muted text-muted-foreground" />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="password">Password</Label>
              <Input
                id="password"
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="Enter your admin password"
                autoFocus
                autoComplete="current-password"
              />
            </div>
            <div className="flex items-start gap-2">
              <Checkbox
                id="agree-terms"
                checked={agreed}
                onCheckedChange={(v) => setAgreed(v === true)}
                className="mt-0.5"
              />
              <Label htmlFor="agree-terms" className="text-sm font-normal leading-relaxed text-muted-foreground">
                I confirm I will use this instance only on challenges and systems I own or am authorized to test.
                <button
                  type="button"
                  onClick={() => setNoticeOpen(true)}
                  className="mx-0.5 font-medium text-primary underline-offset-4 hover:underline"
                >
                  Authorized-use notice
                </button>
              </Label>
            </div>
            {error && <p className="text-sm text-destructive">{error}</p>}
            <Button type="submit" className="w-full" disabled={loading || !password || !agreed}>
              {loading ? "Signing in…" : "Sign in"}
            </Button>
          </form>
          <p className="text-center text-xs text-muted-foreground">
            Self-hosted · credentials stay on this server
          </p>
        </div>
      </div>

      <Dialog open={noticeOpen} onOpenChange={setNoticeOpen}>
        <DialogContent className="gap-0 p-0 sm:max-w-2xl">
          <DialogHeader className="flex-row items-center gap-3 border-b px-6 py-4">
            <div className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
              <ShieldCheck className="size-5" />
            </div>
            <div className="space-y-0.5">
              <DialogTitle className="text-base">Authorized-use notice</DialogTitle>
              <DialogDescription className="text-xs">
                Flagstone is a self-hosted capture-the-flag challenge solver.
              </DialogDescription>
            </div>
          </DialogHeader>
          <div className="max-h-[55vh] space-y-4 overflow-y-auto px-6 py-5 text-sm leading-relaxed text-muted-foreground">
            <p className="rounded-lg border bg-muted/40 p-3 text-foreground/80">
              On first launch you choose the admin password locally. Flagstone stores only a bcrypt hash in PostgreSQL.
            </p>
            <section className="space-y-1.5">
              <h4 className="flex items-center gap-2 font-medium text-foreground">1. Confined workspace</h4>
              <p className="pl-4">
                Challenges, uploaded attachments, solver PoCs, and writeups stay inside the configured workspace root.
              </p>
            </section>
            <section className="space-y-1.5">
              <h4 className="flex items-center gap-2 font-medium text-foreground">2. Human approval gate</h4>
              <p className="pl-4">
                Network probes require explicit human approval of the exact URL and are recorded in the hash-chained audit log. Solver Python runs in a bubblewrap sandbox with no network.
              </p>
            </section>
            <section className="space-y-2">
              <h4 className="flex items-center gap-2 font-medium text-destructive">
                <AlertTriangle className="size-4" /> 3. Authorized environments only
              </h4>
              <p className="pl-4">
                Only generate, audit, or publish projects for systems you own or have written permission to test and
                operate. You are responsible for complying with applicable law and agreements.
              </p>
            </section>
          </div>
          <DialogFooter className="mx-0 mb-0 flex-col items-stretch gap-2 rounded-b-xl px-6 sm:flex-row sm:items-center sm:justify-between">
            <p className="text-xs text-muted-foreground">By continuing you accept responsibility for authorized use.</p>
            <DialogClose asChild>
              <Button
                type="button"
                onClick={() => {
                  setAgreed(true);
                  setError("");
                }}
              >
                I understand
              </Button>
            </DialogClose>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
