package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	spaceKeyPrefix   = "space:"
	spaceLeaderBotID = "__leader__"
	maxSpaceHops     = 6
)

func effectiveLeaderMode(sp Space) string {
	if sp.LeaderMode == "agent" {
		return "agent"
	}
	if sp.LeaderMode == "bot" {
		return "bot"
	}
	if strings.TrimSpace(sp.LeaderAgentID) != "" {
		return "agent"
	}
	return "bot"
}

func spaceLeaderTargetID(sp Space) string {
	if effectiveLeaderMode(sp) == "agent" {
		return spaceLeaderBotID
	}
	if sp.LeadBotID != "" {
		return sp.LeadBotID
	}
	if len(sp.MemberBotIDs) > 0 {
		return sp.MemberBotIDs[0]
	}
	return ""
}

func (h *Host) spaceLeaderDisplayName(sp Space) string {
	if effectiveLeaderMode(sp) == "agent" {
		if n := strings.TrimSpace(sp.LeaderName); n != "" {
			return n
		}
		return "Leader"
	}
	return h.botDisplayName(sp.LeadBotID)
}

func (h *Host) resolveSpaceActor(sp Space, actorID string) (bot Bot, isLead bool, isDedicatedLeader bool, ok bool) {
	if actorID == spaceLeaderBotID && effectiveLeaderMode(sp) == "agent" {
		name := strings.TrimSpace(sp.LeaderName)
		if name == "" {
			name = "Leader"
		}
		return Bot{
			ID:            spaceLeaderBotID,
			Name:          name,
			Description:   "协作空间超级管理员 Bot（Leader），负责任务拆解、调度成员与维护空间记忆",
			Avatar:        sp.LeaderAvatar,
			AgentID:       sp.LeaderAgentID,
			ModelConfigID: sp.LeaderModelConfigID,
			ModelValue:    sp.LeaderModelValue,
			Enabled:       true,
		}, true, true, true
	}
	b, found := h.botByID(actorID)
	if !found {
		return Bot{}, false, false, false
	}
	return b, effectiveLeaderMode(sp) == "bot" && actorID == sp.LeadBotID, false, true
}

// spaceStore manages spaces_index.json and per-space transcript.json / state.json
// with atomic writes and 400ms coalescing.
type spaceStore struct {
	dir string

	mu     sync.Mutex
	spaces map[string]*Space
	events map[string][]Event
	seqs   map[string]int64
	states map[string]map[string]SpaceMemberState
	dirty  map[string]bool // "\x00index", "ev:<id>", "st:<id>"
	gone   map[string]bool
	timer  *time.Timer
}

func openSpaceStore(dir string) (*spaceStore, error) {
	if err := os.MkdirAll(filepath.Join(dir, "spaces"), 0o755); err != nil {
		return nil, err
	}
	s := &spaceStore{
		dir:    dir,
		spaces: map[string]*Space{},
		events: map[string][]Event{},
		seqs:   map[string]int64{},
		states: map[string]map[string]SpaceMemberState{},
		dirty:  map[string]bool{},
		gone:   map[string]bool{},
	}
	b, err := os.ReadFile(filepath.Join(dir, "spaces_index.json"))
	if err == nil {
		var list []*Space
		if json.Unmarshal(b, &list) == nil {
			for _, sp := range list {
				if sp != nil && sp.ID != "" {
					sp.Dir = filepath.Join(dir, "spaces", sp.ID)
					sp.Status = "idle"
					sp.RunningBotIDs = nil
					sp.Pending = 0
					if sp.MemberBotIDs == nil {
						sp.MemberBotIDs = []string{}
					}
					s.spaces[sp.ID] = sp
				}
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return s, nil
}

func (s *spaceStore) spaceDir(id string) string {
	return filepath.Join(s.dir, "spaces", id)
}

func (s *spaceStore) transcriptPath(id string) string {
	return filepath.Join(s.spaceDir(id), "transcript.json")
}

func (s *spaceStore) statePath(id string) string {
	return filepath.Join(s.spaceDir(id), "state.json")
}

func (s *spaceStore) list() []Space {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Space, 0, len(s.spaces))
	for _, sp := range s.spaces {
		cp := cloneSpace(*sp)
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

func (s *spaceStore) get(id string) (Space, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, ok := s.spaces[id]
	if !ok {
		return Space{}, false
	}
	return cloneSpace(*sp), true
}

func (s *spaceStore) create(sp Space) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := cloneSpace(sp)
	s.spaces[sp.ID] = &cp
	s.events[sp.ID] = []Event{}
	s.seqs[sp.ID] = 0
	s.states[sp.ID] = map[string]SpaceMemberState{}
	s.dirty["\x00index"] = true
	s.dirty["ev:"+sp.ID] = true
	s.dirty["st:"+sp.ID] = true
	s.schedule()
}

func (s *spaceStore) update(id string, fn func(sp *Space)) (Space, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, ok := s.spaces[id]
	if !ok {
		return Space{}, false
	}
	fn(sp)
	s.dirty["\x00index"] = true
	s.schedule()
	return cloneSpace(*sp), true
}

func (s *spaceStore) remove(id string) {
	s.mu.Lock()
	delete(s.spaces, id)
	delete(s.events, id)
	delete(s.seqs, id)
	delete(s.states, id)
	delete(s.dirty, "ev:"+id)
	delete(s.dirty, "st:"+id)
	s.gone[id] = true
	s.dirty["\x00index"] = true
	s.schedule()
	s.mu.Unlock()
	_ = os.RemoveAll(s.spaceDir(id))
}

func (s *spaceStore) loadEventsLocked(id string) []Event {
	if ev, ok := s.events[id]; ok {
		return ev
	}
	var ev []Event
	if b, err := os.ReadFile(s.transcriptPath(id)); err == nil {
		_ = json.Unmarshal(b, &ev)
	}
	if ev == nil {
		ev = []Event{}
	}
	var maxSeq int64
	for _, e := range ev {
		if v := eventSeq(e); v > maxSeq {
			maxSeq = v
		}
	}
	if maxSeq == 0 && len(ev) > 0 {
		maxSeq = int64(len(ev))
	}
	s.events[id] = ev
	s.seqs[id] = maxSeq
	return ev
}

func (s *spaceStore) transcript(id string) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Event(nil), s.loadEventsLocked(id)...)
}

func (s *spaceStore) latestSeq(id string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadEventsLocked(id)
	return s.seqs[id]
}

func (s *spaceStore) append(id string, events ...Event) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.spaces[id]; !ok {
		return nil
	}
	ev := s.loadEventsLocked(id)
	stamped := make([]Event, 0, len(events))
	for _, e := range events {
		cp := cloneEvent(e)
		s.seqs[id]++
		cp["seq"] = s.seqs[id]
		ev = compactSpaceEvent(ev, cp)
		stamped = append(stamped, cp)
	}
	s.events[id] = ev
	s.dirty["ev:"+id] = true
	s.schedule()
	return stamped
}

func (s *spaceStore) loadStatesLocked(id string) map[string]SpaceMemberState {
	if st, ok := s.states[id]; ok {
		return st
	}
	st := map[string]SpaceMemberState{}
	if b, err := os.ReadFile(s.statePath(id)); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	if st == nil {
		st = map[string]SpaceMemberState{}
	}
	s.states[id] = st
	return st
}

func (s *spaceStore) memberState(spaceID, botID string) SpaceMemberState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadStatesLocked(spaceID)
	if ms, ok := st[botID]; ok {
		return ms
	}
	return SpaceMemberState{BotID: botID}
}

func (s *spaceStore) setMemberState(spaceID, botID string, fn func(*SpaceMemberState)) SpaceMemberState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadStatesLocked(spaceID)
	ms, ok := st[botID]
	if !ok {
		ms = SpaceMemberState{BotID: botID}
	}
	fn(&ms)
	ms.BotID = botID
	st[botID] = ms
	s.dirty["st:"+spaceID] = true
	s.schedule()
	return ms
}

func (s *spaceStore) schedule() {
	if s.timer != nil {
		return
	}
	s.timer = time.AfterFunc(400*time.Millisecond, s.flush)
}

func (s *spaceStore) flush() {
	s.mu.Lock()
	s.timer = nil
	jobs := map[string][]byte{}
	for key := range s.dirty {
		if key == "\x00index" {
			list := make([]*Space, 0, len(s.spaces))
			for _, sp := range s.spaces {
				cp := cloneSpace(*sp)
				cp.Status = "idle"
				cp.RunningBotIDs = nil
				cp.Pending = 0
				list = append(list, &cp)
			}
			sort.Slice(list, func(i, j int) bool { return list[i].UpdatedAt > list[j].UpdatedAt })
			b, _ := json.MarshalIndent(list, "", "  ")
			jobs[filepath.Join(s.dir, "spaces_index.json")] = b
			continue
		}
		if strings.HasPrefix(key, "ev:") {
			id := strings.TrimPrefix(key, "ev:")
			if ev, ok := s.events[id]; ok {
				b, _ := json.Marshal(ev)
				jobs[s.transcriptPath(id)] = b
			}
			continue
		}
		if strings.HasPrefix(key, "st:") {
			id := strings.TrimPrefix(key, "st:")
			if st, ok := s.states[id]; ok {
				b, _ := json.MarshalIndent(st, "", "  ")
				jobs[s.statePath(id)] = b
			}
		}
	}
	s.dirty = map[string]bool{}
	s.mu.Unlock()
	for path, b := range jobs {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		_ = writeAtomic(path, b)
	}
}

