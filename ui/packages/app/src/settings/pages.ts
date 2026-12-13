import type { IconProps } from "@opencode/ui/icon"
import type { useLanguage } from "@/runtime/i18n/language"
import type { SettingsRootTab } from "./surface"

export const pageIcons = {
  general: "sliders",
  appearance: "appearance",
  notifications: "notifications",
  shortcuts: "keyboard",
  projects: "folder",
  workspaces: "outline-worktree",
  providers: "providers",
  websearch: "search",
  gateway: "comment",
  models: "models",
  teams: "branch-out",
  prompts: "file-document",
  memory: "brain",
  extensions: "extensions",
  terminal: "terminal",
  servers: "server",
  experimental: "flask",
  prewalk: "chevron-double-right",
  migration: "cloud-upload",
  about: "info",
} as const satisfies Record<SettingsRootTab, IconProps["name"]>

export const pageLabels = {
  general: "settings.tab.preferences",
  appearance: "settings.general.section.appearance",
  notifications: "settings.tab.notifications",
  shortcuts: "settings.shortcuts.title",
  projects: "settings.tab.projects",
  workspaces: "settings.tab.workspaces",
  providers: "settings.providers.title",
  websearch: "settings.websearch.title",
  gateway: "settings.gateway.title",
  models: "settings.models.title",
  teams: "settings.teams.title",
  prompts: "settings.prompts.title",
  memory: "settings.memory.title",
  extensions: "settings.tab.extensions",
  terminal: "settings.terminal.title",
  servers: "settings.section.server",
  experimental: "settings.tab.experimental",
  prewalk: "settings.prewalk.title",
  migration: "settings.migration.title",
  about: "settings.tab.about",
} as const satisfies Record<SettingsRootTab, Parameters<ReturnType<typeof useLanguage>["t"]>[0]>
