package host

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	meshFrameRegister    = "register"
	meshFrameRegisterAck = "register_ack"
	meshFrameNodesUpdate = "nodes_update"
	meshFramePing        = "ping"
	meshFramePong        = "pong"
	meshFrameRPCReq      = "rpc_req"
	meshFrameRPCRes      = "rpc_res"
	meshFrameEvent       = "event"
	meshFramePermReq     = "perm_req"
	meshFramePermRes     = "perm_res"
	meshFrameCancel      = "cancel"

	meshErrUnauthorized     = "ERR_UNAUTHORIZED"
	meshErrInvalidFrame     = "ERR_INVALID_FRAME"
	meshErrNodeOffline      = "ERR_NODE_OFFLINE"
	meshErrMaxHopsExceeded  = "ERR_MAX_HOPS_EXCEEDED"
	meshErrLoopDetected     = "ERR_LOOP_DETECTED"
	meshErrWorkspaceDenied  = "ERR_WORKSPACE_DENIED"
	meshErrPermissionDenied = "ERR_PERMISSION_DENIED"
	meshErrTimeout          = "ERR_TIMEOUT"
	meshErrInternal         = "ERR_INTERNAL"

	meshPolicyDelegateToCaller = "delegate_to_caller"
	meshPolicyReadOnly         = "read_only"
	meshPolicyAllowlist        = "allowlist"
	meshPolicyAutoApprove      = "auto_approve"

	meshHeartbeatInterval    = 20 * time.Second
	meshHeartbeatTimeout     = 60 * time.Second
	meshWriteTimeout         = 10 * time.Second
	meshMaxFrameBytes        = 8 << 20
	meshInitialBackoff       = 1 * time.Second
	meshMaxBackoff           = 30 * time.Second
	defaultMeshTaskTimeout   = 600
	remoteMeshBotPrefix      = "mesh:"
)

// MeshConfig is persisted in ~/.config/open-chat/settings.json under "mesh".
type MeshConfig struct {
	Enabled                bool     `json:"enabled"`
	RelayURL               string   `json:"relayUrl"`
	Token                  string   `json:"token"`
	NodeID                 string   `json:"nodeId"`
	NodeName               string   `json:"nodeName"`
	Tags                   []string `json:"tags"`
	AllowedWorkspaces      []string `json:"allowedWorkspaces"`
	RemotePermissionPolicy string   `json:"remotePermissionPolicy"`
	AllowedTools           []string `json:"allowedTools,omitempty"`
	MaxHops                int      `json:"maxHops"`
}

func (c MeshConfig) normalize() MeshConfig {
	out := c
	if out.Tags == nil {
		out.Tags = []string{}
	}
	if out.AllowedWorkspaces == nil {
		out.AllowedWorkspaces = []string{}
	}
	if out.RemotePermissionPolicy == "" {
		out.RemotePermissionPolicy = meshPolicyDelegateToCaller
	}
	if out.MaxHops <= 0 {
		out.MaxHops = 2
	}
	return out
}

// MeshAgentSummary describes an ACP agent available on a node.
type MeshAgentSummary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Available bool   `json:"available"`
}

// MeshNodeInfo describes a node connected to cc-admin /ws/mesh.
type MeshNodeInfo struct {
	NodeID            string             `json:"nodeId"`
	NodeName          string             `json:"nodeName"`
	OS                string             `json:"os"`
	Arch              string             `json:"arch"`
	Version           string             `json:"version"`
	Tags              []string           `json:"tags"`
	Agents            []MeshAgentSummary `json:"agents"`
	AllowedWorkspaces []string           `json:"allowedWorkspaces"`
	PermissionPolicy  string             `json:"permissionPolicy"`
	Status            string             `json:"status"`
	LastSeenAt        time.Time          `json:"lastSeenAt"`
}

// MeshClientStatus reports the local node's relay connection health.
type MeshClientStatus struct {
	Enabled   bool   `json:"enabled"`
	Connected bool   `json:"connected"`
	NodeID    string `json:"nodeId"`
	NodeName  string `json:"nodeName"`
	RelayURL  string `json:"relayUrl"`
	LastError string `json:"lastError,omitempty"`
	PeerCount int    `json:"peerCount"`
}

// MeshPendingPermission is pushed to the caller UI for remote permission approval.
type MeshPendingPermission struct {
	FromNode       string           `json:"fromNode"`
	TraceID        string           `json:"traceId"`
	TaskID         string           `json:"taskId,omitempty"`
	ConversationID string           `json:"conversationId,omitempty"`
	RequestID      string           `json:"requestId"`
	ToolTitle      string           `json:"toolTitle,omitempty"`
	ToolKind       string           `json:"toolKind,omitempty"`
	ToolInput      any              `json:"toolInput,omitempty"`
	Options        []map[string]any `json:"options,omitempty"`
	CreatedAt      int64            `json:"createdAt"`
}

// MeshDelegateTaskInput configures a cross-machine ACP task delegation.
type MeshDelegateTaskInput struct {
	NodeID         string `json:"nodeId"`
	Cwd            string `json:"cwd"`
	Prompt         string `json:"prompt"`
	Agent          string `json:"agent,omitempty"`
	ConversationID string `json:"conversationId,omitempty"`
	TimeoutSec     int    `json:"timeoutSec,omitempty"`
	Async          bool   `json:"async,omitempty"`
}

// MeshTaskStatusResult reports progress and output of a delegated remote task.
type MeshTaskStatusResult struct {
	TaskID         string `json:"taskId"`
	NodeID         string `json:"nodeId"`
	ConversationID string `json:"conversationId,omitempty"`
	TraceID        string `json:"traceId,omitempty"`
	Status         string `json:"status"` // running | completed | failed | cancelled
	Output         string `json:"output,omitempty"`
	Error          string `json:"error,omitempty"`
	ErrorCode      string `json:"errorCode,omitempty"`
	ToolCalls      int    `json:"toolCalls,omitempty"`
	DurationMs     int64  `json:"durationMs,omitempty"`
}

type meshEnvelope struct {
	Type         string          `json:"type"`
	ID           string          `json:"id,omitempty"`
	From         string          `json:"from,omitempty"`
	To           string          `json:"to,omitempty"`
	TraceID      string          `json:"traceId,omitempty"`
	Hop          int             `json:"hop,omitempty"`
	VisitedNodes []string        `json:"visitedNodes,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
}

type meshRPCReq struct {
	Method string            `json:"method"`
	Args   []json.RawMessage `json:"args,omitempty"`
}

type meshRPCRes struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
	Code   string          `json:"code,omitempty"`
}

type meshEventPayload struct {
	TaskID         string          `json:"taskId,omitempty"`
	ConversationID string          `json:"conversationId,omitempty"`
	Push           json.RawMessage `json:"push"`
}

type meshPermReqPayload struct {
	TaskID         string           `json:"taskId,omitempty"`
	ConversationID string           `json:"conversationId,omitempty"`
	RequestID      string           `json:"requestId"`
	ToolTitle      string           `json:"toolTitle,omitempty"`
	ToolKind       string           `json:"toolKind,omitempty"`
	ToolInput      any              `json:"toolInput,omitempty"`
	Options        []map[string]any `json:"options,omitempty"`
	Event          map[string]any   `json:"event,omitempty"`
}

type meshPermResPayload struct {
	RequestID string `json:"requestId"`
	OptionID  string `json:"optionId,omitempty"`
	Approved  bool   `json:"approved"`
	Reason    string `json:"reason,omitempty"`
}

type meshCancelPayload struct {
	TaskID         string `json:"taskId,omitempty"`
	ConversationID string `json:"conversationId,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

type meshCallContext struct {
	traceID      string
	hop          int
	visitedNodes []string
	callerNode   string
}

type meshCallCtxKey struct{}

func withMeshCallContext(ctx context.Context, cc meshCallContext) context.Context {
	cp := meshCallContext{
		traceID:      cc.traceID,
		hop:          cc.hop,
		visitedNodes: append([]string(nil), cc.visitedNodes...),
		callerNode:   cc.callerNode,
	}
	return context.WithValue(ctx, meshCallCtxKey{}, cp)
}

func meshCallContextFrom(ctx context.Context) (meshCallContext, bool) {
	if ctx == nil {
		return meshCallContext{}, false
	}
	cc, ok := ctx.Value(meshCallCtxKey{}).(meshCallContext)
	return cc, ok
}

// ------------------------------------------------------------ Guards (Workspace / Hop / Policy)

func validateMeshWorkspace(cwd string, allowedWorkspaces []string) error {
	if len(allowedWorkspaces) == 0 {
		return fmt.Errorf("%s: 节点未配置 allowedWorkspaces 白名单，拒绝远程工作目录访问", meshErrWorkspaceDenied)
	}
	target := strings.TrimSpace(cwd)
	if target == "" {
		return fmt.Errorf("%s: 工作目录不能为空", meshErrWorkspaceDenied)
	}
	resolvedTarget, err := canonicalMeshPath(target)
	if err != nil {
		return fmt.Errorf("%s: 无法解析工作目录 %q: %v", meshErrWorkspaceDenied, cwd, err)
	}
	for _, rawRoot := range allowedWorkspaces {
		root := strings.TrimSpace(rawRoot)
		if root == "" {
			continue
		}
		resolvedRoot, err := canonicalMeshPath(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(resolvedRoot, resolvedTarget)
		if err != nil {
			continue
		}
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			return nil
		}
	}
	return fmt.Errorf("%s: 目录 %q 不在节点 allowedWorkspaces 白名单内", meshErrWorkspaceDenied, cwd)
}

func canonicalMeshPath(p string) (string, error) {
	p = expandHome(p)
	abs, err := filepath.Abs(filepath.Clean(p))
	if err != nil {
		return "", err
	}
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(eval), nil
	}
	parent := filepath.Dir(abs)
	if parent != abs {
		if evalParent, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(evalParent, filepath.Base(abs)), nil
		}
	}
	return abs, nil
}

