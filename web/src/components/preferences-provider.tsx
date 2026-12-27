"use client";

import * as React from "react";

import {
  applyPreferenceAttributes,
  applyThemeMode,
  CONTENT_LAYOUT_OPTIONS,
  NAVBAR_STYLE_OPTIONS,
  PREFERENCE_DEFAULTS,
  readCookie,
  resolveThemeMode,
  safeOption,
  SIDEBAR_COLLAPSIBLE_OPTIONS,
  SIDEBAR_VARIANT_OPTIONS,
  THEME_MODE_OPTIONS,
  THEME_PRESET_OPTIONS,
  writeCookie,
  type ContentLayout,
  type NavbarStyle,
  type PreferencesState,
  type ResolvedThemeMode,
  type SidebarCollapsible,
  type SidebarVariant,
  type ThemeMode,
  type ThemePreset,
} from "@/lib/preferences";

interface PreferencesContextValue extends PreferencesState {
  resolvedThemeMode: ResolvedThemeMode;
  synced: boolean;
  setThemeMode: (value: ThemeMode) => void;
  setThemePreset: (value: ThemePreset) => void;
  setContentLayout: (value: ContentLayout) => void;
  setNavbarStyle: (value: NavbarStyle) => void;
  setSidebarVariant: (value: SidebarVariant) => void;
  setSidebarCollapsible: (value: SidebarCollapsible) => void;
  restoreDefaults: () => void;
}

const PreferencesContext = React.createContext<PreferencesContextValue | null>(null);

const THEME_MODES = THEME_MODE_OPTIONS.map((o) => o.value);
const THEME_PRESETS = THEME_PRESET_OPTIONS.map((o) => o.value);
const CONTENT_LAYOUTS = CONTENT_LAYOUT_OPTIONS.map((o) => o.value);
const NAVBAR_STYLES = NAVBAR_STYLE_OPTIONS.map((o) => o.value);
const SIDEBAR_VARIANTS = SIDEBAR_VARIANT_OPTIONS.map((o) => o.value);
const SIDEBAR_COLLAPSIBLES = SIDEBAR_COLLAPSIBLE_OPTIONS.map((o) => o.value);

function readInitialState(): PreferencesState {
  if (typeof document === "undefined") return PREFERENCE_DEFAULTS;
  const root = document.documentElement;
  return {
    theme_mode: safeOption(
      root.getAttribute("data-theme-mode") ?? readCookie("theme_mode"),
      THEME_MODES,
      PREFERENCE_DEFAULTS.theme_mode,
    ),
    theme_preset: safeOption(
      root.getAttribute("data-theme-preset") ?? readCookie("theme_preset"),
      THEME_PRESETS,
      PREFERENCE_DEFAULTS.theme_preset,
    ),
    content_layout: safeOption(
      root.getAttribute("data-content-layout") ?? readCookie("content_layout"),
      CONTENT_LAYOUTS,
      PREFERENCE_DEFAULTS.content_layout,
    ),
    navbar_style: safeOption(
      root.getAttribute("data-navbar-style") ?? readCookie("navbar_style"),
      NAVBAR_STYLES,
      PREFERENCE_DEFAULTS.navbar_style,
    ),
    sidebar_variant: safeOption(
      root.getAttribute("data-sidebar-variant") ?? readCookie("sidebar_variant"),
      SIDEBAR_VARIANTS,
      PREFERENCE_DEFAULTS.sidebar_variant,
    ),
    sidebar_collapsible: safeOption(
      root.getAttribute("data-sidebar-collapsible") ?? readCookie("sidebar_collapsible"),
      SIDEBAR_COLLAPSIBLES,
      PREFERENCE_DEFAULTS.sidebar_collapsible,
    ),
    font: PREFERENCE_DEFAULTS.font,
  };
}

export function PreferencesProvider({ children }: { children: React.ReactNode }) {
  const [state, setState] = React.useState<PreferencesState>(PREFERENCE_DEFAULTS);
  const [resolvedThemeMode, setResolvedThemeMode] = React.useState<ResolvedThemeMode>("light");
  const [synced, setSynced] = React.useState(false);

  React.useEffect(() => {
    const initial = readInitialState();
    setState(initial);
    applyPreferenceAttributes(initial);
    setResolvedThemeMode(applyThemeMode(initial.theme_mode));
    const id = requestAnimationFrame(() => setSynced(true));
    return () => cancelAnimationFrame(id);
  }, []);

  React.useEffect(() => {
    if (!synced) return;
    applyThemeMode(state.theme_mode);
    applyPreferenceAttributes(state);
    writeCookie("theme_mode", state.theme_mode);
    writeCookie("theme_preset", state.theme_preset);
    writeCookie("content_layout", state.content_layout);
    writeCookie("navbar_style", state.navbar_style);
    writeCookie("sidebar_variant", state.sidebar_variant);
    writeCookie("sidebar_collapsible", state.sidebar_collapsible);
    setResolvedThemeMode(resolveThemeMode(state.theme_mode));

    if (state.theme_mode !== "system" || typeof window === "undefined") return;
    const media = window.matchMedia?.("(prefers-color-scheme: dark)");
    if (!media) return;
    const listener = () => {
      setResolvedThemeMode(applyThemeMode("system"));
    };
    media.addEventListener("change", listener);
    return () => media.removeEventListener("change", listener);
  }, [state, synced]);

  const value = React.useMemo<PreferencesContextValue>(
    () => ({
      ...state,
      resolvedThemeMode,
      synced,
      setThemeMode: (theme_mode) => setState((s) => ({ ...s, theme_mode })),
      setThemePreset: (theme_preset) => setState((s) => ({ ...s, theme_preset })),
      setContentLayout: (content_layout) => setState((s) => ({ ...s, content_layout })),
      setNavbarStyle: (navbar_style) => setState((s) => ({ ...s, navbar_style })),
      setSidebarVariant: (sidebar_variant) => setState((s) => ({ ...s, sidebar_variant })),
      setSidebarCollapsible: (sidebar_collapsible) => setState((s) => ({ ...s, sidebar_collapsible })),
      restoreDefaults: () => setState(PREFERENCE_DEFAULTS),
    }),
    [state, resolvedThemeMode, synced],
  );

  return <PreferencesContext.Provider value={value}>{children}</PreferencesContext.Provider>;
}

export function usePreferences() {
  const ctx = React.useContext(PreferencesContext);
  if (!ctx) throw new Error("Missing PreferencesProvider");
  return ctx;
}
