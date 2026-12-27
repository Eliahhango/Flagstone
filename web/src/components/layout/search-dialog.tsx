"use client";

import * as React from "react";
import { useRouter } from "next/navigation";

import { Search } from "lucide-react";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { sidebarItems } from "@/lib/navigation";

const searchItems = sidebarItems.flatMap((group) =>
  group.items.map((item) => ({
    id: item.id,
    group: group.label,
    label: item.title,
    url: item.url,
    icon: item.icon,
  })),
);

export function SearchDialog() {
  const [open, setOpen] = React.useState(false);
  const [query, setQuery] = React.useState("");
  const router = useRouter();

  React.useEffect(() => {
    const down = (e: KeyboardEvent) => {
      if (e.key.toLowerCase() === "j" && (e.metaKey || e.ctrlKey)) {
        e.preventDefault();
        setOpen((prev) => !prev);
      }
    };
    document.addEventListener("keydown", down);
    return () => document.removeEventListener("keydown", down);
  }, []);

  const handleOpenChange = (value: boolean) => {
    setOpen(value);
    if (!value) setQuery("");
  };

  const filtered = searchItems.filter((item) => {
    const q = query.trim().toLowerCase();
    if (!q) return true;
    return `${item.group} ${item.label}`.toLowerCase().includes(q);
  });

  const groups = [...new Set(filtered.map((item) => item.group))];

  const handleSelect = (url: string) => {
    handleOpenChange(false);
    router.push(url);
  };

  return (
    <>
      <Button
        onClick={() => handleOpenChange(true)}
        variant="link"
        className="px-0! font-normal text-muted-foreground hover:no-underline"
      >
        <Search data-icon="inline-start" />
        Search
        <kbd className="inline-flex h-5 select-none items-center gap-1 rounded border bg-muted px-1.5 font-medium text-[10px]">
          <span className="text-xs">⌘</span>J
        </kbd>
      </Button>
      <Dialog open={open} onOpenChange={handleOpenChange}>
        <DialogContent className="top-[20%] translate-y-0 gap-3 p-0 sm:max-w-lg">
          <DialogHeader className="sr-only">
            <DialogTitle>Search Flagstone</DialogTitle>
            <DialogDescription>Navigate between Flagstone pages.</DialogDescription>
          </DialogHeader>
          <div className="flex items-center gap-2 border-b px-4 py-3">
            <Search className="size-4 text-muted-foreground" />
            <Input
              autoFocus
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search tools…"
              className="h-7 border-0 bg-transparent px-0 shadow-none focus-visible:ring-0 dark:bg-transparent"
            />
          </div>
          <div className="max-h-80 overflow-y-auto px-2 pb-2">
            {filtered.length === 0 ? (
              <p className="px-3 py-6 text-center text-sm text-muted-foreground">No matching tools.</p>
            ) : (
              groups.map((group) => (
                <div key={group} className="py-1">
                  <p className="px-2 py-1.5 text-xs font-medium text-muted-foreground">{group}</p>
                  {filtered
                    .filter((item) => item.group === group)
                    .map((item) => {
                      const Icon = item.icon;
                      return (
                        <button
                          key={item.id}
                          type="button"
                          onClick={() => handleSelect(item.url)}
                          className="flex w-full items-center gap-2 rounded-md px-2 py-2 text-left text-sm hover:bg-accent hover:text-accent-foreground"
                        >
                          <Icon className="size-4 text-muted-foreground" />
                          <span>{item.label}</span>
                        </button>
                      );
                    })}
                </div>
              ))
            )}
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}
