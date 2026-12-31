package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type testPlugin struct {
	BasePlugin
	manifest Manifest
	ctx      HostContext
	enabled  atomic.Int32
	ticks    atomic.Int32
	lastCfg  map[string]any
}

func (p *testPlugin) Manifest() Manifest { return p.manifest }

func (p *testPlugin) Init(ctx HostContext) error {
	p.ctx = ctx
	if err := ctx.RegisterRPC("echo", func(_ context.Context, params json.RawMessage) (any, error) {
		var body map[string]any
		_ = json.Unmarshal(params, &body)
		return map[string]any{"ok": true, "echo": body}, nil
	}); err != nil {
		return err
	}
	if err := ctx.RegisterRPC("panic", func(_ context.Context, _ json.RawMessage) (any, error) {
		panic("boom")
	}); err != nil {
		return err
	}
	if err := ctx.OnHook(HookTurnBeforeSend, func(_ context.Context, ev *HookEvent) error {
		ev.ExtraBlocks = append(ev.ExtraBlocks, PromptBlock{Type: "text", Text: "injected-by-plugin"})
		return nil
	}); err != nil {
		return err
	}
	if err := ctx.RegisterIntervalJob("tick", 20*time.Millisecond, func(context.Context) error {
		p.ticks.Add(1)
		return nil
	}); err != nil {
		return err
	}
	if err := ctx.RegisterMCPServer(MCPServerSpec{Name: "test-mcp", Command: "node", Args: []string{"server.js"}}); err != nil {
		return err
	}
	return ctx.RegisterAgent(AgentSpec{ID: "plugin-agent", Name: "Plugin Agent", Command: "echo"})
}

func (p *testPlugin) OnEnable(context.Context) error  { p.enabled.Store(1); return nil }
func (p *testPlugin) OnDisable(context.Context) error { p.enabled.Store(0); return nil }
func (p *testPlugin) OnConfigChange(_ context.Context, cfg map[string]any) error {
	p.lastCfg = cfg
	return nil
}

func TestManagerLifecycleRPCHooksAndPersistence(t *testing.T) {
	dir := t.TempDir()
	var emitted []string
	var stateChanges []PluginInfo

	mgr := NewManager(ManagerOptions{
		DataDir: dir,
		OnEmit: func(pluginID, event string, _ any) {
			emitted = append(emitted, pluginID+":"+event)
		},
		OnStateChange: func(info PluginInfo) {
			stateChanges = append(stateChanges, info)
		},
	})
	defer mgr.Close(context.Background())

	tp := &testPlugin{
		manifest: Manifest{
			ID:      "test-plugin",
			Name:    "Test Plugin",
			Version: "0.1.0",
			Permissions: []Permission{
				PermStorage, PermRPC, PermHooksTurn, PermScheduler, PermMCPInject, PermAgentInject,
			},
			ConfigSchema: &ConfigSchema{
				Type: "object",
				Properties: map[string]ConfigProperty{
					"greeting": {Type: "string", Default: "hello"},
				},
			},
		},
	}
	if err := mgr.Register(tp); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if tp.enabled.Load() != 1 {
		t.Fatalf("expected plugin enabled on register")
	}

	// Config default & save.
	cfg, err := mgr.GetConfig("test-plugin")
	if err != nil || cfg["greeting"] != "hello" {
		t.Fatalf("unexpected default config: %v err=%v", cfg, err)
	}
	saved, err := mgr.SaveConfig(context.Background(), "test-plugin", map[string]any{"greeting": "hi"})
	if err != nil || saved["greeting"] != "hi" || tp.lastCfg["greeting"] != "hi" {
		t.Fatalf("SaveConfig failed: saved=%v lastCfg=%v err=%v", saved, tp.lastCfg, err)
	}

	// RPC call & panic recovery.
	res, err := mgr.Call(context.Background(), "test-plugin", "echo", json.RawMessage(`{"x":1}`))
	if err != nil {
		t.Fatalf("RPC echo failed: %v", err)
	}
	if m, ok := res.(map[string]any); !ok || m["ok"] != true {
		t.Fatalf("unexpected RPC response: %#v", res)
	}
	if _, err := mgr.Call(context.Background(), "test-plugin", "panic", nil); err == nil {
		t.Fatalf("expected panic to be recovered as error")
	}

	// Hooks, MCP, Agent, Emit, Interval job.
	ev := &HookEvent{Topic: HookTurnBeforeSend}
	_ = mgr.DispatchHook(context.Background(), ev)
	if len(ev.ExtraBlocks) != 1 || ev.ExtraBlocks[0].Text != "injected-by-plugin" {
		t.Fatalf("unexpected hook blocks: %+v", ev.ExtraBlocks)
	}
	if len(mgr.EnabledMCPServers()) != 1 || len(mgr.EnabledAgents()) != 1 {
		t.Fatalf("expected 1 MCP and 1 Agent while enabled")
	}
	tp.ctx.Emit("ping", map[string]any{"n": 1})
	if len(emitted) != 1 || emitted[0] != "test-plugin:ping" {
		t.Fatalf("unexpected emitted events: %v", emitted)
	}
	time.Sleep(60 * time.Millisecond)
	if tp.ticks.Load() == 0 {
		t.Fatalf("expected interval job to tick")
	}

	// Disable pauses jobs, blocks RPC, skips hooks, removes MCP/Agent.
	info, err := mgr.SetEnabled(context.Background(), "test-plugin", false)
	if err != nil || info.Enabled || info.Status != "disabled" {
		t.Fatalf("SetEnabled(false) failed: info=%+v err=%v", info, err)
	}
	if _, err := mgr.Call(context.Background(), "test-plugin", "echo", nil); err == nil {
		t.Fatalf("expected RPC call to fail when disabled")
	}
	ev2 := &HookEvent{Topic: HookTurnBeforeSend}
	_ = mgr.DispatchHook(context.Background(), ev2)
	if len(ev2.ExtraBlocks) != 0 {
		t.Fatalf("disabled plugin should not run hooks")
	}
	if len(mgr.EnabledMCPServers()) != 0 || len(mgr.EnabledAgents()) != 0 {
		t.Fatalf("disabled plugin should not expose MCP or Agent")
	}
	if len(stateChanges) == 0 {
		t.Fatalf("expected OnStateChange notifications")
	}

	// Re-open manager against same dir verifies persisted disabled state & config.
	mgr2 := NewManager(ManagerOptions{DataDir: dir})
	defer mgr2.Close(context.Background())
	tp2 := &testPlugin{manifest: tp.manifest}
	if err := mgr2.Register(tp2); err != nil {
		t.Fatalf("Register on mgr2: %v", err)
	}
	info2, _ := mgr2.Info("test-plugin")
	if info2.Enabled || info2.Config["greeting"] != "hi" {
		t.Fatalf("persisted state/config mismatch: %+v", info2)
	}
}

func TestDiscoverExternalManifests(t *testing.T) {
	dir := t.TempDir()
	extDir := filepath.Join(dir, "plugins", "ext-demo")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{"id":"ext-demo","name":"External Demo","version":"1.0.0","permissions":["rpc"]}`
	if err := os.WriteFile(filepath.Join(extDir, "plugin.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(ManagerOptions{DataDir: dir})
	defer mgr.Close(context.Background())
	found, err := mgr.DiscoverExternalManifests()
	if err != nil || len(found) != 1 {
		t.Fatalf("DiscoverExternalManifests: found=%d err=%v", len(found), err)
	}
	info, ok := mgr.Info("ext-demo")
	if !ok || info.Source != "external" || info.Enabled {
		t.Fatalf("unexpected external plugin info: %+v", info)
	}
}
