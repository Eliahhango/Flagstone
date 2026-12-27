import { PREFERENCE_DEFAULTS } from "@/lib/preferences";

// Applies theme and layout preferences before hydration to avoid flicker.
export function ThemeBootScript() {
  const defaults = JSON.stringify(PREFERENCE_DEFAULTS);
  const code = `
    (function () {
      try {
        var root = document.documentElement;
        var DEFAULTS = ${defaults};
        function readCookie(name) {
          var match = document.cookie.split("; ").find(function(c) { return c.startsWith(name + "="); });
          return match ? decodeURIComponent(match.split("=")[1]) : null;
        }
        function pick(key, allowed) {
          var value = readCookie(key);
          return value && allowed.indexOf(value) !== -1 ? value : DEFAULTS[key];
        }
        var mode = pick("theme_mode", ["light", "dark", "system"]);
        var resolved = mode === "system" && window.matchMedia
          ? (window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light")
          : mode;
        root.classList.toggle("dark", resolved === "dark");
        root.style.colorScheme = resolved === "dark" ? "dark" : "light";
        root.setAttribute("data-theme-mode", mode);
        root.setAttribute("data-theme-preset", pick("theme_preset", ["default", "brutalist", "soft-pop", "tangerine"]));
        root.setAttribute("data-content-layout", pick("content_layout", ["centered", "full-width"]));
        root.setAttribute("data-navbar-style", pick("navbar_style", ["sticky", "scroll"]));
        root.setAttribute("data-sidebar-variant", pick("sidebar_variant", ["sidebar", "inset", "floating"]));
        root.setAttribute("data-sidebar-collapsible", pick("sidebar_collapsible", ["icon", "offcanvas"]));
        root.setAttribute("data-font", DEFAULTS.font);
      } catch (e) {}
    })();
  `;
  return <script dangerouslySetInnerHTML={{ __html: code }} />;
}
