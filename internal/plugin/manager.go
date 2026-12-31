package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// ManagerOptions wires the plugin Manager into the Infra Host.
type ManagerOptions struct {
	DataDir       string
	OnEmit        func(pluginID, event string, payload any)
	OnStateChange func(info PluginInfo)
	OnAppendCard  func(convID string, card CardPayload) error
}

type intervalJob struct {
	id       string
	interval time.Duration
	fn       func(context.Context) error
	cancel   context.CancelFunc
}

type managedPlugin struct {
	plugin      Plugin
	manifest    Manifest
	source      string
	externalDir string
	enabled     bool
	status      string // active | disabled | error
	errMsg      string
	config      map[string]any
	rpcs        map[string]RPCHandler
	jobs        []*intervalJob
	mcpServers  []MCPServerSpec
	agents      []AgentSpec
}

// Manager owns plugin registration, lifecycle, config persistence, RPC dispatch,
// hooks, scheduled jobs, and MCP/Agent contributions.
type Manager struct {
	opts    ManagerOptions
	storage *pluginStorage
	hooks   *hookBus

	mu      sync.RWMutex
	state   persistedState
	plugins map[string]*managedPlugin
	closed  bool
}

// NewManager creates a plugin Manager backed by opts.DataDir/plugins.
func NewManager(opts ManagerOptions) *Manager {
	st := newPluginStorage(opts.DataDir)
	persisted, err := st.loadState()
	if err != nil {
		log.Printf("plugin: failed to load state.json (using defaults): %v", err)
	}
	return &Manager{
		opts:    opts,
		storage: st,
		hooks:   newHookBus(),
		state:   persisted,
		plugins: map[string]*managedPlugin{},
	}
}

// Register adds a Go plugin, initializes it, and activates it when enabled.
func (m *Manager) Register(p Plugin) error {
	if p == nil {
		return errors.New("nil plugin")
	}
	manifest := p.Manifest()
	if err := manifest.Validate(); err != nil {
		return err
	}
	source := strings.TrimSpace(manifest.Source)
	if source == "" {
		source = "builtin"
		manifest.Source = source
	}

	m.mu.Lock()
	if _, exists := m.plugins[manifest.ID]; exists {
		m.mu.Unlock()
		return fmt.Errorf("duplicate plugin id %q", manifest.ID)
	}
	enabled, hasPersisted := m.state.Enabled[manifest.ID]
	if !hasPersisted {
		enabled = manifest.IsDefaultEnabled()
	}
	cfg, err := m.storage.loadConfig(manifest.ID, manifest.DefaultConfig())
	if err != nil {
		log.Printf("plugin %s: failed to load config.json (using defaults): %v", manifest.ID, err)
	}
	mp := &managedPlugin{
		plugin:   p,
		manifest: manifest,
		source:   source,
		enabled:  enabled,
		status:   "disabled",
		config:   cfg,
		rpcs:     map[string]RPCHandler{},
	}
	m.plugins[manifest.ID] = mp
	m.mu.Unlock()

	hctx := &pluginHostCtx{mgr: m, mp: mp}
	if err := p.Init(hctx); err != nil {
		m.mu.Lock()
		mp.status = "error"
		mp.errMsg = err.Error()
		m.mu.Unlock()
		return fmt.Errorf("init plugin %s: %w", manifest.ID, err)
	}

	if enabled {
		if err := p.OnEnable(context.Background()); err != nil {
			m.mu.Lock()
			mp.status = "error"
			mp.errMsg = err.Error()
			m.mu.Unlock()
			return fmt.Errorf("enable plugin %s: %w", manifest.ID, err)
		}
		m.mu.Lock()
		mp.status = "active"
		mp.errMsg = ""
		m.startJobsLocked(mp)
		m.mu.Unlock()
	}
	return nil
}

// List returns snapshots of all registered plugins sorted by manifest ID.
func (m *Manager) List() []PluginInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PluginInfo, 0, len(m.plugins))
	for _, mp := range m.plugins {
		out = append(out, m.snapshotLocked(mp))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.ID < out[j].Manifest.ID })
	return out
}

