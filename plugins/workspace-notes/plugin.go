package workspacenotes

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/antdv-next/x-chat/internal/plugin"
)

//go:embed plugin.json
var manifestJSON []byte

// Note is one persisted workspace note item.
type Note struct {
	ID        string `json:"id"`
	Cwd       string `json:"cwd"`
	Text      string `json:"text"`
	Pinned    bool   `json:"pinned"`
	Done      bool   `json:"done"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

// Plugin implements the built-in Workspace Notes full-stack pilot plugin.
type Plugin struct {
	plugin.BasePlugin
	manifest plugin.Manifest
	ctx      plugin.HostContext

	mu    sync.Mutex
	notes []Note
	seq   int64
}

// New constructs a Workspace Notes plugin instance from its embedded plugin.json.
func New() *Plugin {
	var m plugin.Manifest
	if err := json.Unmarshal(manifestJSON, &m); err != nil {
		panic("workspace-notes: invalid embedded plugin.json: " + err.Error())
	}
	return &Plugin{manifest: m}
}

func (p *Plugin) Manifest() plugin.Manifest { return p.manifest }

func (p *Plugin) Init(ctx plugin.HostContext) error {
	p.ctx = ctx
	p.loadNotes()

	if err := ctx.RegisterRPC("list", p.rpcList); err != nil {
		return err
	}
	if err := ctx.RegisterRPC("add", p.rpcAdd); err != nil {
		return err
	}
	if err := ctx.RegisterRPC("toggle", p.rpcToggle); err != nil {
		return err
	}
	if err := ctx.RegisterRPC("delete", p.rpcDelete); err != nil {
		return err
	}
	if err := ctx.RegisterRPC("clearDone", p.rpcClearDone); err != nil {
		return err
	}
	return ctx.OnHook(plugin.HookTurnBeforeSend, p.onTurnBeforeSend)
}

func (p *Plugin) notesPath() string {
	return filepath.Join(p.ctx.DataDir(), "notes.json")
}

func (p *Plugin) loadNotes() {
	b, err := os.ReadFile(p.notesPath())
	if err != nil {
		return
	}
	var loaded []Note
	if err := json.Unmarshal(b, &loaded); err == nil {
		p.mu.Lock()
		p.notes = loaded
		p.mu.Unlock()
	}
}

func (p *Plugin) saveNotesLocked() error {
	data, err := json.MarshalIndent(p.notes, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := p.notesPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".notes-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, path)
}

func (p *Plugin) emitChanged(cwd string) {
	p.ctx.Emit("notes_changed", map[string]any{"cwd": cwd})
}

func normalizeCwd(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	return filepath.Clean(raw)
}

func (p *Plugin) rpcList(_ context.Context, raw json.RawMessage) (any, error) {
	var in struct {
		Cwd string `json:"cwd"`
		All bool   `json:"all"`
	}
	_ = json.Unmarshal(raw, &in)
	wantCwd := normalizeCwd(in.Cwd)

	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Note, 0, len(p.notes))
	for _, n := range p.notes {
		if !in.All && wantCwd != "" && normalizeCwd(n.Cwd) != wantCwd {
			continue
		}
		out = append(out, n)
	}
	slices.SortFunc(out, func(a, b Note) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		if a.Done != b.Done {
			if !a.Done {
				return -1
			}
			return 1
		}
		if a.UpdatedAt > b.UpdatedAt {
			return -1
		}
		if a.UpdatedAt < b.UpdatedAt {
			return 1
		}
		return 0
	})
	return out, nil
}

func (p *Plugin) rpcAdd(_ context.Context, raw json.RawMessage) (any, error) {
	var in struct {
		Cwd            string `json:"cwd"`
		Text           string `json:"text"`
		Pinned         bool   `json:"pinned"`
		ConversationID string `json:"conversationId"`
		EmitCard       bool   `json:"emitCard"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return nil, errors.New("便签内容不能为空")
	}
	cwd := normalizeCwd(in.Cwd)
	nowMs := time.Now().UnixMilli()

	p.mu.Lock()
	p.seq++
	note := Note{
		ID:        fmt.Sprintf("note-%d-%d", nowMs, p.seq),
		Cwd:       cwd,
		Text:      text,
		Pinned:    in.Pinned,
		Done:      false,
		CreatedAt: nowMs,
		UpdatedAt: nowMs,
	}
	p.notes = append([]Note{note}, p.notes...)
	if err := p.saveNotesLocked(); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	p.mu.Unlock()

	p.emitChanged(cwd)
	if in.EmitCard && strings.TrimSpace(in.ConversationID) != "" {
		_ = p.ctx.AppendConversationCard(in.ConversationID, plugin.CardPayload{
			ID:       note.ID,
			CardType: "note_saved",
			Title:    "已保存到工作区便签",
			Data: map[string]any{
				"noteId": note.ID,
				"cwd":    cwd,
				"text":   note.Text,
				"pinned": note.Pinned,
			},
		})
	}
	return note, nil
}

