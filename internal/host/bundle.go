package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Bundle is the portable description of Bots and collaboration Spaces: what a
// web catalog serves and what a `.ocbundle` file holds. It intentionally has
// no schedule, cwd or permission fields; those stay local.
const (
	bundleSchemaVersion = 1
	maxBundleBytes      = 4 << 20
	maxBundleBots       = 50
	maxBundleSpaces     = 20
	maxBundleDocBytes   = 512 << 10
)

// BundleSource is where an import request came from: a deep link or a file.
type BundleSource struct {
	URL  string `json:"url,omitempty"`
	Path string `json:"path,omitempty"`
}

// Bundle is the import document. Only name and agentId (Bot) / members
// (Space) are required; everything else has a default.
type Bundle struct {
	Version int           `json:"version,omitempty"`
	Bots    []BundleBot   `json:"bots,omitempty"`
	Spaces  []BundleSpace `json:"spaces,omitempty"`
}

// BundleBot describes one Bot. `key` is only a reference used by Spaces.
type BundleBot struct {
	Key           string `json:"key,omitempty"`
	Name          string `json:"name"`
	AgentID       string `json:"agentId"`
	Description   string `json:"description,omitempty"`
	Avatar        string `json:"avatar,omitempty"`
	ModelConfigID string `json:"modelConfigId,omitempty"`
	ModelValue    string `json:"modelValue,omitempty"`
	Prompt        string `json:"prompt,omitempty"`
	Enabled       *bool  `json:"enabled,omitempty"`
	Soul          string `json:"soul,omitempty"`
	Memory        string `json:"memory,omitempty"`

	// Rejected on purpose: a bundle must not create an autonomous runner.
	Schedule string `json:"schedule,omitempty"`
}

// BundleSpace describes one collaboration Space. Members reference Bot keys
// (or unique Bot names). `leaderAgentId` switches to an agent leader.
type BundleSpace struct {
	Key           string   `json:"key,omitempty"`
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	Members       []string `json:"members,omitempty"`
	Leader        string   `json:"leader,omitempty"`
	LeaderAgentID string   `json:"leaderAgentId,omitempty"`
	LeaderName    string   `json:"leaderName,omitempty"`
	LeaderAvatar  string   `json:"leaderAvatar,omitempty"`
	Soul          string   `json:"soul,omitempty"`
	Memory        string   `json:"memory,omitempty"`

	// Rejected on purpose: the project directory belongs to the target machine.
	Cwd string `json:"cwd,omitempty"`
}

// BundlePreview is what the import dialog shows before writing anything.
type BundlePreview struct {
	Version  int                  `json:"version"`
	Bots     []BundleBotPreview   `json:"bots"`
	Spaces   []BundleSpacePreview `json:"spaces"`
	Warnings []string             `json:"warnings"`
	// Payload is the exact document the caller should pass back to
	// ImportBundle, so a remote URL is fetched only once.
	Payload string `json:"payload"`
}

type BundleBotPreview struct {
	Key            string `json:"key"`
	Name           string `json:"name"`
	AgentID        string `json:"agentId"`
	AgentName      string `json:"agentName,omitempty"`
	AgentAvailable bool   `json:"agentAvailable"`
	Description    string `json:"description,omitempty"`
	Avatar         string `json:"avatar,omitempty"`
	Soul           string `json:"soul,omitempty"`
	Memory         string `json:"memory,omitempty"`
}

type BundleSpacePreview struct {
	Key           string   `json:"key"`
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	Members       []string `json:"members"`
	LeaderName    string   `json:"leaderName,omitempty"`
	LeaderAgentID string   `json:"leaderAgentId,omitempty"`
	Soul          string   `json:"soul,omitempty"`
	Memory        string   `json:"memory,omitempty"`
}

// ImportResult lists what an import actually created.
type ImportResult struct {
	Bots   []Bot   `json:"bots"`
	Spaces []Space `json:"spaces"`
	Source string  `json:"source,omitempty"`
}

type resolvedBundle struct {
	version  int
	bots     []resolvedBot
	spaces   []resolvedSpace
	warnings []string
}

type resolvedBot struct {
	key    string
	bot    Bot
	soul   string
	memory string
}

type resolvedSpace struct {
	key           string
	name          string
	description   string
	memberKeys    []string
	leaderKey     string
	leaderAgentID string
	leaderName    string
	leaderAvatar  string
	soul          string
	memory        string
}