func checkMeshHopAndLoop(targetNodeID string, nextHop, maxHops int, visitedNodes []string) (string, error) {
	if maxHops <= 0 {
		maxHops = 2
	}
	if nextHop > maxHops {
		return meshErrMaxHopsExceeded, fmt.Errorf("%s: 跨机委派跳数 %d 超过上限 %d", meshErrMaxHopsExceeded, nextHop, maxHops)
	}
	for _, n := range visitedNodes {
		if n == targetNodeID {
			return meshErrLoopDetected, fmt.Errorf("%s: 目标节点 %q 已在调用链 visitedNodes 中，拒绝回环委派", meshErrLoopDetected, targetNodeID)
		}
	}
	return "", nil
}

var meshReadOnlyKinds = map[string]bool{
	"read": true, "search": true, "fetch": true, "think": true, "list": true, "grep": true, "glob": true,
}

func evaluateMeshPermissionPolicy(policy, toolTitle, toolKind string, allowlist []string) string {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case meshPolicyAutoApprove:
		return "allow"
	case meshPolicyReadOnly:
		kind := strings.ToLower(strings.TrimSpace(toolKind))
		if meshReadOnlyKinds[kind] {
			return "allow"
		}
		title := strings.ToLower(strings.TrimSpace(toolTitle))
		for k := range meshReadOnlyKinds {
			if strings.HasPrefix(title, k) {
				return "allow"
			}
		}
		return "deny"
	case meshPolicyAllowlist:
		kind := strings.ToLower(strings.TrimSpace(toolKind))
		if meshReadOnlyKinds[kind] {
			return "allow"
		}
		title := strings.ToLower(strings.TrimSpace(toolTitle))
		for _, a := range allowlist {
			al := strings.ToLower(strings.TrimSpace(a))
			if al != "" && (kind == al || strings.Contains(title, al)) {
				return "allow"
			}
		}
		return "delegate"
	default:
		return "delegate"
	}
}

// ------------------------------------------------------------ meshManager

type meshTaskRuntime struct {
	taskID     string
	convID     string
	callerNode string
	traceID    string
	startedAt  int64
	mu         sync.Mutex
	status     string
	output     strings.Builder
	errMsg     string
	toolCalls  int
	done       chan struct{}
	doneOnce   sync.Once
}

func (t *meshTaskRuntime) finish(status, errMsg string) {
	t.doneOnce.Do(func() {
		t.mu.Lock()
		t.status = status
		if errMsg != "" {
			t.errMsg = errMsg
		}
		t.mu.Unlock()
		close(t.done)
	})
}

func (t *meshTaskRuntime) snapshot(nodeID string) MeshTaskStatusResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	var dur int64
	if t.startedAt > 0 {
		dur = now() - t.startedAt
	}
	return MeshTaskStatusResult{
		TaskID:         t.taskID,
		NodeID:         nodeID,
		ConversationID: t.convID,
		TraceID:        t.traceID,
		Status:         t.status,
		Output:         strings.TrimSpace(t.output.String()),
		Error:          t.errMsg,
		ToolCalls:      t.toolCalls,
		DurationMs:     dur,
	}
}

type meshPendingPermEntry struct {
	info     MeshPendingPermission
	convID   string
	spaceID  string
	sessID   string
	botID    string
	runID    string
	replyEnv meshEnvelope
}

type remoteSpaceBinding struct {
	spaceID   string
	sessionID string
	botID     string
	botName   string
	runID     string
	nodeID    string
	taskID    string
}

type remoteConvBinding struct {
	convID  string
	nodeID  string
	traceID string
	taskID  string
}

type meshManager struct {
	host    *Host
	methods map[string]method

	mu           sync.RWMutex
	cfg          MeshConfig
	conn         *websocket.Conn
	writeMu      sync.Mutex
	connected    bool
	lastError    string
	lastActivity time.Time
	nodes        []MeshNodeInfo
	loopCancel   context.CancelFunc
	loopDone     chan struct{}

	pendingMu  sync.Mutex
	pendingRPC map[string]chan meshRPCRes
	pendingPrm map[string]chan meshPermResPayload

	subMu         sync.RWMutex
	eventSubs     map[string]func(meshEnvelope, meshEventPayload)
	downstream    map[string]map[string]struct{}
	tasksByID     map[string]*meshTaskRuntime
	tasksByConv   map[string]*meshTaskRuntime
	tasksByTrace  map[string]*meshTaskRuntime
	pendingPerms  map[string]*meshPendingPermEntry
	traceSpaceMap map[string]*remoteSpaceBinding
	traceConvMap  map[string]*remoteConvBinding
	convTraceMap  map[string]string

	mcpMu       sync.Mutex
	mcpSrv      *http.Server
	mcpEndpoint string
	mcpToken    string
}

func newMeshManager(h *Host) *meshManager {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return &meshManager{
		host:          h,
		methods:       methodTable(NewAPI(h)),
		pendingRPC:    make(map[string]chan meshRPCRes),
		pendingPrm:    make(map[string]chan meshPermResPayload),
		eventSubs:     make(map[string]func(meshEnvelope, meshEventPayload)),
		downstream:    make(map[string]map[string]struct{}),
		tasksByID:     make(map[string]*meshTaskRuntime),
		tasksByConv:   make(map[string]*meshTaskRuntime),
		tasksByTrace:  make(map[string]*meshTaskRuntime),
		pendingPerms:  make(map[string]*meshPendingPermEntry),
		traceSpaceMap: make(map[string]*remoteSpaceBinding),
		traceConvMap:  make(map[string]*remoteConvBinding),
		convTraceMap:  make(map[string]string),
		mcpToken:      hex.EncodeToString(b),
	}
}

func (h *Host) startMesh() {
	if h.mesh == nil {
		h.mesh = newMeshManager(h)
	}
	if _, err := h.mesh.startMCPHTTP(); err != nil {
		logf("mesh mcp server start failed: %v", err)
	}
	h.reconfigureMesh(h.getSettings().Mesh)
}

func (h *Host) stopMesh() {
	if h.mesh == nil {
		return
	}
	h.mesh.stopLoop()
	h.mesh.stopMCPHTTP()
}

func (h *Host) reconfigureMesh(cfg MeshConfig) {
	if h.mesh == nil {
		return
	}
	cfg = cfg.normalize()
	if strings.TrimSpace(cfg.NodeID) == "" {
		if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
			cfg.NodeID = strings.ToLower(strings.TrimSpace(hn))
		} else {
			cfg.NodeID = "node-" + newID()
		}
	}
	if strings.TrimSpace(cfg.NodeName) == "" {
		cfg.NodeName = cfg.NodeID
	}

	h.mesh.stopLoop()
	h.mesh.mu.Lock()
	h.mesh.cfg = cfg
	h.mesh.nodes = nil
	h.mesh.connected = false
	h.mesh.lastError = ""
	h.mesh.mu.Unlock()

	if !cfg.Enabled || strings.TrimSpace(cfg.RelayURL) == "" {
		st := h.meshStatus()
		h.opts.Push(Push{Kind: "mesh_status", MeshStatus: &st})
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	h.mesh.mu.Lock()
	h.mesh.loopCancel = cancel
	h.mesh.loopDone = done
	h.mesh.mu.Unlock()
	go h.mesh.runLoop(ctx, done)
}

func (m *meshManager) stopLoop() {
	m.mu.Lock()
	cancel := m.loopCancel
	done := m.loopDone
	m.loopCancel = nil
	m.loopDone = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.closeActiveConn("reconfiguring or shutting down")
	if done != nil {
		<-done
	}
}

func (h *Host) meshStatus() MeshClientStatus {
	if h.mesh == nil {
		return MeshClientStatus{}
	}
	h.mesh.mu.RLock()
	defer h.mesh.mu.RUnlock()
	peers := 0
	for _, n := range h.mesh.nodes {
		if n.Status == "online" && n.NodeID != h.mesh.cfg.NodeID {
			peers++
		}
	}
	return MeshClientStatus{
		Enabled:   h.mesh.cfg.Enabled,
		Connected: h.mesh.connected,
		NodeID:    h.mesh.cfg.NodeID,
		NodeName:  h.mesh.cfg.NodeName,
		RelayURL:  h.mesh.cfg.RelayURL,
		LastError: h.mesh.lastError,
		PeerCount: peers,
	}
}

func (h *Host) meshNodes() []MeshNodeInfo {
	if h.mesh == nil {
		return []MeshNodeInfo{}
	}
	h.mesh.mu.RLock()
	defer h.mesh.mu.RUnlock()
	return append([]MeshNodeInfo(nil), h.mesh.nodes...)
}

func (h *Host) meshOnlineNodes() []MeshNodeInfo {
	all := h.meshNodes()
	out := make([]MeshNodeInfo, 0, len(all))
	for _, n := range all {
		if n.Status == "online" {
			out = append(out, n)
		}
	}
	return out
}

func (h *Host) meshRemoteOnlineNodes() []MeshNodeInfo {
	if h.mesh == nil {
		return nil
	}
	h.mesh.mu.RLock()
	selfID := h.mesh.cfg.NodeID
	nodes := append([]MeshNodeInfo(nil), h.mesh.nodes...)
	h.mesh.mu.RUnlock()
	var out []MeshNodeInfo
	for _, n := range nodes {
		if n.Status == "online" && n.NodeID != selfID {
			out = append(out, n)
		}
	}
	return out
}

func (h *Host) mcpEndpointInfo() (url, token string) {
	if h.mesh == nil {
		return "", ""
	}
	h.mesh.mcpMu.Lock()
	defer h.mesh.mcpMu.Unlock()
	return h.mesh.mcpEndpoint, h.mesh.mcpToken
}