func cloneSpace(sp Space) Space {
	cp := sp
	if sp.MemberBotIDs != nil {
		cp.MemberBotIDs = append([]string(nil), sp.MemberBotIDs...)
	} else {
		cp.MemberBotIDs = []string{}
	}
	if sp.RunningBotIDs != nil {
		cp.RunningBotIDs = append([]string(nil), sp.RunningBotIDs...)
	}
	if sp.AutoAllow != nil {
		v := *sp.AutoAllow
		cp.AutoAllow = &v
	}
	return cp
}

func eventSeq(e Event) int64 {
	switch v := e["seq"].(type) {
	case int64:
		return v
	case float64:
		return int64(v)
	case int:
		return int64(v)
	default:
		return 0
	}
}

// compactSpaceEvent folds streaming noise within the same runId so concurrent
// bots never interleave or overwrite each other's deltas or tool calls.
func compactSpaceEvent(ev []Event, e Event) []Event {
	t, _ := e["type"].(string)
	runID, _ := e["runId"].(string)
	switch t {
	case "mode_update", "commands_update", "config_update", "raw", "usage":
		return ev
	case "message_delta", "thought_delta":
		// Merge with the last event ONLY if it has the same type and runId.
		if n := len(ev); n > 0 {
			last := ev[n-1]
			lastRun, _ := last["runId"].(string)
			if last["type"] == t && lastRun == runID {
				a, _ := last["text"].(string)
				b, _ := e["text"].(string)
				merged := cloneEvent(last)
				merged["text"] = a + b
				merged["seq"] = e["seq"]
				ev[n-1] = merged
				return ev
			}
		}
	case "tool_call_update", "tool_call":
		call, _ := e["toolCall"].(map[string]any)
		id, _ := call["toolCallId"].(string)
		for i := len(ev) - 1; i >= 0; i-- {
			if ev[i]["type"] == "bot_run_start" && ev[i]["runId"] == runID {
				break
			}
			if ev[i]["type"] != "tool_call" {
				continue
			}
			if r, _ := ev[i]["runId"].(string); r != runID {
				continue
			}
			prev, _ := ev[i]["toolCall"].(map[string]any)
			if prev["toolCallId"] != id {
				continue
			}
			merged := map[string]any{}
			for k, v := range prev {
				merged[k] = v
			}
			for k, v := range call {
				merged[k] = v
			}
			next := cloneEvent(ev[i])
			next["toolCall"] = merged
			next["seq"] = e["seq"]
			ev[i] = next
			return ev
		}
		if t == "tool_call_update" {
			next := cloneEvent(e)
			next["type"] = "tool_call"
			return append(ev, next)
		}
	case "plan":
		for i := len(ev) - 1; i >= 0; i-- {
			if ev[i]["type"] == "bot_run_start" && ev[i]["runId"] == runID {
				break
			}
			if ev[i]["type"] == "plan" && ev[i]["runId"] == runID {
				ev[i] = e
				return ev
			}
		}
	case "permission_resolved":
		for i := len(ev) - 1; i >= 0; i-- {
			if ev[i]["type"] == "permission_request" && ev[i]["requestId"] == e["requestId"] {
				next := cloneEvent(ev[i])
				next["resolved"] = map[string]any{"optionId": e["optionId"], "auto": e["auto"]}
				ev[i] = next
				return ev
			}
		}
		return ev
	}
	return append(ev, e)
}

// ------------------------------------------------------------ runtime state

type spaceMemberSession struct {
	botID        string
	status       string // idle | connecting | ready | running | error
	errMsg       string
	acpSessionID string
	connecting   chan struct{}
	connectErr   error
	pending      map[string]bool
	activeRun    *spaceRun
}

type spaceRun struct {
	runID        string
	botID        string
	botName      string
	isLead       bool
	source       string // mention | lead | dispatch | callback | summarize
	task         string
	hop          int
	batchID      string
	dispatchedBy string
	startedAt    int64
	textBuf      strings.Builder
	cancelGen    int
}

type spaceDispatchResult struct {
	botID   string
	botName string
	task    string
	output  string
	errMsg  string
	done    bool
}

type spaceDispatchBatch struct {
	id        string
	spaceID   string
	hop       int
	cancelGen int
	results   map[string]*spaceDispatchResult // keyed by worker runID
	order     []string
}

type spaceRuntime struct {
	sessions  map[string]*spaceMemberSession // botID -> session
	batches   map[string]*spaceDispatchBatch // batchID -> batch
	cancelGen int
}

func (h *Host) spaceRuntimeLocked(spaceID string) *spaceRuntime {
	if h.spaceRuntimes == nil {
		h.spaceRuntimes = map[string]*spaceRuntime{}
	}
	rt, ok := h.spaceRuntimes[spaceID]
	if !ok {
		rt = &spaceRuntime{
			sessions: map[string]*spaceMemberSession{},
			batches:  map[string]*spaceDispatchBatch{},
		}
		h.spaceRuntimes[spaceID] = rt
	}
	return rt
}

func spaceSessionKey(spaceID, botID string) string {
	return spaceKeyPrefix + spaceID + ":" + botID
}

