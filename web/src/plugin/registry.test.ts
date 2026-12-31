import { defineComponent, h } from "vue";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { apply, emptyTranscript } from "../transcript";
import {
  _resetPluginRegistryForTest,
  applyPluginStatePush,
  configurePluginHostBridge,
  dispatchPluginEvent,
  enabledComposerToolbarItems,
  enabledNavViews,
  enabledSettingsTabs,
  enabledSlashCommands,
  enabledWorkspaceTabs,
  findCardRenderer,
  findSlashCommand,
  findToolRenderer,
  registerFrontendPlugin,
  syncPluginsFromHost,
} from "./registry";

const DummyComp = defineComponent({ render: () => h("div", "dummy") });

describe("plugin registry & transcript plugin_card", () => {
  beforeEach(() => {
    _resetPluginRegistryForTest();
  });

  it("registers contributions, filters reactively by backend enabled state, and routes events", async () => {
    const rpcMock = vi.fn(async (_pid: string, method: string) => ({ method, ok: true }));
    configurePluginHostBridge({
      call: rpcMock as never,
      setEnabled: vi.fn(),
      saveConfig: vi.fn(),
      notify: vi.fn(),
      openPluginView: vi.fn(),
      openWorkspaceTab: vi.fn(),
      openSettings: vi.fn(),
      getContext: () => ({ activeConversationId: "c1", activeCwd: "/tmp", isDark: false, settings: null }),
    });

    const received: unknown[] = [];
    let capturedSdk: { call: (m: string) => Promise<unknown> } | null = null;

    registerFrontendPlugin({
      id: "demo",
      setup(sdk, api) {
        capturedSdk = sdk;
        sdk.on("ping", (payload) => received.push(payload));
        api.registerNavView({ id: "home", title: "Demo Home", component: DummyComp });
        api.registerWorkspaceTab({ id: "panel", title: "Demo Panel", component: DummyComp });
        api.registerComposerToolbar({ id: "btn", component: DummyComp });
        api.registerSlashCommand({ name: "demo", description: "Run demo", execute: () => ({ handled: true }) });
        api.registerCardRenderer({ cardType: "note", component: DummyComp });
        api.registerToolRenderer({ id: "t1", match: (c) => (c.title ?? "").includes("demo"), component: DummyComp });
        api.registerSettingsTab({ id: "cfg", title: "Demo", component: DummyComp });
      },
    });

    syncPluginsFromHost([
      {
        manifest: { id: "demo", name: "Demo", version: "0.1.0" },
        source: "builtin",
        enabled: true,
        status: "active",
        config: { flag: true },
      },
    ]);

    expect(enabledNavViews.value).toHaveLength(1);
    expect(enabledWorkspaceTabs.value).toHaveLength(1);
    expect(enabledComposerToolbarItems.value).toHaveLength(1);
    expect(enabledSlashCommands.value).toHaveLength(1);
    expect(enabledSettingsTabs.value).toHaveLength(1);
    expect(findCardRenderer("demo", "note")).not.toBeNull();
    expect(findSlashCommand("/demo")).not.toBeNull();
    expect(findToolRenderer({ toolCallId: "1", title: "demo_tool", status: "completed" })).not.toBeNull();

    dispatchPluginEvent({ pluginId: "demo", event: "ping", payload: { n: 42 } });
    expect(received).toEqual([{ n: 42 }]);

    await capturedSdk!.call("hello");
    expect(rpcMock).toHaveBeenCalledWith("demo", "hello", {});

    // Disabling immediately hides all contributions.
    applyPluginStatePush({
      manifest: { id: "demo", name: "Demo", version: "0.1.0" },
      source: "builtin",
      enabled: false,
      status: "disabled",
      config: { flag: true },
    });

    expect(enabledNavViews.value).toHaveLength(0);
    expect(enabledWorkspaceTabs.value).toHaveLength(0);
    expect(enabledComposerToolbarItems.value).toHaveLength(0);
    expect(enabledSlashCommands.value).toHaveLength(0);
    expect(enabledSettingsTabs.value).toHaveLength(0);
    expect(findCardRenderer("demo", "note")).toBeNull();
  });

  it("reduces plugin_card consistently in transcript.ts", () => {
    const tr = emptyTranscript();
    apply(tr, [
      {
        type: "plugin_card",
        id: "card-1",
        pluginId: "demo",
        cardType: "note",
        title: "Saved Note",
        data: { body: "hello" },
        t: 1000,
      },
    ]);
    expect(tr.turns).toHaveLength(1);
    expect(tr.turns[0].segments[0]).toMatchObject({
      kind: "plugin_card",
      id: "card-1",
      pluginId: "demo",
      cardType: "note",
      title: "Saved Note",
      data: { body: "hello" },
    });
  });
});
