import { describe, expect, it } from "vitest";
import type { SpaceItem } from "./transcript";
import type { SpaceDispatchEntry, SpaceIndexItem } from "./types";
import {
  isSpaceLeaderActor,
  isSubAgentRunEntry,
  mergeSpaceDispatchEntries,
  partitionSpaceTimeline,
  SPACE_LEADER_BOT_ID,
  type SpaceLeaderRef,
  type SpaceTimelineEntry,
} from "./spaceVisibility";

const dedicatedSpace: SpaceLeaderRef = {
  leaderMode: "agent",
  leaderAgentId: "qoder",
  memberBotIds: ["bot-dev", "bot-qa"],
};

const botLeaderSpace: SpaceLeaderRef = {
  leaderMode: "bot",
  leadBotId: "bot-lead",
  memberBotIds: ["bot-lead", "bot-dev", "bot-qa"],
};

function makeSummary(overrides: Partial<SpaceIndexItem> & { itemId: string; kind: SpaceIndexItem["kind"] }): SpaceIndexItem {
  return {
    seqStart: 1,
    seqEnd: 1,
    t: 1000,
    updatedAt: 2000,
    shard: { path: "", size: 0, encoding: "", schemaVersion: 2, sealed: false },
    ...overrides,
  };
}

function makeBotRunEntry(opts: {
  id: string;
  botId: string;
  botName: string;
  source?: string;
  workerId?: string;
  instanceName?: string;
  dispatchedBy?: string;
  task?: string;
  dispatches?: SpaceDispatchEntry[];
  unhydrated?: boolean;
}): SpaceTimelineEntry {
  const summary = makeSummary({
    itemId: opts.id,
    kind: "bot_run",
    botId: opts.botId,
    botName: opts.botName,
    workerId: opts.workerId,
    instanceName: opts.instanceName,
    source: opts.source,
    dispatchedBy: opts.dispatchedBy,
    preview: opts.task,
  });
  if (opts.unhydrated) return { summary };
  const item: Extract<SpaceItem, { kind: "bot_run" }> = {
    kind: "bot_run",
    id: opts.id,
    botId: opts.botId,
    botName: opts.botName,
    workerId: opts.workerId,
    instanceName: opts.instanceName,
    source: opts.source,
    dispatchedBy: opts.dispatchedBy,
    task: opts.task,
    startedAt: 1000,
    end: null,
    segments: opts.dispatches?.length
      ? [{ kind: "dispatch", id: `disp-${opts.id}`, dispatches: opts.dispatches }]
      : [],
  };
  return { summary, item };
}

function makeUserEntry(id: string): SpaceTimelineEntry {
  return {
    summary: makeSummary({ itemId: id, kind: "user" }),
    item: { kind: "user", id, blocks: [{ type: "text", text: "hi" }], t: 1000 },
  };
}