func parseSpaceSessionKey(key string) (spaceID, botID string, ok bool) {
	if !strings.HasPrefix(key, spaceKeyPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(key, spaceKeyPrefix)
	idx := strings.IndexByte(rest, ':')
	if idx <= 0 || idx == len(rest)-1 {
		return "", "", false
	}
	return rest[:idx], rest[idx+1:], true
}

// ------------------------------------------------------------ files (SOUL / MEMORY / ROSTER)

func validateSpaceID(spaceID string) (string, error) {
	id := strings.TrimSpace(spaceID)
	if id == "" || id == "." || id == ".." {
		return "", errors.New("无效的协作空间 ID")
	}
	if strings.ContainsAny(id, "/\\\x00") || filepath.Base(id) != id {
		return "", fmt.Errorf("无效的协作空间 ID：%s", spaceID)
	}
	return id, nil
}

func defaultSpaceSoul(name, desc string) string {
	title := strings.TrimSpace(name)
	if title == "" {
		title = "协作空间"
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# %s\n\n", title))
	if d := strings.TrimSpace(desc); d != "" {
		b.WriteString(d + "\n\n")
	}
	b.WriteString(`## 协作目标与规矩
- 本空间由多个专长 Bot 协同完成任务，由 Lead Agent 负责任务拆解、派发与汇总。
- 成员之间保持结论简洁、可验证、避免重复劳动；遇到高风险或破坏性操作先汇报等待确认。
- 重要决策、约定与阶段性结论统一沉淀到本空间的 MEMORY.md。
`)
	return b.String()
}

const defaultSpaceMemory = `# 共享长期记忆

<!-- 由 Lead Agent 或人工持续维护：项目关键决策、接口约定、已排查结论与待跟进事项 -->
`

func (h *Host) renderSpaceRoster(sp Space) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# %s · 成员花名册\n\n", sp.Name))
	if strings.TrimSpace(sp.Description) != "" {
		b.WriteString(fmt.Sprintf("- 空间简介：%s\n", strings.TrimSpace(sp.Description)))
	}
	if strings.TrimSpace(sp.Cwd) != "" {
		b.WriteString(fmt.Sprintf("- 绑定工作目录：`%s`\n", sp.Cwd))
	} else if sp.Dir != "" {
		b.WriteString(fmt.Sprintf("- 空间工作目录：`%s`\n", sp.Dir))
	}

	mode := effectiveLeaderMode(sp)
	b.WriteString("\n## Leader Agent（主控调度负责人）\n")
	if mode == "agent" {
		lname := h.spaceLeaderDisplayName(sp)
		agentName := sp.LeaderAgentID
		if a, ok := h.agent(sp.LeaderAgentID); ok {
			agentName = a.Name
		}
		line := fmt.Sprintf("- **%s** (`id: %s`) · 独立 Leader Agent · Agent: %s", lname, spaceLeaderBotID, agentName)
		if sp.LeaderModelValue != "" {
			line += fmt.Sprintf(" · Model: %s", sp.LeaderModelValue)
		}
		b.WriteString(line + "\n")
	} else if sp.LeadBotID != "" {
		leadBot, ok := h.botByID(sp.LeadBotID)
		name := h.botDisplayName(sp.LeadBotID)
		agentName := ""
		desc := ""
		if ok {
			desc = strings.TrimSpace(leadBot.Description)
			if a, aok := h.agent(leadBot.AgentID); aok {
				agentName = a.Name
			} else {
				agentName = leadBot.AgentID
			}
		}
		line := fmt.Sprintf("- **%s** (`id: %s`) · 成员 Bot 担任 Leader", name, sp.LeadBotID)
		if agentName != "" {
			line += fmt.Sprintf(" · Agent: %s", agentName)
		}
		if desc != "" {
			line += fmt.Sprintf(" — %s", desc)
		}
		b.WriteString(line + "\n")
	}

	b.WriteString(fmt.Sprintf("\n## 协作专家成员（共 %d 位 Bot）\n", len(sp.MemberBotIDs)))
	if len(sp.MemberBotIDs) == 0 {
		b.WriteString("- （暂未拉入协作成员 Bot，可随时在空间设定中邀请 Bot 加入）\n")
	}
	for _, botID := range sp.MemberBotIDs {
		bot, ok := h.botByID(botID)
		name := botID
		agentName := ""
		desc := ""
		if ok {
			name = bot.Name
			desc = strings.TrimSpace(bot.Description)
			if a, aok := h.agent(bot.AgentID); aok {
				agentName = a.Name
			} else {
				agentName = bot.AgentID
			}
		}
		roleTag := "协作专家"
		if mode == "bot" && botID == sp.LeadBotID {
			roleTag = "Lead（调度负责人）"
		}
		line := fmt.Sprintf("- **%s** (`id: %s`) · %s", name, botID, roleTag)
		if agentName != "" {
			line += fmt.Sprintf(" · Agent: %s", agentName)
		}
		if desc != "" {
			line += fmt.Sprintf(" — %s", desc)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (h *Host) ensureSpaceFiles(sp Space) (SpaceFiles, error) {
	id, err := validateSpaceID(sp.ID)
	if err != nil {
		return SpaceFiles{}, err
	}
	dir := filepath.Join(h.opts.DataDir, "spaces", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return SpaceFiles{}, fmt.Errorf("创建协作空间目录失败：%w", err)
	}
	soulPath := filepath.Join(dir, "SOUL.md")
	memoryPath := filepath.Join(dir, "MEMORY.md")
	rosterPath := filepath.Join(dir, "ROSTER.md")

	soulBytes, err := os.ReadFile(soulPath)
	if errors.Is(err, os.ErrNotExist) {
		soulBytes = []byte(defaultSpaceSoul(sp.Name, sp.Description))
		if werr := writeAtomic(soulPath, soulBytes); werr != nil {
			return SpaceFiles{}, fmt.Errorf("初始化空间 SOUL.md 失败：%w", werr)
		}
	} else if err != nil {
		return SpaceFiles{}, fmt.Errorf("读取空间 SOUL.md 失败：%w", err)
	}

	memBytes, err := os.ReadFile(memoryPath)
	if errors.Is(err, os.ErrNotExist) {
		memBytes = []byte(defaultSpaceMemory)
		if werr := writeAtomic(memoryPath, memBytes); werr != nil {
			return SpaceFiles{}, fmt.Errorf("初始化空间 MEMORY.md 失败：%w", werr)
		}
	} else if err != nil {
		return SpaceFiles{}, fmt.Errorf("读取空间 MEMORY.md 失败：%w", err)
	}

	rosterContent := h.renderSpaceRoster(sp)
	existingRoster, rerr := os.ReadFile(rosterPath)
	if rerr != nil || string(existingRoster) != rosterContent {
		if werr := writeAtomic(rosterPath, []byte(rosterContent)); werr != nil {
			return SpaceFiles{}, fmt.Errorf("更新空间 ROSTER.md 失败：%w", werr)
		}
	}

	return SpaceFiles{
		SpaceID:    id,
		Dir:        dir,
		Soul:       string(soulBytes),
		Memory:     string(memBytes),
		Roster:     rosterContent,
		SoulPath:   soulPath,
		MemoryPath: memoryPath,
		RosterPath: rosterPath,
	}, nil
}

func (h *Host) getSpaceFiles(spaceID string) (SpaceFiles, error) {
	sp, ok := h.spaces.get(spaceID)
	if !ok {
		return SpaceFiles{}, errors.New("协作空间不存在")
	}
	return h.ensureSpaceFiles(sp)
}

func (h *Host) saveSpaceFiles(spaceID, soul, memory string) (SpaceFiles, error) {
	sp, ok := h.spaces.get(spaceID)
	if !ok {
		return SpaceFiles{}, errors.New("协作空间不存在")
	}
	files, err := h.ensureSpaceFiles(sp)
	if err != nil {
		return SpaceFiles{}, err
	}
	if err := writeAtomic(files.SoulPath, []byte(soul)); err != nil {
		return SpaceFiles{}, fmt.Errorf("保存空间 SOUL.md 失败：%w", err)
	}
	if err := writeAtomic(files.MemoryPath, []byte(memory)); err != nil {
		return SpaceFiles{}, fmt.Errorf("保存空间 MEMORY.md 失败：%w", err)
	}
	files.Soul = soul
	files.Memory = memory
	return files, nil
}

// syncAllSpaceRosters refreshes ROSTER.md for every space after Bot settings change.
func (h *Host) syncAllSpaceRosters() {
	if h.spaces == nil {
		return
	}
	for _, sp := range h.spaces.list() {
		_, _ = h.ensureSpaceFiles(sp)
	}
}

func hashText(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// ------------------------------------------------------------ CRUD

func (h *Host) normalizeSpaceInput(in SpaceInput) (SpaceInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return SpaceInput{}, errors.New("协作空间名称不能为空")
	}
	in.Description = strings.TrimSpace(in.Description)
	in.Cwd = expandHome(strings.TrimSpace(in.Cwd))
	if in.Cwd != "" && !isDir(in.Cwd) {
		return SpaceInput{}, fmt.Errorf("绑定的工作目录不存在：%s", in.Cwd)
	}
	seen := map[string]bool{}
	members := make([]string, 0, len(in.MemberBotIDs))
	for _, raw := range in.MemberBotIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		if _, ok := h.botByID(id); !ok {
			return SpaceInput{}, fmt.Errorf("成员 Bot 不存在：%s", id)
		}
		seen[id] = true
		members = append(members, id)
	}
	in.MemberBotIDs = members

	mode := strings.TrimSpace(in.LeaderMode)
	if mode != "agent" && mode != "bot" {
		if strings.TrimSpace(in.LeaderAgentID) != "" {
			mode = "agent"
		} else {
			mode = "bot"
		}
	}
	in.LeaderMode = mode

	if mode == "agent" {
		in.LeaderAgentID = strings.TrimSpace(in.LeaderAgentID)
		if in.LeaderAgentID == "" {
			return SpaceInput{}, errors.New("请为 Leader Agent 选择底层 Agent")
		}
		if _, ok := h.agent(in.LeaderAgentID); !ok {
			return SpaceInput{}, fmt.Errorf("Leader Agent 绑定的 Agent 不存在：%s", in.LeaderAgentID)
		}
		in.LeaderName = strings.TrimSpace(in.LeaderName)
		if in.LeaderName == "" {
			in.LeaderName = "Leader"
		}
		in.LeaderAvatar = strings.TrimSpace(in.LeaderAvatar)
		in.LeaderModelConfigID = strings.TrimSpace(in.LeaderModelConfigID)
		in.LeaderModelValue = strings.TrimSpace(in.LeaderModelValue)
		in.LeadBotID = ""
		return in, nil
	}

	if len(members) == 0 {
		return SpaceInput{}, errors.New("请至少选择 1 个 Bot 加入协作空间，或使用空间超管 Bot")
	}
	lead := strings.TrimSpace(in.LeadBotID)
	if lead == "" || !seen[lead] {
		lead = members[0]
	}
	in.LeadBotID = lead
	in.LeaderAgentID = ""
	in.LeaderName = ""
	in.LeaderAvatar = ""
	in.LeaderModelConfigID = ""
	in.LeaderModelValue = ""
	return in, nil
}

func (h *Host) createSpace(in SpaceInput) (Space, error) {
	norm, err := h.normalizeSpaceInput(in)
	if err != nil {
		return Space{}, err
	}
	id := "sp-" + newID()
	t := now()
	sp := Space{
		ID:                  id,
		Name:                norm.Name,
		Description:         norm.Description,
		Cwd:                 norm.Cwd,
		Dir:                 filepath.Join(h.opts.DataDir, "spaces", id),
		LeaderMode:          norm.LeaderMode,
		LeaderName:          norm.LeaderName,
		LeaderAvatar:        norm.LeaderAvatar,
		LeaderAgentID:       norm.LeaderAgentID,
		LeaderModelConfigID: norm.LeaderModelConfigID,
		LeaderModelValue:    norm.LeaderModelValue,
		LeadBotID:           norm.LeadBotID,
		MemberBotIDs:        norm.MemberBotIDs,
		AutoAllow:           norm.AutoAllow,
		CreatedAt:           t,
		UpdatedAt:           t,
		Status:              "idle",
	}
	if _, err := h.ensureSpaceFiles(sp); err != nil {
		return Space{}, err
	}
	h.spaces.create(sp)
	h.pushSpaceMeta(sp)
	return h.decorateSpace(sp), nil
}

func (h *Host) updateSpace(id string, in SpaceInput) (Space, error) {
	prev, ok := h.spaces.get(id)
	if !ok {
		return Space{}, errors.New("协作空间不存在")
	}
	norm, err := h.normalizeSpaceInput(in)
	if err != nil {
		return Space{}, err
	}

	prevSet := map[string]bool{}
	for _, m := range prev.MemberBotIDs {
		prevSet[m] = true
	}
	nextSet := map[string]bool{}
	for _, m := range norm.MemberBotIDs {
		nextSet[m] = true
	}

	var addedNames, removedNames []string
	var removedIDs []string
	for _, m := range norm.MemberBotIDs {
		if !prevSet[m] {
			addedNames = append(addedNames, "@"+h.botDisplayName(m))
		}
	}
	for _, m := range prev.MemberBotIDs {
		if !nextSet[m] {
			removedIDs = append(removedIDs, m)
			removedNames = append(removedNames, "@"+h.botDisplayName(m))
		}
	}

	leaderSessionChanged := effectiveLeaderMode(prev) != norm.LeaderMode ||
		prev.LeaderAgentID != norm.LeaderAgentID ||
		prev.LeaderModelValue != norm.LeaderModelValue ||
		prev.Cwd != norm.Cwd

	updated, ok := h.spaces.update(id, func(sp *Space) {
		sp.Name = norm.Name
		sp.Description = norm.Description
		sp.Cwd = norm.Cwd
		sp.LeaderMode = norm.LeaderMode
		sp.LeaderName = norm.LeaderName
		sp.LeaderAvatar = norm.LeaderAvatar
		sp.LeaderAgentID = norm.LeaderAgentID
		sp.LeaderModelConfigID = norm.LeaderModelConfigID
		sp.LeaderModelValue = norm.LeaderModelValue
		sp.LeadBotID = norm.LeadBotID
		sp.MemberBotIDs = norm.MemberBotIDs
		sp.AutoAllow = norm.AutoAllow
		sp.UpdatedAt = now()
	})
	if !ok {
		return Space{}, errors.New("协作空间不存在")
	}

	// Close live sessions for removed members (or replaced dedicated Leader Agent).
	for _, botID := range removedIDs {
		h.closeSpaceMemberSession(id, botID)
	}
	if leaderSessionChanged {
		h.closeSpaceMemberSession(id, spaceLeaderBotID)
		h.spaces.setMemberState(id, spaceLeaderBotID, func(ms *SpaceMemberState) {
			ms.AcpSessionID = ""
		})
	}

	// Always refresh ROSTER.md on disk without touching SOUL.md / MEMORY.md.
	_, _ = h.ensureSpaceFiles(updated)

	// Emit a concise notice when membership or Leader changed.
	var parts []string
	if len(addedNames) > 0 {
		parts = append(parts, "加入 "+strings.Join(addedNames, "、"))
	}
	if len(removedNames) > 0 {
		parts = append(parts, "移除 "+strings.Join(removedNames, "、"))
	}
	leaderChanged := effectiveLeaderMode(prev) != effectiveLeaderMode(updated) ||
		prev.LeadBotID != updated.LeadBotID ||
		prev.LeaderAgentID != updated.LeaderAgentID ||
		prev.LeaderName != updated.LeaderName
	if leaderChanged {
		parts = append(parts, "Lead 切换为 @"+h.spaceLeaderDisplayName(updated))
	}
	if len(parts) > 0 {
		h.emitSpace(id, Event{
			"type":  "notice",
			"level": "info",
			"text":  "成员更新：" + strings.Join(parts, "；"),
			"t":     now(),
		})
	}

	// Update live autoAllow for active member sessions if policy changed.
	h.applySpaceAutoAllowLive(updated)

	h.pushSpaceMeta(updated)
	h.pushSpaceLive(id)
	return h.decorateSpace(updated), nil
}

func (h *Host) deleteSpace(id string) error {
	sp, ok := h.spaces.get(id)
	if !ok {
		return nil
	}
	h.closeSpaceMemberSession(id, spaceLeaderBotID)
	for _, botID := range sp.MemberBotIDs {
		h.closeSpaceMemberSession(id, botID)
	}
	h.spaceMu.Lock()
	delete(h.spaceRuntimes, id)
	h.spaceMu.Unlock()
	h.spaces.remove(id)
	h.opts.Push(Push{Kind: "space_removed", SpaceID: id})
	return nil
}

func (h *Host) openSpace(id string) (SpaceDetail, error) {
	sp, ok := h.spaces.get(id)
	if !ok {
		return SpaceDetail{}, errors.New("协作空间不存在")
	}
	_, _ = h.ensureSpaceFiles(sp)
	return SpaceDetail{
		Space:   h.decorateSpace(sp),
		Events:  h.spaces.transcript(id),
		Members: h.spaceMembersLive(sp),
	}, nil
}

func (h *Host) botDisplayName(botID string) string {
	if b, ok := h.botByID(botID); ok && strings.TrimSpace(b.Name) != "" {
		return b.Name
	}
	return botID
}

func (h *Host) decorateSpace(sp Space) Space {
	members := h.spaceMembersLive(sp)
	running := []string{}
	pending := 0
	hasError := false
	for _, m := range members {
		if m.Status == "running" || m.Status == "connecting" {
			running = append(running, m.BotID)
		}
		if m.Status == "error" {
			hasError = true
		}
		pending += m.Pending
	}
	sp.RunningBotIDs = running
	sp.Pending = pending
	switch {
	case len(running) > 0:
		sp.Status = "running"
	case hasError:
		sp.Status = "error"
	default:
		sp.Status = "idle"
	}
	return sp
}

func (h *Host) spaceMembersLive(sp Space) []SpaceMemberLive {
	h.spaceMu.Lock()
	rt := h.spaceRuntimes[sp.ID]
	mode := effectiveLeaderMode(sp)
	out := make([]SpaceMemberLive, 0, len(sp.MemberBotIDs)+1)

	appendSessionState := func(item *SpaceMemberLive, sessionBotID string) {
		if rt != nil {
			if sess, ok := rt.sessions[sessionBotID]; ok {
				item.Status = sess.status
				item.Error = sess.errMsg
				item.Pending = len(sess.pending)
				if sess.activeRun != nil {
					item.ActiveRunID = sess.activeRun.runID
				}
			}
		}
	}

	if mode == "agent" && sp.LeaderAgentID != "" {
		agentName := sp.LeaderAgentID
		if a, ok := h.agent(sp.LeaderAgentID); ok {
			agentName = a.Name
		}
		leaderItem := SpaceMemberLive{
			BotID:     spaceLeaderBotID,
			BotName:   h.spaceLeaderDisplayName(sp),
			AgentID:   sp.LeaderAgentID,
			AgentName: agentName,
			IsLead:    true,
			Status:    "idle",
		}
		appendSessionState(&leaderItem, spaceLeaderBotID)
		out = append(out, leaderItem)
	}

	for _, botID := range sp.MemberBotIDs {
		bot, hasBot := h.botByID(botID)
		agentID := ""
		agentName := ""
		botName := botID
		if hasBot {
			botName = bot.Name
			agentID = bot.AgentID
			if a, ok := h.agent(bot.AgentID); ok {
				agentName = a.Name
			} else {
				agentName = bot.AgentID
			}
		}
		item := SpaceMemberLive{
			BotID:     botID,
			BotName:   botName,
			AgentID:   agentID,
			AgentName: agentName,
			IsLead:    mode == "bot" && botID == sp.LeadBotID,
			Status:    "idle",
		}
		appendSessionState(&item, botID)
		out = append(out, item)
	}
	h.spaceMu.Unlock()
	return out
}

func (h *Host) pushSpaceMeta(sp Space) {
	dec := h.decorateSpace(sp)
	h.opts.Push(Push{Kind: "space_meta", SpaceID: sp.ID, Space: &dec})
}

func (h *Host) pushSpaceLive(spaceID string) {
	sp, ok := h.spaces.get(spaceID)
	if !ok {
		return
	}
	members := h.spaceMembersLive(sp)
	h.opts.Push(Push{Kind: "space_live", SpaceID: spaceID, SpaceMembers: members})
	h.pushSpaceMeta(sp)
}

func (h *Host) emitSpace(spaceID string, events ...Event) []Event {
	stamped := h.spaces.append(spaceID, events...)
	if len(stamped) > 0 {
		h.opts.Push(Push{Kind: "space_events", SpaceID: spaceID, Events: stamped})
	}
	return stamped
}

func (h *Host) effectiveSpaceAutoAllow(sp Space, bot Bot) bool {
	if sp.AutoAllow != nil {
		return *sp.AutoAllow
	}
	if bot.AutoAllow != nil {
		return *bot.AutoAllow
	}
	return h.getSettings().AutoAllow
}

func (h *Host) applySpaceAutoAllowLive(sp Space) {
	h.scMu.Lock()
	sc := h.sc
	h.scMu.Unlock()
	if sc == nil || !sc.alive() {
		return
	}
	h.spaceMu.Lock()
	rt := h.spaceRuntimes[sp.ID]
	var liveBots []string
	if rt != nil {
		for botID := range rt.sessions {
			liveBots = append(liveBots, botID)
		}
	}
	h.spaceMu.Unlock()
	if len(liveBots) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for _, botID := range liveBots {
			if bot, _, _, ok := h.resolveSpaceActor(sp, botID); ok {
				eff := h.effectiveSpaceAutoAllow(sp, bot)
				_ = sc.call(ctx, "setAutoAllow", map[string]any{
					"key":       spaceSessionKey(sp.ID, botID),
					"autoAllow": eff,
				}, nil)
			}
		}
	}()
}

// ------------------------------------------------------------ @ mentions & <dispatch> parsing

type spaceMention struct {
	BotID   string `json:"botId"`
	BotName string `json:"botName"`
}

func parseSpaceMentions(text string, members []Bot) []spaceMention {
	if !strings.Contains(text, "@") || len(members) == 0 {
		return nil
	}
	// Sort longest name first so "@前端架构师" wins over "@前端".
	sorted := append([]Bot(nil), members...)
	sort.Slice(sorted, func(i, j int) bool {
		return len([]rune(sorted[i].Name)) > len([]rune(sorted[j].Name))
	})

	lowerText := strings.ToLower(text)
	consumed := make([]bool, len(lowerText))
	seen := map[string]bool{}
	type hit struct {
		pos int
		m   spaceMention
	}
	var hits []hit

	for _, b := range sorted {
		if seen[b.ID] {
			continue
		}
		candidates := []string{strings.ToLower(strings.TrimSpace(b.Name)), strings.ToLower(b.ID)}
		for _, cand := range candidates {
			if cand == "" {
				continue
			}
			needle := "@" + cand
			idx := 0
			for {
				pos := strings.Index(lowerText[idx:], needle)
				if pos < 0 {
					break
				}
				abs := idx + pos
				end := abs + len(needle)
				overlap := false
				for k := abs; k < end; k++ {
					if consumed[k] {
						overlap = true
						break
					}
				}
				// Ensure '@' is at start or preceded by whitespace/punctuation (not email like foo@bar).
				validLeft := abs == 0
				if !validLeft {
					prev := lowerText[abs-1]
					validLeft = !((prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') || prev == '_')
				}
				validRight := end >= len(lowerText)
				if !validRight {
					next := lowerText[end]
					validRight = !((next >= 'a' && next <= 'z') || (next >= '0' && next <= '9') || next == '_' || next == '-')
				}
				if !overlap && validLeft && validRight {
					for k := abs; k < end; k++ {
						consumed[k] = true
					}
					seen[b.ID] = true
					hits = append(hits, hit{pos: abs, m: spaceMention{BotID: b.ID, BotName: b.Name}})
					break
				}
				idx = abs + len(needle)
			}
			if seen[b.ID] {
				break
			}
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].pos < hits[j].pos })
	out := make([]spaceMention, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.m)
	}
	return out
}

type spaceDispatchItem struct {
	To   string `json:"to"`
	Task string `json:"task"`
}

var dispatchBlockRe = regexp.MustCompile(`(?is)<dispatch>\s*(?:` + "```" + `(?:json)?\s*)?([\s\S]*?)(?:\s*` + "```" + `)?\s*</dispatch>`)

func parseSpaceDispatches(text string, sp Space, bots []Bot) []spaceDispatchItem {
	matches := dispatchBlockRe.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	memberSet := map[string]bool{}
	for _, id := range sp.MemberBotIDs {
		memberSet[id] = true
	}
	byName := map[string]string{}
	for _, b := range bots {
		if memberSet[b.ID] {
			byName[strings.ToLower(strings.TrimSpace(b.Name))] = b.ID
		}
	}

	var out []spaceDispatchItem
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		raw := strings.TrimSpace(m[1])
		if raw == "" {
			continue
		}
		var items []spaceDispatchItem
		if err := json.Unmarshal([]byte(raw), &items); err != nil {
			var single spaceDispatchItem
			if err2 := json.Unmarshal([]byte(raw), &single); err2 == nil && single.To != "" {
				items = []spaceDispatchItem{single}
			} else {
				continue
			}
		}
		for _, it := range items {
			target := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(it.To), "@"))
			task := strings.TrimSpace(it.Task)
			if target == "" || task == "" {
				continue
			}
			resolved := ""
			if memberSet[target] {
				resolved = target
			} else if id, ok := byName[strings.ToLower(target)]; ok {
				resolved = id
			}
			// Ignore unknown targets or self-dispatch to Leader.
			if resolved == "" || resolved == spaceLeaderTargetID(sp) {
				continue
			}
			out = append(out, spaceDispatchItem{To: resolved, Task: task})
		}
	}
	return out
}

