package mcp

// DelegateTaskInput is the argument payload for mesh_delegate_task.
type DelegateTaskInput struct {
	NodeID     string `json:"nodeId"`
	Cwd        string `json:"cwd"`
	Prompt     string `json:"prompt"`
	Agent      string `json:"agent,omitempty"`
	TimeoutSec int    `json:"timeoutSec,omitempty"`
	Async      bool   `json:"async,omitempty"`
}

// TaskStatusResult describes a remote delegated ACP task's state and output.
type TaskStatusResult struct {
	TaskID     string `json:"taskId"`
	NodeID     string `json:"nodeId"`
	TraceID    string `json:"traceId,omitempty"`
	Status     string `json:"status"`
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
	ErrorCode  string `json:"errorCode,omitempty"`
	ToolCalls  int    `json:"toolCalls,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}
