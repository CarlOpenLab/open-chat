import { computed, markRaw, reactive } from "vue";
import type { Component } from "vue";
import type { PluginEventPayload, PluginInfo, ToolCall } from "../types";
import type {
  FrontendPlugin,
  PluginCardRenderer,
  PluginComposerToolbarItem,
  PluginHostBridge,
  PluginHostSDK,
  PluginNavView,
  PluginRegisterAPI,
  PluginSettingsTab,
  PluginSlashCommand,
  PluginToolRenderer,
  PluginWorkspaceTab,
} from "./types";

interface RegisteredFrontend {
  plugin: FrontendPlugin;
  navViews: PluginNavView[];
  workspaceTabs: PluginWorkspaceTab[];
  composerToolbar: PluginComposerToolbarItem[];
  slashCommands: PluginSlashCommand[];
  cardRenderers: PluginCardRenderer[];
  toolRenderers: PluginToolRenderer[];
  settingsTabs: PluginSettingsTab[];
  settingsComponent: Component | null;
  dispose?: () => void;
}

type EventListener = (payload: unknown) => void;

const eventListeners = new Map<string, Set<EventListener>>();

let hostBridge: PluginHostBridge = {
  async call() {
    throw new Error("PluginHostBridge not initialized");
  },
  async setEnabled() {
    throw new Error("PluginHostBridge not initialized");
  },
  async saveConfig() {
    throw new Error("PluginHostBridge not initialized");
  },
  notify() {},
  openPluginView() {},
  openWorkspaceTab() {},
  openSettings() {},
  getContext() {
    return { activeConversationId: null, activeCwd: "", isDark: false, settings: null };
  },
};

export const pluginState = reactive({
  backendPlugins: {} as Record<string, PluginInfo>,
  frontendIds: [] as string[],
  revision: 0,
  activePluginView: null as { pluginId: string; viewId: string } | null,
});

const frontendRegistry = new Map<string, RegisteredFrontend>();

export function configurePluginHostBridge(bridge: PluginHostBridge): void {
  hostBridge = bridge;
}

export function createPluginSDK(pluginId: string): PluginHostSDK {
  return {
    pluginId,
    call<T = unknown>(method: string, params: unknown = {}): Promise<T> {
      return hostBridge.call<T>(pluginId, method, params);
    },
    on<T = unknown>(event: string, handler: (payload: T) => void): () => void {
      const key = `${pluginId}\0${event}`;
      let set = eventListeners.get(key);
      if (!set) {
        set = new Set();
        eventListeners.set(key, set);
      }
      const wrapped = handler as EventListener;
      set.add(wrapped);
      return () => {
        set?.delete(wrapped);
        if (set && set.size === 0) eventListeners.delete(key);
      };
    },
    getConfig(): Record<string, unknown> {
      return { ...(pluginState.backendPlugins[pluginId]?.config ?? {}) };
    },
    saveConfig(cfg: Record<string, unknown>): Promise<Record<string, unknown>> {
      return savePluginConfig(pluginId, cfg);
    },
    notify(level, text) {
      hostBridge.notify(level, text);
    },
    openPluginView(viewId: string) {
      pluginState.activePluginView = { pluginId, viewId };
      hostBridge.openPluginView(pluginId, viewId);
    },
    openWorkspaceTab(tabId: string) {
      hostBridge.openWorkspaceTab(pluginId, tabId);
    },
    openSettings(tabKey?: string) {
      hostBridge.openSettings(tabKey);
    },
    get context() {
      return hostBridge.getContext();
    },
  };
}

