package mcp

import (
	"context"
	"encoding/json"
	"testing"
)

type fakeBackend struct {
	nodes    []map[string]any
	lastTask DelegateTaskInput
}

func (f *fakeBackend) MeshOnlineNodes() any { return f.nodes }
func (f *fakeBackend) MeshDelegateTask(_ context.Context, in DelegateTaskInput) (TaskStatusResult, error) {
	f.lastTask = in
	return TaskStatusResult{
		TaskID: "task-123",
		NodeID: in.NodeID,
		Status: "completed",
		Output: "regression tests passed",
	}, nil
}
func (f *fakeBackend) MeshGetTaskStatus(_ context.Context, nodeID, taskID string) (TaskStatusResult, error) {
	return TaskStatusResult{TaskID: taskID, NodeID: nodeID, Status: "running"}, nil
}
func (f *fakeBackend) MeshCancelTask(_ context.Context, _, _ string) error { return nil }

func TestMCPServer_ToolsListAndCall(t *testing.T) {
	backend := &fakeBackend{
		nodes: []map[string]any{
			{"nodeId": "win-gpu-01", "nodeName": "Windows GPU", "os": "windows", "status": "online"},
		},
	}
	srv := NewServer(backend)

	listResp, notify := srv.HandleRaw(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if notify || listResp.Error != nil {
		t.Fatalf("unexpected tools/list response: %+v", listResp)
	}
	raw, _ := json.Marshal(listResp.Result)
	var parsed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Tools) != 4 {
		t.Fatalf("expected 4 tools, got %d", len(parsed.Tools))
	}

	callReq := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mesh_delegate_task","arguments":{"nodeId":"win-gpu-01","cwd":"D:/projects/app","prompt":"run tests"}}}`
	callResp, _ := srv.HandleRaw(context.Background(), []byte(callReq))
	if callResp.Error != nil {
		t.Fatalf("unexpected tools/call error: %+v", callResp.Error)
	}
	if backend.lastTask.NodeID != "win-gpu-01" || backend.lastTask.Cwd != "D:/projects/app" {
		t.Fatalf("unexpected delegated task: %+v", backend.lastTask)
	}
}
