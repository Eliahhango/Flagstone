"use client";

import * as React from "react";

import { BookOpen, RefreshCw, RotateCcw, Save } from "lucide-react";

import { PageHeader } from "@/components/shared/page-header";
import { EmptyState, ErrorAlert } from "@/components/shared/states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Textarea } from "@/components/ui/textarea";
import { api, notifyRefresh, type SkillInfo } from "@/lib/api";
import { fmtTime } from "@/lib/utils";

export default function SkillsPage() {
  const [skills, setSkills] = React.useState<SkillInfo[]>([]);
  const [skillsDir, setSkillsDir] = React.useState("");
  const [listLoading, setListLoading] = React.useState(true);
  const [selected, setSelected] = React.useState("");
  const [content, setContent] = React.useState("");
  const [original, setOriginal] = React.useState("");
  const [editorLoading, setEditorLoading] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [error, setError] = React.useState("");
  const [editorError, setEditorError] = React.useState("");
  const [notice, setNotice] = React.useState("");

  const dirty = content !== original;

  const loadList = React.useCallback(async () => {
    setListLoading(true);
    setError("");
    try {
      const res = await api.listSkills();
      setSkills(res.skills ?? []);
      setSkillsDir(res.skills_dir ?? "");
      setSelected((prev) => {
        if (prev && (res.skills ?? []).some((s) => s.name === prev)) return prev;
        return res.skills?.[0]?.name ?? "";
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load skills.");
    } finally {
      setListLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void loadList();
  }, [loadList]);

  React.useEffect(() => {
    if (!selected) {
      setContent("");
      setOriginal("");
      return;
    }
    let alive = true;
    setEditorLoading(true);
    setEditorError("");
    setNotice("");
    api
      .getSkill(selected)
      .then((res) => {
        if (!alive) return;
        setContent(res.skill.content);
        setOriginal(res.skill.content);
      })
      .catch((err) => {
        if (alive) setEditorError(err instanceof Error ? err.message : "Failed to load skill.");
      })
      .finally(() => {
        if (alive) setEditorLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [selected]);

  function selectSkill(name: string) {
    if (name === selected) return;
    if (dirty && !window.confirm("Discard unsaved changes to this playbook?")) return;
    setSelected(name);
  }

  async function saveSkill() {
    if (!selected) return;
    setSaving(true);
    setEditorError("");
    setNotice("");
    try {
      const res = await api.saveSkill(selected, content);
      setContent(res.skill.content);
      setOriginal(res.skill.content);
      setSkills((prev) =>
        prev.map((s) => (s.name === res.skill.name ? { ...s, bytes: res.skill.bytes, updated_at: res.skill.updated_at } : s)),
      );
      setNotice(`Saved ${res.skill.file} (${res.skill.bytes} bytes). The solver uses it on the next prompt.`);
      notifyRefresh();
    } catch (err) {
      setEditorError(err instanceof Error ? err.message : "Save failed.");
    } finally {
      setSaving(false);
    }
  }

  const selectedInfo = skills.find((s) => s.name === selected) ?? null;

  return (
    <div className="space-y-4">
      <PageHeader
        title="Skills"
        description="Flat markdown playbooks injected into solver prompts by challenge category. Edit a playbook here and it reloads on the next solver prompt without a restart."
        actions={
          <Button size="sm" variant="outline" onClick={() => loadList()} disabled={listLoading}>
            <RefreshCw className={listLoading ? "animate-spin" : ""} /> Refresh
          </Button>
        }
      />

      {error ? <ErrorAlert message={error} onRetry={() => loadList()} /> : null}
      {notice ? (
        <Alert>
          <Save />
          <AlertTitle>Playbook saved</AlertTitle>
          <AlertDescription>{notice}</AlertDescription>
        </Alert>
      ) : null}

      <div className="grid gap-4 lg:grid-cols-12">
        <Card className="lg:col-span-4">
          <CardHeader>
            <CardTitle className="text-base">Playbooks</CardTitle>
            <CardDescription>
              {skills.length} playbook{skills.length === 1 ? "" : "s"}
              {skillsDir ? (
                <>
                  {" "}
                  in <code className="font-mono text-[11px]">{skillsDir}</code>
                </>
              ) : null}
            </CardDescription>
          </CardHeader>
          <CardContent>
            {listLoading && skills.length === 0 ? (
              <p className="text-muted-foreground text-sm">Loading skills...</p>
            ) : skills.length === 0 ? (
              <EmptyState
                icon={<BookOpen className="size-5" />}
                title="No playbooks found"
                description="Run `go run ./scripts/build_skills.go` to generate the category playbooks, then refresh."
              />
            ) : (
              <div className="space-y-2">
                {skills.map((s) => (
                  <button
                    key={s.name}
                    type="button"
                    onClick={() => selectSkill(s.name)}
                    className={`w-full rounded-lg border px-3 py-2.5 text-left transition-colors ${
                      s.name === selected ? "border-primary bg-primary/5" : "hover:border-primary/40"
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-mono text-sm font-medium">{s.name}</span>
                      <Badge variant="outline" className="font-mono text-[10px]">
                        {s.bytes} B
                      </Badge>
                    </div>
                    <p className="mt-1 font-mono text-muted-foreground text-[11px]">{s.file}</p>
                    <p className="mt-0.5 text-muted-foreground text-[11px]">updated {fmtTime(s.updated_at)}</p>
                  </button>
                ))}
              </div>
            )}
          </CardContent>
        </Card>

        <Card className="lg:col-span-8">
          <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
            <div className="space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <CardTitle className="text-base">
                  {selected ? `skills/${selected}.md` : "Playbook editor"}
                </CardTitle>
                {dirty ? (
                  <Badge variant="destructive" className="text-[10px]">
                    unsaved
                  </Badge>
                ) : null}
              </div>
              <CardDescription>
                Injected under <code className="font-mono text-[11px]">## Playbook: &lt;category&gt;</code>. Keep routing
                guidance and techniques concise; the prompt truncates long playbooks.
              </CardDescription>
            </div>
            {selected ? (
              <div className="flex flex-wrap gap-2">
                <Button size="sm" variant="outline" onClick={() => setContent(original)} disabled={!dirty || saving}>
                  <RotateCcw /> Revert
                </Button>
                <Button size="sm" onClick={() => saveSkill()} disabled={!dirty || saving || editorLoading}>
                  <Save /> {saving ? "Saving..." : "Save changes"}
                </Button>
              </div>
            ) : null}
          </CardHeader>
          <CardContent className="space-y-3">
            {editorError ? <ErrorAlert message={editorError} /> : null}
            {selectedInfo ? (
              <div className="flex flex-wrap gap-3 text-muted-foreground text-xs">
                <span>
                  size: <span className="font-mono">{content.length}</span> chars
                </span>
                <span>
                  saved: <span className="font-mono">{selectedInfo.bytes}</span> bytes
                </span>
                <span>updated: {fmtTime(selectedInfo.updated_at)}</span>
              </div>
            ) : null}
            {!selected && !listLoading ? (
              <p className="text-muted-foreground text-sm">Select a playbook to view or edit it.</p>
            ) : (
              <Textarea
                value={content}
                onChange={(e) => setContent(e.target.value)}
                disabled={editorLoading || saving || !selected}
                rows={24}
                spellCheck={false}
                className="min-h-[520px] font-mono text-xs leading-relaxed"
                placeholder={editorLoading ? "Loading..." : "Playbook markdown"}
              />
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