func (h *Host) buildLocalMeshNodeInfo(cfg MeshConfig) MeshNodeInfo {
	ags := h.agents()
	summaries := make([]MeshAgentSummary, 0, len(ags))
	for _, a := range ags {
		if a.Disabled {
			continue
		}
		summaries = append(summaries, MeshAgentSummary{
			ID:        a.ID,
			Name:      a.Name,
			Available: a.Available,
		})
	}
	return MeshNodeInfo{
		NodeID:            cfg.NodeID,
		NodeName:          cfg.NodeName,
		OS:                runtime.GOOS,
		Arch:              runtime.GOARCH,
		Version:           h.opts.Version,
		Tags:              append([]string(nil), cfg.Tags...),
		Agents:            summaries,
		AllowedWorkspaces: append([]string(nil), cfg.AllowedWorkspaces...),
		PermissionPolicy:  cfg.RemotePermissionPolicy,
		Status:            "online",
		LastSeenAt:        time.Now().UTC(),
	}
}

// ------------------------------------------------------------ WebSocket Client Loop

func (m *meshManager) runLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	backoff := meshInitialBackoff
	for {
		if ctx.Err() != nil {
			return
		}
		err := m.connectAndServe(ctx)
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		m.connected = false
		if err != nil {
			m.lastError = err.Error()
		}
		m.mu.Unlock()
		st := m.host.meshStatus()
		m.host.opts.Push(Push{Kind: "mesh_status", MeshStatus: &st})
		logf("mesh disconnected (%v); reconnecting in %s", err, backoff)

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > meshMaxBackoff {
			backoff = meshMaxBackoff
		}
	}
}

func (m *meshManager) connectAndServe(ctx context.Context) error {
	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()

	headers := http.Header{}
	if token := strings.TrimSpace(cfg.Token); token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	conn, _, err := websocket.Dial(dialCtx, strings.TrimSpace(cfg.RelayURL), &websocket.DialOptions{
		HTTPHeader: headers,
	})
	cancel()
	if err != nil {
		return err
	}
	conn.SetReadLimit(meshMaxFrameBytes)

	m.mu.Lock()
	m.conn = conn
	m.connected = true
	m.lastError = ""
	m.lastActivity = time.Now()
	m.mu.Unlock()

	defer func() {
		m.closeActiveConn("session ended")
		m.failAllPending("mesh connection closed")
	}()

	info := m.host.buildLocalMeshNodeInfo(cfg)
	regPayload, _ := json.Marshal(map[string]any{"node": info})
	if err := m.sendEnvelope(ctx, meshEnvelope{
		Type:    meshFrameRegister,
		ID:      "reg-" + newID(),
		From:    cfg.NodeID,
		Payload: regPayload,
	}); err != nil {
		return err
	}

	st := m.host.meshStatus()
	m.host.opts.Push(Push{Kind: "mesh_status", MeshStatus: &st})

	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	go m.heartbeatLoop(hbCtx, conn, cfg.NodeID)

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		m.mu.Lock()
		m.lastActivity = time.Now()
		m.mu.Unlock()

		var env meshEnvelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		m.dispatchFrame(ctx, env)
	}
}

func (m *meshManager) heartbeatLoop(ctx context.Context, conn *websocket.Conn, nodeID string) {
	ticker := time.NewTicker(meshHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.mu.RLock()
			last := m.lastActivity
			cur := m.conn
			m.mu.RUnlock()
			if cur != conn {
				return
			}
			if time.Since(last) > meshHeartbeatTimeout {
				_ = conn.Close(websocket.StatusGoingAway, "heartbeat timeout")
				return
			}
			_ = m.sendEnvelope(ctx, meshEnvelope{
				Type: meshFramePing,
				ID:   "ping-" + newID(),
				From: nodeID,
			})
		}
	}
}

func (m *meshManager) sendEnvelope(ctx context.Context, env meshEnvelope) error {
	m.mu.RLock()
	conn := m.conn
	m.mu.RUnlock()
	if conn == nil {
		return fmt.Errorf("%s: mesh 未连接到中继服务器", meshErrNodeOffline)
	}
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, meshWriteTimeout)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, data)
}

func (m *meshManager) closeActiveConn(reason string) {
	m.mu.Lock()
	conn := m.conn
	m.conn = nil
	m.connected = false
	m.mu.Unlock()
	if conn != nil {
		_ = conn.Close(websocket.StatusNormalClosure, reason)
	}
}

func (m *meshManager) failAllPending(reason string) {
	m.pendingMu.Lock()
	for id, ch := range m.pendingRPC {
		select {
		case ch <- meshRPCRes{Error: reason, Code: meshErrNodeOffline}:
		default:
		}
		delete(m.pendingRPC, id)
	}
	for id, ch := range m.pendingPrm {
		select {
		case ch <- meshPermResPayload{RequestID: id, Approved: false, Reason: reason}:
		default:
		}
		delete(m.pendingPrm, id)
	}
	m.pendingMu.Unlock()
}

func (m *meshManager) dispatchFrame(ctx context.Context, env meshEnvelope) {
	switch env.Type {
	case meshFramePong:
		return
	case meshFramePing:
		_ = m.sendEnvelope(ctx, meshEnvelope{Type: meshFramePong, ID: env.ID})
	case meshFrameRegisterAck:
		var ack struct {
			Nodes []MeshNodeInfo `json:"nodes"`
		}
		if json.Unmarshal(env.Payload, &ack) == nil {
			m.updateNodes(ack.Nodes)
		}
	case meshFrameNodesUpdate:
		var upd struct {
			Nodes []MeshNodeInfo `json:"nodes"`
		}
		if json.Unmarshal(env.Payload, &upd) == nil {
			m.updateNodes(upd.Nodes)
		}
	case meshFrameRPCRes:
		var res meshRPCRes
		if json.Unmarshal(env.Payload, &res) == nil {
			m.pendingMu.Lock()
			ch := m.pendingRPC[env.ID]
			m.pendingMu.Unlock()
			if ch != nil {
				select {
				case ch <- res:
				default:
				}
			}
		}
	case meshFrameRPCReq:
		go m.handleInboundRPC(ctx, env)
	case meshFrameEvent:
		var ev meshEventPayload
		if json.Unmarshal(env.Payload, &ev) == nil {
			m.subMu.RLock()
			fn := m.eventSubs[env.TraceID]
			m.subMu.RUnlock()
			if fn != nil {
				fn(env, ev)
			}
		}
	case meshFramePermReq:
		var req meshPermReqPayload
		if json.Unmarshal(env.Payload, &req) == nil {
			go m.host.handleInboundMeshPermReq(env, req)
		}
	case meshFramePermRes:
		var res meshPermResPayload
		if json.Unmarshal(env.Payload, &res) == nil {
			key := res.RequestID
			if key == "" {
				key = env.ID
			}
			m.pendingMu.Lock()
			ch := m.pendingPrm[key]
			if ch == nil && env.ID != "" {
				ch = m.pendingPrm[env.ID]
			}
			m.pendingMu.Unlock()
			if ch != nil {
				select {
				case ch <- res:
				default:
				}
			}
		}
	case meshFrameCancel:
		var req meshCancelPayload
		_ = json.Unmarshal(env.Payload, &req)
		m.subMu.RLock()
		children := make([]string, 0, len(m.downstream[env.TraceID]))
		for child := range m.downstream[env.TraceID] {
			children = append(children, child)
		}
		m.subMu.RUnlock()
		for _, child := range children {
			_ = m.sendCancel(ctx, child, env.TraceID, req)
		}
		go m.host.cancelInboundMeshTask(ctx, req.TaskID, env.TraceID)
	}
}

func (m *meshManager) updateNodes(nodes []MeshNodeInfo) {
	m.mu.Lock()
	m.nodes = append([]MeshNodeInfo(nil), nodes...)
	m.mu.Unlock()
	m.host.opts.Push(Push{Kind: "mesh_nodes", MeshNodes: m.host.meshNodes()})
	st := m.host.meshStatus()
	m.host.opts.Push(Push{Kind: "mesh_status", MeshStatus: &st})
	m.host.syncAllSpaceRosters()
}

// ------------------------------------------------------------ Outbound RPC / Cancel / Perm

func (m *meshManager) callRPC(ctx context.Context, targetNode, methodName string, args ...any) (json.RawMessage, error) {
	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()

	targetNode = strings.TrimSpace(targetNode)
	if targetNode == "" {
		return nil, fmt.Errorf("%s: target nodeId is required", meshErrInvalidFrame)
	}
	if targetNode == cfg.NodeID {
		return nil, fmt.Errorf("%s: cannot delegate RPC to self", meshErrLoopDetected)
	}

	cc, hasCC := meshCallContextFrom(ctx)
	traceID := cc.traceID
	if traceID == "" {
		traceID = "tr-" + newID()
	}
	nextHop := cc.hop + 1
	visited := append([]string(nil), cc.visitedNodes...)
	if !hasCC || len(visited) == 0 {
		visited = []string{cfg.NodeID}
	} else if visited[len(visited)-1] != cfg.NodeID {
		visited = append(visited, cfg.NodeID)
	}
	if _, err := checkMeshHopAndLoop(targetNode, nextHop, cfg.MaxHops, visited); err != nil {
		return nil, err
	}

	rawArgs := make([]json.RawMessage, 0, len(args))
	for _, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			return nil, err
		}
		rawArgs = append(rawArgs, b)
	}
	payload, err := json.Marshal(meshRPCReq{Method: methodName, Args: rawArgs})
	if err != nil {
		return nil, err
	}

	reqID := "rpc-" + newID()
	ch := make(chan meshRPCRes, 1)
	m.pendingMu.Lock()
	m.pendingRPC[reqID] = ch
	m.pendingMu.Unlock()
	defer func() {
		m.pendingMu.Lock()
		delete(m.pendingRPC, reqID)
		m.pendingMu.Unlock()
	}()

	m.subMu.Lock()
	if m.downstream[traceID] == nil {
		m.downstream[traceID] = make(map[string]struct{})
	}
	m.downstream[traceID][targetNode] = struct{}{}
	m.subMu.Unlock()

	if err := m.sendEnvelope(ctx, meshEnvelope{
		Type:         meshFrameRPCReq,
		ID:           reqID,
		From:         cfg.NodeID,
		To:           targetNode,
		TraceID:      traceID,
		Hop:          nextHop,
		VisitedNodes: visited,
		Payload:      payload,
	}); err != nil {
		return nil, err
	}

	select {
	case res := <-ch:
		if res.Error != "" {
			if res.Code != "" {
				return nil, fmt.Errorf("%s: %s", res.Code, res.Error)
			}
			return nil, errors.New(res.Error)
		}
		return res.Result, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%s: %v", meshErrTimeout, ctx.Err())
	}
}