// PreviewBundle parses and validates a document without touching the data dir.
func (a *API) PreviewBundle(payload string) (BundlePreview, error) {
	b, err := parseBundle(payload)
	if err != nil {
		return BundlePreview{}, err
	}
	rb, err := a.h.resolveBundle(b)
	if err != nil {
		return BundlePreview{}, err
	}
	return a.h.previewBundle(rb, payload), nil
}

// PreviewBundleSource reads a document from a URL or a file, then previews it.
func (a *API) PreviewBundleSource(ctx context.Context, src BundleSource) (BundlePreview, error) {
	payload, err := a.h.readBundleSource(ctx, src)
	if err != nil {
		return BundlePreview{}, err
	}
	return a.PreviewBundle(payload)
}

// ImportBundle creates the Bots and Spaces of a document, remapping all IDs.
func (a *API) ImportBundle(payload, source string) (ImportResult, error) {
	b, err := parseBundle(payload)
	if err != nil {
		return ImportResult{}, err
	}
	rb, err := a.h.resolveBundle(b)
	if err != nil {
		return ImportResult{}, err
	}
	return a.h.importResolvedBundle(rb, source)
}

// ConsumeBundleSource returns the deep-link/file import queued before the page
// was ready, if any.
func (a *API) ConsumeBundleSource() *BundleSource {
	h := a.h
	h.bundleMu.Lock()
	defer h.bundleMu.Unlock()
	src := h.pendingBundle
	h.pendingBundle = nil
	return src
}

// QueueBundleSource remembers a deep link or file and notifies open pages.
func (h *Host) QueueBundleSource(src BundleSource) {
	normalized, ok := normalizeBundleSource(src)
	if !ok {
		return
	}
	h.bundleMu.Lock()
	h.pendingBundle = &normalized
	h.bundleMu.Unlock()
	h.opts.Push(Push{Kind: "bundle_source", BundleSource: &normalized})
}

// QueueBundlePaths queues the first associated bundle among dropped/opened files.
func (h *Host) QueueBundlePaths(paths []string) {
	for _, p := range paths {
		if strings.EqualFold(filepath.Ext(p), ".ocbundle") {
			h.QueueBundleSource(BundleSource{Path: p})
			return
		}
	}
}

func normalizeBundleSource(src BundleSource) (BundleSource, bool) {
	raw := strings.TrimSpace(src.URL)
	if raw != "" {
		u, err := url.Parse(raw)
		if err == nil {
			if strings.EqualFold(u.Scheme, "openchat") {
				// openchat://install?url=https%3A%2F%2F...
				if target := strings.TrimSpace(u.Query().Get("url")); target != "" {
					return normalizeBundleSource(BundleSource{URL: target})
				}
				return BundleSource{}, false
			}
			if u.Scheme == "http" || u.Scheme == "https" {
				return BundleSource{URL: raw}, true
			}
		}
		return BundleSource{}, false
	}
	p := strings.TrimSpace(src.Path)
	if p == "" {
		return BundleSource{}, false
	}
	return BundleSource{Path: p}, true
}

func parseBundle(payload string) (Bundle, error) {
	if strings.TrimSpace(payload) == "" {
		return Bundle{}, errors.New("导入内容为空")
	}
	if len(payload) > maxBundleBytes {
		return Bundle{}, fmt.Errorf("导入内容超过 %d MB", maxBundleBytes>>20)
	}
	var b Bundle
	if err := json.Unmarshal([]byte(payload), &b); err != nil {
		return Bundle{}, fmt.Errorf("JSON 解析失败：%w", err)
	}
	if b.Version == 0 {
		b.Version = bundleSchemaVersion
	}
	if b.Version != bundleSchemaVersion {
		return Bundle{}, fmt.Errorf("不支持的 bundle 版本：%d", b.Version)
	}
	return b, nil
}

