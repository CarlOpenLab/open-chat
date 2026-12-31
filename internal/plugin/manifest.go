package plugin

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Permission declares a capability a plugin is allowed to use via HostContext.
type Permission string

const (
	PermStorage          Permission = "storage"
	PermRPC              Permission = "rpc"
	PermEventsRead       Permission = "events.read"
	PermHooksTurn        Permission = "hooks.turn"
	PermHooksLifecycle   Permission = "hooks.lifecycle"
	PermScheduler        Permission = "scheduler"
	PermMCPInject        Permission = "mcp.inject"
	PermAgentInject      Permission = "agent.inject"
	PermConversationCard Permission = "conversation.card"
)

// NavViewContrib declares a sidebar navigation item + standalone main view.
type NavViewContrib struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Icon  string `json:"icon,omitempty"`
	Order int    `json:"order,omitempty"`
}

// WorkspaceTabContrib declares a tab in the right-hand WorkspacePanel.
type WorkspaceTabContrib struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Icon  string `json:"icon,omitempty"`
}

// SlashCommandContrib declares a `/command` entry in the Composer slash menu.
type SlashCommandContrib struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
}

// Contributions lists the UI/backend surfaces a plugin declares in plugin.json.
type Contributions struct {
	NavViews      []NavViewContrib      `json:"navViews,omitempty"`
	WorkspaceTabs []WorkspaceTabContrib `json:"workspaceTabs,omitempty"`
	SlashCommands []SlashCommandContrib `json:"slashCommands,omitempty"`
	SettingsTab   bool                  `json:"settingsTab,omitempty"`
}

// ConfigProperty describes one setting field for auto-generated plugin config forms.
type ConfigProperty struct {
	Type        string   `json:"type"` // string | boolean | number | select
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Default     any      `json:"default,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Secret      bool     `json:"secret,omitempty"`
}

// ConfigSchema is a lightweight JSON-Schema-like declaration for plugin settings.
type ConfigSchema struct {
	Type       string                    `json:"type,omitempty"`
	Properties map[string]ConfigProperty `json:"properties,omitempty"`
}

// Manifest is the shared declarative metadata for built-in and external plugins.
type Manifest struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Version        string         `json:"version"`
	Description    string         `json:"description,omitempty"`
	Author         string         `json:"author,omitempty"`
	Source         string         `json:"source,omitempty"` // builtin | external
	DefaultEnabled *bool          `json:"defaultEnabled,omitempty"`
	Permissions    []Permission   `json:"permissions,omitempty"`
	Contributes    Contributions  `json:"contributes,omitempty"`
	ConfigSchema   *ConfigSchema  `json:"configSchema,omitempty"`
	FrontendEntry  string         `json:"frontendEntry,omitempty"` // Phase 2 external ESM entry
	BackendCommand []string       `json:"backendCommand,omitempty"`
}

var pluginIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidPluginID reports whether id is a safe, path-traversal-free plugin identifier.
func ValidPluginID(id string) bool {
	if !pluginIDPattern.MatchString(id) {
		return false
	}
	return !strings.Contains(id, "..")
}

// Validate checks that required manifest fields are present and well-formed.
func (m Manifest) Validate() error {
	if !ValidPluginID(m.ID) {
		return fmt.Errorf("invalid plugin id %q: must match ^[a-z0-9][a-z0-9._-]{0,63}$", m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return errors.New("plugin manifest missing name")
	}
	if strings.TrimSpace(m.Version) == "" {
		return errors.New("plugin manifest missing version")
	}
	return nil
}

// HasPermission reports whether the manifest grants perm.
func (m Manifest) HasPermission(perm Permission) bool {
	return slices.Contains(m.Permissions, perm)
}

// IsDefaultEnabled reports whether the plugin starts enabled when no user state exists.
func (m Manifest) IsDefaultEnabled() bool {
	if m.DefaultEnabled == nil {
		return true
	}
	return *m.DefaultEnabled
}

// DefaultConfig returns a copy of default values declared in ConfigSchema.
func (m Manifest) DefaultConfig() map[string]any {
	out := map[string]any{}
	if m.ConfigSchema == nil {
		return out
	}
	for k, prop := range m.ConfigSchema.Properties {
		if prop.Default != nil {
			out[k] = prop.Default
		}
	}
	return out
}

// PluginInfo is the runtime view of a plugin sent to the UI over Host API & Push.
type PluginInfo struct {
	Manifest    Manifest       `json:"manifest"`
	Source      string         `json:"source"` // builtin | external
	Enabled     bool           `json:"enabled"`
	Status      string         `json:"status"` // active | disabled | error
	Error       string         `json:"error,omitempty"`
	Config      map[string]any `json:"config"`
	ExternalDir string         `json:"externalDir,omitempty"`
}
