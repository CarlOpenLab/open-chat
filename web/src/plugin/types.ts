import type { Component } from "vue";
import type { PluginInfo, PluginManifest, Settings, ToolCall } from "../types";

export interface PluginNavView {
  pluginId: string;
  id: string;
  title: string;
  icon?: string;
  order?: number;
  component: Component;
  badge?: () => number | string | null;
}

export interface PluginWorkspaceTab {
  pluginId: string;
  id: string;
  title: string;
  icon?: string;
  component: Component;
}

export interface PluginComposerToolbarItem {
  pluginId: string;
  id: string;
  order?: number;
  component: Component;
}

export interface PluginSlashContext {
  command: string;
  args: string;
  rawText: string;
  conversationId: string | null;
  cwd: string;
}

export interface PluginSlashResult {
  handled?: boolean;
  replacePrompt?: string;
  clearInput?: boolean;
}

export interface PluginSlashCommand {
  pluginId: string;
  name: string;
  description?: string;
  placeholder?: string;
  execute: (ctx: PluginSlashContext) => Promise<PluginSlashResult | void> | PluginSlashResult | void;
}

export interface PluginCardRenderer {
  pluginId: string;
  cardType: string;
  component: Component;
}

export interface PluginToolRenderer {
  pluginId: string;
  id: string;
  match: (call: ToolCall) => boolean;
  component: Component;
}

export interface PluginSettingsTab {
  pluginId: string;
  id: string;
  title: string;
  description?: string;
  component: Component;
}

export interface PluginHostReadonlyContext {
  readonly activeConversationId: string | null;
  readonly activeCwd: string;
  readonly isDark: boolean;
  readonly settings: Settings | null;
}

export interface PluginHostSDK {
  readonly pluginId: string;
  call<T = unknown>(method: string, params?: unknown): Promise<T>;
  on<T = unknown>(event: string, handler: (payload: T) => void): () => void;
  getConfig(): Record<string, unknown>;
  saveConfig(cfg: Record<string, unknown>): Promise<Record<string, unknown>>;
  notify(level: "info" | "success" | "warning" | "error", text: string): void;
  openPluginView(viewId: string): void;
  openWorkspaceTab(tabId: string): void;
  openSettings(tabKey?: string): void;
  readonly context: PluginHostReadonlyContext;
}

export interface PluginRegisterAPI {
  registerNavView(view: Omit<PluginNavView, "pluginId">): void;
  registerWorkspaceTab(tab: Omit<PluginWorkspaceTab, "pluginId">): void;
  registerComposerToolbar(item: Omit<PluginComposerToolbarItem, "pluginId">): void;
  registerSlashCommand(cmd: Omit<PluginSlashCommand, "pluginId">): void;
  registerCardRenderer(renderer: Omit<PluginCardRenderer, "pluginId">): void;
  registerToolRenderer(renderer: Omit<PluginToolRenderer, "pluginId">): void;
  registerSettingsTab(tab: Omit<PluginSettingsTab, "pluginId">): void;
  registerSettingsComponent(component: Component): void;
}

export interface FrontendPlugin {
  id: string;
  manifest?: Partial<PluginManifest>;
  setup(sdk: PluginHostSDK, api: PluginRegisterAPI): void | (() => void);
}

export interface PluginHostBridge {
  call<T = unknown>(pluginId: string, method: string, params?: unknown): Promise<T>;
  setEnabled(pluginId: string, enabled: boolean): Promise<PluginInfo>;
  saveConfig(pluginId: string, cfg: Record<string, unknown>): Promise<Record<string, unknown>>;
  notify(level: "info" | "success" | "warning" | "error", text: string): void;
  openPluginView(pluginId: string, viewId: string): void;
  openWorkspaceTab(pluginId: string, tabId: string): void;
  openSettings(tabKey?: string): void;
  getContext(): PluginHostReadonlyContext;
}
