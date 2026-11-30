package mesh

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateWorkspace(t *testing.T) {
	base := t.TempDir()
	allowedDir := filepath.Join(base, "projects")
	subDir := filepath.Join(allowedDir, "app")
	outsideDir := filepath.Join(base, "secret")

	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := ValidateWorkspace(subDir, []string{allowedDir}); err != nil {
		t.Fatalf("expected subdirectory to be allowed, got: %v", err)
	}
	if err := ValidateWorkspace(outsideDir, []string{allowedDir}); err == nil {
		t.Fatalf("expected outside directory to be rejected")
	}
	if err := ValidateWorkspace(filepath.Join(allowedDir, "..", "secret"), []string{allowedDir}); err == nil {
		t.Fatalf("expected path traversal to be rejected")
	}
	if err := ValidateWorkspace(subDir, nil); err == nil {
		t.Fatalf("expected empty allowedWorkspaces to reject")
	}

	// Symlink escape test
	linkPath := filepath.Join(allowedDir, "escape")
	if err := os.Symlink(outsideDir, linkPath); err == nil {
		if err := ValidateWorkspace(linkPath, []string{allowedDir}); err == nil {
			t.Fatalf("expected symlink escape to be rejected")
		}
	}
}

func TestCheckHopAndLoop(t *testing.T) {
	// A -> B (hop 1 <= 2): allowed
	if code, err := CheckHopAndLoop("node-b", 1, 2, []string{"node-a"}); err != nil || code != "" {
		t.Fatalf("expected hop 1 to pass, got %s %v", code, err)
	}
	// A -> B -> C (hop 2 <= 2): allowed
	if code, err := CheckHopAndLoop("node-c", 2, 2, []string{"node-a", "node-b"}); err != nil || code != "" {
		t.Fatalf("expected hop 2 to pass, got %s %v", code, err)
	}
	// A -> B -> C -> D (hop 3 > 2): ERR_MAX_HOPS_EXCEEDED
	if code, err := CheckHopAndLoop("node-d", 3, 2, []string{"node-a", "node-b", "node-c"}); err == nil || code != ErrMaxHopsExceeded {
		t.Fatalf("expected ERR_MAX_HOPS_EXCEEDED, got %s %v", code, err)
	}
	// A -> B -> A: ERR_LOOP_DETECTED
	if code, err := CheckHopAndLoop("node-a", 2, 2, []string{"node-a", "node-b"}); err == nil || code != ErrLoopDetected {
		t.Fatalf("expected ERR_LOOP_DETECTED, got %s %v", code, err)
	}
}

func TestEvaluatePermissionPolicy(t *testing.T) {
	if got := EvaluatePermissionPolicy(PolicyAutoApprove, "bash", "execute", nil); got != DecisionAllow {
		t.Fatalf("auto_approve should allow, got %s", got)
	}
	if got := EvaluatePermissionPolicy(PolicyReadOnly, "read_file", "read", nil); got != DecisionAllow {
		t.Fatalf("read_only should allow read, got %s", got)
	}
	if got := EvaluatePermissionPolicy(PolicyReadOnly, "rm -rf", "execute", nil); got != DecisionDeny {
		t.Fatalf("read_only should deny execute, got %s", got)
	}
	if got := EvaluatePermissionPolicy(PolicyAllowlist, "git status", "execute", []string{"git status"}); got != DecisionAllow {
		t.Fatalf("allowlist should allow matching command, got %s", got)
	}
	if got := EvaluatePermissionPolicy(PolicyAllowlist, "rm -rf /", "execute", []string{"git status"}); got != DecisionDelegate {
		t.Fatalf("allowlist should delegate non-matching command, got %s", got)
	}
	if got := EvaluatePermissionPolicy(PolicyDelegateToCaller, "bash", "execute", nil); got != DecisionDelegate {
		t.Fatalf("delegate_to_caller should delegate, got %s", got)
	}
}
