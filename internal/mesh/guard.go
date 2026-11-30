package mesh

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ValidateWorkspace enforces that cwd resolves (after filepath.Clean and
// filepath.EvalSymlinks) inside at least one configured allowedWorkspaces root.
func ValidateWorkspace(cwd string, allowedWorkspaces []string) error {
	if len(allowedWorkspaces) == 0 {
		return fmt.Errorf("%s: 节点未配置 allowedWorkspaces 白名单，拒绝远程工作目录访问", ErrWorkspaceDenied)
	}
	target := strings.TrimSpace(cwd)
	if target == "" {
		return fmt.Errorf("%s: 工作目录不能为空", ErrWorkspaceDenied)
	}
	resolvedTarget, err := canonicalPath(target)
	if err != nil {
		return fmt.Errorf("%s: 无法解析工作目录 %q: %v", ErrWorkspaceDenied, cwd, err)
	}

	for _, rawRoot := range allowedWorkspaces {
		root := strings.TrimSpace(rawRoot)
		if root == "" {
			continue
		}
		resolvedRoot, err := canonicalPath(root)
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
	return fmt.Errorf("%s: 目录 %q 不在节点 allowedWorkspaces 白名单内", ErrWorkspaceDenied, cwd)
}

func canonicalPath(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	cleaned := filepath.Clean(p)
	abs, err := filepath.Abs(cleaned)
	if err != nil {
		return "", err
	}
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(eval), nil
	}
	// If the leaf does not exist yet, resolve its existing ancestor directory.
	parent := filepath.Dir(abs)
	if parent != abs {
		if evalParent, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(evalParent, filepath.Base(abs)), nil
		}
	}
	return abs, nil
}

// CheckHopAndLoop validates hop count and visitedNodes to prevent infinite cross-machine delegation loops.
func CheckHopAndLoop(targetNodeID string, nextHop, maxHops int, visitedNodes []string) (string, error) {
	if maxHops <= 0 {
		maxHops = 2
	}
	if nextHop > maxHops {
		return ErrMaxHopsExceeded, fmt.Errorf("%s: 跨机委派跳数 %d 超过上限 %d", ErrMaxHopsExceeded, nextHop, maxHops)
	}
	for _, node := range visitedNodes {
		if node == targetNodeID {
			return ErrLoopDetected, fmt.Errorf("%s: 目标节点 %q 已在调用链 visitedNodes 中，拒绝回环委派", ErrLoopDetected, targetNodeID)
		}
	}
	return "", nil
}

// PermissionDecision is the outcome of evaluating a node's remotePermissionPolicy.
type PermissionDecision string

const (
	DecisionAllow    PermissionDecision = "allow"
	DecisionDeny     PermissionDecision = "deny"
	DecisionDelegate PermissionDecision = "delegate"
)

var readOnlyToolKinds = map[string]bool{
	"read":   true,
	"search": true,
	"fetch":  true,
	"think":  true,
	"list":   true,
	"grep":   true,
	"glob":   true,
}

// EvaluatePermissionPolicy determines whether an incoming remote ACP permission
// request should be auto-approved, denied, or delegated back to the caller node.
func EvaluatePermissionPolicy(policy, toolTitle, toolKind string, allowlist []string) PermissionDecision {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case PolicyAutoApprove:
		return DecisionAllow
	case PolicyReadOnly:
		kind := strings.ToLower(strings.TrimSpace(toolKind))
		if readOnlyToolKinds[kind] {
			return DecisionAllow
		}
		title := strings.ToLower(strings.TrimSpace(toolTitle))
		for k := range readOnlyToolKinds {
			if strings.HasPrefix(title, k) {
				return DecisionAllow
			}
		}
		return DecisionDeny
	case PolicyAllowlist:
		kind := strings.ToLower(strings.TrimSpace(toolKind))
		if readOnlyToolKinds[kind] {
			return DecisionAllow
		}
		title := strings.ToLower(strings.TrimSpace(toolTitle))
		for _, allowed := range allowlist {
			a := strings.ToLower(strings.TrimSpace(allowed))
			if a != "" && (kind == a || strings.Contains(title, a)) {
				return DecisionAllow
			}
		}
		return DecisionDelegate
	case PolicyDelegateToCaller, "":
		return DecisionDelegate
	default:
		return DecisionDelegate
	}
}

// ErrorCodeOf extracts a standard mesh error code from err if present.
func ErrorCodeOf(err error) string {
	if err == nil {
		return ""
	}
	var coded *CodedError
	if errors.As(err, &coded) {
		return coded.Code
	}
	msg := err.Error()
	for _, code := range []string{
		ErrMaxHopsExceeded,
		ErrLoopDetected,
		ErrWorkspaceDenied,
		ErrPermissionDenied,
		ErrNodeOffline,
		ErrUnauthorized,
		ErrTimeout,
		ErrInvalidFrame,
	} {
		if strings.Contains(msg, code) {
			return code
		}
	}
	return ErrInternal
}

// CodedError carries a structured mesh error code alongside a human-readable message.
type CodedError struct {
	Code    string
	Message string
}

func (e *CodedError) Error() string {
	if e.Code == "" {
		return e.Message
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}
