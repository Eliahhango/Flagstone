"use client";

import * as React from "react";
import type { ReactNode } from "react";

import { AppSidebar } from "@/components/layout/app-sidebar";
import { MainContent } from "@/components/layout/main-content";
import { usePreferences } from "@/components/preferences-provider";
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar";
import { auth } from "@/lib/api";
import { readCookie } from "@/lib/preferences";
import { cn } from "@/lib/utils";

export default function MainLayout({ children }: Readonly<{ children: ReactNode }>) {
  const [authed, setAuthed] = React.useState(false);
  const prefs = usePreferences();

  // Client-side auth gate for static export: no local token bounces to /login.
  React.useEffect(() => {
    if (auth.getToken()) {
      setAuthed(true);
    } else {
      auth.clearToken();
      window.location.replace("/login");
    }
  }, []);

  if (!authed) return null;

  const defaultOpen = typeof document === "undefined" ? true : readCookie("sidebar_state") !== "false";
  const variant = prefs.synced ? prefs.sidebar_variant : "floating";
  const collapsible = prefs.synced ? prefs.sidebar_collapsible : "icon";

  return (
    <SidebarProvider
      defaultOpen={defaultOpen}
      style={{ "--sidebar-width": "calc(var(--spacing) * 68)" } as React.CSSProperties}
    >
      <AppSidebar variant={variant} collapsible={collapsible} />
      <SidebarInset
        className={cn(
          "[html[data-content-layout=centered]_&>*]:mx-auto",
          "[html[data-content-layout=centered]_&>*]:w-full",
          "[html[data-content-layout=centered]_&>*]:max-w-screen-2xl",
          "peer-data-[variant=inset]:border",
          "min-w-0 overflow-x-hidden",
        )}
      >
        <MainContent>{children}</MainContent>
      </SidebarInset>
    </SidebarProvider>
  );
}