describe("spaceVisibility", () => {
  it("identifies leader actors for dedicated-agent and bot-leader modes", () => {
    expect(isSpaceLeaderActor(dedicatedSpace, SPACE_LEADER_BOT_ID)).toBe(true);
    expect(isSpaceLeaderActor(dedicatedSpace, "bot-dev")).toBe(false);
    expect(isSpaceLeaderActor(dedicatedSpace, SPACE_LEADER_BOT_ID, "w-1")).toBe(false);

    expect(isSpaceLeaderActor(botLeaderSpace, "bot-lead")).toBe(true);
    expect(isSpaceLeaderActor(botLeaderSpace, "bot-lead", "w-1")).toBe(false);
    expect(isSpaceLeaderActor(botLeaderSpace, "bot-dev")).toBe(false);
  });

  it("hides leader-dispatched sub-agent runs while keeping user-mentioned member runs visible", () => {
    const entries: SpaceTimelineEntry[] = [
      makeUserEntry("u-1"),
      makeBotRunEntry({
        id: "r-lead-1",
        botId: SPACE_LEADER_BOT_ID,
        botName: "总调度",
        source: "lead",
        dispatches: [{ botId: "bot-dev", botName: "研发工程师", task: "改代码", runId: "r-dev-1" }],
      }),
      makeBotRunEntry({
        id: "r-dev-1",
        botId: "bot-dev",
        botName: "研发工程师",
        source: "dispatch",
        dispatchedBy: "总调度",
        task: "改代码",
      }),
      makeBotRunEntry({
        id: "r-lead-2",
        botId: SPACE_LEADER_BOT_ID,
        botName: "总调度",
        source: "callback",
      }),
      makeUserEntry("u-2"),
      makeBotRunEntry({
        id: "r-dev-mention",
        botId: "bot-dev",
        botName: "研发工程师",
        source: "mention",
      }),
    ];

    const res = partitionSpaceTimeline(entries, dedicatedSpace);
    expect(res.visibleEntries.map((e) => e.summary.itemId)).toEqual([
      "u-1",
      "r-lead-1",
      "r-lead-2",
      "u-2",
      "r-dev-mention",
    ]);
    expect(res.hiddenRunIds.has("r-dev-1")).toBe(true);
    expect(res.attachedDispatchesByRunId.size).toBe(0);
  });

  it("attaches space_wake handoffs to non-leader members onto the preceding visible run and keeps handoffs back to leader visible", () => {
    const entries: SpaceTimelineEntry[] = [
      makeUserEntry("u-1"),
      makeBotRunEntry({
        id: "r-lead-1",
        botId: SPACE_LEADER_BOT_ID,
        botName: "总调度",
        source: "lead",
      }),
      makeBotRunEntry({
        id: "r-dev-wake",
        botId: "bot-dev",
        botName: "研发工程师",
        source: "handoff",
        dispatchedBy: "总调度",
        task: "补齐接口",
      }),
      makeBotRunEntry({
        id: "r-qa-wake",
        botId: "bot-qa",
        botName: "测试验收官",
        source: "handoff",
        dispatchedBy: "研发工程师",
        task: "截图复测",
      }),
      makeBotRunEntry({
        id: "r-lead-back",
        botId: SPACE_LEADER_BOT_ID,
        botName: "总调度",
        source: "handoff",
        dispatchedBy: "测试验收官",
      }),
    ];

    const res = partitionSpaceTimeline(entries, dedicatedSpace);
    expect(res.visibleEntries.map((e) => e.summary.itemId)).toEqual(["u-1", "r-lead-1", "r-lead-back"]);
    expect(res.hiddenRunIds).toEqual(new Set(["r-dev-wake", "r-qa-wake"]));
    expect(res.attachedDispatchesByRunId.get("r-lead-1")).toEqual([
      { botId: "bot-dev", botName: "研发工程师", task: "补齐接口", runId: "r-dev-wake" },
      { botId: "bot-qa", botName: "测试验收官", task: "截图复测", runId: "r-qa-wake" },
    ]);
  });

  it("hides unhydrated v2 dispatched runs using summary.source without flashing", () => {
    const entries: SpaceTimelineEntry[] = [
      makeBotRunEntry({ id: "r-lead-1", botId: SPACE_LEADER_BOT_ID, botName: "总调度", source: "lead", unhydrated: true }),
      makeBotRunEntry({ id: "r-dev-1", botId: "bot-dev", botName: "研发工程师", source: "dispatch", task: "写代码", unhydrated: true }),
    ];

    expect(isSubAgentRunEntry(entries[1], dedicatedSpace)).toBe(true);
    const res = partitionSpaceTimeline(entries, dedicatedSpace);
    expect(res.visibleEntries.map((e) => e.summary.itemId)).toEqual(["r-lead-1"]);
    expect(res.attachedDispatchesByRunId.get("r-lead-1")).toEqual([
      { botId: "bot-dev", botName: "研发工程师", task: "写代码", runId: "r-dev-1" },
    ]);
  });

  it("keeps orphan sub-agent runs visible when no preceding visible bot run exists on the loaded page", () => {
    const entries: SpaceTimelineEntry[] = [
      makeBotRunEntry({ id: "r-dev-orphan", botId: "bot-dev", botName: "研发工程师", source: "dispatch" }),
    ];
    const res = partitionSpaceTimeline(entries, dedicatedSpace);
    expect(res.visibleEntries.map((e) => e.summary.itemId)).toEqual(["r-dev-orphan"]);
    expect(res.hiddenRunIds.size).toBe(0);
  });

  it("returns all entries untouched when showSubAgentRuns is enabled", () => {
    const entries: SpaceTimelineEntry[] = [
      makeBotRunEntry({ id: "r-lead-1", botId: SPACE_LEADER_BOT_ID, botName: "总调度", source: "lead" }),
      makeBotRunEntry({ id: "r-dev-1", botId: "bot-dev", botName: "研发工程师", source: "dispatch" }),
    ];
    const res = partitionSpaceTimeline(entries, dedicatedSpace, { showSubAgentRuns: true });
    expect(res.visibleEntries).toHaveLength(2);
    expect(res.hiddenRunIds.size).toBe(0);
  });

  it("deduplicates merged dispatch entries by runId", () => {
    const merged = mergeSpaceDispatchEntries(
      [{ botId: "bot-dev", botName: "研发工程师", task: "完整任务说明", runId: "r-1" }],
      [
        { botId: "bot-dev", botName: "研发工程师", task: "预览", runId: "r-1" },
        { botId: "bot-qa", botName: "测试验收官", task: "复测", runId: "r-2" },
      ],
    );
    expect(merged).toEqual([
      { botId: "bot-dev", botName: "研发工程师", task: "完整任务说明", runId: "r-1" },
      { botId: "bot-qa", botName: "测试验收官", task: "复测", runId: "r-2" },
    ]);
  });
});
