package host

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/antdv-next/x-chat/internal/plugin"
)

type bridgeTestPlugin struct {
	plugin.BasePlugin
	ctx plugin.HostContext
}

func (p *bridgeTestPlugin) Manifest() plugin.Manifest {
	return plugin.Manifest{
		ID:      "bridge-demo",
		Name:    "Bridge Demo",
		Version: "0.1.0",
		Permissions: []plugin.Permission{
			plugin.PermRPC,
			plugin.PermStorage,
			plugin.PermConversationCard,
			plugin.PermMCPInject,
			plugin.PermAgentInject,
		},
		ConfigSchema: &plugin.ConfigSchema{
			Type: "object",
			Properties: map[string]plugin.ConfigProperty{
				"prefix": {Type: "string", Default: "ok"},
			},
		},
	}
}

func (p *bridgeTestPlugin) Init(ctx plugin.HostContext) error {
	p.ctx = ctx
	if err := ctx.RegisterRPC("ping", func(_ context.Context, params json.RawMessage) (any, error) {
		var in struct {
			ConvID string `json:"convId"`
			Text   string `json:"text"`
		}
		_ = json.Unmarshal(params, &in)
		ctx.Emit("pong", map[string]any{"text": in.Text})
		if in.ConvID != "" {
			if err := ctx.AppendConversationCard(in.ConvID, plugin.CardPayload{
				CardType: "note",
				Title:    "Plugin Note",
				Data:     map[string]any{"text": in.Text},
			}); err != nil {
				return nil, err
			}
		}
		return map[string]any{"prefix": ctx.Config()["prefix"], "text": in.Text}, nil
	}); err != nil {
		return err
	}
	if err := ctx.RegisterMCPServer(plugin.MCPServerSpec{Name: "bridge-mcp", Command: "node", Args: []string{"mcp.js"}}); err != nil {
		return err
	}
	return ctx.RegisterAgent(plugin.AgentSpec{ID: "bridge-agent", Name: "Bridge Agent", Command: "sh"})
}

func TestPluginBridgeAPIAndCardPersistence(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var pushes []Push

	h, err := New(Options{
		DataDir:  dir,
		CacheDir: dir,
		Mode:     "web",
		Plugins:  []plugin.Plugin{&bridgeTestPlugin{}},
		Push: func(p Push) {
			mu.Lock()
			pushes = append(pushes, p)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("New host: %v", err)
	}
	defer h.Close()

	api := NewAPI(h)

	// Bootstrap includes plugins and plugin-contributed agents.
	boot := api.Bootstrap()
	if len(boot.Plugins) != 1 || boot.Plugins[0].Manifest.ID != "bridge-demo" || !boot.Plugins[0].Enabled {
		t.Fatalf("unexpected boot.Plugins: %+v", boot.Plugins)
	}
	foundAgent := false
	for _, a := range boot.Agents {
		if a.ID == "bridge-agent" {
			foundAgent = true
			break
		}
	}
	if !foundAgent {
		t.Fatalf("expected bridge-agent in boot.Agents")
	}

	// Create conversation and invoke PluginCall that emits an event + persists a plugin_card.
	meta, err := h.create("bridge-agent", dir)
	if err != nil {
		t.Fatalf("create conv: %v", err)
	}
	res, err := api.PluginCall(context.Background(), "bridge-demo", "ping", json.RawMessage(`{"convId":"`+meta.ID+`","text":"hello"}`))
	if err != nil {
		t.Fatalf("PluginCall: %v", err)
	}
	if m, ok := res.(map[string]any); !ok || m["prefix"] != "ok" || m["text"] != "hello" {
		t.Fatalf("unexpected PluginCall result: %#v", res)
	}

	// Verify plugin_card was persisted in conversation transcript.
	conv, err := api.Open(meta.ID)
	if err != nil {
		t.Fatalf("Open conv: %v", err)
	}
	foundCard := false
	for _, ev := range conv.Events {
		if ev["type"] == "plugin_card" && ev["pluginId"] == "bridge-demo" && ev["cardType"] == "note" {
			foundCard = true
			break
		}
	}
	if !foundCard {
		t.Fatalf("expected persisted plugin_card event in transcript, got %+v", conv.Events)
	}

	// Verify plugin_event push was delivered.
	mu.Lock()
	foundEventPush := false
	for _, p := range pushes {
		if p.Kind == "plugin_event" && p.PluginEvent != nil && p.PluginEvent.PluginID == "bridge-demo" && p.PluginEvent.Event == "pong" {
			foundEventPush = true
			break
		}
	}
	mu.Unlock()
	if !foundEventPush {
		t.Fatalf("expected plugin_event push")
	}

	// Config update + disable.
	savedCfg, err := api.SavePluginConfig(context.Background(), "bridge-demo", map[string]any{"prefix": "custom"})
	if err != nil || savedCfg["prefix"] != "custom" {
		t.Fatalf("SavePluginConfig: %v err=%v", savedCfg, err)
	}
	if len(h.pluginMCPServers()) != 1 {
		t.Fatalf("expected 1 MCP server when enabled")
	}
	info, err := api.SetPluginEnabled(context.Background(), "bridge-demo", false)
	if err != nil || info.Enabled {
		t.Fatalf("SetPluginEnabled(false): %+v err=%v", info, err)
	}
	if len(h.pluginMCPServers()) != 0 {
		t.Fatalf("expected 0 MCP servers when disabled")
	}
}
