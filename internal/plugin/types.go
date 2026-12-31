package plugin

import (
	"context"
	"encoding/json"
	"time"
)

// HookTopic names a lifecycle or domain event emitted by the Infra Host.
type HookTopic string

const (
	HookAppReady            HookTopic = "app.ready"
	HookAppShutdown         HookTopic = "app.shutdown"
	HookConversationCreated HookTopic = "conversation.created"
	HookConversationDeleted HookTopic = "conversation.deleted"
	HookTurnBeforeSend      HookTopic = "turn.before_send"
	HookTurnCompleted       HookTopic = "turn.completed"
	HookPermissionRequested HookTopic = "permission.requested"
	HookSettingsChanged     HookTopic = "settings.changed"
)

// PromptBlock is a lightweight text block a `turn.before_send` hook can append.
type PromptBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// HookEvent carries context for an Infra lifecycle/domain hook.
type HookEvent struct {
	Topic          HookTopic      `json:"topic"`
	ConversationID string         `json:"conversationId,omitempty"`
	AgentID        string         `json:"agentId,omitempty"`
	Cwd            string         `json:"cwd,omitempty"`
	Payload        map[string]any `json:"payload,omitempty"`
	// ExtraBlocks may be appended by `turn.before_send` hooks to inject context.
	ExtraBlocks []PromptBlock `json:"extraBlocks,omitempty"`
}

// HookHandler handles a HookEvent for a plugin.
type HookHandler func(ctx context.Context, ev *HookEvent) error

// RPCHandler serves one `Host.PluginCall(pluginId, method, params)` invocation.
type RPCHandler func(ctx context.Context, params json.RawMessage) (any, error)

// CardPayload describes a persistent plugin card rendered in a conversation transcript.
type CardPayload struct {
	ID       string         `json:"id,omitempty"`
	PluginID string         `json:"pluginId"`
	CardType string         `json:"cardType"`
	Title    string         `json:"title,omitempty"`
	Data     map[string]any `json:"data,omitempty"`
}

// MCPServerSpec describes an MCP server injected into ACP sessions by a plugin.
type MCPServerSpec struct {
	Name    string            `json:"name"`
	Type    string            `json:"type,omitempty"` // stdio | http | sse
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
}

// AgentSpec describes a custom ACP agent contributed by a plugin.
type AgentSpec struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Command     string            `json:"command"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
}

// HostContext is the scoped capability facade injected into each plugin.
type HostContext interface {
	PluginID() string
	DataDir() string
	Config() map[string]any
	SaveConfig(cfg map[string]any) error
	Emit(event string, payload any)
	AppendConversationCard(convID string, card CardPayload) error
	RegisterRPC(method string, fn RPCHandler) error
	OnHook(topic HookTopic, fn HookHandler) error
	RegisterIntervalJob(jobID string, interval time.Duration, fn func(context.Context) error) error
	RegisterMCPServer(spec MCPServerSpec) error
	RegisterAgent(spec AgentSpec) error
}

// Plugin is implemented by built-in (and bridged external) Go plugins.
type Plugin interface {
	Manifest() Manifest
	Init(ctx HostContext) error
	OnEnable(ctx context.Context) error
	OnDisable(ctx context.Context) error
	OnConfigChange(ctx context.Context, cfg map[string]any) error
	Shutdown(ctx context.Context) error
}

// BasePlugin provides no-op defaults for optional Plugin lifecycle callbacks.
type BasePlugin struct{}

func (BasePlugin) OnEnable(context.Context) error                       { return nil }
func (BasePlugin) OnDisable(context.Context) error                      { return nil }
func (BasePlugin) OnConfigChange(context.Context, map[string]any) error { return nil }
func (BasePlugin) Shutdown(context.Context) error                       { return nil }