func stripSpaceDispatchBlocks(text string) string {
	return strings.TrimSpace(dispatchBlockRe.ReplaceAllString(text, ""))
}

// ------------------------------------------------------------ prompt & lazy hash sync

func extractRecentSpaceDigest(events []Event, afterSeq, beforeSeq int64, maxItems int) string {
	type line struct {
		speaker string
		body    string
	}
	// Group final bot text by runId for events after afterSeq (and strictly before beforeSeq if > 0).
	botTexts := map[string]*strings.Builder{}
	botNames := map[string]string{}
	var order []struct {
		kind  string
		key   string
		text  string
		label string
	}
	seenRun := map[string]bool{}

	for _, e := range events {
		seq := eventSeq(e)
		if seq <= afterSeq {
			continue
		}
		if beforeSeq > 0 && seq >= beforeSeq {
			continue
		}
		t, _ := e["type"].(string)
		switch t {
		case "user_message":
			blocks, _ := e["blocks"].([]any)
			var txt strings.Builder
			for _, raw := range blocks {
				if bm, ok := raw.(map[string]any); ok && bm["type"] == "text" {
					if s, _ := bm["text"].(string); s != "" {
						txt.WriteString(s)
					}
				}
			}
			s := strings.TrimSpace(txt.String())
			if s != "" {
				order = append(order, struct {
					kind, key, text, label string
				}{kind: "user", text: s, label: "用户"})
			}
		case "bot_run_start":
			rid, _ := e["runId"].(string)
			bname, _ := e["botName"].(string)
			if rid != "" && !seenRun[rid] {
				seenRun[rid] = true
				botNames[rid] = bname
				botTexts[rid] = &strings.Builder{}
				order = append(order, struct {
					kind, key, text, label string
				}{kind: "bot", key: rid, label: bname})
			}
		case "message_delta":
			rid, _ := e["runId"].(string)
			if rid != "" {
				if sb, ok := botTexts[rid]; ok {
					if s, _ := e["text"].(string); s != "" {
						sb.WriteString(s)
					}
				}
			}
		case "notice":
			if s, _ := e["text"].(string); strings.TrimSpace(s) != "" {
				order = append(order, struct {
					kind, key, text, label string
				}{kind: "notice", text: strings.TrimSpace(s), label: "系统通知"})
			}
		}
	}

	var lines []line
	for _, it := range order {
		if it.kind == "bot" {
			sb := botTexts[it.key]
			if sb == nil {
				continue
			}
			cleaned := stripSpaceDispatchBlocks(sb.String())
			if cleaned == "" {
				continue
			}
			lines = append(lines, line{speaker: it.label, body: truncateRunes(cleaned, 1200)})
		} else {
			lines = append(lines, line{speaker: it.label, body: truncateRunes(it.text, 1200)})
		}
	}
	if maxItems > 0 && len(lines) > maxItems {
		lines = lines[len(lines)-maxItems:]
	}
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(fmt.Sprintf("[%s]: %s\n\n", l.speaker, l.body))
	}
	return strings.TrimSpace(b.String())
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