func (m *meshManager) sendCancel(ctx context.Context, targetNode, traceID string, req meshCancelPayload) error {
	m.mu.RLock()
	selfID := m.cfg.NodeID
	m.mu.RUnlock()
	payload, _ := json.Marshal(req)
	return m.sendEnvelope(ctx, meshEnvelope{
		Type:    meshFrameCancel,
		ID:      "cancel-" + newID(),
		From:    selfID,
		To:      targetNode,
		TraceID: traceID,
		Payload: payload,
	})
}

func (m *meshManager) requestPermission(ctx context.Context, callerNode, traceID string, req meshPermReqPayload) (meshPermResPayload, error) {
	m.mu.RLock()
	selfID := m.cfg.NodeID
	m.mu.RUnlock()
	if req.RequestID == "" {
		req.RequestID = "perm-" + newID()
	}
	payload, _ := json.Marshal(req)
	ch := make(chan meshPermResPayload, 1)
	m.pendingMu.Lock()
	m.pendingPrm[req.RequestID] = ch
	m.pendingMu.Unlock()
	defer func() {
		m.pendingMu.Lock()
		delete(m.pendingPrm, req.RequestID)
		m.pendingMu.Unlock()
	}()

	if err := m.sendEnvelope(ctx, meshEnvelope{
		Type:    meshFramePermReq,
		ID:      req.RequestID,
		From:    selfID,
		To:      callerNode,
		TraceID: traceID,
		Payload: payload,
	}); err != nil {
		return meshPermResPayload{}, err
	}

	select {
	case res := <-ch:
		return res, nil
	case <-ctx.Done():
		return meshPermResPayload{RequestID: req.RequestID, Approved: false, Reason: ctx.Err().Error()}, ctx.Err()
	}
}

// ------------------------------------------------------------ Inbound RPC (Executor Side)

var meshWorkspaceGuardedMethods = map[string]int{
	"Create": 1, "CreateWorktree": 1, "AttachWorktree": 1,
	"ListWorktrees": 0, "ListDir": 0, "ListSkills": 0,
	"GitInfo": 0, "GitCheckout": 0, "GitCreateBranch": 0, "GitDeleteBranch": 0,
	"WorkspaceTree": 0, "WorkspaceReadFile": 0, "WorkspaceWriteFile": 0,
	"WorkspaceFileInfo": 0, "WorkspaceCreate": 0, "WorkspaceRename": 0, "WorkspaceDelete": 0,
	"TermCreate": 0, "ProbeModels": 1, "RefreshModels": 1,
}

// meshLocalOnlyMethods may only be called from this machine's pages. Import is
// a filesystem write surface; never expose it to other relay nodes.
var meshLocalOnlyMethods = map[string]bool{
	"PreviewBundle":       true,
	"PreviewBundleSource": true,
	"ImportBundle":        true,
	"ConsumeBundleSource": true,
}

func (m *meshManager) handleInboundRPC(ctx context.Context, env meshEnvelope) {
	var req meshRPCReq
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		m.replyRPCError(ctx, env, meshErrInvalidFrame, "invalid rpc_req payload")
		return
	}
	cfg := m.host.getSettings().Mesh.normalize()
	if code, err := checkMeshHopAndLoop(cfg.NodeID, env.Hop, cfg.MaxHops, env.VisitedNodes); err != nil {
		m.replyRPCError(ctx, env, code, err.Error())
		return
	}

	callCtx := withMeshCallContext(ctx, meshCallContext{
		traceID:      env.TraceID,
		hop:          env.Hop,
		visitedNodes: env.VisitedNodes,
		callerNode:   env.From,
	})

	switch req.Method {
	case "MeshExecTask":
		var in MeshDelegateTaskInput
		if len(req.Args) < 1 || json.Unmarshal(req.Args[0], &in) != nil {
			m.replyRPCError(ctx, env, meshErrInvalidFrame, "invalid MeshExecTask args")
			return
		}
		res, code, err := m.host.execInboundMeshTask(env, in)
		if err != nil {
			m.replyRPCError(ctx, env, code, err.Error())
			return
		}
		m.replyRPCResult(ctx, env, res)
		return
	case "MeshQueryTask":
		var taskID string
		if len(req.Args) < 1 || json.Unmarshal(req.Args[0], &taskID) != nil {
			m.replyRPCError(ctx, env, meshErrInvalidFrame, "invalid MeshQueryTask args")
			return
		}
		res, err := m.host.queryInboundMeshTask(taskID)
		if err != nil {
			m.replyRPCError(ctx, env, meshErrInvalidFrame, err.Error())
			return
		}
		m.replyRPCResult(ctx, env, res)
		return
	case "MeshCancelLocalTask":
		var taskID string
		if len(req.Args) >= 1 {
			_ = json.Unmarshal(req.Args[0], &taskID)
		}
		m.host.cancelInboundMeshTask(callCtx, taskID, env.TraceID)
		m.replyRPCResult(ctx, env, map[string]any{"cancelled": true})
		return
	}

	if idx, guarded := meshWorkspaceGuardedMethods[req.Method]; guarded && idx < len(req.Args) {
		var cwd string
		if json.Unmarshal(req.Args[idx], &cwd) == nil {
			if err := validateMeshWorkspace(cwd, cfg.AllowedWorkspaces); err != nil {
				m.replyRPCError(ctx, env, meshErrWorkspaceDenied, err.Error())
				return
			}
		}
	}

	if meshLocalOnlyMethods[req.Method] {
		m.replyRPCError(ctx, env, meshErrPermissionDenied, fmt.Sprintf("method is local-only: %s", req.Method))
		return
	}

	fn, ok := m.methods[req.Method]
	if !ok {
		m.replyRPCError(ctx, env, meshErrInvalidFrame, fmt.Sprintf("unknown host method: %s", req.Method))
		return
	}
	res, err := fn.call(callCtx, req.Args)
	if err != nil {
		m.replyRPCError(ctx, env, meshErrInternal, err.Error())
		return
	}
	m.replyRPCResult(ctx, env, res)
}

func (m *meshManager) replyRPCResult(ctx context.Context, env meshEnvelope, result any) {
	raw, err := json.Marshal(result)
	if err != nil {
		m.replyRPCError(ctx, env, meshErrInternal, err.Error())
		return
	}
	payload, _ := json.Marshal(meshRPCRes{Result: raw})
	_ = m.sendEnvelope(ctx, meshEnvelope{
		Type:    meshFrameRPCRes,
		ID:      env.ID,
		From:    m.cfg.NodeID,
		To:      env.From,
		TraceID: env.TraceID,
		Payload: payload,
	})
}

func (m *meshManager) replyRPCError(ctx context.Context, env meshEnvelope, code, msg string) {
	payload, _ := json.Marshal(meshRPCRes{Error: msg, Code: code})
	_ = m.sendEnvelope(ctx, meshEnvelope{
		Type:    meshFrameRPCRes,
		ID:      env.ID,
		From:    m.cfg.NodeID,
		To:      env.From,
		TraceID: env.TraceID,
		Payload: payload,
	})
}

func (h *Host) execInboundMeshTask(env meshEnvelope, in MeshDelegateTaskInput) (MeshTaskStatusResult, string, error) {
	cfg := h.getSettings().Mesh.normalize()
	if err := validateMeshWorkspace(in.Cwd, cfg.AllowedWorkspaces); err != nil {
		return MeshTaskStatusResult{}, meshErrWorkspaceDenied, err
	}
	var m Meta
	if cid := strings.TrimSpace(in.ConversationID); cid != "" {
		if existing, ok := h.store.meta(cid); ok {
			m = existing
		}
	}
	if m.ID == "" {
		agentID := strings.TrimSpace(in.Agent)
		if agentID == "" {
			agentID = h.getSettings().DefaultAgent
		}
		if agentID == "" {
			for _, a := range h.agents() {
				if a.Available && !a.Disabled {
					agentID = a.ID
					break
				}
			}
		}
		if agentID == "" {
			return MeshTaskStatusResult{}, meshErrInternal, errors.New("目标节点没有可用的 ACP Agent")
		}
		created, err := h.createOpts(agentID, in.Cwd, false, func(mm *Meta) {
			mm.Title = fmt.Sprintf("[Mesh:%s] %s", env.From, oneLine(in.Prompt, 36))
			mm.TitleLocked = true
		})
		if err != nil {
			return MeshTaskStatusResult{}, meshErrInternal, err
		}
		m = created
	}

	taskID := "mtask-" + newID()
	rt := &meshTaskRuntime{
		taskID:     taskID,
		convID:     m.ID,
		callerNode: env.From,
		traceID:    env.TraceID,
		startedAt:  now(),
		status:     "running",
		done:       make(chan struct{}),
	}

	h.mesh.subMu.Lock()
	h.mesh.tasksByID[taskID] = rt
	h.mesh.tasksByConv[m.ID] = rt
	if env.TraceID != "" {
		h.mesh.tasksByTrace[env.TraceID] = rt
	}
	h.mesh.subMu.Unlock()

	blocks := []Block{{"type": "text", "text": in.Prompt}}
	go func() {
		if err := h.send(context.Background(), m.ID, blocks); err != nil {
			rt.finish("failed", err.Error())
		}
	}()
	return rt.snapshot(cfg.NodeID), "", nil
}

