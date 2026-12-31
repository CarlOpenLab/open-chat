package workspacenotes

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/antdv-next/x-chat/internal/plugin"
)

func TestWorkspaceNotesRPCAndTurnHook(t *testing.T) {
	dir := t.TempDir()
	var cards []plugin.CardPayload

	mgr := plugin.NewManager(plugin.ManagerOptions{
		DataDir: dir,
		OnAppendCard: func(_ string, card plugin.CardPayload) error {
			cards = append(cards, card)
			return nil
		},
	})
	defer mgr.Close(context.Background())

	if err := mgr.Register(New()); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Add a pinned note with card emission.
	res, err := mgr.Call(context.Background(), "workspace-notes", "add", json.RawMessage(`{
		"cwd": "/repo/a",
		"text": "Always keep upstream diff minimal",
		"pinned": true,
		"conversationId": "conv-1",
		"emitCard": true
	}`))
	if err != nil {
		t.Fatalf("add failed: %v", err)
	}
	note, ok := res.(Note)
	if !ok || note.ID == "" || !note.Pinned {
		t.Fatalf("unexpected note: %#v", res)
	}
	if len(cards) != 1 || cards[0].CardType != "note_saved" {
		t.Fatalf("expected note_saved card, got %+v", cards)
	}

	// List filtered by cwd.
	listRes, err := mgr.Call(context.Background(), "workspace-notes", "list", json.RawMessage(`{"cwd":"/repo/a"}`))
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	notes, _ := listRes.([]Note)
	if len(notes) != 1 {
		t.Fatalf("expected 1 note, got %d", len(notes))
	}

	// Hook does not inject while injectPinnedIntoPrompt is false.
	ev := &plugin.HookEvent{Topic: plugin.HookTurnBeforeSend, Cwd: "/repo/a"}
	_ = mgr.DispatchHook(context.Background(), ev)
	if len(ev.ExtraBlocks) != 0 {
		t.Fatalf("expected no injection when config disabled")
	}

	// Enable prompt injection via config.
	if _, err := mgr.SaveConfig(context.Background(), "workspace-notes", map[string]any{
		"injectPinnedIntoPrompt": true,
	}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	ev2 := &plugin.HookEvent{Topic: plugin.HookTurnBeforeSend, Cwd: "/repo/a"}
	_ = mgr.DispatchHook(context.Background(), ev2)
	if len(ev2.ExtraBlocks) != 1 || !strings.Contains(ev2.ExtraBlocks[0].Text, "Always keep upstream diff minimal") {
		t.Fatalf("expected pinned note injected, got %+v", ev2.ExtraBlocks)
	}
}
