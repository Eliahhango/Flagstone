"use client";

import { Monitor, Moon, Sun } from "lucide-react";

import { usePreferences } from "@/components/preferences-provider";
import { Button } from "@/components/ui/button";

const THEME_CYCLE = ["light", "dark", "system"] as const;

export function ThemeSwitcher() {
  const { theme_mode, setThemeMode } = usePreferences();

  const cycleTheme = () => {
    const currentIndex = THEME_CYCLE.indexOf(theme_mode);
    const nextTheme = THEME_CYCLE[(currentIndex + 1) % THEME_CYCLE.length];
    setThemeMode(nextTheme);
  };

  const label =
    theme_mode === "light" ? "Switch theme (currently light)" : theme_mode === "dark" ? "Switch theme (currently dark)" : "Switch theme (currently system)";

  return (
    <Button size="icon" onClick={cycleTheme} aria-label={label} title={label}>
      <Monitor className="hidden [html[data-theme-mode=system]_&]:block" />
      <Sun className="hidden dark:block [html[data-theme-mode=system]_&]:hidden" />
      <Moon className="block dark:hidden [html[data-theme-mode=system]_&]:hidden" />
    </Button>
  );
}