func (h *Host) queryInboundMeshTask(taskID string) (MeshTaskStatusResult, error) {
	cfg := h.getSettings().Mesh.normalize()
	h.mesh.subMu.RLock()
	rt := h.mesh.tasksByID[taskID]
	h.mesh.subMu.RUnlock()
	if rt == nil {
		return MeshTaskStatusResult{}, fmt.Errorf("mesh task not found: %s", taskID)
	}
	return rt.snapshot(cfg.NodeID), nil
}

func (h *Host) cancelInboundMeshTask(ctx context.Context, taskID, traceID string) {
	if h.mesh == nil {
		return
	}
	h.mesh.subMu.RLock()
	var rt *meshTaskRuntime
	if taskID != "" {
		rt = h.mesh.tasksByID[taskID]
	}
	if rt == nil && traceID != "" {
		rt = h.mesh.tasksByTrace[traceID]
	}
	h.mesh.subMu.RUnlock()
	if rt == nil {
		return
	}
	_ = h.callLive(ctx, rt.convID, "cancel", map[string]any{})
	rt.finish("cancelled", "cancelled by caller")
}

// onHostPush streams host.Push updates for mesh-delegated conversations back to
// the caller node and applies remotePermissionPolicy to permission_request events.
func (h *Host) onHostPush(p Push) {
	if h.mesh == nil || p.ConversationID == "" {
		return
	}
	h.mesh.subMu.RLock()
	rt := h.mesh.tasksByConv[p.ConversationID]
	h.mesh.subMu.RUnlock()
	if rt == nil {
		return
	}

	if p.Kind == "events" {
		for _, ev := range p.Events {
			t, _ := ev["type"].(string)
			switch t {
			case "message_delta":
				if s, _ := ev["text"].(string); s != "" {
					rt.mu.Lock()
					rt.output.WriteString(s)
					rt.mu.Unlock()
				}
			case "tool_call":
				rt.mu.Lock()
				rt.toolCalls++
				rt.mu.Unlock()
			case "permission_request":
				go h.handleExecutorMeshPermission(rt, ev)
			case "turn_end":
				stopReason, _ := ev["stopReason"].(string)
				errMsg, _ := ev["error"].(string)
				switch stopReason {
				case "cancelled":
					rt.finish("cancelled", errMsg)
				case "error":
					rt.finish("failed", errMsg)
				default:
					rt.finish("completed", errMsg)
				}
			}
		}
	}

	if rt.callerNode != "" {
		rawPush, err := json.Marshal(p)
		if err == nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				evPayload, _ := json.Marshal(meshEventPayload{
					TaskID:         rt.taskID,
					ConversationID: p.ConversationID,
					Push:           rawPush,
				})
				_ = h.mesh.sendEnvelope(ctx, meshEnvelope{
					Type:    meshFrameEvent,
					From:    h.mesh.cfg.NodeID,
					To:      rt.callerNode,
					TraceID: rt.traceID,
					Payload: evPayload,
				})
			}()
		}
	}
}

func (h *Host) handleExecutorMeshPermission(rt *meshTaskRuntime, ev Event) {
	if _, resolved := ev["resolved"]; resolved {
		return
	}
	reqID, _ := ev["requestId"].(string)
	if reqID == "" {
		return
	}
	toolCall, _ := ev["toolCall"].(map[string]any)
	toolTitle, _ := toolCall["title"].(string)
	toolKind, _ := toolCall["kind"].(string)
	toolInput := toolCall["rawInput"]

	rawOpts, _ := ev["options"].([]any)
	opts := make([]map[string]any, 0, len(rawOpts))
	allowOptionID := ""
	for _, raw := range rawOpts {
		if om, ok := raw.(map[string]any); ok {
			opts = append(opts, om)
			kind, _ := om["kind"].(string)
			oid, _ := om["optionId"].(string)
			if allowOptionID == "" && (kind == "allow_once" || strings.HasPrefix(kind, "allow")) {
				allowOptionID = oid
			}
		}
	}

	cfg := h.getSettings().Mesh.normalize()
	decision := evaluateMeshPermissionPolicy(cfg.RemotePermissionPolicy, toolTitle, toolKind, cfg.AllowedTools)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	switch decision {
	case "allow":
		_ = h.callLive(ctx, rt.convID, "permission", map[string]any{"requestId": reqID, "optionId": allowOptionID})
	case "deny":
		_ = h.callLive(ctx, rt.convID, "permission", map[string]any{"requestId": reqID})
	default:
		res, err := h.mesh.requestPermission(ctx, rt.callerNode, rt.traceID, meshPermReqPayload{
			TaskID:         rt.taskID,
			ConversationID: rt.convID,
			RequestID:      reqID,
			ToolTitle:      toolTitle,
			ToolKind:       toolKind,
			ToolInput:      toolInput,
			Options:        opts,
			Event:          ev,
		})
		params := map[string]any{"requestId": reqID}
		if err == nil && res.Approved {
			oid := res.OptionID
			if oid == "" {
				oid = allowOptionID
			}
			if oid != "" {
				params["optionId"] = oid
			}
		}
		_ = h.callLive(context.Background(), rt.convID, "permission", params)
	}
}

// ------------------------------------------------------------ Caller Side (Permissions + Delegation)

func (h *Host) handleInboundMeshPermReq(env meshEnvelope, req meshPermReqPayload) {
	if h.mesh == nil {
		return
	}
	info := MeshPendingPermission{
		FromNode:       env.From,
		TraceID:        env.TraceID,
		TaskID:         req.TaskID,
		ConversationID: req.ConversationID,
		RequestID:      req.RequestID,
		ToolTitle:      req.ToolTitle,
		ToolKind:       req.ToolKind,
		ToolInput:      req.ToolInput,
		Options:        req.Options,
		CreatedAt:      now(),
	}

	h.mesh.subMu.Lock()
	binding := h.mesh.traceSpaceMap[env.TraceID]
	convBinding := h.mesh.traceConvMap[env.TraceID]
	entry := &meshPendingPermEntry{info: info, replyEnv: env}
	if binding != nil {
		entry.spaceID = binding.spaceID
		entry.sessID = binding.sessionID
		entry.botID = binding.botID
		entry.runID = binding.runID
	}
	if convBinding != nil {
		entry.convID = convBinding.convID
	}
	h.mesh.pendingPerms[req.RequestID] = entry
	h.mesh.subMu.Unlock()

	if convBinding != nil {
		h.emit(convBinding.convID, Event{
			"type":      "permission_request",
			"requestId": req.RequestID,
			"toolCall": map[string]any{
				"title":    fmt.Sprintf("[%s] %s", env.From, req.ToolTitle),
				"kind":     req.ToolKind,
				"rawInput": req.ToolInput,
			},
			"options": req.Options,
			"t":       now(),
		})
		h.liveMu.Lock()
		if l := h.lives[convBinding.convID]; l != nil {
			l.pending[req.RequestID] = true
		}
		h.liveMu.Unlock()
		h.pushLive(convBinding.convID)
	}

	if binding != nil {
		h.emitSpace(spaceRunKey(binding.spaceID, binding.sessionID), Event{
			"type":       "permission_request",
			"requestId":  req.RequestID,
			"runId":      binding.runID,
			"botId":      binding.botID,
			"botName":    binding.botName,
			"remoteNode": env.From,
			"toolCall": map[string]any{
				"title":    fmt.Sprintf("[%s] %s", env.From, req.ToolTitle),
				"kind":     req.ToolKind,
				"rawInput": req.ToolInput,
			},
			"options": req.Options,
			"t":       now(),
		})
		h.spaceMu.Lock()
		if rt := h.spaceRuntimes[spaceRunKey(binding.spaceID, binding.sessionID)]; rt != nil {
			if sess := rt.sessions[binding.botID]; sess != nil {
				sess.pending[req.RequestID] = true
			}
		}
		h.spaceMu.Unlock()
		h.pushSpaceLive(binding.spaceID, binding.sessionID)
	}

	h.opts.Push(Push{Kind: "mesh_perm_req", MeshPermReq: &info})
}

func (h *Host) hasPendingMeshPermission(requestID string) bool {
	if h.mesh == nil {
		return false
	}
	h.mesh.subMu.RLock()
	_, ok := h.mesh.pendingPerms[requestID]
	h.mesh.subMu.RUnlock()
	return ok
}