// Info returns the current runtime view of a single plugin.
func (m *Manager) Info(id string) (PluginInfo, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mp, ok := m.plugins[id]
	if !ok {
		return PluginInfo{}, false
	}
	return m.snapshotLocked(mp), true
}

// SetEnabled toggles a plugin's active state, persists it, and notifies listeners.
func (m *Manager) SetEnabled(ctx context.Context, id string, enabled bool) (PluginInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	mp, ok := m.plugins[id]
	if !ok {
		m.mu.Unlock()
		return PluginInfo{}, fmt.Errorf("plugin %q not found", id)
	}
	if mp.enabled == enabled && ((enabled && mp.status == "active") || (!enabled && mp.status == "disabled")) {
		info := m.snapshotLocked(mp)
		m.mu.Unlock()
		return info, nil
	}
	p := mp.plugin
	m.mu.Unlock()

	var lifecycleErr error
	if p != nil {
		if enabled {
			lifecycleErr = p.OnEnable(ctx)
		} else {
			lifecycleErr = p.OnDisable(ctx)
		}
	}

	m.mu.Lock()
	mp.enabled = enabled
	if lifecycleErr != nil {
		mp.status = "error"
		mp.errMsg = lifecycleErr.Error()
		m.stopJobsLocked(mp)
	} else if enabled {
		mp.status = "active"
		mp.errMsg = ""
		m.startJobsLocked(mp)
	} else {
		mp.status = "disabled"
		mp.errMsg = ""
		m.stopJobsLocked(mp)
	}
	m.state.Enabled[id] = enabled
	stateCopy := persistedState{Enabled: map[string]bool{}}
	for k, v := range m.state.Enabled {
		stateCopy.Enabled[k] = v
	}
	info := m.snapshotLocked(mp)
	m.mu.Unlock()

	if err := m.storage.saveState(stateCopy); err != nil {
		log.Printf("plugin: save state.json failed: %v", err)
	}
	if m.opts.OnStateChange != nil {
		m.opts.OnStateChange(info)
	}
	return info, lifecycleErr
}

// GetConfig returns a deep copy of a plugin's persisted configuration.
func (m *Manager) GetConfig(id string) (map[string]any, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mp, ok := m.plugins[id]
	if !ok {
		return nil, fmt.Errorf("plugin %q not found", id)
	}
	return cloneMap(mp.config), nil
}

// SaveConfig validates, persists, and notifies the plugin of config updates.
func (m *Manager) SaveConfig(ctx context.Context, id string, cfg map[string]any) (map[string]any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	mp, ok := m.plugins[id]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("plugin %q not found", id)
	}
	merged := mp.manifest.DefaultConfig()
	for k, v := range cfg {
		merged[k] = v
	}
	mp.config = cloneMap(merged)
	p := mp.plugin
	enabled := mp.enabled
	info := m.snapshotLocked(mp)
	m.mu.Unlock()

	if err := m.storage.saveConfig(id, merged); err != nil {
		return nil, err
	}
	if p != nil && enabled {
		if err := p.OnConfigChange(ctx, cloneMap(merged)); err != nil {
			return nil, err
		}
	}
	if m.opts.OnStateChange != nil {
		m.opts.OnStateChange(info)
	}
	return cloneMap(merged), nil
}

// Call invokes an RPC method registered by pluginID.
func (m *Manager) Call(ctx context.Context, pluginID, method string, params json.RawMessage) (res any, retErr error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.RLock()
	mp, ok := m.plugins[pluginID]
	if !ok {
		m.mu.RUnlock()
		return nil, fmt.Errorf("plugin %q not found", pluginID)
	}
	if !mp.enabled || mp.status != "active" {
		m.mu.RUnlock()
		return nil, fmt.Errorf("plugin %q is disabled", pluginID)
	}
	if !mp.manifest.HasPermission(PermRPC) {
		m.mu.RUnlock()
		return nil, fmt.Errorf("plugin %q does not declare permission %q", pluginID, PermRPC)
	}
	fn := mp.rpcs[method]
	m.mu.RUnlock()
	if fn == nil {
		return nil, fmt.Errorf("plugin %q has no RPC method %q", pluginID, method)
	}
	defer func() {
		if r := recover(); r != nil {
			retErr = fmt.Errorf("plugin %s rpc %s panic: %v", pluginID, method, r)
		}
	}()
	return fn(ctx, params)
}

