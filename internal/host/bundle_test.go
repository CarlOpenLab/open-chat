package host

import (
	"strings"
	"testing"
)

func TestBundlePreviewAndImport(t *testing.T) {
	h, api := newTestSpaceHost(t)

	payload := `{
	  "version": 1,
	  "bots": [
	    {
	      "key": "reviewer",
	      "name": "审查员",
	      "agentId": "claude-code",
	      "description": "只读审查",
	      "soul": "# 审查员\n你是代码审查员。",
	      "memory": "# 记忆\n只读。"
	    },
	    {
	      "name": "实现者",
	      "agentId": "codex",
	      "soul": "# 实现者\n你负责实现。"
	    }
	  ],
	  "spaces": [
	    {
	      "name": "交付组",
	      "members": ["reviewer", "实现者"],
	      "leader": "reviewer",
	      "soul": "# 空间守则\n先审查后实现。"
	    }
	  ]
	}`

	preview, err := api.PreviewBundle(payload)
	if err != nil {
		t.Fatalf("PreviewBundle: %v", err)
	}
	if len(preview.Bots) != 2 || len(preview.Spaces) != 1 {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if got := preview.Spaces[0].Members; len(got) != 2 || got[0] != "审查员" || got[1] != "实现者" {
		t.Fatalf("unexpected members: %v", got)
	}
	if preview.Payload != payload {
		t.Fatal("preview should return the fetched payload")
	}
	if len(h.getSettings().Bots) != 4 {
		t.Fatal("preview must not write bots")
	}

	result, err := api.ImportBundle(preview.Payload, "test")
	if err != nil {
		t.Fatalf("ImportBundle: %v", err)
	}
	if len(result.Bots) != 2 || len(result.Spaces) != 1 {
		t.Fatalf("unexpected import result: %+v", result)
	}
	for _, b := range result.Bots {
		if !strings.HasPrefix(b.ID, "bot-") {
			t.Fatalf("imported bot should get a local id: %+v", b)
		}
	}
	stored := h.getSettings().Bots
	if len(stored) != 6 {
		t.Fatalf("expected 4 existing + 2 imported bots, got %d", len(stored))
	}

	reviewerID := ""
	implementerID := ""
	for _, b := range result.Bots {
		switch b.Name {
		case "审查员":
			reviewerID = b.ID
		case "实现者":
			implementerID = b.ID
		}
	}
	if reviewerID == "" || implementerID == "" {
		t.Fatalf("import did not return both bots: %+v", result.Bots)
	}

	files, err := api.GetBotFiles(reviewerID)
	if err != nil {
		t.Fatalf("GetBotFiles: %v", err)
	}
	if !strings.Contains(files.Soul, "你是代码审查员") || !strings.Contains(files.Memory, "只读") {
		t.Fatalf("bot documents not imported: %+v", files)
	}

	sp := result.Spaces[0]
	if sp.LeaderMode != "bot" || sp.LeadBotID != reviewerID {
		t.Fatalf("leader not remapped: %+v", sp)
	}
	if len(sp.MemberBotIDs) != 2 {
		t.Fatalf("members not remapped: %+v", sp.MemberBotIDs)
	}
	for _, id := range sp.MemberBotIDs {
		if id != reviewerID && id != implementerID {
			t.Fatalf("member id was not remapped: %q", id)
		}
	}
	spaceFiles, err := api.GetSpaceFiles(sp.ID)
	if err != nil {
		t.Fatalf("GetSpaceFiles: %v", err)
	}
	if !strings.Contains(spaceFiles.Soul, "先审查后实现") {
		t.Fatalf("space soul not imported: %q", spaceFiles.Soul)
	}
}

func TestBundleRejectsUnsafeAndBrokenInput(t *testing.T) {
	_, api := newTestSpaceHost(t)

	cases := []struct {
		name    string
		payload string
		want    string
	}{
		{
			name:    "schedule",
			payload: `{"bots":[{"name":"定时","agentId":"codex","schedule":"every 5m"}]}`,
			want:    "schedule",
		},
		{
			name:    "unknown member",
			payload: `{"spaces":[{"name":"组","members":["nobody"]}]}`,
			want:    "找不到 Bot",
		},
		{
			name:    "space cwd",
			payload: `{"spaces":[{"name":"组","members":["x"],"cwd":"/tmp"}]}`,
			want:    "cwd",
		},
		{
			name:    "unknown leader agent",
			payload: `{"spaces":[{"name":"组","leaderAgentId":"missing"}]}`,
			want:    "leaderAgentId",
		},
		{
			name:    "empty document",
			payload: `{}`,
			want:    "没有 Bot 或协作空间",
		},
		{
			name:    "wrong version",
			payload: `{"version":9,"bots":[{"name":"x","agentId":"codex"}]}`,
			want:    "版本",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := api.PreviewBundle(tc.payload)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestBundleSourceQueue(t *testing.T) {
	h, api := newTestSpaceHost(t)

	h.QueueBundleSource(BundleSource{URL: "openchat://install?url=https%3A%2F%2Fexample.com%2Fb.ocbundle"})
	src := api.ConsumeBundleSource()
	if src == nil || src.URL != "https://example.com/b.ocbundle" {
		t.Fatalf("queued source: %+v", src)
	}
	if again := api.ConsumeBundleSource(); again != nil {
		t.Fatalf("source should be consumed once: %+v", again)
	}

	h.QueueBundleSource(BundleSource{URL: "file:///tmp/b.ocbundle"})
	if src := api.ConsumeBundleSource(); src != nil {
		t.Fatalf("file URLs must not be queued: %+v", src)
	}
}

func TestBundleSourceNormalization(t *testing.T) {
	got, ok := normalizeBundleSource(BundleSource{URL: "openchat://install?url=https%3A%2F%2Fexample.com%2Fb.ocbundle"})
	if !ok || got.URL != "https://example.com/b.ocbundle" {
		t.Fatalf("deep link: %+v %v", got, ok)
	}
	got, ok = normalizeBundleSource(BundleSource{URL: "file:///tmp/b.ocbundle"})
	if ok || got.URL != "" {
		t.Fatalf("file URLs must not be fetched: %+v %v", got, ok)
	}
	got, ok = normalizeBundleSource(BundleSource{Path: "/tmp/b.ocbundle"})
	if !ok || got.Path != "/tmp/b.ocbundle" {
		t.Fatalf("path: %+v %v", got, ok)
	}
	for method := range meshLocalOnlyMethods {
		if !meshLocalOnlyMethods[method] {
			t.Fatalf("%s should be local only", method)
		}
	}
}
