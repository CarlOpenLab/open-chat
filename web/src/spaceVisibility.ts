import type { SpaceItem } from "./transcript";
import type { Space, SpaceDispatchEntry, SpaceIndexItem } from "./types";

export const SPACE_LEADER_BOT_ID = "__leader__";

export type SpaceLeaderRef = Pick<Space, "leaderMode" | "leaderAgentId" | "leadBotId" | "memberBotIds">;

export interface SpaceTimelineEntry {
  summary: SpaceIndexItem;
  item?: SpaceItem;
}

export interface SpaceTimelinePartition<T extends SpaceTimelineEntry = SpaceTimelineEntry> {
  visibleEntries: T[];
  attachedDispatchesByRunId: Map<string, SpaceDispatchEntry[]>;
  hiddenRunIds: Set<string>;
}

/** Reports whether (botId, workerId) refers to the space's Leader actor (never a parallel worker instance). */
export function isSpaceLeaderActor(
  space: SpaceLeaderRef | null | undefined,
  botId?: string,
  workerId?: string,
): boolean {
  if (!space || !botId || workerId) return false;
  const dedicated = space.leaderMode === "agent" || (!space.leaderMode && Boolean(space.leaderAgentId));
  if (dedicated) return botId === SPACE_LEADER_BOT_ID;
  const leadId = space.leadBotId || space.memberBotIds?.[0] || "";
  return Boolean(leadId && botId === leadId);
}

/**
 * Reports whether a transcript entry is a background sub-agent run triggered by
 * internal delegation rather than directly by the user.
 *
 * Visibility rule ("who dispatched the work decides UI visibility"):
 * - User messages, Leader turns (`lead`, `callback`, `summarize`, handoffs back to Leader),
 *   and members explicitly `@mentioned` / interrupted by the user stay in the main chat.
 * - Sub-agent runs dispatched by Leader (`dispatch`) or handed off to non-Leader members
 *   via `space_wake` (`handoff`) fold into status buttons under the parent turn.
 */
export function isSubAgentRunEntry(
  entry: SpaceTimelineEntry,
  space: SpaceLeaderRef | null | undefined,
): boolean {
  if (entry.summary.kind !== "bot_run") return false;
  const run = entry.item?.kind === "bot_run" ? entry.item : undefined;
  const source = run?.source ?? entry.summary.source;
  const botId = run?.botId ?? entry.summary.botId;
  const workerId = run?.workerId ?? entry.summary.workerId;
  if (source === "dispatch") return true;
  if (source === "handoff") return !isSpaceLeaderActor(space, botId, workerId);
  return false;
}

function syntheticDispatchEntry(entry: SpaceTimelineEntry): SpaceDispatchEntry | null {
  const run = entry.item?.kind === "bot_run" ? entry.item : undefined;
  const botId = run?.botId ?? entry.summary.botId ?? "";
  const botName = run?.botName ?? entry.summary.botName ?? botId;
  const runId = run?.id ?? entry.summary.itemId;
  if (!botId || !runId) return null;
  const workerId = run?.workerId ?? entry.summary.workerId;
  const instanceName = run?.instanceName ?? entry.summary.instanceName;
  return {
    botId,
    botName,
    ...(workerId ? { workerId } : {}),
    ...(instanceName ? { instanceName } : {}),
    task: run?.task ?? entry.summary.preview ?? "",
    runId,
  };
}

/**
 * Partitions space timeline entries into visible main-chat entries and
 * background sub-agent runs attached to their originating visible turn's status bar.
 *
 * Invariant: a sub-agent run is hidden only if it is already represented by a
 * visible parent's `<dispatch>` block or attached to a preceding visible bot run,
 * so no running or historical sub-agent work can ever vanish silently.
 */
export function partitionSpaceTimeline<T extends SpaceTimelineEntry>(
  entries: T[],
  space: SpaceLeaderRef | null | undefined,
  opts?: { showSubAgentRuns?: boolean },
): SpaceTimelinePartition<T> {
  const attachedDispatchesByRunId = new Map<string, SpaceDispatchEntry[]>();
  const hiddenRunIds = new Set<string>();
  if (opts?.showSubAgentRuns) {
    return { visibleEntries: entries, attachedDispatchesByRunId, hiddenRunIds };
  }

  const visibleEntries: T[] = [];
  const representedRunIds = new Set<string>();
  let lastVisibleBotRunId: string | null = null;

  for (const entry of entries) {
    if (!isSubAgentRunEntry(entry, space)) {
      visibleEntries.push(entry);
      if (entry.summary.kind === "bot_run") {
        const id = entry.item?.id ?? entry.summary.itemId;
        lastVisibleBotRunId = id;
        if (entry.item?.kind === "bot_run") {
          for (const seg of entry.item.segments) {
            if (seg.kind !== "dispatch") continue;
            for (const d of seg.dispatches) {
              if (d.runId) representedRunIds.add(d.runId);
            }
          }
        }
      }
      continue;
    }

    const runId = entry.item?.id ?? entry.summary.itemId;
    if (representedRunIds.has(runId)) {
      hiddenRunIds.add(runId);
      continue;
    }

    if (lastVisibleBotRunId) {
      const synth = syntheticDispatchEntry(entry);
      if (synth) {
        const list = attachedDispatchesByRunId.get(lastVisibleBotRunId) ?? [];
        list.push(synth);
        attachedDispatchesByRunId.set(lastVisibleBotRunId, list);
        representedRunIds.add(runId);
        hiddenRunIds.add(runId);
        continue;
      }
    }

    // No preceding visible bot run to anchor this sub-agent run (e.g. paginated boundary):
    // keep it visible rather than hiding it without a status button.
    visibleEntries.push(entry);
  }

  return { visibleEntries, attachedDispatchesByRunId, hiddenRunIds };
}

/** Merges explicit `<dispatch>` entries with attached sub-agent runs, deduped by runId. */
export function mergeSpaceDispatchEntries(
  primary: SpaceDispatchEntry[],
  attached?: SpaceDispatchEntry[],
): SpaceDispatchEntry[] {
  if (!attached || attached.length === 0) return primary;
  if (primary.length === 0) return attached;
  const seen = new Set<string>();
  for (const d of primary) {
    if (d.runId) seen.add(d.runId);
  }
  const extra = attached.filter((d) => !d.runId || !seen.has(d.runId));
  return extra.length > 0 ? [...primary, ...extra] : primary;
}
