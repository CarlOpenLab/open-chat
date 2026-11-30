// Package mesh implements the open-chat multi-machine relay protocol,
// WebSocket client with exponential backoff reconnect, workspace & anti-loop
// guards, RPC tunneling, streaming event forwarding, and cross-machine
// permission approval.
package mesh

import (
	"context"
	"encoding/json"
	"time"
)

// WebSocket frame types shared with cc-admin relay.
const (
	FrameRegister    = "register"
	FrameRegisterAck = "register_ack"
	FrameNodesUpdate = "nodes_update"
	FramePing        = "ping"
	FramePong        = "pong"
	FrameRPCReq      = "rpc_req"
	FrameRPCRes      = "rpc_res"
	FrameEvent       = "event"
	FramePermReq     = "perm_req"
	FramePermRes     = "perm_res"
	FrameCancel      = "cancel"
)

// Standard mesh error codes.
const (
	ErrUnauthorized     = "ERR_UNAUTHORIZED"
	ErrInvalidFrame     = "ERR_INVALID_FRAME"
	ErrNodeOffline      = "ERR_NODE_OFFLINE"
	ErrMaxHopsExceeded  = "ERR_MAX_HOPS_EXCEEDED"
	ErrLoopDetected     = "ERR_LOOP_DETECTED"
	ErrWorkspaceDenied  = "ERR_WORKSPACE_DENIED"
	ErrPermissionDenied = "ERR_PERMISSION_DENIED"
	ErrTimeout          = "ERR_TIMEOUT"
	ErrInternal         = "ERR_INTERNAL"
)

// Remote permission policies for incoming cross-machine tasks.
const (
	PolicyDelegateToCaller = "delegate_to_caller"
	PolicyReadOnly         = "read_only"
	PolicyAllowlist        = "allowlist"
	PolicyAutoApprove      = "auto_approve"
)

// NodeStatus values.
const (
	StatusOnline  = "online"
	StatusOffline = "offline"
)

// Config is persisted in ~/.config/open-chat/settings.json under the "mesh" key.
type Config struct {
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

// Normalize fills default values for a Mesh Config without mutating the caller's slices.
func (c Config) Normalize() Config {
	out := c
	if out.Tags == nil {
		out.Tags = []string{}
	}
	if out.AllowedWorkspaces == nil {
		out.AllowedWorkspaces = []string{}
	}
	if out.RemotePermissionPolicy == "" {
		out.RemotePermissionPolicy = PolicyDelegateToCaller
	}
	if out.MaxHops <= 0 {
		out.MaxHops = 2
	}
	return out
}

// AgentSummary describes an ACP agent installed on a mesh node.
type AgentSummary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Available bool   `json:"available"`
}

// NodeInfo is reported to cc-admin on connect and broadcast to all peers.
type NodeInfo struct {
	NodeID            string         `json:"nodeId"`
	NodeName          string         `json:"nodeName"`
	OS                string         `json:"os"`
	Arch              string         `json:"arch"`
	Version           string         `json:"version"`
	Tags              []string       `json:"tags"`
	Agents            []AgentSummary `json:"agents"`
	AllowedWorkspaces []string       `json:"allowedWorkspaces"`
	PermissionPolicy  string         `json:"permissionPolicy"`
	Status            string         `json:"status"`
	LastSeenAt        time.Time      `json:"lastSeenAt"`
}

// Envelope is the unified JSON frame sent over /ws/mesh.
type Envelope struct {
	Type         string          `json:"type"`
	ID           string          `json:"id,omitempty"`
	From         string          `json:"from,omitempty"`
	To           string          `json:"to,omitempty"`
	TraceID      string          `json:"traceId,omitempty"`
	Hop          int             `json:"hop,omitempty"`
	VisitedNodes []string        `json:"visitedNodes,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
}

type RegisterPayload struct {
	Node NodeInfo `json:"node"`
}

type RegisterAckPayload struct {
	NodeID string     `json:"nodeId"`
	Nodes  []NodeInfo `json:"nodes"`
}

type NodesUpdatePayload struct {
	Nodes []NodeInfo `json:"nodes"`
}

type RPCRequestPayload struct {
	Method string            `json:"method"`
	Args   []json.RawMessage `json:"args,omitempty"`
}

type RPCResponsePayload struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
	Code   string          `json:"code,omitempty"`
}

// EventPayload carries a streamed host.Push (or task progress event) back to the caller node.
type EventPayload struct {
	TaskID         string          `json:"taskId,omitempty"`
	ConversationID string          `json:"conversationId,omitempty"`
	SpaceID        string          `json:"spaceId,omitempty"`
	SessionID      string          `json:"sessionId,omitempty"`
	BotID          string          `json:"botId,omitempty"`
	Push           json.RawMessage `json:"push"`
}

// PermReqPayload forwards an ACP permission confirmation request from executor node B to caller node A.
type PermReqPayload struct {
	TaskID         string           `json:"taskId,omitempty"`
	ConversationID string           `json:"conversationId,omitempty"`
	RequestID      string           `json:"requestId"`
	ToolTitle      string           `json:"toolTitle,omitempty"`
	ToolKind       string           `json:"toolKind,omitempty"`
	ToolInput      any              `json:"toolInput,omitempty"`
	Options        []map[string]any `json:"options,omitempty"`
	Event          map[string]any   `json:"event,omitempty"`
}

// PermResPayload carries the caller's Allow/Deny decision back to executor node B.
type PermResPayload struct {
	RequestID string `json:"requestId"`
	OptionID  string `json:"optionId,omitempty"` // empty means deny / dismiss
	Approved  bool   `json:"approved"`
	Reason    string `json:"reason,omitempty"`
}

// CancelPayload requests cancellation of a remote task and cascades along traceId.
type CancelPayload struct {
	TaskID         string `json:"taskId,omitempty"`
	ConversationID string `json:"conversationId,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// ClientStatus reports the local mesh client's connection health to the UI.
type ClientStatus struct {
	Enabled   bool   `json:"enabled"`
	Connected bool   `json:"connected"`
	NodeID    string `json:"nodeId"`
	NodeName  string `json:"nodeName"`
	RelayURL  string `json:"relayUrl"`
	LastError string `json:"lastError,omitempty"`
	PeerCount int    `json:"peerCount"`
}

// CallContext tracks cross-machine call chain metadata for anti-loop and hop limits.
type CallContext struct {
	TraceID      string
	Hop          int
	VisitedNodes []string
	CallerNode   string
}

type callCtxKey struct{}

// WithCallContext attaches mesh call chain metadata to ctx.
func WithCallContext(ctx context.Context, cc CallContext) context.Context {
	cp := CallContext{
		TraceID:      cc.TraceID,
		Hop:          cc.Hop,
		VisitedNodes: append([]string(nil), cc.VisitedNodes...),
		CallerNode:   cc.CallerNode,
	}
	return context.WithValue(ctx, callCtxKey{}, cp)
}

// CallContextFrom extracts mesh call chain metadata from ctx, if present.
func CallContextFrom(ctx context.Context) (CallContext, bool) {
	if ctx == nil {
		return CallContext{}, false
	}
	cc, ok := ctx.Value(callCtxKey{}).(CallContext)
	return cc, ok
}
