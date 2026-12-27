import type { Metadata } from "next";
import localFont from "next/font/local";

import { PreferencesProvider } from "@/components/preferences-provider";
import { ThemeBootScript } from "@/components/theme-boot-script";
import { TooltipProvider } from "@/components/ui/tooltip";

import "./globals.css";

const geist = localFont({
  src: "../src/fonts/Geist-Variable.woff2",
  variable: "--font-geist",
  display: "swap",
});

const geistMono = localFont({
  src: "../src/fonts/GeistMono-Variable.woff2",
  variable: "--font-geist-mono",
  display: "swap",
});

export const metadata: Metadata = {
  title: "Flagstone — Solve, verify, prove",
  description: "Self-hosted autonomous CTF challenge solver: confined tool execution, approval-gated network probes, verified flags, and full writeups.",
};

export default function RootLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return (
    <html
      lang="en"
      data-theme-mode="light"
      data-theme-preset="default"
      data-content-layout="full-width"
      data-navbar-style="sticky"
      data-sidebar-variant="floating"
      data-sidebar-collapsible="icon"
      data-font="geist"
      suppressHydrationWarning
    >
      <head>
        <ThemeBootScript />
      </head>
      <body className={`${geist.variable} ${geistMono.variable} min-h-screen antialiased`}>
        <TooltipProvider>
          <PreferencesProvider>{children}</PreferencesProvider>
        </TooltipProvider>
      </body>
    </html>
  );
}