func (h *Host) respondMeshPermission(ctx context.Context, requestID, optionID string) error {
	if h.mesh == nil {
		return errors.New("mesh 未初始化")
	}
	h.mesh.subMu.Lock()
	entry, ok := h.mesh.pendingPerms[requestID]
	if ok {
		delete(h.mesh.pendingPerms, requestID)
	}
	h.mesh.subMu.Unlock()
	if !ok {
		return fmt.Errorf("未找到待审批的跨机权限请求：%s", requestID)
	}
	approved := strings.TrimSpace(optionID) != ""
	payload, _ := json.Marshal(meshPermResPayload{
		RequestID: requestID,
		OptionID:  optionID,
		Approved:  approved,
	})
	err := h.mesh.sendEnvelope(ctx, meshEnvelope{
		Type:    meshFramePermRes,
		ID:      entry.replyEnv.ID,
		From:    h.mesh.cfg.NodeID,
		To:      entry.info.FromNode,
		TraceID: entry.info.TraceID,
		Payload: payload,
	})
	if entry.convID != "" {
		h.emit(entry.convID, Event{
			"type":      "permission_resolved",
			"requestId": requestID,
			"optionId":  optionID,
			"t":         now(),
		})
		h.liveMu.Lock()
		if l := h.lives[entry.convID]; l != nil {
			delete(l.pending, requestID)
		}
		h.liveMu.Unlock()
		h.pushLive(entry.convID)
	}
	if entry.spaceID != "" {
		h.emitSpace(spaceRunKey(entry.spaceID, entry.sessID), Event{
			"type":      "permission_resolved",
			"requestId": requestID,
			"optionId":  optionID,
			"runId":     entry.runID,
			"botId":     entry.botID,
			"t":         now(),
		})
		h.spaceMu.Lock()
		if rt := h.spaceRuntimes[spaceRunKey(entry.spaceID, entry.sessID)]; rt != nil {
			if sess := rt.sessions[entry.botID]; sess != nil {
				delete(sess.pending, requestID)
			}
		}
		h.spaceMu.Unlock()
		h.pushSpaceLive(entry.spaceID, entry.sessID)
	}
	return err
}

func (h *Host) meshDelegateTask(ctx context.Context, in MeshDelegateTaskInput) (MeshTaskStatusResult, error) {
	if h.mesh == nil {
		return MeshTaskStatusResult{}, errors.New("mesh 未启用或未连接到中继服务器")
	}
	cc, hasCC := meshCallContextFrom(ctx)
	traceID := cc.traceID
	if traceID == "" {
		traceID = "tr-" + newID()
		ctx = withMeshCallContext(ctx, meshCallContext{
			traceID:      traceID,
			hop:          0,
			visitedNodes: []string{h.mesh.cfg.NodeID},
		})
	} else if !hasCC {
		ctx = withMeshCallContext(ctx, cc)
	}

	timeoutSec := in.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = defaultMeshTaskTimeout
	}

	var outBuf strings.Builder
	var toolCalls int
	var streamMu sync.Mutex
	doneCh := make(chan MeshTaskStatusResult, 1)

	if !in.Async {
		h.mesh.subMu.Lock()
		h.mesh.eventSubs[traceID] = func(_ meshEnvelope, ev meshEventPayload) {
			var p Push
			if json.Unmarshal(ev.Push, &p) != nil || p.Kind != "events" {
				return
			}
			for _, e := range p.Events {
				t, _ := e["type"].(string)
				switch t {
				case "message_delta":
					if s, _ := e["text"].(string); s != "" {
						streamMu.Lock()
						outBuf.WriteString(s)
						streamMu.Unlock()
					}
				case "tool_call":
					streamMu.Lock()
					toolCalls++
					streamMu.Unlock()
				case "turn_end":
					stopReason, _ := e["stopReason"].(string)
					errMsg, _ := e["error"].(string)
					status := "completed"
					if stopReason == "cancelled" {
						status = "cancelled"
					} else if stopReason == "error" || errMsg != "" {
						status = "failed"
					}
					streamMu.Lock()
					out := strings.TrimSpace(outBuf.String())
					tc := toolCalls
					streamMu.Unlock()
					select {
					case doneCh <- MeshTaskStatusResult{
						TaskID:    ev.TaskID,
						NodeID:    in.NodeID,
						TraceID:   traceID,
						Status:    status,
						Output:    out,
						Error:     errMsg,
						ToolCalls: tc,
					}:
					default:
					}
				}
			}
		}
		h.mesh.subMu.Unlock()
		defer func() {
			h.mesh.subMu.Lock()
			delete(h.mesh.eventSubs, traceID)
			delete(h.mesh.downstream, traceID)
			h.mesh.subMu.Unlock()
		}()
	}

	raw, err := h.mesh.callRPC(ctx, in.NodeID, "MeshExecTask", in)
	if err != nil {
		return MeshTaskStatusResult{}, err
	}
	var started MeshTaskStatusResult
	if err := json.Unmarshal(raw, &started); err != nil {
		return MeshTaskStatusResult{}, err
	}
	started.TraceID = traceID
	if in.Async {
		return started, nil
	}

	waitCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()
	startedAt := now()
	select {
	case res := <-doneCh:
		if res.TaskID == "" {
			res.TaskID = started.TaskID
		}
		res.DurationMs = now() - startedAt
		return res, nil
	case <-waitCtx.Done():
		_ = h.mesh.sendCancel(context.Background(), in.NodeID, traceID, meshCancelPayload{
			TaskID: started.TaskID,
			Reason: "delegation timeout or cancelled",
		})
		return MeshTaskStatusResult{
			TaskID:     started.TaskID,
			NodeID:     in.NodeID,
			TraceID:    traceID,
			Status:     "cancelled",
			Error:      waitCtx.Err().Error(),
			ErrorCode:  meshErrTimeout,
			DurationMs: now() - startedAt,
		}, waitCtx.Err()
	}
}

func (h *Host) meshGetTaskStatus(ctx context.Context, nodeID, taskID string) (MeshTaskStatusResult, error) {
	if h.mesh == nil {
		return MeshTaskStatusResult{}, errors.New("mesh 未启用或未连接到中继服务器")
	}
	raw, err := h.mesh.callRPC(ctx, nodeID, "MeshQueryTask", taskID)
	if err != nil {
		return MeshTaskStatusResult{}, err
	}
	var res MeshTaskStatusResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return MeshTaskStatusResult{}, err
	}
	return res, nil
}

func (h *Host) meshCancelTask(ctx context.Context, nodeID, taskID string) error {
	if h.mesh == nil {
		return errors.New("mesh 未启用或未连接到中继服务器")
	}
	_, err := h.mesh.callRPC(ctx, nodeID, "MeshCancelLocalTask", taskID)
	return err
}

func (h *Host) meshCallRPC(ctx context.Context, nodeID, methodName string, args []any) (any, error) {
	if h.mesh == nil {
		return nil, errors.New("mesh 未启用或未连接到中继服务器")
	}
	raw, err := h.mesh.callRPC(ctx, nodeID, methodName, args...)
	if err != nil {
		return nil, err
	}
	var out any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out, nil
}

// ------------------------------------------------------------ Built-in Loopback HTTP MCP Server

