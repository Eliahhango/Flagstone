import {
  BookOpen,
  Brain,
  ClipboardList,
  Crosshair,
  FileText,
  Flag,
  Globe,
  LayoutDashboard,
  ScrollText,
  Settings2,
  Terminal,
  type LucideIcon,
} from "lucide-react";

export interface NavItem {
  id: string;
  title: string;
  url: string;
  icon: LucideIcon;
}

export interface NavGroup {
  id: number;
  label: string;
  items: NavItem[];
}

export const sidebarItems: NavGroup[] = [
  {
    id: 1,
    label: "Challenge ops",
    items: [
      { id: "dashboard", title: "Dashboard", url: "/dashboard", icon: LayoutDashboard },
      { id: "challenges", title: "Challenges", url: "/challenges", icon: Flag },
      { id: "platforms", title: "Platforms", url: "/platforms", icon: Globe },
      { id: "findings", title: "Findings", url: "/findings", icon: FileText },
      { id: "skills", title: "Skills", url: "/skills", icon: BookOpen },
      { id: "solver", title: "Solver runs", url: "/solver", icon: Terminal },
      { id: "approvals", title: "Approvals", url: "/approvals", icon: ClipboardList },
    ],
  },
  {
    id: 2,
    label: "System",
    items: [
      { id: "llm", title: "Models & LLM", url: "/llm", icon: Brain },
      { id: "logs", title: "Logs", url: "/logs", icon: ScrollText },
      { id: "settings", title: "System settings", url: "/settings", icon: Settings2 },
      { id: "audit-log", title: "Audit log", url: "/audit-log", icon: ScrollText },
    ],
  },
];
