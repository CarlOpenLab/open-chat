// Package mcp implements open-chat's built-in lightweight MCP Server exposing
// cross-machine discovery and task delegation tools to local ACP Agents
// (Claude Code, Codex, OpenCode, etc.).
package mcp

import (
	"bufio"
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
	"strings"
	"sync"
	"time"
)

// MeshBackend decouples the MCP server from internal/host to avoid import cycles.
type MeshBackend interface {
	MeshOnlineNodes() any
	MeshDelegateTask(ctx context.Context, in DelegateTaskInput) (TaskStatusResult, error)
	MeshGetTaskStatus(ctx context.Context, nodeID, taskID string) (TaskStatusResult, error)
	MeshCancelTask(ctx context.Context, nodeID, taskID string) error
}

// Server serves MCP JSON-RPC 2.0 over local HTTP (/mcp) and/or stdio.
type Server struct {
	backend MeshBackend
	token   string

	mu       sync.Mutex
	srv      *http.Server
	endpoint string
}

// NewServer creates a built-in MCP server backed by the host's mesh client.
func NewServer(backend MeshBackend) *Server {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return &Server{
		backend: backend,
		token:   hex.EncodeToString(b),
	}
}

// StartHTTP starts a loopback-only HTTP JSON-RPC MCP endpoint on an ephemeral port.
func (s *Server) StartHTTP() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.endpoint != "" {
		return s.endpoint, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp", s.handleHTTP)
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	s.srv = srv
	s.endpoint = "http://" + ln.Addr().String() + "/mcp"
	go func() {
		_ = srv.Serve(ln)
	}()
	return s.endpoint, nil
}

// Endpoint returns the running local HTTP MCP URL, or "" if not started.
func (s *Server) Endpoint() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.endpoint
}

// Token returns the per-process Bearer token protecting the local HTTP MCP endpoint.
func (s *Server) Token() string {
	return s.token
}

// Close shuts down the local HTTP MCP server.
func (s *Server) Close() {
	s.mu.Lock()
	srv := s.srv
	s.srv = nil
	s.endpoint = ""
	s.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
}

// ServeStdio serves line-delimited JSON-RPC 2.0 MCP requests over r/w.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(w)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		resp, notify := s.HandleRaw(ctx, []byte(line))
		if notify {
			continue
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (s *Server) handleHTTP(w http.ResponseWriter, r *http.Request) {
	auth := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if subtle.ConstantTimeCompare([]byte(auth), []byte(s.token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	resp, notify := s.HandleRaw(r.Context(), body)
	if notify {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

// HandleRaw processes a single MCP JSON-RPC 2.0 message.
// Returns (response, isNotification).
func (s *Server) HandleRaw(ctx context.Context, raw []byte) (rpcResponse, bool) {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
		}, false
	}
	if req.ID == nil && strings.HasPrefix(req.Method, "notifications/") {
		return rpcResponse{}, true
	}

	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities": map[string]any{
					"tools": map[string]any{"listChanged": false},
				},
				"serverInfo": map[string]any{
					"name":    "open-chat-mesh",
					"version": "1.0.0",
				},
			},
		}, false

	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}, false

	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": toolDefinitions()},
		}, false

	case "tools/call":
		res, err := s.callTool(ctx, req.Params)
		if err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"isError": true,
					"content": []map[string]any{{"type": "text", "text": err.Error()}},
				},
			}, false
		}
		textBytes, _ := json.MarshalIndent(res, "", "  ")
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"isError": false,
				"content": []map[string]any{{"type": "text", "text": string(textBytes)}},
			},
		}, false

	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}, false
	}
}