func (h *Host) resolveBundle(b Bundle) (resolvedBundle, error) {
	out := resolvedBundle{version: b.Version}
	if len(b.Bots) == 0 && len(b.Spaces) == 0 {
		return out, errors.New("导入内容里没有 Bot 或协作空间")
	}
	if len(b.Bots) > maxBundleBots {
		return out, fmt.Errorf("一次最多导入 %d 个 Bot", maxBundleBots)
	}
	if len(b.Spaces) > maxBundleSpaces {
		return out, fmt.Errorf("一次最多导入 %d 个协作空间", maxBundleSpaces)
	}

	keySet := map[string]bool{}
	names := map[string]string{}
	ambiguous := map[string]bool{}
	for i, bb := range b.Bots {
		name := strings.TrimSpace(bb.Name)
		if name == "" {
			return out, fmt.Errorf("第 %d 个 Bot 缺少 name", i+1)
		}
		agentID := strings.TrimSpace(bb.AgentID)
		if agentID == "" {
			return out, fmt.Errorf("Bot「%s」缺少 agentId", name)
		}
		if strings.TrimSpace(bb.Schedule) != "" {
			return out, fmt.Errorf("Bot「%s」不能用导入设置 schedule，请在界面里单独开启", name)
		}
		if err := checkBundleDoc("Bot「"+name+"」", "soul", bb.Soul); err != nil {
			return out, err
		}
		if err := checkBundleDoc("Bot「"+name+"」", "memory", bb.Memory); err != nil {
			return out, err
		}
		key := strings.TrimSpace(bb.Key)
		if key == "" {
			key = name
		}
		if keySet[key] {
			return out, fmt.Errorf("重复的 Bot key：%s", key)
		}
		keySet[key] = true
		if _, ok := names[name]; ok {
			ambiguous[name] = true
		} else {
			names[name] = key
		}
		enabled := true
		if bb.Enabled != nil {
			enabled = *bb.Enabled
		}
		out.bots = append(out.bots, resolvedBot{
			key: key,
			bot: Bot{
				Name:          name,
				AgentID:       agentID,
				Description:   strings.TrimSpace(bb.Description),
				Avatar:        strings.TrimSpace(bb.Avatar),
				ModelConfigID: strings.TrimSpace(bb.ModelConfigID),
				ModelValue:    strings.TrimSpace(bb.ModelValue),
				Prompt:        strings.TrimSpace(bb.Prompt),
				Enabled:       enabled,
			},
			soul:   bb.Soul,
			memory: bb.Memory,
		})
		if a, ok := h.agent(agentID); !ok {
			out.warnings = append(out.warnings, fmt.Sprintf("Bot「%s」绑定的 Agent %s 在本机不存在，导入后请改成已安装的 Agent", name, agentID))
		} else if !a.Available {
			out.warnings = append(out.warnings, fmt.Sprintf("Bot「%s」绑定的 Agent %s 本机暂不可用", name, a.Name))
		}
	}
	for name := range ambiguous {
		delete(names, name)
	}

	resolve := func(ref string) (string, error) {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return "", nil
		}
		if keySet[ref] {
			return ref, nil
		}
		if key, ok := names[ref]; ok {
			return key, nil
		}
		if ambiguous[ref] {
			return "", fmt.Errorf("Bot 名称「%s」在导入内容里不唯一，请用 key 引用", ref)
		}
		return "", fmt.Errorf("找不到 Bot「%s」", ref)
	}

	for i, bs := range b.Spaces {
		name := strings.TrimSpace(bs.Name)
		if name == "" {
			return out, fmt.Errorf("第 %d 个协作空间缺少 name", i+1)
		}
		if strings.TrimSpace(bs.Cwd) != "" {
			return out, fmt.Errorf("协作空间「%s」不能用导入指定 cwd，请导入后在本机选择目录", name)
		}
		if err := checkBundleDoc("协作空间「"+name+"」", "soul", bs.Soul); err != nil {
			return out, err
		}
		if err := checkBundleDoc("协作空间「"+name+"」", "memory", bs.Memory); err != nil {
			return out, err
		}
		rs := resolvedSpace{
			key:           strings.TrimSpace(bs.Key),
			name:          name,
			description:   strings.TrimSpace(bs.Description),
			leaderAgentID: strings.TrimSpace(bs.LeaderAgentID),
			leaderName:    strings.TrimSpace(bs.LeaderName),
			leaderAvatar:  strings.TrimSpace(bs.LeaderAvatar),
			soul:          bs.Soul,
			memory:        bs.Memory,
		}
		if rs.key == "" {
			rs.key = name
		}
		seen := map[string]bool{}
		for _, raw := range bs.Members {
			key, err := resolve(raw)
			if err != nil {
				return out, fmt.Errorf("协作空间「%s」：%w", name, err)
			}
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			rs.memberKeys = append(rs.memberKeys, key)
		}
		if rs.leaderAgentID != "" {
			if _, ok := h.agent(rs.leaderAgentID); !ok {
				return out, fmt.Errorf("协作空间「%s」的 leaderAgentId 不存在：%s", name, rs.leaderAgentID)
			}
			if rs.leaderName == "" {
				rs.leaderName = "Leader"
			}
			out.spaces = append(out.spaces, rs)
			continue
		}
		if len(rs.memberKeys) == 0 {
			return out, fmt.Errorf("协作空间「%s」需要至少 1 个成员，或指定 leaderAgentId", name)
		}
		lead, err := resolve(bs.Leader)
		if err != nil {
			return out, fmt.Errorf("协作空间「%s」：%w", name, err)
		}
		if lead == "" {
			lead = rs.memberKeys[0]
		}
		if !seen[lead] {
			rs.memberKeys = append([]string{lead}, rs.memberKeys...)
		}
		rs.leaderKey = lead
		out.spaces = append(out.spaces, rs)
	}
	return out, nil
}