type spacePromptHashes struct {
	soulHash     string
	memoryHash   string
	rosterHash   string
	botFilesHash string
}

func computeSpacePromptHashes(sf SpaceFiles, bf BotFiles) spacePromptHashes {
	return spacePromptHashes{
		soulHash:     hashText(sf.Soul),
		memoryHash:   hashText(sf.Memory),
		rosterHash:   hashText(sf.Roster),
		botFilesHash: hashText(bf.Soul + "\n---\n" + bf.Memory),
	}
}

// buildSpaceMemberPrompt constructs either a full initial context injection (when
// the ACP session is fresh) or a minimal lazy-synced delta prompt (injecting only
// files whose hashes changed since the member's last wake + new messages).
func buildSpaceMemberPrompt(
	sp Space,
	bot Bot,
	sf SpaceFiles,
	bf BotFiles,
	ms SpaceMemberState,
	hashes spacePromptHashes,
	freshSession bool,
	deltaDigest string,
	source string,
	instruction string,
) string {
	isLead := bot.ID == spaceLeaderTargetID(sp)
	isDedicatedLeader := bot.ID == spaceLeaderBotID && effectiveLeaderMode(sp) == "agent"
	var b strings.Builder

	if freshSession {
		b.WriteString("<space-context>\n")
		b.WriteString(fmt.Sprintf("协作空间: %s (%s)\n", sp.Name, sp.ID))
		if sp.Cwd != "" {
			b.WriteString(fmt.Sprintf("当前执行工作目录（项目目录）: %s\n", sp.Cwd))
		}
		b.WriteString(fmt.Sprintf("协作空间资料目录: %s\n", sf.Dir))
		b.WriteString(fmt.Sprintf("你的身份: %s (%s)", bot.Name, bot.ID))
		if isLead {
			b.WriteString(" — 本空间超级管理员 Bot（Leader）\n")
		} else {
			b.WriteString(" — 本空间协作专家\n")
		}

		if !isDedicatedLeader {
			b.WriteString("\n## 你的个人身份 (Bot SOUL.md)\n")
			if s := strings.TrimSpace(bf.Soul); s != "" {
				b.WriteString(s + "\n")
			} else {
				b.WriteString("（未配置）\n")
			}
			b.WriteString("\n## 你的个人长期记忆 (Bot MEMORY.md)\n")
			if s := strings.TrimSpace(bf.Memory); s != "" {
				b.WriteString(s + "\n")
			} else {
				b.WriteString("（暂无）\n")
			}
		}

		b.WriteString("\n## 协作空间章程 (Space SOUL.md)\n")
		b.WriteString(strings.TrimSpace(sf.Soul) + "\n")

		b.WriteString("\n## 协作空间共享记忆 (Space MEMORY.md)\n")
		b.WriteString(strings.TrimSpace(sf.Memory) + "\n")

		b.WriteString("\n## 成员花名册 (Space ROSTER.md)\n")
		b.WriteString(strings.TrimSpace(sf.Roster) + "\n")

		b.WriteString("\n## 协作与记忆规则\n")
		if isLead {
			b.WriteString("- 你是本空间的超级管理员 Bot（Leader），拥有本空间的统筹调度权：负责理解目标、直接回答或将任务拆解并派发给最合适的成员 Bot。\n")
			b.WriteString("- 如需派发任务给群成员，请在回复**末尾**附加标准派发块（系统会自动唤醒对应成员并在其完成后把结论回传给你）：\n")
			b.WriteString("<dispatch>\n[{\"to\": \"<成员botId或名称>\", \"task\": \"清晰具体的子任务说明\"}]\n</dispatch>\n")
			b.WriteString("- 只有在确实需要其他成员专长协作时才输出 `<dispatch>`；若你可以直接完成或正在做最终总结，则不要输出 `<dispatch>`。\n")
			b.WriteString(fmt.Sprintf("- 空间共享长期记忆路径：`%s`；空间章程路径：`%s`。作为空间超级管理员，你是共享记忆的唯一维护者：当完成重要阶段决策或用户要求沉淀记忆时，请增量更新 MEMORY.md；仅在用户明确要求修改群规时才更新 SOUL.md。\n", sf.MemoryPath, sf.SoulPath))
			if !isDedicatedLeader && bf.MemoryPath != "" {
				b.WriteString(fmt.Sprintf("- 你的个人记忆路径：`%s`。\n", bf.MemoryPath))
			}
		} else {
			b.WriteString("- 你是本空间的协作专家，请基于你的专长高质量完成当前指派或 `@` 提问，给出清晰、可验证的结论。\n")
			b.WriteString("- 不要输出 `<dispatch>` 派发块（任务调度由 Leader 负责）。\n")
			b.WriteString(fmt.Sprintf("- 群共享记忆（只读参考）：`%s`，请不要直接修改群共享记忆，关键结论在回复中汇报给 Leader 即可。\n", sf.MemoryPath))
			b.WriteString(fmt.Sprintf("- 如需记录个人偏好/经验，可更新你自己的个人记忆：`%s`。\n", bf.MemoryPath))
		}
		b.WriteString("</space-context>\n\n")
	} else {
		// Lazy incremental sync: inject ONLY changed files!
		var updates strings.Builder
		if hashes.rosterHash != ms.RosterHash {
			updates.WriteString("### 成员花名册已更新 (ROSTER.md)\n")
			updates.WriteString(strings.TrimSpace(sf.Roster) + "\n\n")
		}
		if hashes.soulHash != ms.SoulHash {
			updates.WriteString("### 协作空间章程已更新 (Space SOUL.md)\n")
			updates.WriteString(strings.TrimSpace(sf.Soul) + "\n\n")
		}
		if hashes.memoryHash != ms.MemoryHash {
			updates.WriteString("### 协作空间共享记忆已更新 (Space MEMORY.md)\n")
			updates.WriteString(strings.TrimSpace(sf.Memory) + "\n\n")
		}
		if !isDedicatedLeader && hashes.botFilesHash != ms.BotFilesHash {
			updates.WriteString("### 你的个人设定/记忆已更新\n")
			updates.WriteString(strings.TrimSpace(bf.Soul) + "\n\n" + strings.TrimSpace(bf.Memory) + "\n\n")
		}
		if updates.Len() > 0 {
			b.WriteString("<space-context-update>\n")
			b.WriteString(updates.String())
			b.WriteString("</space-context-update>\n\n")
		}
	}

	if strings.TrimSpace(deltaDigest) != "" {
		b.WriteString("<space-recent-messages>\n")
		b.WriteString(deltaDigest)
		b.WriteString("\n</space-recent-messages>\n\n")
	}

	switch source {
	case "mention":
		b.WriteString("【用户在群聊中显式 @ 了你】\n")
	case "dispatch":
		b.WriteString("【Lead Agent 向你派发了协作任务】\n")
	case "callback":
		b.WriteString("【成员协作结果已回报，请你汇总并决定直接回复用户或继续下一步】\n")
	case "summarize":
		b.WriteString(fmt.Sprintf("【请整理近期群聊中的关键决策、约定与结论，增量写入群共享记忆 `%s`，并简短汇报更新了哪些内容】\n", sf.MemoryPath))
	}
	b.WriteString(strings.TrimSpace(instruction))
	return b.String()
}