export function registerFrontendPlugin(plugin: FrontendPlugin): void {
  const existing = frontendRegistry.get(plugin.id);
  if (existing) {
    existing.dispose?.();
    frontendRegistry.delete(plugin.id);
  }

  const entry: RegisteredFrontend = {
    plugin,
    navViews: [],
    workspaceTabs: [],
    composerToolbar: [],
    slashCommands: [],
    cardRenderers: [],
    toolRenderers: [],
    settingsTabs: [],
    settingsComponent: null,
  };

  const sdk = createPluginSDK(plugin.id);
  const regAPI: PluginRegisterAPI = {
    registerNavView(view) {
      entry.navViews.push({ ...view, pluginId: plugin.id, component: markRaw(view.component) });
    },
    registerWorkspaceTab(tab) {
      entry.workspaceTabs.push({ ...tab, pluginId: plugin.id, component: markRaw(tab.component) });
    },
    registerComposerToolbar(item) {
      entry.composerToolbar.push({ ...item, pluginId: plugin.id, component: markRaw(item.component) });
    },
    registerSlashCommand(cmd) {
      entry.slashCommands.push({ ...cmd, pluginId: plugin.id });
    },
    registerCardRenderer(renderer) {
      entry.cardRenderers.push({ ...renderer, pluginId: plugin.id, component: markRaw(renderer.component) });
    },
    registerToolRenderer(renderer) {
      entry.toolRenderers.push({ ...renderer, pluginId: plugin.id, component: markRaw(renderer.component) });
    },
    registerSettingsTab(tab) {
      entry.settingsTabs.push({ ...tab, pluginId: plugin.id, component: markRaw(tab.component) });
    },
    registerSettingsComponent(component) {
      entry.settingsComponent = markRaw(component);
    },
  };

  const dispose = plugin.setup(sdk, regAPI);
  if (typeof dispose === "function") {
    entry.dispose = dispose;
  }

  frontendRegistry.set(plugin.id, entry);
  if (!pluginState.frontendIds.includes(plugin.id)) {
    pluginState.frontendIds.push(plugin.id);
  }
  pluginState.revision++;
}

export function syncPluginsFromHost(list: PluginInfo[] | null | undefined): void {
  const next: Record<string, PluginInfo> = {};
  for (const item of list ?? []) {
    if (item?.manifest?.id) {
      next[item.manifest.id] = item;
    }
  }
  pluginState.backendPlugins = next;
  pluginState.revision++;
}

export function applyPluginStatePush(info: PluginInfo): void {
  if (!info?.manifest?.id) return;
  pluginState.backendPlugins[info.manifest.id] = info;
  if (!info.enabled && pluginState.activePluginView?.pluginId === info.manifest.id) {
    pluginState.activePluginView = null;
  }
  pluginState.revision++;
}

export function dispatchPluginEvent(ev: PluginEventPayload): void {
  if (!ev?.pluginId || !ev.event) return;
  const set = eventListeners.get(`${ev.pluginId}\0${ev.event}`);
  if (!set) return;
  for (const fn of [...set]) {
    try {
      fn(ev.payload);
    } catch (err) {
      console.error(`[plugin:${ev.pluginId}] event "${ev.event}" handler error`, err);
    }
  }
}

export function isPluginEnabled(pluginId: string): boolean {
  const backend = pluginState.backendPlugins[pluginId];
  if (backend) {
    return backend.enabled && backend.status !== "error";
  }
  // Frontend-only plugin without a Go backend defaults to enabled if registered.
  return frontendRegistry.has(pluginId);
}

export async function setPluginEnabled(pluginId: string, enabled: boolean): Promise<PluginInfo> {
  const info = await hostBridge.setEnabled(pluginId, enabled);
  applyPluginStatePush(info);
  return info;
}

export async function savePluginConfig(
  pluginId: string,
  cfg: Record<string, unknown>,
): Promise<Record<string, unknown>> {
  const saved = await hostBridge.saveConfig(pluginId, cfg);
  const existing = pluginState.backendPlugins[pluginId];
  if (existing) {
    pluginState.backendPlugins[pluginId] = { ...existing, config: saved };
    pluginState.revision++;
  }
  return saved;
}

