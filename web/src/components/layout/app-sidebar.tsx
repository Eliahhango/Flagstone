"use client";

import Link from "next/link";

import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from "@/components/ui/sidebar";
import { usePreferences } from "@/components/preferences-provider";
import { sidebarItems } from "@/lib/navigation";

import { NavMain } from "./nav-main";
import { NavUser } from "./nav-user";

export function AppSidebar({ ...props }: React.ComponentProps<typeof Sidebar>) {
  const { sidebar_variant, sidebar_collapsible, synced, resolvedThemeMode } = usePreferences();

  const variant = synced ? sidebar_variant : props.variant;
  const collapsible = synced ? sidebar_collapsible : props.collapsible;
  const logoSrc = resolvedThemeMode === "dark" ? "/flagstone-dark.svg" : "/flagstone.svg";

  return (
    <Sidebar {...props} variant={variant} collapsible={collapsible}>
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton asChild>
              <Link prefetch={false} href="/dashboard" className="gap-2.5">
                {/* eslint-disable-next-line @next/next/no-img-element */}
                <img src={logoSrc} alt="Flagstone" width={36} height={36} className="shrink-0" />
                <span className="font-semibold text-base group-data-[collapsible=icon]:hidden">Flagstone</span>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <NavMain items={sidebarItems} />
      </SidebarContent>
      <SidebarFooter>
        <NavUser />
      </SidebarFooter>
    </Sidebar>
  );
}