// ------------------------------------------------------------ sidecar session & execution

func (h *Host) connectSpaceMember(ctx context.Context, sp Space, bot Bot) (resumed bool, err error) {
	a, ok := h.agent(bot.AgentID)
	if !ok {
		return false, fmt.Errorf("Bot「%s」绑定的 Agent 不存在：%s", bot.Name, bot.AgentID)
	}
	if !a.Available {
		return false, fmt.Errorf("没有找到 %s 的命令行（%s）", a.Name, a.Probe)
	}

	h.spaceMu.Lock()
	rt := h.spaceRuntimeLocked(sp.ID)
	sess, exists := rt.sessions[bot.ID]
	if exists {
		if sess.connecting != nil {
			ch := sess.connecting
			h.spaceMu.Unlock()
			select {
			case <-ch:
			case <-ctx.Done():
				return false, ctx.Err()
			}
			h.spaceMu.Lock()
			s2 := rt.sessions[bot.ID]
			if s2 == nil {
				h.spaceMu.Unlock()
				return false, errors.New("成员会话已关闭")
			}
			cerr := s2.connectErr
			h.spaceMu.Unlock()
			return cerr == nil, cerr
		}
		if sess.status == "ready" || sess.status == "running" {
			h.spaceMu.Unlock()
			return true, nil
		}
	}
	sess = &spaceMemberSession{
		botID:      bot.ID,
		status:     "connecting",
		connecting: make(chan struct{}),
		pending:    map[string]bool{},
	}
	rt.sessions[bot.ID] = sess
	h.spaceMu.Unlock()
	h.pushSpaceLive(sp.ID)

	sc, scErr := h.sidecar()
	var openRes struct {
		AcpSessionID string `json:"acpSessionId"`
		Resumed      bool   `json:"resumed"`
	}
	if scErr == nil {
		openCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		defer cancel()
		sessionCwd := sp.Cwd
		if sessionCwd == "" || !isDir(sessionCwd) {
			sessionCwd = sp.Dir
		}
		if sessionCwd == "" || !isDir(sessionCwd) {
			sessionCwd = h.scratchDir()
		}
		ms := h.spaces.memberState(sp.ID, bot.ID)
		params := map[string]any{
			"key":       spaceSessionKey(sp.ID, bot.ID),
			"agent":     map[string]any{"id": a.ID, "command": a.Command, "args": a.Args, "env": h.effectiveAgentEnv(a)},
			"cwd":       sessionCwd,
			"autoAllow": h.effectiveSpaceAutoAllow(sp, bot),
		}
		if ms.AcpSessionID != "" {
			params["resumeId"] = ms.AcpSessionID
		}
		if err := sc.call(openCtx, "open", params, &openRes); err != nil {
			scErr = friendlyError(a, err)
		} else if bot.ModelConfigID != "" && bot.ModelValue != "" {
			_ = sc.call(openCtx, "setConfig", map[string]any{
				"key":      spaceSessionKey(sp.ID, bot.ID),
				"configId": bot.ModelConfigID,
				"value":    bot.ModelValue,
			}, nil)
		}
	}

	h.spaceMu.Lock()
	if scErr != nil {
		sess.status = "error"
		sess.errMsg = scErr.Error()
		sess.connectErr = scErr
	} else {
		sess.status = "ready"
		sess.errMsg = ""
		sess.connectErr = nil
		sess.acpSessionID = openRes.AcpSessionID
	}
	close(sess.connecting)
	sess.connecting = nil
	h.spaceMu.Unlock()

	if scErr == nil {
		if openRes.Resumed {
			h.spaces.setMemberState(sp.ID, bot.ID, func(ms *SpaceMemberState) {
				ms.AcpSessionID = openRes.AcpSessionID
			})
		} else {
			h.spaces.setMemberState(sp.ID, bot.ID, func(ms *SpaceMemberState) {
				ms.AcpSessionID = openRes.AcpSessionID
			})
		}
	}
	h.pushSpaceLive(sp.ID)
	return openRes.Resumed, scErr
}

func (h *Host) closeSpaceMemberSession(spaceID, botID string) {
	key := spaceSessionKey(spaceID, botID)
	h.spaceMu.Lock()
	wasLive := false
	if rt, ok := h.spaceRuntimes[spaceID]; ok {
		if _, exists := rt.sessions[botID]; exists {
			wasLive = true
			delete(rt.sessions, botID)
		}
	}
	h.spaceMu.Unlock()
	if wasLive {
		if sc, err := h.sidecar(); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			_ = sc.call(ctx, "close", map[string]any{"key": key}, nil)
			cancel()
		}
	}
}

func (h *Host) sendSpaceMessage(ctx context.Context, spaceID string, blocks []Block) error {
	sp, ok := h.spaces.get(spaceID)
	if !ok {
		return errors.New("协作空间不存在")
	}
	if len(blocks) == 0 {
		return errors.New("消息不能为空")
	}
	var textParts []string
	var extraBlocks []Block
	for _, b := range blocks {
		if b["type"] == "text" {
			if s, _ := b["text"].(string); s != "" {
				textParts = append(textParts, s)
			}
		} else {
			extraBlocks = append(extraBlocks, b)
		}
	}
	text := strings.TrimSpace(strings.Join(textParts, "\n"))

	mentionables := make([]Bot, 0, len(sp.MemberBotIDs)+1)
	if leaderBot, _, _, lok := h.resolveSpaceActor(sp, spaceLeaderBotID); lok {
		mentionables = append(mentionables, leaderBot)
	}
	for _, id := range sp.MemberBotIDs {
		if b, ok := h.botByID(id); ok {
			mentionables = append(mentionables, b)
		}
	}
	mentions := parseSpaceMentions(text, mentionables)

	userEv := Event{
		"type":   "user_message",
		"id":     newID(),
		"blocks": blocks,
		"t":      now(),
	}
	if len(mentions) > 0 {
		userEv["mentions"] = mentions
	}
	stamped := h.emitSpace(spaceID, userEv)
	var msgSeq int64
	if len(stamped) > 0 {
		msgSeq = eventSeq(stamped[len(stamped)-1])
	}

	updated, _ := h.spaces.update(spaceID, func(s *Space) {
		s.UpdatedAt = now()
		if p := oneLine(text, 80); p != "" {
			s.Preview = p
		}
	})
	h.pushSpaceMeta(updated)

	// Routing: explicit @ mentions go directly to mentioned actors; otherwise default to Leader Agent.
	if len(mentions) > 0 {
		for _, m := range mentions {
			targetID := m.BotID
			go h.invokeSpaceBot(context.WithoutCancel(ctx), spaceID, targetID, "run-"+newID(), "mention", text, extraBlocks, 0, "", "", msgSeq)
		}
		return nil
	}

	leadID := spaceLeaderTargetID(sp)
	if leadID == "" {
		return errors.New("协作空间没有可用的 Leader Agent")
	}
	go h.invokeSpaceBot(context.WithoutCancel(ctx), spaceID, leadID, "run-"+newID(), "lead", text, extraBlocks, 0, "", "", msgSeq)
	return nil
}

