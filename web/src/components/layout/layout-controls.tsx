"use client";

import { Settings } from "lucide-react";

import { usePreferences } from "@/components/preferences-provider";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import {
  CONTENT_LAYOUT_OPTIONS,
  NAVBAR_STYLE_OPTIONS,
  SIDEBAR_COLLAPSIBLE_OPTIONS,
  SIDEBAR_VARIANT_OPTIONS,
  THEME_MODE_OPTIONS,
  THEME_PRESET_OPTIONS,
} from "@/lib/preferences";

export function LayoutControls() {
  const prefs = usePreferences();
  const preset = THEME_PRESET_OPTIONS.find((p) => p.value === prefs.theme_preset) ?? THEME_PRESET_OPTIONS[0];

  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button size="icon" aria-label="Layout and theme settings" title="Layout and theme settings">
          <Settings />
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-80">
        <div className="flex flex-col gap-5">
          <div className="space-y-1.5">
            <h4 className="font-medium text-sm leading-none">Appearance</h4>
            <p className="text-muted-foreground text-xs">Theme preset, mode, and layout preferences.</p>
          </div>
          <div className="space-y-3 **:data-[slot=toggle-group]:w-full **:data-[slot=toggle-group-item]:flex-1 **:data-[slot=toggle-group-item]:text-xs">
            <div className="space-y-1">
              <Label className="font-medium text-xs">Theme preset</Label>
              <Select value={prefs.theme_preset} onValueChange={(v) => prefs.setThemePreset(v as typeof prefs.theme_preset)}>
                <SelectTrigger size="sm" className="w-full text-xs">
                  <SelectValue placeholder="Select preset" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {THEME_PRESET_OPTIONS.map((item) => (
                      <SelectItem key={item.value} className="text-xs" value={item.value}>
                        <span
                          className="size-2.5 rounded-full"
                          style={{
                            backgroundColor:
                              prefs.resolvedThemeMode === "dark" ? item.primary.dark : item.primary.light,
                          }}
                        />
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>

            <div className="space-y-1">
              <Label className="font-medium text-xs">Theme mode {preset.label === "Default" ? "" : `· ${preset.label}`}</Label>
              <ToggleGroup
                size="sm"
                spacing={0}
                variant="outline"
                type="single"
                value={prefs.theme_mode}
                onValueChange={(v) => v && prefs.setThemeMode(v as typeof prefs.theme_mode)}
              >
                {THEME_MODE_OPTIONS.map((item) => (
                  <ToggleGroupItem key={item.value} value={item.value} aria-label={item.label}>
                    {item.label}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </div>

            <div className="space-y-1">
              <Label className="font-medium text-xs">Content layout</Label>
              <ToggleGroup
                size="sm"
                spacing={0}
                variant="outline"
                type="single"
                value={prefs.content_layout}
                onValueChange={(v) => v && prefs.setContentLayout(v as typeof prefs.content_layout)}
              >
                {CONTENT_LAYOUT_OPTIONS.map((item) => (
                  <ToggleGroupItem key={item.value} value={item.value} aria-label={item.label}>
                    {item.label}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </div>

            <div className="space-y-1">
              <Label className="font-medium text-xs">Navbar style</Label>
              <ToggleGroup
                size="sm"
                spacing={0}
                variant="outline"
                type="single"
                value={prefs.navbar_style}
                onValueChange={(v) => v && prefs.setNavbarStyle(v as typeof prefs.navbar_style)}
              >
                {NAVBAR_STYLE_OPTIONS.map((item) => (
                  <ToggleGroupItem key={item.value} value={item.value} aria-label={item.label}>
                    {item.label}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </div>

            <div className="space-y-1">
              <Label className="font-medium text-xs">Sidebar variant</Label>
              <ToggleGroup
                size="sm"
                spacing={0}
                variant="outline"
                type="single"
                value={prefs.sidebar_variant}
                onValueChange={(v) => v && prefs.setSidebarVariant(v as typeof prefs.sidebar_variant)}
              >
                {SIDEBAR_VARIANT_OPTIONS.map((item) => (
                  <ToggleGroupItem key={item.value} value={item.value} aria-label={item.label}>
                    {item.label}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </div>

            <div className="space-y-1">
              <Label className="font-medium text-xs">Sidebar collapse mode</Label>
              <ToggleGroup
                size="sm"
                spacing={0}
                variant="outline"
                type="single"
                value={prefs.sidebar_collapsible}
                onValueChange={(v) => v && prefs.setSidebarCollapsible(v as typeof prefs.sidebar_collapsible)}
              >
                {SIDEBAR_COLLAPSIBLE_OPTIONS.map((item) => (
                  <ToggleGroupItem key={item.value} value={item.value} aria-label={item.label}>
                    {item.label}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </div>

            <Button type="button" size="sm" variant="outline" className="w-full text-xs" onClick={prefs.restoreDefaults}>
              Restore defaults
            </Button>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}
