package plugins

import (
	"github.com/antdv-next/x-chat/internal/plugin"
	workspacenotes "github.com/antdv-next/x-chat/plugins/workspace-notes"
)

// Builtin returns all source-level Go plugins compiled into open-chat.
// New built-in plugins only need to be added here without touching upstream host code.
func Builtin() []plugin.Plugin {
	return []plugin.Plugin{
		workspacenotes.New(),
	}
}