func (h *Host) summarizeSpaceMemory(ctx context.Context, spaceID string) error {
	sp, ok := h.spaces.get(spaceID)
	if !ok {
		return errors.New("协作空间不存在")
	}
	leadID := spaceLeaderTargetID(sp)
	if leadID == "" {
		return errors.New("协作空间未设置 Leader Agent")
	}
	seq := h.spaces.latestSeq(spaceID)
	go h.invokeSpaceBot(
		context.WithoutCancel(ctx),
		spaceID,
		leadID,
		"run-"+newID(),
		"summarize",
		"请梳理最近的群聊内容，将值得长期保留的决策、项目约定、结论与待办事项增量整理并写入群共享 MEMORY.md，完成后简短说明本次沉淀的内容。",
		nil,
		0,
		"",
		"",
		seq,
	)
	return nil
}

func (h *Host) invokeSpaceBot(
	ctx context.Context,
	spaceID, botID, runID, source, instruction string,
	extraBlocks []Block,
	hop int,
	batchID, dispatchedBy string,
	triggerSeq int64,
) {
	sp, ok := h.spaces.get(spaceID)
	if !ok {
		return
	}
	if runID == "" {
		runID = "run-" + newID()
	}
	bot, isLead, isDedicatedLeader, ok := h.resolveSpaceActor(sp, botID)
	if !ok {
		h.emitSpace(spaceID, Event{"type": "notice", "level": "error", "text": fmt.Sprintf("成员不存在：%s", botID), "t": now()})
		h.recordBatchFailure(spaceID, batchID, runID, "成员不存在")
		return
	}
	agentName := bot.AgentID
	if a, aok := h.agent(bot.AgentID); aok {
		agentName = a.Name
	}

	// Claim non-overlapping run for this specific actor in this space.
	h.spaceMu.Lock()
	rt := h.spaceRuntimeLocked(spaceID)
	cancelGen := rt.cancelGen
	if existing, ok := rt.sessions[botID]; ok && existing.status == "running" {
		h.spaceMu.Unlock()
		h.emitSpace(spaceID, Event{
			"type":  "notice",
			"level": "warn",
			"text":  fmt.Sprintf("@%s 正在执行上一项任务，请稍候或先停止它", bot.Name),
			"t":     now(),
		})
		if batchID != "" {
			h.recordBatchFailure(spaceID, batchID, runID, "该成员正在执行其他任务")
		}
		return
	}
	h.spaceMu.Unlock()

	sf, err := h.ensureSpaceFiles(sp)
	if err != nil {
		h.emitSpace(spaceID, Event{"type": "notice", "level": "error", "text": err.Error(), "t": now()})
		h.recordBatchFailure(spaceID, batchID, runID, err.Error())
		return
	}
	var bf BotFiles
	if !isDedicatedLeader {
		bf, err = h.ensureBotFiles(bot.ID)
		if err != nil {
			h.emitSpace(spaceID, Event{"type": "notice", "level": "error", "text": err.Error(), "t": now()})
			h.recordBatchFailure(spaceID, batchID, runID, err.Error())
			return
		}
	}

	resumed, err := h.connectSpaceMember(ctx, sp, bot)
	if err != nil {
		h.emitSpace(spaceID, Event{
			"type":      "bot_run_start",
			"runId":     runID,
			"botId":     bot.ID,
			"botName":   bot.Name,
			"agentId":   bot.AgentID,
			"agentName": agentName,
			"isLead":    isLead,
			"source":    source,
			"task":      oneLine(instruction, 120),
			"t":         now(),
		})
		h.emitSpace(spaceID, Event{
			"type":       "bot_run_end",
			"runId":      runID,
			"botId":      bot.ID,
			"botName":    bot.Name,
			"stopReason": "error",
			"error":      err.Error(),
			"t":          now(),
		})
		h.recordBatchFailure(spaceID, batchID, runID, err.Error())
		return
	}

	// Build prompt with lazy hash sync + delta messages.
	ms := h.spaces.memberState(spaceID, bot.ID)
	hashes := computeSpacePromptHashes(sf, bf)
	freshSession := !resumed || ms.RosterHash == ""
	allEvents := h.spaces.transcript(spaceID)
	beforeSeq := int64(0)
	if source == "mention" || source == "lead" {
		beforeSeq = triggerSeq
	}
	var digest string
	if freshSession {
		digest = extractRecentSpaceDigest(allEvents, 0, beforeSeq, 16)
	} else {
		digest = extractRecentSpaceDigest(allEvents, ms.LastSeenSeq, beforeSeq, 16)
	}

	promptText := buildSpaceMemberPrompt(sp, bot, sf, bf, ms, hashes, freshSession, digest, source, instruction)
	promptBlocks := append([]Block{{"type": "text", "text": promptText}}, extraBlocks...)

	// Register active run & emit bot_run_start.
	run := &spaceRun{
		runID:        runID,
		botID:        bot.ID,
		botName:      bot.Name,
		isLead:       isLead,
		source:       source,
		task:         instruction,
		hop:          hop,
		batchID:      batchID,
		dispatchedBy: dispatchedBy,
		startedAt:    now(),
		cancelGen:    cancelGen,
	}

	h.spaceMu.Lock()
	rt = h.spaceRuntimeLocked(spaceID)
	if rt.cancelGen != cancelGen {
		h.spaceMu.Unlock()
		return
	}
	sess := rt.sessions[bot.ID]
	if sess == nil {
		h.spaceMu.Unlock()
		return
	}
	sess.status = "running"
	sess.errMsg = ""
	sess.activeRun = run
	sid := sess.acpSessionID
	h.spaceMu.Unlock()

	latestSeq := h.spaces.latestSeq(spaceID)
	if triggerSeq > latestSeq {
		latestSeq = triggerSeq
	}
	h.spaces.setMemberState(spaceID, bot.ID, func(s *SpaceMemberState) {
		if sid != "" {
			s.AcpSessionID = sid
		}
		s.LastSeenSeq = latestSeq
		s.SoulHash = hashes.soulHash
		s.MemoryHash = hashes.memoryHash
		s.RosterHash = hashes.rosterHash
		s.BotFilesHash = hashes.botFilesHash
	})

	startEv := Event{
		"type":      "bot_run_start",
		"runId":     runID,
		"botId":     bot.ID,
		"botName":   bot.Name,
		"agentId":   bot.AgentID,
		"agentName": agentName,
		"isLead":    run.isLead,
		"source":    source,
		"t":         run.startedAt,
	}
	if source == "dispatch" {
		startEv["task"] = oneLine(instruction, 140)
		startEv["dispatchedBy"] = dispatchedBy
	}
	h.emitSpace(spaceID, startEv)
	h.pushSpaceLive(spaceID)

	sc, err := h.sidecar()
	if err == nil {
		err = sc.call(ctx, "prompt", map[string]any{
			"key":    spaceSessionKey(spaceID, bot.ID),
			"blocks": promptBlocks,
		}, nil)
	}
	if err != nil {
		h.finishSpaceRun(spaceID, bot.ID, Event{"type": "turn_end", "stopReason": "error", "error": err.Error()})
	}
}

func (h *Host) spaceAgentEvents(spaceID, botID string, events []Event) {
	sp, ok := h.spaces.get(spaceID)
	if !ok {
		return
	}
	liveChanged := false
	var keep []Event
	var turnEnd Event

	h.spaceMu.Lock()
	rt := h.spaceRuntimes[spaceID]
	var sess *spaceMemberSession
	var run *spaceRun
	if rt != nil {
		sess = rt.sessions[botID]
		if sess != nil {
			run = sess.activeRun
		}
	}
	runID := ""
	botName := h.botDisplayName(botID)
	if botID == spaceLeaderBotID {
		botName = h.spaceLeaderDisplayName(sp)
	}
	if run != nil {
		runID = run.runID
		botName = run.botName
	}

	for _, e := range events {
		e["t"] = now()
		if runID != "" {
			e["runId"] = runID
		}
		e["botId"] = botID
		e["botName"] = botName
		t, _ := e["type"].(string)
		switch t {
		case "mode_update", "commands_update", "config_update", "usage", "raw", "session_info":
			continue
		case "message_delta":
			if run != nil {
				if s, _ := e["text"].(string); s != "" {
					run.textBuf.WriteString(s)
				}
			}
		case "permission_request":
			if sess != nil {
				if rid, ok := e["requestId"].(string); ok {
					sess.pending[rid] = true
					liveChanged = true
				}
			}
		case "permission_resolved":
			if sess != nil {
				if rid, ok := e["requestId"].(string); ok {
					delete(sess.pending, rid)
					liveChanged = true
				}
			}
		case "turn_end":
			turnEnd = e
			continue
		}
		keep = append(keep, e)
	}
	h.spaceMu.Unlock()

	if len(keep) > 0 {
		h.emitSpace(spaceID, keep...)
	}
	if turnEnd != nil {
		h.finishSpaceRun(spaceID, botID, turnEnd)
	} else if liveChanged {
		h.pushSpaceLive(spaceID)
	}
}

