"use client";

import * as React from "react";
import Link from "next/link";
import { usePathname } from "next/navigation";

import {
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
} from "@/components/ui/sidebar";
import { api } from "@/lib/api";
import type { NavGroup, NavItem } from "@/lib/navigation";

function normalizePath(pathname: string) {
  if (!pathname) return "/";
  try {
    const decoded = decodeURIComponent(pathname);
    return decoded.length > 1 ? decoded.replace(/\/+$/, "") : decoded;
  } catch {
    return pathname.length > 1 ? pathname.replace(/\/+$/, "") : pathname;
  }
}

function PendingApprovalsBadge() {
  const [count, setCount] = React.useState(0);

  React.useEffect(() => {
    let live = true;
    async function poll() {
      try {
        const data = await api.listApprovals("pending");
        if (live) setCount(data.pending_count ?? data.approvals.length);
      } catch {
        // The header already handles auth/network errors on interactive pages.
      }
    }
    poll();
    const timer = window.setInterval(poll, 5000);
    window.addEventListener("flagstone:refresh", poll);
    return () => {
      live = false;
      window.clearInterval(timer);
      window.removeEventListener("flagstone:refresh", poll);
    };
  }, []);

  if (count === 0) return null;
  return (
    <SidebarMenuBadge className="flex h-4.5 min-w-[18px] items-center justify-center rounded-full bg-amber-500 px-1 text-[10px] font-semibold leading-none text-white shadow-sm ring-1 ring-amber-400/40">
      {count > 99 ? "99+" : count}
    </SidebarMenuBadge>
  );
}

function NavLinkItem({ item, isActive }: { item: NavItem; isActive: boolean }) {
  const Icon = item.icon;
  return (
    <SidebarMenuItem>
      <SidebarMenuButton asChild tooltip={item.title} isActive={isActive}>
        <Link prefetch={false} href={item.url}>
          <Icon />
          <span>{item.title}</span>
        </Link>
      </SidebarMenuButton>
      {item.id === "approvals" ? <PendingApprovalsBadge /> : null}
    </SidebarMenuItem>
  );
}

export function NavMain({ items }: { items: readonly NavGroup[] }) {
  const pathname = usePathname();
  const path = normalizePath(pathname);

  const isItemActive = (item: NavItem) => path === item.url || path.startsWith(`${item.url}/`);

  return (
    <>
      {items.map((group) => (
        <SidebarGroup key={group.id}>
          {group.label ? (
            <SidebarGroupLabel className="group-data-[collapsible=icon]:pointer-events-none">
              {group.label}
            </SidebarGroupLabel>
          ) : null}
          <SidebarGroupContent>
            <SidebarMenu>
              {group.items.map((item) => (
                <NavLinkItem key={item.id} item={item} isActive={isItemActive(item)} />
              ))}
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      ))}
    </>
  );
}
