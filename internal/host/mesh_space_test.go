package host

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestMeshWorkspaceGuardAndAntiLoop(t *testing.T) {
	base := t.TempDir()
	allowed := filepath.Join(base, "projects")
	sub := filepath.Join(allowed, "open-chat")
	outside := filepath.Join(base, "private")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := validateMeshWorkspace(sub, []string{allowed}); err != nil {
		t.Fatalf("expected subdirectory inside allowedWorkspaces to pass: %v", err)
	}
	if err := validateMeshWorkspace(outside, []string{allowed}); err == nil {
		t.Fatalf("expected outside directory to be denied")
	}

	if code, err := checkMeshHopAndLoop("node-c", 3, 2, []string{"node-a", "node-b"}); err == nil || code != meshErrMaxHopsExceeded {
		t.Fatalf("expected ERR_MAX_HOPS_EXCEEDED, got %s %v", code, err)
	}
	if code, err := checkMeshHopAndLoop("node-a", 2, 2, []string{"node-a", "node-b"}); err == nil || code != meshErrLoopDetected {
		t.Fatalf("expected ERR_LOOP_DETECTED, got %s %v", code, err)
	}
}

func TestSpaceRemoteNodeMentionAndDispatch(t *testing.T) {
	remoteBot := Bot{ID: remoteMeshBotID("win-gpu-01"), Name: "win-gpu-01"}
	mentions := parseSpaceMentions("请 @win-gpu-01 跑一下回归测试", []Bot{remoteBot})
	if len(mentions) != 1 || mentions[0].BotID != "mesh:win-gpu-01" {
		t.Fatalf("expected remote node mention mesh:win-gpu-01, got %+v", mentions)
	}

	sp := Space{ID: "sp-1", LeaderMode: "agent", LeaderAgentID: "claude-code"}
	raw := "交给你了\n<dispatch>\n[{\"to\": \"win-gpu-01\", \"task\": \"pull latest & run pytest\"}]\n</dispatch>"
	items, diag := parseSpaceDispatches(raw, sp, []Bot{{ID: remoteMeshBotID("win-gpu-01"), Name: "Windows GPU 主机"}})
	if len(diag.invalidTargets) != 0 || len(items) != 1 || items[0].To != "mesh:win-gpu-01" {
		t.Fatalf("expected dispatch to mesh:win-gpu-01, got items=%+v diag=%+v", items, diag)
	}
}

func TestBuiltinMCPHTTPServer(t *testing.T) {
	h := &Host{}
	h.mesh = newMeshManager(h)
	endpoint, err := h.mesh.startMCPHTTP()
	if err != nil {
		t.Fatal(err)
	}
	defer h.mesh.stopMCPHTTP()

	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	req, _ := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+h.mesh.mcpToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	var out struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Result.Tools) != 4 {
		t.Fatalf("expected 4 MCP tools, got %d", len(out.Result.Tools))
	}
}