func checkBundleDoc(what, field, v string) error {
	if len(v) > maxBundleDocBytes {
		return fmt.Errorf("%s 的 %s 超过 %d KB", what, field, maxBundleDocBytes>>10)
	}
	return nil
}

func (h *Host) previewBundle(rb resolvedBundle, payload string) BundlePreview {
	out := BundlePreview{
		Version:  rb.version,
		Bots:     make([]BundleBotPreview, 0, len(rb.bots)),
		Spaces:   make([]BundleSpacePreview, 0, len(rb.spaces)),
		Warnings: append([]string{}, rb.warnings...),
		Payload:  payload,
	}
	botNames := map[string]string{}
	for _, b := range rb.bots {
		agent, known := h.agent(b.bot.AgentID)
		out.Bots = append(out.Bots, BundleBotPreview{
			Key:            b.key,
			Name:           b.bot.Name,
			AgentID:        b.bot.AgentID,
			AgentName:      agent.Name,
			AgentAvailable: known && agent.Available,
			Description:    b.bot.Description,
			Avatar:         b.bot.Avatar,
			Soul:           b.soul,
			Memory:         b.memory,
		})
		botNames[b.key] = b.bot.Name
	}
	for _, s := range rb.spaces {
		members := make([]string, 0, len(s.memberKeys))
		for _, key := range s.memberKeys {
			if name := botNames[key]; name != "" {
				members = append(members, name)
			} else {
				members = append(members, key)
			}
		}
		leader := s.leaderName
		if s.leaderKey != "" {
			leader = botNames[s.leaderKey]
		}
		out.Spaces = append(out.Spaces, BundleSpacePreview{
			Key:           s.key,
			Name:          s.name,
			Description:   s.description,
			Members:       members,
			LeaderName:    leader,
			LeaderAgentID: s.leaderAgentID,
			Soul:          s.soul,
			Memory:        s.memory,
		})
	}
	return out
}

