export const THEME_MODE_OPTIONS = [
  { label: "Light", value: "light" },
  { label: "Dark", value: "dark" },
  { label: "System", value: "system" },
] as const;
export type ThemeMode = (typeof THEME_MODE_OPTIONS)[number]["value"];
export type ResolvedThemeMode = "light" | "dark";

export const THEME_PRESET_OPTIONS = [
  { label: "Default", value: "default", primary: { light: "oklch(0.205 0 0)", dark: "oklch(0.922 0 0)" } },
  {
    label: "Brutalist",
    value: "brutalist",
    primary: { light: "oklch(0.6489 0.237 26.9728)", dark: "oklch(0.7044 0.1872 23.1858)" },
  },
  {
    label: "Soft Pop",
    value: "soft-pop",
    primary: { light: "oklch(0.5106 0.2301 276.9656)", dark: "oklch(0.6801 0.1583 276.9349)" },
  },
  {
    label: "Tangerine",
    value: "tangerine",
    primary: { light: "oklch(0.64 0.17 36.44)", dark: "oklch(0.64 0.17 36.44)" },
  },
] as const;
export type ThemePreset = (typeof THEME_PRESET_OPTIONS)[number]["value"];

export const SIDEBAR_VARIANT_OPTIONS = [
  { label: "Floating", value: "floating" },
  { label: "Sidebar", value: "sidebar" },
  { label: "Inset", value: "inset" },
] as const;
export type SidebarVariant = (typeof SIDEBAR_VARIANT_OPTIONS)[number]["value"];

export const SIDEBAR_COLLAPSIBLE_OPTIONS = [
  { label: "Icon", value: "icon" },
  { label: "Offcanvas", value: "offcanvas" },
] as const;
export type SidebarCollapsible = (typeof SIDEBAR_COLLAPSIBLE_OPTIONS)[number]["value"];

export const CONTENT_LAYOUT_OPTIONS = [
  { label: "Centered", value: "centered" },
  { label: "Full width", value: "full-width" },
] as const;
export type ContentLayout = (typeof CONTENT_LAYOUT_OPTIONS)[number]["value"];

export const NAVBAR_STYLE_OPTIONS = [
  { label: "Sticky", value: "sticky" },
  { label: "Scroll", value: "scroll" },
] as const;
export type NavbarStyle = (typeof NAVBAR_STYLE_OPTIONS)[number]["value"];

export const PREFERENCE_DEFAULTS = {
  theme_mode: "light" as ThemeMode,
  theme_preset: "default" as ThemePreset,
  content_layout: "full-width" as ContentLayout,
  navbar_style: "sticky" as NavbarStyle,
  sidebar_variant: "floating" as SidebarVariant,
  sidebar_collapsible: "icon" as SidebarCollapsible,
  font: "geist" as const,
};

export type PreferencesState = typeof PREFERENCE_DEFAULTS;

export function applyThemeMode(mode: ThemeMode): ResolvedThemeMode {
  const resolved = resolveThemeMode(mode);
  const doc = document.documentElement;
  doc.setAttribute("data-theme-mode", mode);
  doc.classList.add("disable-transitions");
  doc.classList.toggle("dark", resolved === "dark");
  doc.style.colorScheme = resolved;
  requestAnimationFrame(() => doc.classList.remove("disable-transitions"));
  return resolved;
}

export function resolveThemeMode(mode: ThemeMode): ResolvedThemeMode {
  if (mode === "system") {
    const prefersDark = window.matchMedia?.("(prefers-color-scheme: dark)")?.matches;
    return prefersDark ? "dark" : "light";
  }
  return mode === "dark" ? "dark" : "light";
}

export function applyPreferenceAttributes(state: PreferencesState) {
  const doc = document.documentElement;
  doc.setAttribute("data-theme-preset", state.theme_preset);
  doc.setAttribute("data-content-layout", state.content_layout);
  doc.setAttribute("data-navbar-style", state.navbar_style);
  doc.setAttribute("data-sidebar-variant", state.sidebar_variant);
  doc.setAttribute("data-sidebar-collapsible", state.sidebar_collapsible);
  doc.setAttribute("data-font", state.font);
}

export function readCookie(name: string): string | null {
  if (typeof document === "undefined") return null;
  const match = document.cookie.split("; ").find((row) => row.startsWith(`${name}=`));
  return match ? decodeURIComponent(match.split("=")[1]) : null;
}

export function writeCookie(name: string, value: string, days = 7) {
  if (typeof document === "undefined") return;
  const expires = new Date(Date.now() + days * 864e5).toUTCString();
  document.cookie = `${name}=${encodeURIComponent(value)}; expires=${expires}; path=/; SameSite=Lax`;
}

export function safeOption<T extends string>(raw: string | null, allowed: readonly T[], fallback: T): T {
  return raw && (allowed as readonly string[]).includes(raw) ? (raw as T) : fallback;
}