func (s *Server) callTool(ctx context.Context, rawParams json.RawMessage) (any, error) {
	if s.backend == nil {
		return nil, errors.New("mesh backend is not initialized")
	}
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return nil, fmt.Errorf("invalid tools/call params: %w", err)
	}

	switch params.Name {
	case "mesh_list_nodes":
		nodes := s.backend.MeshOnlineNodes()
		return map[string]any{"nodes": nodes}, nil

	case "mesh_delegate_task":
		var args DelegateTaskInput
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return nil, fmt.Errorf("invalid mesh_delegate_task arguments: %w", err)
		}
		if strings.TrimSpace(args.NodeID) == "" {
			return nil, errors.New("nodeId is required")
		}
		if strings.TrimSpace(args.Cwd) == "" {
			return nil, errors.New("cwd is required")
		}
		if strings.TrimSpace(args.Prompt) == "" {
			return nil, errors.New("prompt is required")
		}
		return s.backend.MeshDelegateTask(ctx, args)

	case "mesh_get_task_status":
		var args struct {
			NodeID string `json:"nodeId"`
			TaskID string `json:"taskId"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return nil, fmt.Errorf("invalid mesh_get_task_status arguments: %w", err)
		}
		if strings.TrimSpace(args.NodeID) == "" || strings.TrimSpace(args.TaskID) == "" {
			return nil, errors.New("nodeId and taskId are required")
		}
		return s.backend.MeshGetTaskStatus(ctx, args.NodeID, args.TaskID)

	case "mesh_cancel_task":
		var args struct {
			NodeID string `json:"nodeId"`
			TaskID string `json:"taskId"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return nil, fmt.Errorf("invalid mesh_cancel_task arguments: %w", err)
		}
		if strings.TrimSpace(args.NodeID) == "" || strings.TrimSpace(args.TaskID) == "" {
			return nil, errors.New("nodeId and taskId are required")
		}
		if err := s.backend.MeshCancelTask(ctx, args.NodeID, args.TaskID); err != nil {
			return nil, err
		}
		return map[string]any{"cancelled": true, "nodeId": args.NodeID, "taskId": args.TaskID}, nil

	default:
		return nil, fmt.Errorf("unknown tool: %s", params.Name)
	}
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "mesh_list_nodes",
			"description": "返回当前集群所有在线 open-chat 节点及其 tags、os、可用 ACP agents 与 allowedWorkspaces 白名单，用于判断哪台机器最适合接手任务。",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"name":        "mesh_delegate_task",
			"description": "向目标节点发起一次独立的 ACP 任务会话（自动透传 traceId、hop+1 与 visitedNodes 防回环）。默认等待完成并返回摘要与输出，长任务可设置 async=true 立即返回 taskId。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"nodeId", "cwd", "prompt"},
				"properties": map[string]any{
					"nodeId":     map[string]any{"type": "string", "description": "目标节点 ID（可先通过 mesh_list_nodes 获取）"},
					"cwd":        map[string]any{"type": "string", "description": "目标机器上的工作目录（必须在目标节点的 allowedWorkspaces 白名单内）"},
					"prompt":     map[string]any{"type": "string", "description": "要委派给目标节点 AI Agent 执行的完整任务指令"},
					"agent":      map[string]any{"type": "string", "description": "可选：指定目标节点上的 ACP Agent ID（如 claude-code、codex），默认使用目标节点默认 Agent"},
					"timeoutSec": map[string]any{"type": "integer", "description": "可选：同步等待超时秒数，默认 600 秒"},
					"async":      map[string]any{"type": "boolean", "description": "可选：为 true 时立即返回 taskId，可通过 mesh_get_task_status 轮询进度"},
				},
			},
		},
		{
			"name":        "mesh_get_task_status",
			"description": "查询异步跨机任务的实时进度、已收集输出与错误状态。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"nodeId", "taskId"},
				"properties": map[string]any{
					"nodeId": map[string]any{"type": "string", "description": "目标节点 ID"},
					"taskId": map[string]any{"type": "string", "description": "mesh_delegate_task 返回的任务 ID"},
				},
			},
		},
		{
			"name":        "mesh_cancel_task",
			"description": "中止目标节点上正在运行的跨机任务，并沿 traceId 向所有下游节点级联传播取消。",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"nodeId", "taskId"},
				"properties": map[string]any{
					"nodeId": map[string]any{"type": "string", "description": "目标节点 ID"},
					"taskId": map[string]any{"type": "string", "description": "要取消的任务 ID"},
				},
			},
		},
	}
}