func (m *meshManager) startMCPHTTP() (string, error) {
	m.mcpMu.Lock()
	defer m.mcpMu.Unlock()
	if m.mcpEndpoint != "" {
		return m.mcpEndpoint, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp", m.handleMCPHTTP)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	m.mcpSrv = srv
	m.mcpEndpoint = "http://" + ln.Addr().String() + "/mcp"
	go func() { _ = srv.Serve(ln) }()
	return m.mcpEndpoint, nil
}

func (m *meshManager) stopMCPHTTP() {
	m.mcpMu.Lock()
	srv := m.mcpSrv
	m.mcpSrv = nil
	m.mcpEndpoint = ""
	m.mcpMu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
}

func (m *meshManager) handleMCPHTTP(w http.ResponseWriter, r *http.Request) {
	auth := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if subtle.ConstantTimeCompare([]byte(auth), []byte(m.mcpToken)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      any             `json:"id,omitempty"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params,omitempty"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "error": map[string]any{"code": -32700, "message": err.Error()}})
		return
	}
	if req.ID == nil && strings.HasPrefix(req.Method, "notifications/") {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	var resp map[string]any
	switch req.Method {
	case "initialize":
		resp = map[string]any{
			"jsonrpc": "2.0", "id": req.ID,
			"result": map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
				"serverInfo":      map[string]any{"name": "open-chat-mesh", "version": "1.0.0"},
			},
		}
	case "ping":
		resp = map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}}
	case "tools/list":
		resp = map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"tools": meshMCPToolDefs()}}
	case "tools/call":
		out, callErr := m.dispatchMCPTool(r.Context(), req.Params)
		if callErr != nil {
			resp = map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"isError": true, "content": []map[string]any{{"type": "text", "text": callErr.Error()}}},
			}
		} else {
			txt, _ := json.MarshalIndent(out, "", "  ")
			resp = map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"isError": false, "content": []map[string]any{{"type": "text", "text": string(txt)}}},
			}
		}
	default:
		resp = map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (m *meshManager) dispatchMCPTool(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	switch p.Name {
	case "mesh_list_nodes":
		nodes := m.host.meshOnlineNodes()
		return map[string]any{"count": len(nodes), "nodes": nodes}, nil
	case "mesh_delegate_task":
		var in MeshDelegateTaskInput
		if err := json.Unmarshal(p.Arguments, &in); err != nil {
			return nil, err
		}
		return m.host.meshDelegateTask(ctx, in)
	case "mesh_get_task_status":
		var in struct {
			NodeID string `json:"nodeId"`
			TaskID string `json:"taskId"`
		}
		if err := json.Unmarshal(p.Arguments, &in); err != nil {
			return nil, err
		}
		return m.host.meshGetTaskStatus(ctx, in.NodeID, in.TaskID)
	case "mesh_cancel_task":
		var in struct {
			NodeID string `json:"nodeId"`
			TaskID string `json:"taskId"`
		}
		if err := json.Unmarshal(p.Arguments, &in); err != nil {
			return nil, err
		}
		if err := m.host.meshCancelTask(ctx, in.NodeID, in.TaskID); err != nil {
			return nil, err
		}
		return map[string]any{"cancelled": true, "nodeId": in.NodeID, "taskId": in.TaskID}, nil
	default:
		return nil, fmt.Errorf("unknown tool: %s", p.Name)
	}
}

func meshMCPToolDefs() []map[string]any {
	return []map[string]any{
		{
			"name":        "mesh_list_nodes",
			"description": "返回当前集群所有在线 open-chat 节点及其 tags、os、agents、allowedWorkspaces。",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "mesh_delegate_task",
			"description": "向目标节点委派一次独立的 ACP 任务会话（自动透传 traceId、hop+1 与 visitedNodes）。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"nodeId", "cwd", "prompt"},
				"properties": map[string]any{
					"nodeId":     map[string]any{"type": "string"},
					"cwd":        map[string]any{"type": "string"},
					"prompt":     map[string]any{"type": "string"},
					"agent":      map[string]any{"type": "string"},
					"timeoutSec": map[string]any{"type": "integer"},
					"async":      map[string]any{"type": "boolean"},
				},
			},
		},
		{
			"name":        "mesh_get_task_status",
			"description": "查询异步跨机任务的实时进度、输出与错误状态。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"nodeId", "taskId"},
				"properties": map[string]any{
					"nodeId": map[string]any{"type": "string"},
					"taskId": map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "mesh_cancel_task",
			"description": "中止目标节点上正在运行的任务，并沿 traceId 向下游级联取消。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"nodeId", "taskId"},
				"properties": map[string]any{
					"nodeId": map[string]any{"type": "string"},
					"taskId": map[string]any{"type": "string"},
				},
			},
		},
	}
}

// ------------------------------------------------------------ Space Remote Node Bot Helpers

func isRemoteMeshBotID(botID string) bool {
	return strings.HasPrefix(botID, remoteMeshBotPrefix)
}

func remoteNodeIDFromBotID(botID string) string {
	return strings.TrimPrefix(botID, remoteMeshBotPrefix)
}

func remoteMeshBotID(nodeID string) string {
	return remoteMeshBotPrefix + nodeID
}

func (h *Host) resolveRemoteMeshBot(botID string) (Bot, MeshNodeInfo, bool) {
	if !isRemoteMeshBotID(botID) {
		return Bot{}, MeshNodeInfo{}, false
	}
	nodeID := remoteNodeIDFromBotID(botID)
	for _, n := range h.meshNodes() {
		if n.NodeID == nodeID {
			name := strings.TrimSpace(n.NodeName)
			if name == "" {
				name = n.NodeID
			}
			agentID := ""
			for _, a := range n.Agents {
				if a.Available {
					agentID = a.ID
					break
				}
			}
			return Bot{
				ID:          botID,
				Name:        name,
				Description: fmt.Sprintf("远程节点 [%s] (%s/%s, tags: %s)", n.NodeID, n.OS, n.Arch, strings.Join(n.Tags, ",")),
				AgentID:     agentID,
				Enabled:     n.Status == "online",
			}, n, true
		}
	}
	return Bot{}, MeshNodeInfo{}, false
}

// invokeRemoteSpaceNode routes a Space @mention or <dispatch> to an online
// remote mesh node, streaming remote events and permission requests into the Space.
func (h *Host) invokeRemoteSpaceNode(
	ctx context.Context,
	sp Space,
	sessionID, botID, runID, source, instruction string,
	hop int,
	batchID, dispatchedBy string,
) {
	runKey := spaceRunKey(sp.ID, sessionID)
	bot, node, ok := h.resolveRemoteMeshBot(botID)
	if !ok || node.Status != "online" {
		errMsg := fmt.Sprintf("远程节点 %s 当前不在线", remoteNodeIDFromBotID(botID))
		h.emitSpace(runKey, Event{"type": "notice", "level": "error", "text": errMsg, "t": now()})
		h.recordBatchFailure(sp.ID, sessionID, batchID, runID, errMsg)
		return
	}

	targetCwd := ""
	if len(node.AllowedWorkspaces) > 0 {
		targetCwd = node.AllowedWorkspaces[0]
	} else if sp.Cwd != "" {
		targetCwd = sp.Cwd
	}

	traceID := "tr-" + newID()
	startedAt := now()
	binding := &remoteSpaceBinding{
		spaceID:   sp.ID,
		sessionID: sessionID,
		botID:     botID,
		botName:   bot.Name,
		runID:     runID,
		nodeID:    node.NodeID,
	}

	h.spaceMu.Lock()
	rt := h.spaceRuntimeLocked(runKey)
	sess := rt.sessions[botID]
	if sess == nil {
		sess = &spaceMemberSession{botID: botID, pending: map[string]bool{}}
		rt.sessions[botID] = sess
	}
	sess.status = "running"
	sess.errMsg = ""
	run := &spaceRun{
		runID:        runID,
		spaceID:      sp.ID,
		sessionID:    sessionID,
		botID:        botID,
		botName:      bot.Name,
		source:       source,
		task:         instruction,
		hop:          hop,
		batchID:      batchID,
		dispatchedBy: dispatchedBy,
		startedAt:    startedAt,
		cancelGen:    rt.cancelGen,
	}
	sess.activeRun = run
	h.spaceMu.Unlock()

	h.emitSpace(runKey, Event{
		"type":       "bot_run_start",
		"runId":      runID,
		"botId":      botID,
		"botName":    bot.Name,
		"agentId":    bot.AgentID,
		"agentName":  fmt.Sprintf("远程节点 · %s", node.NodeID),
		"remoteNode": node.NodeID,
		"source":     source,
		"task":       oneLine(instruction, 140),
		"t":          startedAt,
	})
	h.pushSpaceLive(sp.ID, sessionID)

	doneCh := make(chan Event, 1)
	h.mesh.subMu.Lock()
	h.mesh.traceSpaceMap[traceID] = binding
	h.mesh.eventSubs[traceID] = func(_ meshEnvelope, ev meshEventPayload) {
		var p Push
		if json.Unmarshal(ev.Push, &p) != nil || p.Kind != "events" {
			return
		}
		var forwarded []Event
		for _, e := range p.Events {
			t, _ := e["type"].(string)
			if t == "permission_request" {
				// Handled via dedicated perm_req frame to preserve interactive approval.
				continue
			}
			cp := cloneEvent(e)
			cp["runId"] = runID
			cp["botId"] = botID
			cp["botName"] = bot.Name
			cp["remoteNode"] = node.NodeID
			cp["t"] = now()
			if t == "message_delta" {
				if s, _ := cp["text"].(string); s != "" {
					run.textBuf.WriteString(s)
				}
			}
			if t == "turn_end" {
				select {
				case doneCh <- cp:
				default:
				}
				continue
			}
			forwarded = append(forwarded, cp)
		}
		if len(forwarded) > 0 {
			h.emitSpace(runKey, forwarded...)
		}
	}
	h.mesh.subMu.Unlock()

	defer func() {
		h.mesh.subMu.Lock()
		delete(h.mesh.traceSpaceMap, traceID)
		delete(h.mesh.eventSubs, traceID)
		delete(h.mesh.downstream, traceID)
		h.mesh.subMu.Unlock()
	}()

	callCtx := withMeshCallContext(ctx, meshCallContext{
		traceID:      traceID,
		hop:          0,
		visitedNodes: []string{h.mesh.cfg.NodeID},
	})
	raw, err := h.mesh.callRPC(callCtx, node.NodeID, "MeshExecTask", MeshDelegateTaskInput{
		NodeID: node.NodeID,
		Cwd:    targetCwd,
		Prompt: instruction,
		Agent:  bot.AgentID,
	})
	if err != nil {
		h.finishSpaceRun(sp.ID, sessionID, botID, Event{"type": "turn_end", "stopReason": "error", "error": err.Error()})
		return
	}
	var started MeshTaskStatusResult
	if json.Unmarshal(raw, &started) == nil {
		binding.taskID = started.TaskID
	}

	waitCtx, cancel := context.WithTimeout(ctx, defaultMeshTaskTimeout*time.Second)
	defer cancel()
	select {
	case endEv := <-doneCh:
		h.finishSpaceRun(sp.ID, sessionID, botID, endEv)
	case <-waitCtx.Done():
		_ = h.mesh.sendCancel(context.Background(), node.NodeID, traceID, meshCancelPayload{
			TaskID: binding.taskID,
			Reason: "space remote task cancelled or timed out",
		})
		h.finishSpaceRun(sp.ID, sessionID, botID, Event{"type": "turn_end", "stopReason": "cancelled", "error": waitCtx.Err().Error()})
	}
}

func (h *Host) cancelRemoteSpaceBots(spaceID, sessionID, targetBotID string) {
	if h.mesh == nil {
		return
	}
	h.mesh.subMu.RLock()
	var targets []struct {
		traceID string
		nodeID  string
		taskID  string
	}
	for tid, b := range h.mesh.traceSpaceMap {
		if b.spaceID == spaceID && b.sessionID == sessionID && (targetBotID == "" || b.botID == targetBotID) {
			targets = append(targets, struct {
				traceID string
				nodeID  string
				taskID  string
			}{tid, b.nodeID, b.taskID})
		}
	}
	h.mesh.subMu.RUnlock()
	for _, t := range targets {
		_ = h.mesh.sendCancel(context.Background(), t.nodeID, t.traceID, meshCancelPayload{
			TaskID: t.taskID,
			Reason: "cancelled from space",
		})
	}
}

// ------------------------------------------------------------ Direct Remote Chat & Local Mesh Context

const (
	meshContextOpenTag  = "<mesh-context>"
	meshContextCloseTag = "</mesh-context>"
)

func (h *Host) createRemote(nodeID, agentID, cwd string) (Meta, error) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return Meta{}, errors.New("目标远程节点不能为空")
	}
	var node *MeshNodeInfo
	for _, n := range h.meshNodes() {
		if n.NodeID == nodeID {
			cp := n
			node = &cp
			break
		}
	}
	if node == nil || node.Status != "online" {
		return Meta{}, fmt.Errorf("远程节点 %s 当前不在线", nodeID)
	}
	nodeName := strings.TrimSpace(node.NodeName)
	if nodeName == "" {
		nodeName = node.NodeID
	}

	agentID = strings.TrimSpace(agentID)
	agentName := agentID
	if agentID == "" {
		for _, a := range node.Agents {
			if a.Available {
				agentID = a.ID
				agentName = a.Name
				break
			}
		}
	} else {
		for _, a := range node.Agents {
			if a.ID == agentID {
				agentName = a.Name
				break
			}
		}
	}
	if agentID == "" {
		agentID = "default"
		agentName = "默认 Agent"
	}
	if agentName == "" {
		agentName = agentID
	}

	cwd = strings.TrimSpace(cwd)
	if cwd == "" && len(node.AllowedWorkspaces) > 0 {
		cwd = node.AllowedWorkspaces[0]
	}

	t := now()
	m := Meta{
		ID:             newID(),
		Title:          "新对话",
		AgentID:        agentID,
		AgentName:      agentName,
		Cwd:            cwd,
		RemoteNodeID:   node.NodeID,
		RemoteNodeName: nodeName,
		CreatedAt:      t,
		UpdatedAt:      t,
		Status:         "ready",
	}
	h.store.create(m)
	h.liveMu.Lock()
	h.lives[m.ID] = &live{
		state:   LiveState{Status: "ready", ConfigOptions: []any{}, Commands: []Command{}},
		pending: map[string]bool{},
	}
	h.liveMu.Unlock()
	h.pushMeta(m)
	return m, nil
}

func (h *Host) sendRemoteConversation(ctx context.Context, m Meta, blocks []Block) error {
	if h.mesh == nil {
		h.finishTurn(m.ID, Event{"type": "turn_end", "stopReason": "error", "error": "多机中继未连接"})
		return nil
	}
	var promptParts []string
	for _, b := range blocks {
		if b["type"] == "text" {
			if s, _ := b["text"].(string); strings.TrimSpace(s) != "" {
				promptParts = append(promptParts, s)
			}
		}
	}
	promptText := strings.TrimSpace(strings.Join(promptParts, "\n"))
	if promptText == "" {
		h.finishTurn(m.ID, Event{"type": "turn_end", "stopReason": "error", "error": "远程对话暂仅支持文本指令"})
		return nil
	}

	h.liveMu.Lock()
	l := h.lives[m.ID]
	if l == nil {
		l = &live{
			state:   LiveState{Status: "ready", ConfigOptions: []any{}, Commands: []Command{}},
			pending: map[string]bool{},
		}
		h.lives[m.ID] = l
	}
	l.state.Status = "running"
	l.state.TurnStartedAt = now()
	h.liveMu.Unlock()
	h.pushLive(m.ID)

	traceID := "tr-" + newID()
	binding := &remoteConvBinding{
		convID:  m.ID,
		nodeID:  m.RemoteNodeID,
		traceID: traceID,
	}

	doneCh := make(chan Event, 1)
	h.mesh.subMu.Lock()
	h.mesh.traceConvMap[traceID] = binding
	h.mesh.convTraceMap[m.ID] = traceID
	h.mesh.eventSubs[traceID] = func(_ meshEnvelope, ev meshEventPayload) {
		var p Push
		if json.Unmarshal(ev.Push, &p) != nil || p.Kind != "events" {
			return
		}
		var forwarded []Event
		for _, e := range p.Events {
			t, _ := e["type"].(string)
			if t == "user_message" || t == "permission_request" {
				continue
			}
			cp := cloneEvent(e)
			cp["t"] = now()
			if t == "turn_end" {
				select {
				case doneCh <- cp:
				default:
				}
				continue
			}
			forwarded = append(forwarded, cp)
		}
		if len(forwarded) > 0 {
			h.emit(m.ID, forwarded...)
		}
	}
	h.mesh.subMu.Unlock()

	go func() {
		defer func() {
			h.mesh.subMu.Lock()
			delete(h.mesh.traceConvMap, traceID)
			if h.mesh.convTraceMap[m.ID] == traceID {
				delete(h.mesh.convTraceMap, m.ID)
			}
			delete(h.mesh.eventSubs, traceID)
			delete(h.mesh.downstream, traceID)
			h.mesh.subMu.Unlock()
		}()

		callCtx := withMeshCallContext(context.Background(), meshCallContext{
			traceID:      traceID,
			hop:          0,
			visitedNodes: []string{h.mesh.cfg.NodeID},
		})
		agentArg := m.AgentID
		if agentArg == "default" {
			agentArg = ""
		}
		raw, err := h.mesh.callRPC(callCtx, m.RemoteNodeID, "MeshExecTask", MeshDelegateTaskInput{
			NodeID:         m.RemoteNodeID,
			Cwd:            m.Cwd,
			Prompt:         promptText,
			Agent:          agentArg,
			ConversationID: m.RemoteConvID,
		})
		if err != nil {
			h.finishTurn(m.ID, Event{"type": "turn_end", "stopReason": "error", "error": err.Error()})
			return
		}
		var started MeshTaskStatusResult
		if json.Unmarshal(raw, &started) == nil {
			binding.taskID = started.TaskID
			if started.ConversationID != "" && started.ConversationID != m.RemoteConvID {
				h.store.update(m.ID, func(mm *Meta) {
					mm.RemoteConvID = started.ConversationID
				})
			}
		}

		waitCtx, cancel := context.WithTimeout(context.Background(), defaultMeshTaskTimeout*time.Second)
		defer cancel()
		select {
		case endEv := <-doneCh:
			h.finishTurn(m.ID, endEv)
		case <-waitCtx.Done():
			_ = h.mesh.sendCancel(context.Background(), m.RemoteNodeID, traceID, meshCancelPayload{
				TaskID: binding.taskID,
				Reason: "remote chat timeout",
			})
			h.finishTurn(m.ID, Event{"type": "turn_end", "stopReason": "error", "error": "远程执行超时"})
		}
	}()
	return nil
}

func (h *Host) cancelRemoteConversation(ctx context.Context, convID string) error {
	if h.mesh == nil {
		return nil
	}
	h.mesh.subMu.RLock()
	traceID := h.mesh.convTraceMap[convID]
	binding := h.mesh.traceConvMap[traceID]
	h.mesh.subMu.RUnlock()
	if binding != nil {
		_ = h.mesh.sendCancel(ctx, binding.nodeID, traceID, meshCancelPayload{
			TaskID: binding.taskID,
			Reason: "cancelled by user",
		})
	}
	h.finishTurn(convID, Event{"type": "turn_end", "stopReason": "cancelled"})
	return nil
}

func (h *Host) injectMeshContextIfNeeded(m Meta, blocks []Block) []Block {
	if h.mesh == nil || m.RemoteNodeID != "" || len(blocks) == 0 {
		return blocks
	}
	peers := h.meshRemoteOnlineNodes()
	if len(peers) == 0 {
		return blocks
	}
	for _, ev := range h.store.transcript(m.ID) {
		if t, _ := ev["type"].(string); t == "user_message" {
			return blocks
		}
	}
	for _, b := range blocks {
		if b["type"] == "text" {
			if s, _ := b["text"].(string); strings.Contains(s, meshContextOpenTag) {
				return blocks
			}
		}
	}

	var sb strings.Builder
	sb.WriteString(meshContextOpenTag)
	sb.WriteString("\n当前本机已接入多机协作网络，以下远程机器在线并可随时委派执行：\n")
	for _, n := range peers {
		var ags []string
		for _, a := range n.Agents {
			if a.Available {
				ags = append(ags, a.ID)
			}
		}
		sb.WriteString(fmt.Sprintf(
			"- nodeId: %s (名称: %s, 系统: %s/%s, 目录白名单: %s, 可用Agent: %s)\n",
			n.NodeID,
			n.NodeName,
			n.OS,
			n.Arch,
			strings.Join(n.AllowedWorkspaces, ", "),
			strings.Join(ags, ", "),
		))
	}
	sb.WriteString("当用户明确要求查看、操作或在某台远程机器上执行任务时：\n")
	sb.WriteString("1. 若已加载 open-chat-mesh MCP 工具，直接调用 mesh_list_nodes / mesh_delegate_task。\n")
	sb.WriteString("2. 若未加载 MCP 工具，可直接通过 shell 调用本机环境变量 $OPEN_CHAT_MCP_URL（携带头 Authorization: Bearer $OPEN_CHAT_MCP_TOKEN），POST JSON-RPC 2.0 请求：\n")
	sb.WriteString(`   {"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"mesh_delegate_task","arguments":{"nodeId":"<目标nodeId>","cwd":"<目标目录>","prompt":"<要执行的任务>"}}}` + "\n")
	sb.WriteString("3. 如果用户只提到机器名称/别名，请自动匹配上面列表对应的 nodeId 与 allowedWorkspaces 目录；如果用户没提跨机操作，则完全按普通本地对话处理，无需提及此上下文。\n")
	sb.WriteString(meshContextCloseTag)
	sb.WriteString("\n\n")

	ctxText := sb.String()
	out := make([]Block, len(blocks))
	injected := false
	for i, b := range blocks {
		cp := make(Block, len(b))
		for k, v := range b {
			cp[k] = v
		}
		if !injected && cp["type"] == "text" {
			s, _ := cp["text"].(string)
			cp["text"] = ctxText + s
			injected = true
		}
		out[i] = cp
	}
	if !injected {
		out = append([]Block{{"type": "text", "text": ctxText}}, out...)
	}
	return out
}

func stripMeshContext(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, meshContextOpenTag) {
		return text
	}
	if idx := strings.Index(trimmed, meshContextCloseTag); idx >= 0 {
		rest := strings.TrimSpace(trimmed[idx+len(meshContextCloseTag):])
		if rest != "" {
			return rest
		}
	}
	return text
}