func (h *Host) finishSpaceRun(spaceID, botID string, turnEnd Event) {
	h.spaceMu.Lock()
	rt := h.spaceRuntimes[spaceID]
	var run *spaceRun
	curCancelGen := 0
	if rt != nil {
		curCancelGen = rt.cancelGen
		if sess, ok := rt.sessions[botID]; ok {
			run = sess.activeRun
			sess.activeRun = nil
			if sess.status == "running" {
				sess.status = "ready"
			}
			sess.pending = map[string]bool{}
		}
	}
	h.spaceMu.Unlock()

	if run == nil {
		h.pushSpaceLive(spaceID)
		return
	}

	stopReason, _ := turnEnd["stopReason"].(string)
	errMsg, _ := turnEnd["error"].(string)
	endEv := Event{
		"type":       "bot_run_end",
		"runId":      run.runID,
		"botId":      run.botID,
		"botName":    run.botName,
		"stopReason": stopReason,
		"t":          now(),
	}
	if errMsg != "" {
		endEv["error"] = errMsg
	}
	if run.startedAt > 0 {
		endEv["durationMs"] = now() - run.startedAt
	}
	h.emitSpace(spaceID, endEv)

	// Refresh member's LastSeenSeq to include its own output.
	latestSeq := h.spaces.latestSeq(spaceID)
	h.spaces.setMemberState(spaceID, botID, func(s *SpaceMemberState) {
		if latestSeq > s.LastSeenSeq {
			s.LastSeenSeq = latestSeq
		}
	})

	// Update space preview from clean bot response text.
	rawOutput := run.textBuf.String()
	cleanOutput := stripSpaceDispatchBlocks(rawOutput)
	h.spaces.update(spaceID, func(sp *Space) {
		sp.UpdatedAt = now()
		if p := oneLine(cleanOutput, 80); p != "" {
			sp.Preview = run.botName + ": " + p
		}
	})
	h.pushSpaceLive(spaceID)

	// If cancelled globally, do not orchestrate further hops.
	if run.cancelGen != curCancelGen || stopReason == "cancelled" {
		return
	}

	// 1) If this was a Worker run inside a dispatch batch, report back to the batch.
	if run.batchID != "" {
		h.completeBatchWorker(spaceID, run.batchID, run.runID, cleanOutput, errMsg)
		return
	}

	// 2) If this was Lead finishing cleanly, inspect for structured <dispatch> directives.
	if run.isLead && stopReason == "end_turn" {
		sp, ok := h.spaces.get(spaceID)
		if !ok {
			return
		}
		dispatches := parseSpaceDispatches(rawOutput, sp, h.getSettings().Bots)
		if len(dispatches) == 0 {
			return
		}
		if run.hop >= maxSpaceHops {
			h.emitSpace(spaceID, Event{
				"type":  "notice",
				"level": "warn",
				"text":  fmt.Sprintf("已达到单轮协作调度上限（%d 跳），已停止继续派发，请人工指示下一步", maxSpaceHops),
				"t":     now(),
			})
			return
		}

		batchID := "batch-" + newID()
		type plannedWorker struct {
			runID string
			item  spaceDispatchItem
		}
		planned := make([]plannedWorker, 0, len(dispatches))
		batch := &spaceDispatchBatch{
			id:        batchID,
			spaceID:   spaceID,
			hop:       run.hop + 1,
			cancelGen: curCancelGen,
			results:   map[string]*spaceDispatchResult{},
		}
		for _, d := range dispatches {
			wid := "run-" + newID()
			planned = append(planned, plannedWorker{runID: wid, item: d})
			batch.results[wid] = &spaceDispatchResult{
				botID:   d.To,
				botName: h.botDisplayName(d.To),
				task:    d.Task,
			}
			batch.order = append(batch.order, wid)
		}

		h.spaceMu.Lock()
		rt2 := h.spaceRuntimeLocked(spaceID)
		if rt2.cancelGen != curCancelGen {
			h.spaceMu.Unlock()
			return
		}
		rt2.batches[batchID] = batch
		h.spaceMu.Unlock()

		// Record structured dispatch event for clean UI cards & reload fidelity.
		dispatchEntries := make([]map[string]any, 0, len(dispatches))
		for _, p := range planned {
			dispatchEntries = append(dispatchEntries, map[string]any{
				"runId":   p.runID,
				"botId":   p.item.To,
				"botName": h.botDisplayName(p.item.To),
				"task":    p.item.Task,
			})
		}
		h.emitSpace(spaceID, Event{
			"type":       "space_dispatch",
			"runId":      run.runID,
			"botId":      run.botID,
			"botName":    run.botName,
			"batchId":    batchID,
			"dispatches": dispatchEntries,
			"t":          now(),
		})

		// Launch each dispatched Worker bot.
		seq := h.spaces.latestSeq(spaceID)
		for _, p := range planned {
			pw := p
			go h.invokeSpaceBot(
				context.Background(),
				spaceID,
				pw.item.To,
				pw.runID,
				"dispatch",
				pw.item.Task,
				nil,
				run.hop+1,
				batchID,
				run.botName,
				seq,
			)
		}
	}
}

func (h *Host) recordBatchFailure(spaceID, batchID, runID, errMsg string) {
	if batchID == "" || runID == "" {
		return
	}
	h.completeBatchWorker(spaceID, batchID, runID, "", errMsg)
}

func (h *Host) completeBatchWorker(spaceID, batchID, runID, output, errMsg string) {
	h.spaceMu.Lock()
	rt := h.spaceRuntimes[spaceID]
	if rt == nil {
		h.spaceMu.Unlock()
		return
	}
	b := rt.batches[batchID]
	if b == nil || b.cancelGen != rt.cancelGen {
		h.spaceMu.Unlock()
		return
	}
	res := b.results[runID]
	if res == nil {
		h.spaceMu.Unlock()
		return
	}
	res.output = output
	res.errMsg = errMsg
	res.done = true

	allDone := true
	for _, r := range b.results {
		if !r.done {
			allDone = false
			break
		}
	}
	if !allDone {
		h.spaceMu.Unlock()
		return
	}
	delete(rt.batches, batchID)
	ordered := make([]spaceDispatchResult, 0, len(b.order))
	for _, rid := range b.order {
		if r := b.results[rid]; r != nil {
			ordered = append(ordered, *r)
		}
	}
	hop := b.hop
	h.spaceMu.Unlock()

	sp, ok := h.spaces.get(spaceID)
	if !ok {
		return
	}
	leadID := spaceLeaderTargetID(sp)
	if leadID == "" {
		return
	}
	var sb strings.Builder
	sb.WriteString("你之前派发的协作子任务已全部执行完毕，以下是各成员回报：\n\n")
	for _, r := range ordered {
		sb.WriteString(fmt.Sprintf("### @%s（任务：%s）\n", r.botName, oneLine(r.task, 80)))
		if r.errMsg != "" {
			sb.WriteString(fmt.Sprintf("状态：执行失败（%s）\n\n", r.errMsg))
		} else if strings.TrimSpace(r.output) != "" {
			sb.WriteString(truncateRunes(strings.TrimSpace(r.output), 2000) + "\n\n")
		} else {
			sb.WriteString("（无正文输出）\n\n")
		}
	}
	sb.WriteString("请综合以上结果给出清晰总结并回应用户；如仍有必要继续下一步协作，可在末尾输出新的 `<dispatch>` 派发块。")

	seq := h.spaces.latestSeq(spaceID)
	go h.invokeSpaceBot(context.Background(), spaceID, leadID, "run-"+newID(), "callback", sb.String(), nil, hop, "", "", seq)
}

func (h *Host) spaceSessionClosed(spaceID, botID, reason string) {
	h.spaceMu.Lock()
	rt := h.spaceRuntimes[spaceID]
	var run *spaceRun
	if rt != nil {
		if sess, ok := rt.sessions[botID]; ok {
			run = sess.activeRun
			if sess.connecting == nil {
				delete(rt.sessions, botID)
			}
		}
	}
	h.spaceMu.Unlock()

	if run != nil {
		msg := "成员会话中断了"
		if reason != "" {
			msg += "：" + reason
		}
		h.emitSpace(spaceID, Event{
			"type":       "bot_run_end",
			"runId":      run.runID,
			"botId":      run.botID,
			"botName":    run.botName,
			"stopReason": "error",
			"error":      msg,
			"t":          now(),
		})
		if run.batchID != "" {
			h.recordBatchFailure(spaceID, run.batchID, run.runID, msg)
		}
	}
	h.pushSpaceLive(spaceID)
}

func (h *Host) cancelSpace(ctx context.Context, spaceID string) error {
	h.spaceMu.Lock()
	rt := h.spaceRuntimes[spaceID]
	var runningBots []string
	if rt != nil {
		rt.cancelGen++
		rt.batches = map[string]*spaceDispatchBatch{}
		for botID, sess := range rt.sessions {
			if sess.status == "running" {
				runningBots = append(runningBots, botID)
			}
		}
	}
	h.spaceMu.Unlock()

	if len(runningBots) == 0 {
		return nil
	}
	sc, err := h.sidecar()
	if err != nil {
		return err
	}
	for _, botID := range runningBots {
		_ = sc.call(ctx, "cancel", map[string]any{"key": spaceSessionKey(spaceID, botID)}, nil)
	}
	return nil
}

func (h *Host) cancelSpaceBot(ctx context.Context, spaceID, botID string) error {
	sc, err := h.sidecar()
	if err != nil {
		return err
	}
	return sc.call(ctx, "cancel", map[string]any{"key": spaceSessionKey(spaceID, botID)}, nil)
}

func (h *Host) respondSpacePermission(ctx context.Context, spaceID, botID, requestID, optionID string) error {
	sc, err := h.sidecar()
	if err != nil {
		return err
	}
	params := map[string]any{
		"key":       spaceSessionKey(spaceID, botID),
		"requestId": requestID,
	}
	if optionID != "" {
		params["optionId"] = optionID
	}
	return sc.call(ctx, "permission", params, nil)
}

func (h *Host) closeAllSpaceSessions(reason string) {
	h.spaceMu.Lock()
	type pair struct{ spaceID, botID string }
	var pairs []pair
	for sid, rt := range h.spaceRuntimes {
		for bid := range rt.sessions {
			pairs = append(pairs, pair{sid, bid})
		}
	}
	h.spaceMu.Unlock()
	for _, p := range pairs {
		h.spaceSessionClosed(p.spaceID, p.botID, reason)
	}
}