func (p *Plugin) rpcToggle(_ context.Context, raw json.RawMessage) (any, error) {
	var in struct {
		ID     string `json:"id"`
		Field  string `json:"field"` // done | pinned
		Value  *bool  `json:"value"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	p.mu.Lock()
	var updated *Note
	var cwd string
	for i := range p.notes {
		if p.notes[i].ID != in.ID {
			continue
		}
		switch in.Field {
		case "pinned":
			if in.Value != nil {
				p.notes[i].Pinned = *in.Value
			} else {
				p.notes[i].Pinned = !p.notes[i].Pinned
			}
		default:
			if in.Value != nil {
				p.notes[i].Done = *in.Value
			} else {
				p.notes[i].Done = !p.notes[i].Done
			}
		}
		p.notes[i].UpdatedAt = time.Now().UnixMilli()
		cp := p.notes[i]
		updated = &cp
		cwd = cp.Cwd
		break
	}
	if updated == nil {
		p.mu.Unlock()
		return nil, errors.New("便签不存在")
	}
	if err := p.saveNotesLocked(); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	p.mu.Unlock()

	p.emitChanged(cwd)
	return updated, nil
}

func (p *Plugin) rpcDelete(_ context.Context, raw json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	p.mu.Lock()
	cwd := ""
	removed := false
	next := make([]Note, 0, len(p.notes))
	for _, n := range p.notes {
		if n.ID == in.ID {
			removed = true
			cwd = n.Cwd
			continue
		}
		next = append(next, n)
	}
	if !removed {
		p.mu.Unlock()
		return map[string]any{"removed": false}, nil
	}
	p.notes = next
	if err := p.saveNotesLocked(); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	p.mu.Unlock()

	p.emitChanged(cwd)
	return map[string]any{"removed": true}, nil
}

func (p *Plugin) rpcClearDone(_ context.Context, raw json.RawMessage) (any, error) {
	var in struct {
		Cwd string `json:"cwd"`
	}
	_ = json.Unmarshal(raw, &in)
	wantCwd := normalizeCwd(in.Cwd)

	p.mu.Lock()
	removed := 0
	next := make([]Note, 0, len(p.notes))
	for _, n := range p.notes {
		if n.Done && (wantCwd == "" || normalizeCwd(n.Cwd) == wantCwd) {
			removed++
			continue
		}
		next = append(next, n)
	}
	p.notes = next
	if removed > 0 {
		if err := p.saveNotesLocked(); err != nil {
			p.mu.Unlock()
			return nil, err
		}
	}
	p.mu.Unlock()

	if removed > 0 {
		p.emitChanged(wantCwd)
	}
	return map[string]any{"removed": removed}, nil
}

func (p *Plugin) onTurnBeforeSend(_ context.Context, ev *plugin.HookEvent) error {
	cfg := p.ctx.Config()
	inject, _ := cfg["injectPinnedIntoPrompt"].(bool)
	if !inject {
		return nil
	}
	cwd := normalizeCwd(ev.Cwd)
	p.mu.Lock()
	var pinned []string
	for _, n := range p.notes {
		if !n.Pinned || n.Done {
			continue
		}
		if cwd != "" && normalizeCwd(n.Cwd) != cwd {
			continue
		}
		pinned = append(pinned, "- "+n.Text)
	}
	p.mu.Unlock()
	if len(pinned) == 0 {
		return nil
	}
	ev.ExtraBlocks = append(ev.ExtraBlocks, plugin.PromptBlock{
		Type: "text",
		Text: "[Workspace Notes - Pinned]\n" + strings.Join(pinned, "\n"),
	})
	return nil
}