export const allPluginInfos = computed<PluginInfo[]>(() => {
  void pluginState.revision;
  const list = Object.values(pluginState.backendPlugins);
  for (const id of pluginState.frontendIds) {
    if (pluginState.backendPlugins[id]) continue;
    const entry = frontendRegistry.get(id);
    if (!entry) continue;
    const m = entry.plugin.manifest;
    list.push({
      manifest: {
        id,
        name: m?.name || id,
        version: m?.version || "0.1.0",
        description: m?.description,
        author: m?.author,
        source: "builtin",
        permissions: m?.permissions,
        contributes: m?.contributes,
        configSchema: m?.configSchema,
      },
      source: "builtin",
      enabled: true,
      status: "active",
      config: {},
    });
  }
  return list.sort((a, b) => a.manifest.id.localeCompare(b.manifest.id));
});

function activeFrontendEntries(): RegisteredFrontend[] {
  void pluginState.revision;
  const out: RegisteredFrontend[] = [];
  for (const id of pluginState.frontendIds) {
    if (!isPluginEnabled(id)) continue;
    const entry = frontendRegistry.get(id);
    if (entry) out.push(entry);
  }
  return out;
}

export const enabledNavViews = computed<PluginNavView[]>(() =>
  activeFrontendEntries()
    .flatMap((e) => e.navViews)
    .sort((a, b) => (a.order ?? 100) - (b.order ?? 100)),
);

export const enabledWorkspaceTabs = computed<PluginWorkspaceTab[]>(() =>
  activeFrontendEntries().flatMap((e) => e.workspaceTabs),
);

export const enabledComposerToolbarItems = computed<PluginComposerToolbarItem[]>(() =>
  activeFrontendEntries()
    .flatMap((e) => e.composerToolbar)
    .sort((a, b) => (a.order ?? 100) - (b.order ?? 100)),
);

export const enabledSlashCommands = computed<PluginSlashCommand[]>(() =>
  activeFrontendEntries().flatMap((e) => e.slashCommands),
);

export const enabledSettingsTabs = computed<PluginSettingsTab[]>(() =>
  activeFrontendEntries().flatMap((e) => e.settingsTabs),
);

export function getPluginSettingsComponent(pluginId: string): Component | null {
  void pluginState.revision;
  return frontendRegistry.get(pluginId)?.settingsComponent ?? null;
}

export function findNavView(pluginId: string, viewId: string): PluginNavView | null {
  return enabledNavViews.value.find((v) => v.pluginId === pluginId && v.id === viewId) ?? null;
}

export function findWorkspaceTab(pluginId: string, tabId: string): PluginWorkspaceTab | null {
  return enabledWorkspaceTabs.value.find((t) => t.pluginId === pluginId && t.id === tabId) ?? null;
}

export function findCardRenderer(pluginId: string, cardType: string): PluginCardRenderer | null {
  for (const entry of activeFrontendEntries()) {
    if (entry.plugin.id !== pluginId) continue;
    const found = entry.cardRenderers.find((r) => r.cardType === cardType);
    if (found) return found;
  }
  return null;
}

export function findToolRenderer(call: ToolCall): PluginToolRenderer | null {
  for (const entry of activeFrontendEntries()) {
    for (const r of entry.toolRenderers) {
      try {
        if (r.match(call)) return r;
      } catch {
        /* ignore broken matcher */
      }
    }
  }
  return null;
}

export function findSlashCommand(name: string): PluginSlashCommand | null {
  const norm = name.replace(/^\//, "").trim().toLowerCase();
  if (!norm) return null;
  return enabledSlashCommands.value.find((c) => c.name.toLowerCase() === norm) ?? null;
}

/** Test-only helper to clear registry state between test cases. */
export function _resetPluginRegistryForTest(): void {
  for (const entry of frontendRegistry.values()) {
    entry.dispose?.();
  }
  frontendRegistry.clear();
  eventListeners.clear();
  pluginState.backendPlugins = {};
  pluginState.frontendIds = [];
  pluginState.activePluginView = null;
  pluginState.revision++;
}
