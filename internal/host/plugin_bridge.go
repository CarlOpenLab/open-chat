package host

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/antdv-next/x-chat/internal/plugin"
)

func (h *Host) initPlugins(builtins []plugin.Plugin) {
	mgr := plugin.NewManager(plugin.ManagerOptions{
		DataDir: h.opts.DataDir,
		OnEmit: func(pluginID, event string, payload any) {
			if h.opts.Push != nil {
				h.opts.Push(Push{
					Kind: "plugin_event",
					PluginEvent: &PluginEvent{
						PluginID: pluginID,
						Event:    event,
						Payload:  payload,
					},
				})
			}
		},
		OnStateChange: func(info plugin.PluginInfo) {
			if h.opts.Push != nil {
				cp := info
				h.opts.Push(Push{
					Kind:   "plugin_state",
					Plugin: &cp,
				})
			}
		},
		OnAppendCard: func(convID string, card plugin.CardPayload) error {
			return h.appendPluginCard(convID, card)
		},
	})
	h.plugins = mgr
	for _, p := range builtins {
		if p == nil {
			continue
		}
		if err := mgr.Register(p); err != nil {
			log.Printf("plugin: register built-in failed: %v", err)
		}
	}
	if _, err := mgr.DiscoverExternalManifests(); err != nil {
		log.Printf("plugin: external manifest scan failed: %v", err)
	}
	_ = mgr.DispatchHook(context.Background(), &plugin.HookEvent{Topic: plugin.HookAppReady})
}

// Plugins returns the host's plugin manager.
func (h *Host) Plugins() *plugin.Manager { return h.plugins }

// RegisterPlugin registers a Go plugin at runtime before or after Host startup.
func (h *Host) RegisterPlugin(p plugin.Plugin) error {
	if h.plugins == nil {
		return errors.New("plugin manager not initialized")
	}
	return h.plugins.Register(p)
}

func (h *Host) listPlugins() []plugin.PluginInfo {
	if h.plugins == nil {
		return []plugin.PluginInfo{}
	}
	return h.plugins.List()
}

func (h *Host) dispatchPluginHook(ctx context.Context, ev *plugin.HookEvent) {
	if h.plugins == nil || ev == nil {
		return
	}
	_ = h.plugins.DispatchHook(ctx, ev)
}

func (h *Host) appendPluginCard(convID string, card plugin.CardPayload) error {
	convID = strings.TrimSpace(convID)
	if convID == "" {
		return errors.New("conversation id is required")
	}
	if _, ok := h.store.meta(convID); !ok {
		return errors.New("对话不存在")
	}
	cardID := strings.TrimSpace(card.ID)
	if cardID == "" {
		cardID = newID()
	}
	ev := Event{
		"type":     "plugin_card",
		"id":       cardID,
		"pluginId": card.PluginID,
		"cardType": card.CardType,
		"title":    card.Title,
		"data":     card.Data,
		"t":        now(),
	}
	h.emit(convID, ev)
	return nil
}

func (h *Host) pluginMCPServers() []map[string]any {
	if h.plugins == nil {
		return nil
	}
	specs := h.plugins.EnabledMCPServers()
	if len(specs) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(specs))
	for _, s := range specs {
		entry := map[string]any{"name": s.Name}
		if s.Type != "" {
			entry["type"] = s.Type
		}
		if s.Command != "" {
			entry["command"] = s.Command
		}
		if len(s.Args) > 0 {
			entry["args"] = s.Args
		}
		if len(s.Env) > 0 {
			envList := make([]map[string]string, 0, len(s.Env))
			for k, v := range s.Env {
				envList = append(envList, map[string]string{"name": k, "value": v})
			}
			entry["env"] = envList
		}
		if s.URL != "" {
			entry["url"] = s.URL
		}
		out = append(out, entry)
	}
	return out
}

func (h *Host) appendPluginAgents(env []string, out []AgentInfo) []AgentInfo {
	if h.plugins == nil {
		return out
	}
	seen := make(map[string]bool, len(out))
	for _, a := range out {
		seen[a.ID] = true
	}
	for _, spec := range h.plugins.EnabledAgents() {
		if seen[spec.ID] {
			continue
		}
		seen[spec.ID] = true
		desc := strings.TrimSpace(spec.Description)
		if desc == "" {
			desc = strings.TrimSpace(spec.Command + " " + strings.Join(spec.Args, " "))
		}
		a := AgentInfo{
			ID:          spec.ID,
			Name:        spec.Name,
			Description: desc,
			Command:     spec.Command,
			Args:        spec.Args,
			Env:         spec.Env,
			Probe:       spec.Command,
			Custom:      true,
		}
		a.Resolved = lookPath(env, spec.Command)
		a.Available = a.Resolved != ""
		out = append(out, a)
	}
	return out
}

// --- Host.API plugin seam (5 methods exposed across Desktop / HTTP / E2EE) ---

// ListPlugins returns all registered built-in and discovered external plugins.
func (a *API) ListPlugins() []plugin.PluginInfo {
	return a.h.listPlugins()
}

// SetPluginEnabled enables or disables a plugin and persists the choice.
func (a *API) SetPluginEnabled(ctx context.Context, id string, enabled bool) (plugin.PluginInfo, error) {
	if a.h.plugins == nil {
		return plugin.PluginInfo{}, errors.New("plugin manager not initialized")
	}
	return a.h.plugins.SetEnabled(context.WithoutCancel(ctx), id, enabled)
}

// GetPluginConfig returns the persisted configuration map for plugin id.
func (a *API) GetPluginConfig(id string) (map[string]any, error) {
	if a.h.plugins == nil {
		return nil, errors.New("plugin manager not initialized")
	}
	return a.h.plugins.GetConfig(id)
}

// SavePluginConfig persists a plugin's configuration and notifies the plugin.
func (a *API) SavePluginConfig(ctx context.Context, id string, cfg map[string]any) (map[string]any, error) {
	if a.h.plugins == nil {
		return nil, errors.New("plugin manager not initialized")
	}
	return a.h.plugins.SaveConfig(context.WithoutCancel(ctx), id, cfg)
}

// PluginCall routes a generic RPC call to an active plugin without changing
// Host API bindings per plugin.
func (a *API) PluginCall(ctx context.Context, pluginID, method string, params json.RawMessage) (any, error) {
	if a.h.plugins == nil {
		return nil, errors.New("plugin manager not initialized")
	}
	return a.h.plugins.Call(context.WithoutCancel(ctx), pluginID, method, params)
}