func (h *Host) importResolvedBundle(rb resolvedBundle, source string) (ImportResult, error) {
	h.settingsWriteMu.Lock()
	defer h.settingsWriteMu.Unlock()

	current := h.getSettings()
	used := make(map[string]bool, len(current.Bots))
	for _, b := range current.Bots {
		used[b.ID] = true
	}
	created := make([]Bot, 0, len(rb.bots))
	keyToID := map[string]string{}
	for _, r := range rb.bots {
		b := r.bot
		for {
			b.ID = "bot-" + newID()
			if !used[b.ID] {
				break
			}
		}
		used[b.ID] = true
		created = append(created, b)
		keyToID[r.key] = b.ID
	}

	next := current
	next.Bots = append(append([]Bot(nil), current.Bots...), created...)
	normalized, err := normalizeBots(next.Bots)
	if err != nil {
		return ImportResult{}, err
	}
	next.Bots = normalized
	if _, err := h.writeSettings(next); err != nil {
		return ImportResult{}, err
	}

	createdIDs := make([]string, 0, len(created))
	for _, b := range created {
		createdIDs = append(createdIDs, b.ID)
	}
	fail := func(err error, spaceIDs []string) (ImportResult, error) {
		h.rollbackBundleImport(createdIDs, spaceIDs)
		return ImportResult{}, err
	}

	for _, r := range rb.bots {
		if r.soul == "" && r.memory == "" {
			continue
		}
		id := keyToID[r.key]
		files, err := h.ensureBotFiles(id)
		if err != nil {
			return fail(err, nil)
		}
		soul, memory := files.Soul, files.Memory
		if r.soul != "" {
			soul = r.soul
		}
		if r.memory != "" {
			memory = r.memory
		}
		if _, err := h.saveBotFiles(id, soul, memory); err != nil {
			return fail(err, nil)
		}
	}

	spaces := make([]Space, 0, len(rb.spaces))
	spaceIDs := make([]string, 0, len(rb.spaces))
	for _, rs := range rb.spaces {
		members := make([]string, 0, len(rs.memberKeys))
		for _, key := range rs.memberKeys {
			if id := keyToID[key]; id != "" {
				members = append(members, id)
			}
		}
		in := SpaceInput{
			Name:          rs.name,
			Description:   rs.description,
			LeaderName:    rs.leaderName,
			LeaderAvatar:  rs.leaderAvatar,
			LeaderAgentID: rs.leaderAgentID,
			MemberBotIDs:  members,
			LeaderMode:    "bot",
			LeadBotID:     keyToID[rs.leaderKey],
		}
		if rs.leaderAgentID != "" {
			in.LeaderMode = "agent"
			in.LeadBotID = ""
		}
		sp, err := h.createSpace(in)
		if err != nil {
			return fail(err, spaceIDs)
		}
		spaceIDs = append(spaceIDs, sp.ID)
		if rs.soul != "" || rs.memory != "" {
			files, ferr := h.ensureSpaceFiles(sp)
			if ferr != nil {
				return fail(ferr, spaceIDs)
			}
			soul, memory := files.Soul, files.Memory
			if rs.soul != "" {
				soul = rs.soul
			}
			if rs.memory != "" {
				memory = rs.memory
			}
			if _, err := h.saveSpaceFiles(sp.ID, soul, memory); err != nil {
				return fail(err, spaceIDs)
			}
		}
		spaces = append(spaces, sp)
	}

	result := ImportResult{Spaces: spaces, Source: source}
	byID := map[string]Bot{}
	for _, b := range normalized {
		byID[b.ID] = b
	}
	for _, id := range createdIDs {
		if b, ok := byID[id]; ok {
			result.Bots = append(result.Bots, b)
		}
	}
	return result, nil
}

func (h *Host) rollbackBundleImport(botIDs, spaceIDs []string) {
	for _, id := range spaceIDs {
		_ = h.deleteSpace(id)
	}
	if len(botIDs) == 0 {
		return
	}
	drop := map[string]bool{}
	for _, id := range botIDs {
		drop[id] = true
	}
	current := h.getSettings()
	keep := make([]Bot, 0, len(current.Bots))
	for _, b := range current.Bots {
		if !drop[b.ID] {
			keep = append(keep, b)
		}
	}
	current.Bots = keep
	_, _ = h.writeSettings(current)
	for _, id := range botIDs {
		if dir, err := h.botDir(id); err == nil {
			_ = os.RemoveAll(dir)
		}
	}
}

func (h *Host) readBundleSource(ctx context.Context, src BundleSource) (string, error) {
	normalized, ok := normalizeBundleSource(src)
	if !ok {
		return "", errors.New("不支持的导入来源")
	}
	if normalized.Path != "" {
		return readBundleFile(normalized.Path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, normalized.URL, nil)
	if err != nil {
		return "", fmt.Errorf("无效的 bundle 地址：%w", err)
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return "", fmt.Errorf("下载 bundle 失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 bundle 失败：HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBundleBytes+1))
	if err != nil {
		return "", fmt.Errorf("读取 bundle 失败：%w", err)
	}
	if len(data) > maxBundleBytes {
		return "", fmt.Errorf("bundle 超过 %d MB", maxBundleBytes>>20)
	}
	return string(data), nil
}

func readBundleFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("读取 bundle 失败：%w", err)
	}
	if info.IsDir() {
		return "", errors.New("bundle 路径是目录")
	}
	if info.Size() > maxBundleBytes {
		return "", fmt.Errorf("bundle 超过 %d MB", maxBundleBytes>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("读取 bundle 失败：%w", err)
	}
	return string(data), nil
}