// DispatchHook delivers ev to all enabled plugins subscribed to ev.Topic.
func (m *Manager) DispatchHook(ctx context.Context, ev *HookEvent) error {
	return m.hooks.dispatch(ctx, ev, func(pluginID string) bool {
		m.mu.RLock()
		defer m.mu.RUnlock()
		mp, ok := m.plugins[pluginID]
		return ok && mp.enabled && mp.status == "active"
	})
}

// EnabledMCPServers returns all MCP server specs contributed by active plugins.
func (m *Manager) EnabledMCPServers() []MCPServerSpec {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []MCPServerSpec
	for _, mp := range m.plugins {
		if !mp.enabled || mp.status != "active" {
			continue
		}
		out = append(out, mp.mcpServers...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// EnabledAgents returns all custom ACP agent specs contributed by active plugins.
func (m *Manager) EnabledAgents() []AgentSpec {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []AgentSpec
	for _, mp := range m.plugins {
		if !mp.enabled || mp.status != "active" {
			continue
		}
		out = append(out, mp.agents...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Close stops all plugin interval jobs and calls Shutdown on every registered plugin.
func (m *Manager) Close(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	list := make([]*managedPlugin, 0, len(m.plugins))
	for _, mp := range m.plugins {
		m.stopJobsLocked(mp)
		list = append(list, mp)
	}
	m.mu.Unlock()

	for _, mp := range list {
		if mp.plugin != nil {
			_ = mp.plugin.Shutdown(ctx)
		}
	}
}

func (m *Manager) snapshotLocked(mp *managedPlugin) PluginInfo {
	return PluginInfo{
		Manifest:    mp.manifest,
		Source:      mp.source,
		Enabled:     mp.enabled,
		Status:      mp.status,
		Error:       mp.errMsg,
		Config:      cloneMap(mp.config),
		ExternalDir: mp.externalDir,
	}
}

func (m *Manager) startJobsLocked(mp *managedPlugin) {
	if m.closed {
		return
	}
	for _, job := range mp.jobs {
		if job.cancel != nil || job.interval <= 0 || job.fn == nil {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		job.cancel = cancel
		j := job
		pid := mp.manifest.ID
		go func() {
			ticker := time.NewTicker(j.interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					func() {
						defer func() {
							if r := recover(); r != nil {
								log.Printf("plugin %s job %s panic: %v", pid, j.id, r)
							}
						}()
						if err := j.fn(ctx); err != nil && ctx.Err() == nil {
							log.Printf("plugin %s job %s error: %v", pid, j.id, err)
						}
					}()
				}
			}
		}()
	}
}

func (m *Manager) stopJobsLocked(mp *managedPlugin) {
	for _, job := range mp.jobs {
		if job.cancel != nil {
			job.cancel()
			job.cancel = nil
		}
	}
}

// pluginHostCtx implements HostContext for a single managed plugin.
type pluginHostCtx struct {
	mgr *Manager
	mp  *managedPlugin
}

func (c *pluginHostCtx) PluginID() string { return c.mp.manifest.ID }

func (c *pluginHostCtx) DataDir() string {
	dir := c.mgr.storage.pluginDataDir(c.mp.manifest.ID)
	if dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	return dir
}

func (c *pluginHostCtx) Config() map[string]any {
	c.mgr.mu.RLock()
	defer c.mgr.mu.RUnlock()
	return cloneMap(c.mp.config)
}

func (c *pluginHostCtx) SaveConfig(cfg map[string]any) error {
	if !c.mp.manifest.HasPermission(PermStorage) {
		return fmt.Errorf("plugin %q missing permission %q", c.mp.manifest.ID, PermStorage)
	}
	_, err := c.mgr.SaveConfig(context.Background(), c.mp.manifest.ID, cfg)
	return err
}

func (c *pluginHostCtx) Emit(event string, payload any) {
	c.mgr.mu.RLock()
	active := c.mp.enabled && c.mp.status == "active"
	c.mgr.mu.RUnlock()
	if !active {
		return
	}
	if c.mgr.opts.OnEmit != nil {
		c.mgr.opts.OnEmit(c.mp.manifest.ID, event, payload)
	}
}

func (c *pluginHostCtx) AppendConversationCard(convID string, card CardPayload) error {
	if !c.mp.manifest.HasPermission(PermConversationCard) {
		return fmt.Errorf("plugin %q missing permission %q", c.mp.manifest.ID, PermConversationCard)
	}
	if c.mgr.opts.OnAppendCard == nil {
		return errors.New("conversation card bridge unavailable")
	}
	card.PluginID = c.mp.manifest.ID
	return c.mgr.opts.OnAppendCard(convID, card)
}

func (c *pluginHostCtx) RegisterRPC(method string, fn RPCHandler) error {
	if !c.mp.manifest.HasPermission(PermRPC) {
		return fmt.Errorf("plugin %q missing permission %q", c.mp.manifest.ID, PermRPC)
	}
	if strings.TrimSpace(method) == "" || fn == nil {
		return errors.New("invalid rpc registration")
	}
	c.mgr.mu.Lock()
	defer c.mgr.mu.Unlock()
	c.mp.rpcs[method] = fn
	return nil
}

func (c *pluginHostCtx) OnHook(topic HookTopic, fn HookHandler) error {
	need := PermHooksLifecycle
	switch topic {
	case HookTurnBeforeSend, HookTurnCompleted, HookPermissionRequested:
		need = PermHooksTurn
	}
	if !c.mp.manifest.HasPermission(need) && !c.mp.manifest.HasPermission(PermEventsRead) {
		return fmt.Errorf("plugin %q missing permission %q for hook %q", c.mp.manifest.ID, need, topic)
	}
	if fn == nil {
		return errors.New("nil hook handler")
	}
	c.mgr.hooks.add(c.mp.manifest.ID, topic, fn)
	return nil
}

func (c *pluginHostCtx) RegisterIntervalJob(jobID string, interval time.Duration, fn func(context.Context) error) error {
	if !c.mp.manifest.HasPermission(PermScheduler) {
		return fmt.Errorf("plugin %q missing permission %q", c.mp.manifest.ID, PermScheduler)
	}
	if strings.TrimSpace(jobID) == "" || interval <= 0 || fn == nil {
		return errors.New("invalid interval job registration")
	}
	c.mgr.mu.Lock()
	defer c.mgr.mu.Unlock()
	c.mp.jobs = append(c.mp.jobs, &intervalJob{
		id:       jobID,
		interval: interval,
		fn:       fn,
	})
	return nil
}

func (c *pluginHostCtx) RegisterMCPServer(spec MCPServerSpec) error {
	if !c.mp.manifest.HasPermission(PermMCPInject) {
		return fmt.Errorf("plugin %q missing permission %q", c.mp.manifest.ID, PermMCPInject)
	}
	if strings.TrimSpace(spec.Name) == "" {
		return errors.New("mcp server spec missing name")
	}
	c.mgr.mu.Lock()
	defer c.mgr.mu.Unlock()
	c.mp.mcpServers = append(c.mp.mcpServers, spec)
	return nil
}

func (c *pluginHostCtx) RegisterAgent(spec AgentSpec) error {
	if !c.mp.manifest.HasPermission(PermAgentInject) {
		return fmt.Errorf("plugin %q missing permission %q", c.mp.manifest.ID, PermAgentInject)
	}
	if strings.TrimSpace(spec.ID) == "" || strings.TrimSpace(spec.Command) == "" {
		return errors.New("agent spec missing id or command")
	}
	c.mgr.mu.Lock()
	defer c.mgr.mu.Unlock()
	c.mp.agents = append(c.mp.agents, spec)
	return nil
}
