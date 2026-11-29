<script setup lang="ts">
import {
  DeleteOutlined,
  MenuUnfoldOutlined,
  MoreOutlined,
  PushpinFilled,
  PushpinOutlined,
  SettingOutlined,
  WarningOutlined,
} from "@antdv-next/icons";
import { Sender } from "@antdv-next/x";
import type { SenderRef } from "@antdv-next/x";
import type { SlotConfigType } from "@antdv-next/x/dist/sender/interface";
import { MessageScroller } from "@antdv-next/x-pro";
import type { MessageScrollerRef } from "@antdv-next/x-pro";
import { Icon } from "@iconify/vue";
import { Dropdown, Image, Modal, Tooltip, message } from "antdv-next";
import { computed, h, nextTick, ref, watch } from "vue";
import {
  LEADER_BOT_ID,
  activeSpace,
  activeSpaceMembersLive,
  activeSpaceSession,
  activeSpaceTranscript,
  archiveSpace,
  archiveSpaceSession,
  botById,
  cancelSpaceBot,
  cancelSpaceSession,
  deleteSpace,
  deleteSpaceSession,
  isMac,
  newSpaceSession,
  openSpaceDialog,
  pinSpace,
  renameSpaceSession,
  respondSpace,
  selectSpace,
  selectSpaceSession,
  sendSpace,
  store,
} from "../store";
import {
  spaceBotAnswerText,
  stripSpaceDispatchBlocks,
  userText,
  type Segment,
  type SpaceItem,
} from "../transcript";
import type { Block, PermissionOption, SpaceMention, ToolCall } from "../types";
import BotAvatar from "./BotAvatar.vue";
import PlanCard from "./PlanCard.vue";
import ReasoningBlock from "./ReasoningBlock.vue";
import TextBlock from "./TextBlock.vue";
import ToolChain from "./ToolChain.vue";
import WindowControls from "./WindowControls.vue";

const space = computed(() => activeSpace.value!);
const session = computed(() => activeSpaceSession.value);
const sessionId = computed(() => store.activeSpaceSessionId ?? "");
const transcript = computed(() => activeSpaceTranscript.value);
const isDedicatedLeaderSpace = computed(
  () => space.value.leaderMode === "agent" || (!space.value.leaderMode && Boolean(space.value.leaderAgentId)),
);
const membersLive = activeSpaceMembersLive;

const leadMember = computed(() => membersLive.value.find((m) => m.isLead) ?? membersLive.value[0] ?? null);
const runningMembers = computed(() =>
  membersLive.value.filter((m) => m.status === "running" || m.status === "connecting"),
);
const anyRunning = computed(() => runningMembers.value.length > 0);
const loadingHistory = computed(() => Boolean(store.spaceLoading[space.value.id]) && !transcript.value);
const items = computed(() => transcript.value?.items ?? []);

const scroller = ref<MessageScrollerRef | null>(null);
const following = ref(true);
const canScroll = ref(false);
const deleteOpen = ref(false);
const copiedItemId = ref<string | null>(null);

const draft = computed({
  get: () => (sessionId.value ? store.spaceDrafts[sessionId.value] ?? "" : ""),
  set: (v: string) => {
    if (sessionId.value) store.spaceDrafts[sessionId.value] = v;
  },
});

// ------------------------------------------------------------ 会话（频道话题）管理

const renameOpen = ref(false);
const renameValue = ref("");
const renameBusy = ref(false);
const archiveSessionOpen = ref(false);
const deleteSessionOpen = ref(false);
const sessionActionBusy = ref(false);

const activeSessions = computed(() => (space.value.sessions ?? []).filter((s) => !s.archived));

const sessionMenu = computed(() => ({
  items: [
    ...activeSessions.value.map((s) => ({
      key: s.id,
      label: s.id === sessionId.value ? `● # ${s.name}` : `# ${s.name}`,
    })),
    { type: "divider" as const },
    { key: "__new", label: "新建会话" },
    { key: "__rename", label: "重命名当前会话", disabled: !session.value },
    {
      key: "__archive",
      label: session.value?.archived ? "恢复当前会话" : "归档当前会话",
      disabled: !session.value || (!session.value.archived && activeSessions.value.length <= 1),
    },
    { key: "__delete", label: "删除当前会话", danger: true, disabled: (space.value.sessions?.length ?? 0) <= 1 },
  ],
  onClick: ({ key }: { key: string }) => {
    if (key === "__new") {
      void newSpaceSession(space.value.id).then(() => message.success("已新建会话"));
    } else if (key === "__rename") {
      renameValue.value = session.value?.name ?? "";
      renameOpen.value = true;
    } else if (key === "__archive") {
      if (!session.value) return;
      if (session.value.archived) {
        void confirmArchiveSession();
      } else if (activeSessions.value.length <= 1) {
        message.warning("空间至少保留一个活跃会话");
      } else {
        archiveSessionOpen.value = true;
      }
    } else if (key === "__delete") {
      if ((space.value.sessions?.length ?? 0) <= 1) {
        message.warning("空间至少保留一个会话");
      } else {
        deleteSessionOpen.value = true;
      }
    } else if (key !== sessionId.value) {
      void selectSpaceSessionById(key);
    }
  },
}));

async function selectSpaceSessionById(sid: string) {
  try {
    await selectSpaceSession(space.value.id, sid);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

async function submitRename() {
  const name = renameValue.value.trim();
  if (!name || !session.value || renameBusy.value) return;
  renameBusy.value = true;
  try {
    await renameSpaceSession(space.value.id, session.value.id, name);
    renameOpen.value = false;
    message.success("已重命名会话");
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  } finally {
    renameBusy.value = false;
  }
}

async function confirmArchiveSession() {
  const cur = session.value;
  if (!cur || sessionActionBusy.value) return;
  const nextArchived = !cur.archived;
  if (nextArchived && activeSessions.value.length <= 1) {
    archiveSessionOpen.value = false;
    message.warning("空间至少保留一个活跃会话");
    return;
  }
  sessionActionBusy.value = true;
  try {
    await archiveSpaceSession(space.value.id, cur.id, nextArchived);
    archiveSessionOpen.value = false;
    message.success(nextArchived ? "已归档会话" : "已恢复会话");
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  } finally {
    sessionActionBusy.value = false;
  }
}

async function confirmDeleteSession() {
  const sid = sessionId.value;
  if (!sid || sessionActionBusy.value) return;
  if ((space.value.sessions?.length ?? 0) <= 1) {
    deleteSessionOpen.value = false;
    message.warning("空间至少保留一个会话");
    return;
  }
  sessionActionBusy.value = true;
  try {
    await deleteSpaceSession(space.value.id, sid);
    deleteSessionOpen.value = false;
    message.success("已删除会话");
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  } finally {
    sessionActionBusy.value = false;
  }
}


// Stable Sender props & IME composition guard
const senderRef = ref<SenderRef | null>(null);
const senderAutoSize = { minRows: 1, maxRows: 10 };
const sendKey = computed(() => (store.settings?.sendKey === "enter" ? "enter" : "shiftEnter"));
const senderPlaceholder = computed(() => {
  const chan = session.value?.name || space.value.name;
  const lead = leadMember.value?.botName || "超管";
  return `发送消息到 #${chan}（默认由 ${lead} 统筹，输入 @ 指定成员）…`;
});
const composing = ref(false);
let lastCompositionEndAt = 0;

function onCompositionStart() {
  composing.value = true;
}

function onCompositionEnd() {
  composing.value = false;
  lastCompositionEndAt = performance.now();
  updateMentionTrigger(draft.value);
}

function isImeComposing(e: KeyboardEvent) {
  return (
    composing.value ||
    e.isComposing ||
    e.keyCode === 229 ||
    performance.now() - lastCompositionEndAt < 100
  );
}

const attachedImages = ref<Extract<Block, { type: "image" }>[]>([]);
const imageInput = ref<HTMLInputElement | null>(null);

// @ Mention autocomplete state (supports Space Super-Admin Leader Bot and Worker Bots)
interface MentionTarget {
  id: string;
  name: string;
  description?: string;
  avatar?: string;
  agentId?: string;
  agentName?: string;
  isLead: boolean;
}

const mentionOpen = ref(false);
const mentionQuery = ref("");
const mentionIndex = ref(0);
const mentionRange = ref<{ start: number; end: number } | null>(null);

const mentionTargets = computed<MentionTarget[]>(() => {
  const list: MentionTarget[] = [];
  if (isDedicatedLeaderSpace.value && space.value.leaderAgentId) {
    const a = store.agents.find((x) => x.id === space.value.leaderAgentId);
    list.push({
      id: LEADER_BOT_ID,
      name: space.value.leaderName || "超管",
      description: `空间超管 · ${a?.name || space.value.leaderAgentId}`,
      avatar: space.value.leaderAvatar || "",
      agentId: space.value.leaderAgentId,
      agentName: a?.name || space.value.leaderAgentId,
      isLead: true,
    });
  }
  for (const id of space.value.memberBotIds ?? []) {
    const b = botById(id);
    if (!b) continue;
    const a = store.agents.find((x) => x.id === b.agentId);
    list.push({
      id: b.id,
      name: b.name,
      description: b.description || a?.name || b.agentId,
      avatar: b.avatar,
      agentId: b.agentId,
      agentName: a?.name || b.agentId,
      isLead: !isDedicatedLeaderSpace.value && b.id === space.value.leadBotId,
    });
  }
  return list;
});

const filteredMentionTargets = computed(() => {
  const q = mentionQuery.value.trim().toLowerCase();
  const list = mentionTargets.value;
  if (!q) return list;
  return list.filter(
    (b) =>
      b.name.toLowerCase().includes(q) ||
      b.id.toLowerCase().includes(q) ||
      (b.description ?? "").toLowerCase().includes(q),
  );
});

watch(filteredMentionTargets, (list) => {
  if (mentionIndex.value >= list.length) mentionIndex.value = 0;
});

function updateMentionTrigger(val: string) {
  const match = /(?:^|[\s\u3000])@([^\s@]*)$/.exec(val);
  if (!match) {
    mentionOpen.value = false;
    mentionRange.value = null;
    return;
  }
  const query = match[1] ?? "";
  const atPos = val.lastIndexOf("@");
  mentionQuery.value = query;
  mentionRange.value = { start: atPos, end: val.length };
  mentionOpen.value = filteredMentionTargets.value.length > 0;
  mentionIndex.value = 0;
}

function onDraftChange(val: string, _event?: Event, slotConfig?: SlotConfigType[]) {
  draft.value = val;
  lastEditorValue = val;
  draftSlots.value = slotConfig ?? [];
  if (!composing.value) {
    updateMentionTrigger(val);
  }
}

// @ 提及在 Sender 里以 tag 标识渲染：slot 模式（ProseMirror 受控）。
const draftSlots = ref<SlotConfigType[]>([]);
let lastEditorValue: string | null = null;

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function tokenizeDraft(val: string): SlotConfigType[] {
  if (!val) return [];
  const names = [...new Set(mentionTargets.value.map((t) => t.name).filter(Boolean))].sort(
    (a, b) => b.length - a.length,
  );
  if (!names.length) return [{ type: "text", value: val }];
  const re = new RegExp(`(^|[\\s\\u3000])@(${names.map(escapeRegExp).join("|")})(?=$|[\\s\\u3000])`, "g");
  const segs: SlotConfigType[] = [];
  let last = 0;
  let idx = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(val))) {
    const pre = val.slice(last, m.index) + (m[1] ?? "");
    const prevIsTag = segs.length > 0 && segs[segs.length - 1].type === "tag";
    if (pre && !(prevIsTag && /^[\s\u3000]+$/.test(pre))) {
      segs.push({ type: "text", value: prevIsTag ? pre.replace(/^[ \u3000]/, "") : pre });
    }
    const name = m[2];
    segs.push({
      type: "tag",
      key: `mention-${idx++}`,
      props: { label: `@${name}`, value: `@${name}` },
      formatResult: () => `@${name} `,
    });
    last = m.index + m[0].length;
  }
  const rest = val.slice(last);
  const lastIsTag = segs.length > 0 && segs[segs.length - 1].type === "tag";
  const cleanRest = lastIsTag ? rest.replace(/^[ \u3000]/, "") : rest;
  if (cleanRest) segs.push({ type: "text", value: cleanRest });
  return segs;
}

watch(
  draft,
  (val) => {
    if (val === lastEditorValue) {
      lastEditorValue = null;
      return;
    }
    draftSlots.value = tokenizeDraft(val);
  },
  { immediate: true },
);

// Reset transient UI state when switching space or session
watch([() => space.value.id, sessionId], () => {
  following.value = true;
  mentionOpen.value = false;
  mentionRange.value = null;
  attachedImages.value = [];
  expandedActivity.value = {};
  expandedDispatch.value = {};
  lastEditorValue = null;
  draftSlots.value = tokenizeDraft(draft.value);
  void nextTick(() => updateScrollable());
});

function insertMentionName(targetName: string) {
  const cur = draft.value;
  const range = mentionRange.value;
  if (range && mentionOpen.value) {
    const before = cur.slice(0, range.start);
    const after = cur.slice(range.end);
    draft.value = `${before}@${targetName}${after}`;
  } else {
    const sep = cur && !/\s$/.test(cur) ? " " : "";
    draft.value = `${cur}${sep}@${targetName}`;
  }
  mentionOpen.value = false;
  mentionRange.value = null;
  void nextTick(() => {
    senderRef.value?.focus({ cursor: "end" });
  });
}

function openMentionPicker() {
  const cur = draft.value;
  const sep = cur && !/\s$/.test(cur) ? " " : "";
  const next = `${cur}${sep}@`;
  draft.value = next;
  updateMentionTrigger(next);
  void nextTick(() => {
    senderRef.value?.focus({ cursor: "end" });
  });
}

function onComposerKeydownCapture(e: KeyboardEvent) {
  if (isImeComposing(e)) return;
  if (!mentionOpen.value || filteredMentionTargets.value.length === 0) return;
  if (e.key === "ArrowDown") {
    e.preventDefault();
    e.stopPropagation();
    mentionIndex.value = (mentionIndex.value + 1) % filteredMentionTargets.value.length;
    return;
  }
  if (e.key === "ArrowUp") {
    e.preventDefault();
    e.stopPropagation();
    mentionIndex.value =
      (mentionIndex.value - 1 + filteredMentionTargets.value.length) % filteredMentionTargets.value.length;
    return;
  }
  if (e.key === "Enter" || e.key === "Tab") {
    e.preventDefault();
    e.stopPropagation();
    const chosen = filteredMentionTargets.value[mentionIndex.value];
    if (chosen) insertMentionName(chosen.name);
    return;
  }
  if (e.key === "Escape") {
    e.preventDefault();
    e.stopPropagation();
    mentionOpen.value = false;
  }
}

function onComposerKeydown(e: KeyboardEvent): void | false {
  if (isImeComposing(e)) {
    if (e.key === "Enter") return false;
    return;
  }
  if (mentionOpen.value && filteredMentionTargets.value.length > 0) {
    if (e.key === "ArrowDown" || e.key === "ArrowUp" || e.key === "Enter" || e.key === "Tab" || e.key === "Escape") {
      e.preventDefault();
      return false;
    }
  }
  const modKey = isMac.value ? e.metaKey : e.ctrlKey;
  if (store.settings?.sendKey !== "enter" && modKey && e.key === "Enter") {
    e.preventDefault();
    void onSendClick();
    return false;
  }
  return;
}

interface PendingSpacePerm {
  runId: string;
  botId: string;
  botName: string;
  requestId: string;
  title: string;
  detail?: string;
  options: PermissionOption[];
}

const pendingPerms = computed<PendingSpacePerm[]>(() => {
  const list: PendingSpacePerm[] = [];
  for (const it of items.value) {
    if (it.kind !== "bot_run") continue;
    for (const seg of it.segments) {
      if (seg.kind === "permission" && !seg.resolved) {
        list.push({
          runId: it.id,
          botId: it.botId,
          botName: it.botName,
          requestId: seg.requestId,
          title: seg.toolCall?.title || seg.toolCall?.kind || "需要你的确认",
          detail: seg.toolCall?.locations?.[0]?.path,
          options: seg.options,
        });
      }
    }
  }
  return list;
});

async function onRespondPerm(p: PendingSpacePerm, optionId: string) {
  try {
    await respondSpace(space.value.id, store.activeSpaceSessionId ?? "", p.botId, p.requestId, optionId);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

async function onStopBot(botId: string, botName: string) {
  if (!sessionId.value) return;
  try {
    await cancelSpaceBot(space.value.id, sessionId.value, botId);
    message.success(`已停止 @${botName}`);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

async function onStopAll() {
  if (!sessionId.value) return;
  try {
    await cancelSpaceSession(space.value.id, sessionId.value);
    message.success("已停止全部正在运行的成员");
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}


async function doSend(msgFromSender?: string) {
  const raw =
    typeof msgFromSender === "string"
      ? msgFromSender
      : (senderRef.value?.getValue?.().value ?? draft.value);
  const text = raw.trim();
  const imgs = [...attachedImages.value];
  if (!text && imgs.length === 0) return;
  const blocks: Block[] = [];
  if (text) blocks.push({ type: "text", text });
  for (const img of imgs) blocks.push(img);
  mentionOpen.value = false;
  mentionRange.value = null;
  attachedImages.value = [];
  draft.value = "";
  senderRef.value?.clear?.();
  following.value = true;
  try {
    await sendSpace(space.value.id, store.activeSpaceSessionId ?? "", blocks);
  } catch (e) {
    // Restore draft if sending fails
    if (text) draft.value = text;
    if (imgs.length) attachedImages.value = imgs;
    message.error(e instanceof Error ? e.message : String(e));
  }
}

function onSenderSubmit(msgFromSender?: string) {
  if (mentionOpen.value) return;
  void doSend(msgFromSender);
}

function onSendClick() {
  mentionOpen.value = false;
  void doSend();
}

async function onImageFiles(fileList: FileList | null) {
  if (!fileList?.length) return;
  for (const file of Array.from(fileList)) {
    if (!file.type.startsWith("image/")) continue;
    const dataUrl = await new Promise<string>((resolve, reject) => {
      const r = new FileReader();
      r.onload = () => resolve(String(r.result));
      r.onerror = reject;
      r.readAsDataURL(file);
    }).catch(() => "");
    const comma = dataUrl.indexOf(",");
    if (comma > 0) {
      attachedImages.value.push({
        type: "image",
        mimeType: file.type,
        data: dataUrl.slice(comma + 1),
      });
    }
  }
}

function onPasteFile(files: FileList) {
  void onImageFiles(files);
}

function updateScrollable() {
  const vp = scroller.value?.viewportElement;
  if (!vp) {
    canScroll.value = false;
    return;
  }
  canScroll.value = vp.scrollHeight - vp.clientHeight > 40;
}

watch(
  () => transcript.value?.version,
  () => {
    void nextTick(() => updateScrollable());
  },
);

function sourceLabel(run: Extract<SpaceItem, { kind: "bot_run" }>): string {
  switch (run.source) {
    case "mention":
      return "被 @ 呼叫";
    case "dispatch":
      return run.dispatchedBy ? `${run.dispatchedBy} 派发` : "超管派发";
    case "callback":
      return "汇总回报";
    case "summarize":
      return "沉淀记忆";
    default:
      return run.isLead ? "统筹响应" : "";
  }
}

function botAvatarOf(botId: string): string {
  if (botId === LEADER_BOT_ID) return space.value.leaderAvatar || "";
  return botById(botId)?.avatar || "";
}

function memberStatusOf(botId: string): string {
  return membersLive.value.find((m) => m.botId === botId)?.status ?? "idle";
}

function isRunStreaming(run: Extract<SpaceItem, { kind: "bot_run" }>): boolean {
  return !run.end;
}

function runDurationText(run: Extract<SpaceItem, { kind: "bot_run" }>): string {
  const d = run.end?.durationMs;
  if (!d || d < 1000) return "";
  const s = Math.round(d / 1000);
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${s % 60}s`;
}

function runReasoningSec(run: Extract<SpaceItem, { kind: "bot_run" }>): number | undefined {
  let total = 0;
  let any = false;
  for (const s of run.segments) {
    if (s.kind !== "thought") continue;
    any = true;
    if (s.endedAt) total += Math.max(0, s.endedAt - s.startedAt);
  }
  if (!any) return undefined;
  return Math.max(1, Math.round(total / 1000));
}

function activityThinking(run: Extract<SpaceItem, { kind: "bot_run" }>): boolean {
  return run.segments.some((s) => s.kind === "thought" && !s.endedAt);
}

function activityThoughtText(run: Extract<SpaceItem, { kind: "bot_run" }>): string {
  return run.segments
    .filter((s): s is Extract<Segment, { kind: "thought" }> => s.kind === "thought")
    .map((s) => s.text.trim())
    .filter(Boolean)
    .join("\n\n");
}

function activityCalls(run: Extract<SpaceItem, { kind: "bot_run" }>): ToolCall[] {
  return run.segments.flatMap((s) => (s.kind === "tools" ? s.calls : []));
}

function cleanSegmentText(seg: Extract<Segment, { kind: "text" }>): string {
  return stripSpaceDispatchBlocks(seg.text);
}

async function copyText(itemId: string, text: string) {
  if (!text) return;
  try {
    await navigator.clipboard.writeText(text);
    copiedItemId.value = itemId;
    setTimeout(() => {
      if (copiedItemId.value === itemId) copiedItemId.value = null;
    }, 1500);
  } catch {
    message.error("复制失败");
  }
}

type DispatchRunState = "pending" | "running" | "done" | "failed";

function dispatchRunState(runId?: string): DispatchRunState | undefined {
  if (!runId) return undefined;
  const run = items.value.find(
    (it): it is Extract<SpaceItem, { kind: "bot_run" }> => it.kind === "bot_run" && it.id === runId,
  );
  if (!run) return "pending";
  if (!run.end) return "running";
  return run.end.stopReason === "end_turn" ? "done" : "failed";
}

const dispatchStateLabel: Record<DispatchRunState, string> = {
  pending: "排队中",
  running: "执行中",
  done: "已完成",
  failed: "失败",
};

// ---- Slack-style rows, date dividers & compact grouping --------------------

const expandedActivity = ref<Record<string, boolean>>({});
const expandedDispatch = ref<Record<string, boolean>>({});

function toggleActivity(runId: string) {
  expandedActivity.value = { ...expandedActivity.value, [runId]: !expandedActivity.value[runId] };
}

function toggleDispatch(runId?: string) {
  if (!runId) return;
  expandedDispatch.value = { ...expandedDispatch.value, [runId]: !expandedDispatch.value[runId] };
}

function itemTimestamp(it: SpaceItem): number {
  return it.kind === "bot_run" ? it.startedAt : it.t;
}

function dayKey(t?: number): string {
  if (!t) return "";
  const d = new Date(t);
  return `${d.getFullYear()}-${d.getMonth() + 1}-${d.getDate()}`;
}

function dayLabel(t?: number): string {
  if (!t) return "";
  const d = new Date(t);
  const now = new Date();
  const startToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const startTarget = new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const diffDays = Math.round((startToday - startTarget) / 86_400_000);
  if (diffDays === 0) return "今天";
  if (diffDays === 1) return "昨天";
  const sameYear = d.getFullYear() === now.getFullYear();
  return sameYear
    ? `${d.getMonth() + 1}月${d.getDate()}日`
    : `${d.getFullYear()}年${d.getMonth() + 1}月${d.getDate()}日`;
}

function showDateDivider(idx: number): boolean {
  const cur = items.value[idx];
  if (!cur) return false;
  const curKey = dayKey(itemTimestamp(cur));
  if (!curKey) return false;
  if (idx === 0) return true;
  const prev = items.value[idx - 1];
  return curKey !== dayKey(itemTimestamp(prev));
}

function isCompactUserRow(idx: number): boolean {
  const cur = items.value[idx];
  if (!cur || cur.kind !== "user" || idx === 0) return false;
  if (showDateDivider(idx)) return false;
  const prev = items.value[idx - 1];
  if (!prev || prev.kind !== "user") return false;
  return cur.t - prev.t < 5 * 60 * 1000;
}

function timeOnlyText(t?: number): string {
  if (!t) return "";
  const d = new Date(t);
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

function toolCallCount(run: Extract<SpaceItem, { kind: "bot_run" }>): number {
  return run.segments.reduce((n, s) => (s.kind === "tools" ? n + s.calls.length : n), 0);
}

function currentToolTitle(run: Extract<SpaceItem, { kind: "bot_run" }>): string {
  for (let i = run.segments.length - 1; i >= 0; i--) {
    const seg = run.segments[i];
    if (seg.kind !== "tools") continue;
    for (let j = seg.calls.length - 1; j >= 0; j--) {
      const c = seg.calls[j];
      if (c.status === "pending" || c.status === "in_progress") return c.title || c.kind || "";
    }
  }
  return "";
}

function hasActivity(run: Extract<SpaceItem, { kind: "bot_run" }>): boolean {
  return run.segments.some((s) => s.kind === "thought" || s.kind === "tools");
}

function activityLabel(run: Extract<SpaceItem, { kind: "bot_run" }>): string {
  const calls = toolCallCount(run);
  const sec = runReasoningSec(run);
  const thinking = run.segments.some((s) => s.kind === "thought" && !s.endedAt);
  const parts: string[] = [];
  if (thinking) parts.push("思考中…");
  else if (sec) parts.push(`思考 ${sec}s`);
  if (calls > 0) {
    const cur = currentToolTitle(run);
    if (cur && isRunStreaming(run)) parts.push(`正在 ${cur.length > 28 ? cur.slice(0, 28) + "…" : cur}`);
    else parts.push(`${calls} 步工具调用`);
  }
  return parts.join(" · ") || "执行过程";
}

function dispatchWorkerRun(runId?: string): Extract<SpaceItem, { kind: "bot_run" }> | null {
  if (!runId) return null;
  const it = items.value.find((x) => x.kind === "bot_run" && x.id === runId);
  return it && it.kind === "bot_run" ? it : null;
}

function workerReplyText(runId?: string): string {
  const run = dispatchWorkerRun(runId);
  return run ? spaceBotAnswerText(run) : "";
}

interface MentionPart {
  text: string;
  botName?: string;
  botId?: string;
}

function splitMentionParts(text: string, mentions?: SpaceMention[]): MentionPart[] {
  if (!text) return [];
  const names = (mentions ?? [])
    .filter((m) => m.botName)
    .map((m) => ({ botId: m.botId, name: m.botName }))
    .sort((a, b) => b.name.length - a.name.length);
  if (names.length === 0) return [{ text }];
  const out: MentionPart[] = [];
  let buf = "";
  let rest = text;
  while (rest) {
    let hit: { botId: string; name: string } | null = null;
    for (const n of names) {
      if (rest.startsWith("@" + n.name)) {
        hit = n;
        break;
      }
    }
    if (hit) {
      if (buf) {
        out.push({ text: buf });
        buf = "";
      }
      out.push({ text: "@" + hit.name, botName: hit.name, botId: hit.botId });
      rest = rest.slice(hit.name.length + 1);
    } else {
      buf += rest[0];
      rest = rest.slice(1);
    }
  }
  if (buf) out.push({ text: buf });
  return out;
}

const moreMenu = computed(() => ({
  items: [
    {
      key: "settings",
      label: "空间设定",
      icon: h(SettingOutlined),
    },
    {
      key: "diagnostics",
      label: "复制诊断信息",
      icon: h(WarningOutlined),
    },
    {
      key: "pin",
      label: space.value.pinned ? "取消置顶" : "置顶空间",
      icon: space.value.pinned ? h(PushpinFilled) : h(PushpinOutlined),
    },
    {
      key: "archive",
      label: space.value.archived ? "取消归档" : "归档空间",
      icon: h(Icon, { icon: space.value.archived ? "lucide:archive-arrow-up" : "lucide:archive-arrow-down", width: 13, height: 13 }),
    },
    { type: "divider" as const },
    {
      key: "delete",
      label: "删除协作空间",
      danger: true,
      icon: h(DeleteOutlined),
    },
  ],
  onClick: ({ key }: { key: string }) => {
    if (key === "settings") openSpaceDialog(space.value.id);
    if (key === "diagnostics") void copyDiagnostics();
    if (key === "pin") void pinSpace(space.value.id, !space.value.pinned);
    if (key === "archive") {
      const nextArchived = !space.value.archived;
      void archiveSpace(space.value.id, nextArchived).then(() => {
        if (nextArchived) void selectSpace(null, false);
        message.success(nextArchived ? "已归档" : "已恢复");
      });
    }
    if (key === "delete") deleteOpen.value = true;
  },
}));

async function copyDiagnostics() {
  const lines: string[] = [];
  const hm = (t?: number) => (t ? new Date(t).toLocaleTimeString("zh-CN", { hour12: false }) : "-");
  lines.push(`# 协作空间诊断 ${new Date().toLocaleString("zh-CN", { hour12: false })}`);
  lines.push(`空间: ${space.value.name} (${space.value.id})`);
  lines.push(`Leader模式: ${space.value.leaderMode || "bot"} · Lead: ${leadMember.value?.botName ?? "-"}`);
  lines.push(`工作目录: ${space.value.cwd || space.value.dir || "-"}`);
  lines.push("");
  lines.push("## 成员实时状态");
  for (const m of membersLive.value) {
    lines.push(
      `- @${m.botName} (${m.botId}) agent=${m.agentId} status=${m.status}` +
        `${m.pending ? ` pending=${m.pending}` : ""}` +
        `${m.queued ? ` queued=${m.queued}` : ""}` +
        `${m.activeRunId ? ` activeRun=${m.activeRunId}` : ""}` +
        `${m.error ? ` error="${m.error}"` : ""}`,
    );
  }
  lines.push("");
  lines.push("## 未结束的 run");
  const open = items.value.filter((it): it is Extract<SpaceItem, { kind: "bot_run" }> => it.kind === "bot_run" && !it.end);
  if (open.length === 0) lines.push("- （无）");
  for (const r of open) {
    lines.push(`- ${r.botName} run=${r.id} src=${r.source ?? "-"} 开始=${hm(r.startedAt)} 工具=${toolCallCount(r)}步`);
  }
  lines.push("");
  lines.push("## 最近消息轨迹（新→旧）");
  for (const it of [...items.value].reverse().slice(0, 30)) {
    if (it.kind === "user") {
      lines.push(`[${hm(it.t)}] 用户: ${userText(it.blocks).slice(0, 100)}`);
    } else if (it.kind === "bot_run") {
      const end = it.end
        ? `end=${it.end.stopReason}${it.end.error ? `(${it.end.error.slice(0, 80)})` : ""} @${hm(it.end.t)}`
        : "end=（未结束）";
      lines.push(`[${hm(it.startedAt)}] ${it.botName}: ${end} · 回复=${spaceBotAnswerText(it).length}字 · 工具=${toolCallCount(it)}步`);
    } else {
      lines.push(`[${hm(it.t)}] 通知(${it.level}): ${it.text.slice(0, 120)}`);
    }
  }
  try {
    await navigator.clipboard.writeText(lines.join("\n"));
    message.success("已复制空间诊断信息，可直接发给 Agent 分析");
  } catch {
    message.error("复制失败");
  }
}

async function confirmDelete() {
  deleteOpen.value = false;
  try {
    await deleteSpace(space.value.id);
    message.success("已删除协作空间");
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}
</script>

<template>
  <div class="flex h-full min-h-0 min-w-0 w-full">
    <div class="flex-1 min-w-0 flex flex-col h-full min-h-0 relative">
      <!-- Slack-style Channel Top Bar -->
      <header class="oc-chat-topbar flex-none h-titlebar flex items-center gap-2 pl-[16px] pr-3 bg-sidebar glass border-0 border-b border-solid border-line relative z-12">
        <div class="flex items-center gap-2 min-w-0 flex-1 overflow-hidden drag" :class="{ 'pl-[66px]': isMac && store.sidebarCollapsed }">
          <Tooltip v-if="store.sidebarCollapsed" :title="`展开侧栏 (${isMac ? '⌘' : 'Ctrl'} B)`" :mouse-enter-delay="0.4">
            <button class="icon-btn text-[14px] no-drag" @click="store.sidebarCollapsed = false">
              <MenuUnfoldOutlined />
            </button>
          </Tooltip>

          <div class="flex items-center gap-1.5 min-w-0 flex-1 overflow-hidden">
            <!-- # Channel Name -->
            <button
              type="button"
              class="inline-flex items-center gap-1 h-[28px] px-1.5 -ml-1.5 rounded-[7px] border-0 bg-transparent text-ink text-[14px] font-semibold tracking-[-0.018em] cursor-pointer transition-colors hover:bg-hover max-w-[200px] min-w-0 flex-[0_1_auto] no-drag"
              title="点击查看空间设定"
              @click="openSpaceDialog(space.id)"
            >
              <Icon icon="lucide:hash" :width="14.5" :height="14.5" class="text-ink-3 flex-none" />
              <span class="truncate">{{ space.name }}</span>
            </button>

            <span class="text-ink-3/50 text-[12px] flex-none select-none">/</span>

            <!-- Session Switcher -->
            <Dropdown :menu="sessionMenu" :trigger="['click']" placement="bottomLeft">
              <button
                type="button"
                class="inline-flex items-center gap-1 h-[24px] px-2 rounded-[6px] border border-solid border-transparent bg-hover/70 text-[12px] fw-530 text-ink-2 max-w-[220px] min-w-0 flex-[0_1_auto] cursor-pointer transition-colors hover:bg-hover hover:border-line hover:text-ink no-drag"
                title="切换 / 管理会话"
              >
                <span class="truncate">{{ session?.name || "默认会话" }}</span>
                <span v-if="session?.archived" class="px-1 py-[1px] rounded-[4px] bg-warn-soft text-warn text-[9.5px] fw-600 flex-none leading-none">已归档</span>
                <Icon icon="lucide:chevron-down" :width="11" :height="11" class="flex-none opacity-65" />
              </button>
            </Dropdown>

            <!-- Topic Description -->
            <span
              v-if="space.description"
              class="hidden lg:inline text-[11.5px] text-ink-3 truncate ml-1 min-w-0 flex-1"
              :title="space.description"
            >
              {{ space.description }}
            </span>


          </div>
        </div>

        <!-- Right Controls: Workspace Panel Toggle + More -->
        <div class="flex items-center gap-[2px] flex-none no-drag">
          <Tooltip :title="`成员、文件与终端面板 (${isMac ? '⌘' : 'Ctrl'} J)`" :mouse-enter-delay="0.35">
            <button
              class="icon-btn text-[14px]"
              :class="{ 'text-ink': store.workspaceOpen }"
              aria-label="切换工作区面板"
              @click="store.workspaceOpen = !store.workspaceOpen"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round" class="w-[15px] h-[15px] block">
                <rect width="18" height="18" x="3" y="3" rx="2" />
                <path d="M15 3v18" />
              </svg>
            </button>
          </Tooltip>

          <Dropdown :menu="moreMenu" :trigger="['click']" placement="bottomRight">
            <button class="icon-btn text-[14px]"><MoreOutlined /></button>
          </Dropdown>
          <WindowControls />
        </div>
      </header>

      <!-- Slack-style Channel Feed -->
      <div class="flex-1 min-h-0 relative flex flex-col">
        <div
          v-if="loadingHistory"
          class="absolute inset-0 z-5 flex items-center justify-center px-5 pointer-events-none"
        >
          <div class="inline-flex items-center gap-2 px-3.5 py-2 rounded-full bg-surface glass-sm border border-solid border-line shadow-card text-[12.5px] text-ink-2">
            <span class="w-3 h-3 rounded-full border-[1.5px] border-solid border-line-strong border-t-ink-solid animate-oc-spin" />
            <span>正在加载频道消息…</span>
          </div>
        </div>

        <!-- Clean Centered Empty State -->
        <div
          v-else-if="items.length === 0"
          class="absolute inset-0 z-5 flex items-center justify-center px-6 pointer-events-none"
        >
          <div class="max-w-[420px] w-full flex flex-col items-center text-center gap-3.5 -mt-8 animate-oc-bubble-in pointer-events-auto">
            <!-- Stacked Fan-Out Animated Bot Avatars -->
            <div
              class="oc-space-avatar-deck cursor-pointer"
              :class="{ 'is-stacked': membersLive.length > 1 }"
              :style="{ '--fan-count': Math.min(membersLive.length, 5) }"
            >
              <Tooltip
                v-for="(m, mi) in membersLive.slice(0, 5)"
                :key="m.botId"
                :title="m.isLead ? `${m.botName}（超管）` : m.botName"
                :mouse-enter-delay="0.25"
              >
                <div
                  class="oc-space-avatar-card w-[64px] h-[64px] rounded-[16px] border border-solid border-line-strong bg-modal grid place-items-center shadow-card select-none"
                  :style="{ '--fan-index': mi }"
                >
                  <BotAvatar
                    :avatar="botAvatarOf(m.botId)"
                    :name="m.botName"
                    :size="52"
                    state="happy"
                    animated
                    interactive
                    :halo="false"
                  />
                  <span
                    v-if="m.isLead"
                    class="absolute -top-1.5 -left-1.5 z-20 w-[19px] h-[19px] rounded-full bg-modal border border-solid border-line-strong grid place-items-center text-warn shadow-card"
                  >
                    <Icon icon="lucide:crown" :width="10.5" :height="10.5" />
                  </span>
                </div>
              </Tooltip>
            </div>

            <div class="flex flex-col items-center gap-1">
              <h2 class="m-0 text-[16px] font-semibold tracking-[-0.02em] text-ink">{{ space.name }}</h2>
              <p class="m-0 text-[12px] text-ink-3 max-w-[340px] truncate">
                {{ space.description || "输入内容开始协作" }}
              </p>
            </div>
          </div>
        </div>

        <MessageScroller
          ref="scroller"
          :key="`${space.id}:${sessionId}`"
          :follow="following"
          class="flex-1 min-h-0"
          :busy="anyRunning"
          :back-to-bottom="canScroll"
          @update:follow="(v) => (following = v)"
          @scroll="updateScrollable"
        >
          <div class="max-w-[960px] mx-auto w-full px-3 pt-3 pb-4 min-h-full flex flex-col">
            <template v-for="(item, idx) in items" :key="item.id">
              <!-- Slack Date Divider -->
              <div
                v-if="showDateDivider(idx)"
                class="flex items-center gap-3 my-3 px-2 select-none"
              >
                <div class="flex-1 h-[1px] bg-line" />
                <span class="px-3 py-[2px] rounded-full border border-solid border-line bg-surface/90 text-[11px] fw-560 text-ink-2 shadow-card">
                  {{ dayLabel(itemTimestamp(item)) }}
                </span>
                <div class="flex-1 h-[1px] bg-line" />
              </div>

              <!-- System Notice -->
              <div
                v-if="item.kind === 'notice'"
                class="flex justify-center my-1.5 px-3"
              >
                <span
                  class="inline-flex items-center gap-1.5 px-3 py-1 rounded-full text-[11.5px] border border-solid"
                  :class="
                    item.level === 'error'
                      ? 'bg-err-soft text-err border-err/25'
                      : item.level === 'warn'
                        ? 'bg-warn-soft text-warn border-warn/25'
                        : 'bg-hover text-ink-3 border-line'
                  "
                >
                  {{ item.text }}
                </span>
              </div>

              <!-- Slack-style Left-Aligned User Message Row -->
              <div
                v-else-if="item.kind === 'user'"
                class="group/msg relative flex items-start gap-3 px-3 rounded-[10px] transition-colors duration-100 hover:bg-hover/65 animate-oc-bubble-in"
                :class="isCompactUserRow(idx) ? 'py-[3px]' : 'pt-2.5 pb-1.5 mt-1'"
              >
                <!-- Floating Hover Action Bar -->
                <div
                  v-if="userText(item.blocks)"
                  class="absolute right-3 -top-3 z-10 inline-flex items-center gap-0.5 p-[3px] rounded-[8px] bg-surface-strong glass border border-solid border-line-strong shadow-card opacity-0 pointer-events-none group-hover/msg:opacity-100 group-hover/msg:pointer-events-auto transition-opacity duration-120"
                >
                  <Tooltip title="复制消息" :mouse-enter-delay="0.3">
                    <button
                      type="button"
                      class="inline-grid place-items-center w-[24px] h-[24px] rounded-[5px] border-0 p-0 bg-transparent text-ink-2 cursor-pointer hover:bg-hover hover:text-ink"
                      @click="copyText(item.id, userText(item.blocks))"
                    >
                      <Icon :icon="copiedItemId === item.id ? 'lucide:check' : 'lucide:copy'" :width="13" :height="13" :class="copiedItemId === item.id ? 'text-ok' : ''" />
                    </button>
                  </Tooltip>
                </div>

                <!-- Left Gutter: 36px Rounded-Square Avatar or Compact Hover Timestamp -->
                <div class="w-[36px] flex-none flex justify-center">
                  <div
                    v-if="!isCompactUserRow(idx)"
                    class="w-[36px] h-[36px] mt-[2px] rounded-[9px] inline-flex items-center justify-center overflow-hidden bg-surface-strong border border-solid border-line-strong shadow-card text-ink-2"
                  >
                    <img v-if="store.userAvatar" :src="store.userAvatar" alt="我" class="w-full h-full object-cover block" />
                    <Icon v-else icon="lucide:user" :width="17" :height="17" />
                  </div>
                  <span
                    v-else
                    class="text-[10px] font-mono text-ink-3 leading-[22px] opacity-0 group-hover/msg:opacity-100 transition-opacity select-none"
                  >
                    {{ timeOnlyText(item.t) }}
                  </span>
                </div>

                <!-- Right Content Column -->
                <div class="min-w-0 flex-1">
                  <div v-if="!isCompactUserRow(idx)" class="flex items-baseline gap-2 mb-0.5 leading-tight">
                    <span class="text-[13.5px] fw-650 text-ink">你</span>
                    <span class="text-[11px] font-mono text-ink-3">{{ timeOnlyText(item.t) }}</span>
                  </div>

                  <div class="flex flex-col gap-2">
                    <div
                      v-if="item.blocks.some((b) => b.type === 'image')"
                      class="oc-turn-imgs flex gap-[6px] flex-wrap justify-start"
                    >
                      <Image
                        v-for="(img, imgIdx) in item.blocks.filter((b): b is Extract<Block, { type: 'image' }> => b.type === 'image')"
                        :key="imgIdx"
                        :src="`data:${img.mimeType};base64,${img.data}`"
                        alt="附件图片"
                      />
                    </div>
                    <div v-if="userText(item.blocks)" class="user-text text-[14px] leading-[1.65] text-ink whitespace-pre-wrap break-words">
                      <template v-for="(part, pi) in splitMentionParts(userText(item.blocks), item.mentions)" :key="pi">
                        <button
                          v-if="part.botName"
                          type="button"
                          class="oc-mention-pill inline-flex items-center px-1.5 py-[1px] mx-[1px] rounded-[5px] border-0 text-[13px] fw-580 cursor-pointer align-baseline"
                          @click="insertMentionName(part.botName)"
                        >@{{ part.botName }}</button>
                        <template v-else>{{ part.text }}</template>
                      </template>
                    </div>
                  </div>
                </div>
              </div>

              <!-- Slack-style Left-Aligned Bot Message Row -->
              <div
                v-else-if="item.kind === 'bot_run'"
                class="group/msg relative flex items-start gap-3 px-3 pt-2.5 pb-2 mt-1 rounded-[10px] transition-colors duration-100 hover:bg-hover/65 animate-oc-bubble-in"
                :class="isRunStreaming(item) ? 'bg-surface/45' : ''"
              >
                <!-- Slack Floating Hover Action Bar -->
                <div
                  class="absolute right-3 -top-3 z-10 inline-flex items-center gap-0.5 p-[3px] rounded-[8px] bg-surface-strong glass border border-solid border-line-strong shadow-card opacity-0 pointer-events-none group-hover/msg:opacity-100 group-hover/msg:pointer-events-auto transition-opacity duration-120"
                >
                  <Tooltip v-if="isRunStreaming(item)" :title="`停止 @${item.botName}`" :mouse-enter-delay="0.25">
                    <button
                      type="button"
                      class="inline-flex items-center gap-1 h-[24px] px-2 rounded-[5px] border-0 bg-err-soft text-err text-[11px] fw-560 cursor-pointer hover:bg-err hover:text-white"
                      @click="onStopBot(item.botId, item.botName)"
                    >
                      <Icon icon="lucide:square" :width="9" :height="9" />
                      <span>停止</span>
                    </button>
                  </Tooltip>
                  <Tooltip :title="`@${item.botName} 继续追问`" :mouse-enter-delay="0.3">
                    <button
                      type="button"
                      class="inline-grid place-items-center w-[24px] h-[24px] rounded-[5px] border-0 p-0 bg-transparent text-ink-2 cursor-pointer hover:bg-hover hover:text-ink"
                      @click="insertMentionName(item.botName)"
                    >
                      <Icon icon="lucide:at-sign" :width="13" :height="13" />
                    </button>
                  </Tooltip>
                  <Tooltip v-if="hasActivity(item)" :title="expandedActivity[item.id] ? '收起执行过程' : '查看执行过程'" :mouse-enter-delay="0.3">
                    <button
                      type="button"
                      class="inline-grid place-items-center w-[24px] h-[24px] rounded-[5px] border-0 p-0 bg-transparent text-ink-2 cursor-pointer hover:bg-hover hover:text-ink"
                      @click="toggleActivity(item.id)"
                    >
                      <Icon icon="lucide:workflow" :width="13" :height="13" />
                    </button>
                  </Tooltip>
                  <Tooltip v-if="spaceBotAnswerText(item)" title="复制回复" :mouse-enter-delay="0.3">
                    <button
                      type="button"
                      class="inline-grid place-items-center w-[24px] h-[24px] rounded-[5px] border-0 p-0 bg-transparent text-ink-2 cursor-pointer hover:bg-hover hover:text-ink"
                      @click="copyText(item.id, spaceBotAnswerText(item))"
                    >
                      <Icon :icon="copiedItemId === item.id ? 'lucide:check' : 'lucide:copy'" :width="13" :height="13" :class="copiedItemId === item.id ? 'text-ok' : ''" />
                    </button>
                  </Tooltip>
                </div>

                <!-- Left Gutter: 36px Slack Rounded-Square Bot Avatar -->
                <div class="relative w-[36px] flex-none mt-[2px]">
                  <div
                    class="w-[36px] h-[36px] rounded-[9px] bg-surface border border-solid grid place-items-center overflow-visible shadow-card"
                    :class="item.isLead ? 'border-warn/40' : 'border-line'"
                  >
                    <BotAvatar
                      :avatar="botAvatarOf(item.botId)"
                      :name="item.botName"
                      :size="32"
                      :state="
                        isRunStreaming(item)
                          ? 'working'
                          : item.end?.stopReason === 'error'
                            ? 'sad'
                            : 'idle'
                      "
                      :animated="isRunStreaming(item)"
                      :halo="false"
                      interactive
                    />
                  </div>
                  <span
                    v-if="item.isLead"
                    class="absolute -top-1 -right-1 w-[15px] h-[15px] rounded-full bg-modal border border-solid border-warn/60 grid place-items-center text-warn shadow-card"
                    title="空间超管"
                  >
                    <Icon icon="lucide:crown" :width="8.5" :height="8.5" />
                  </span>
                </div>

                <!-- Right Content Column -->
                <div class="min-w-0 flex-1">
                  <!-- Author Header Line -->
                  <div class="flex items-center gap-1.5 flex-wrap leading-tight mb-1">
                    <button
                      type="button"
                      class="border-0 bg-transparent p-0 text-[13.5px] fw-650 text-ink cursor-pointer hover:underline underline-offset-2"
                      @click="insertMentionName(item.botName)"
                    >
                      {{ item.botName }}
                    </button>
                    <span
                      v-if="item.isLead"
                      class="inline-flex items-center gap-0.5 px-1.5 h-[16px] rounded-[4px] bg-warn-soft text-warn text-[10px] fw-600"
                    >
                      超管
                    </span>
                    <span
                      v-else
                      class="inline-flex items-center px-1.5 h-[16px] rounded-[4px] bg-hover text-ink-3 text-[9.5px] fw-600 tracking-[0.02em]"
                    >
                      BOT
                    </span>
                    <span
                      v-if="item.agentName"
                      class="text-[10.5px] text-ink-3"
                    >
                      {{ item.agentName }}
                    </span>
                    <span
                      v-if="sourceLabel(item)"
                      class="text-[10.5px] text-ink-3 px-1.5 py-[1px] rounded-[4px] bg-hover/80"
                    >
                      {{ sourceLabel(item) }}
                    </span>
                    <span class="text-[11px] font-mono text-ink-3">{{ timeOnlyText(item.startedAt) }}</span>
                    <span v-if="runDurationText(item)" class="text-[10.5px] font-mono text-ink-3/80">
                      · {{ runDurationText(item) }}
                    </span>
                    <span v-if="isRunStreaming(item)" class="inline-flex items-center gap-1.5 ml-0.5 text-[11px] text-ok fw-530">
                      <span class="w-[5.5px] h-[5.5px] rounded-full bg-ok animate-[oc-pulse_1.2s_ease-in-out_infinite]" />
                      <span>执行中</span>
                    </span>
                  </div>

                  <!-- Dispatched Task Context Quote (Slack left-bar style) -->
                  <div
                    v-if="item.source === 'dispatch' && item.task"
                    class="mb-2 pl-2.5 py-1 border-0 border-l-[3px] border-solid border-l-line-strong bg-hover/40 rounded-r-[6px] text-[12px] text-ink-2 leading-relaxed"
                  >
                    <span class="text-ink-3 fw-540">指派任务：</span>{{ item.task }}
                  </div>

                  <!-- Collapsed Execution Activity Chip -->
                  <div v-if="hasActivity(item)" class="mb-1.5">
                    <button
                      type="button"
                      class="inline-flex items-center gap-1.5 h-[22px] px-2 rounded-[6px] border border-solid border-line/70 bg-surface/60 text-[11px] text-ink-3 cursor-pointer transition-colors hover:bg-hover hover:border-line-strong hover:text-ink-2"
                      @click="toggleActivity(item.id)"
                    >
                      <Icon
                        :icon="expandedActivity[item.id] ? 'lucide:chevron-down' : 'lucide:chevron-right'"
                        :width="11"
                        :height="11"
                      />
                      <Icon icon="lucide:workflow" :width="11.5" :height="11.5" />
                      <span>{{ activityLabel(item) }}</span>
                    </button>

                    <div
                      v-if="expandedActivity[item.id]"
                      class="oc-space-activity mt-1.5 pl-2.5 border-0 border-l-2 border-solid border-line flex flex-col items-start"
                    >
                      <ReasoningBlock
                        v-if="activityThoughtText(item)"
                        :text="activityThoughtText(item)"
                        :live="isRunStreaming(item) && activityThinking(item)"
                        :duration-sec="runReasoningSec(item)"
                      />
                      <ToolChain
                        v-if="activityCalls(item).length"
                        :calls="activityCalls(item)"
                        :live="isRunStreaming(item)"
                      />
                    </div>
                  </div>

                  <!-- Segments: Markdown Text, Plans, Dispatches, Permissions -->
                  <div class="min-w-0">
                    <template v-for="(seg, si) in item.segments" :key="seg.id">
                      <div v-if="seg.kind === 'text' && cleanSegmentText(seg)" class="mb-[6px]">
                        <TextBlock
                          :content="cleanSegmentText(seg)"
                          :streaming="isRunStreaming(item) && si === item.segments.length - 1"
                        />
                      </div>

                      <PlanCard v-else-if="seg.kind === 'plan'" :entries="seg.entries" class="my-1.5" />

                      <div
                        v-else-if="seg.kind === 'permission' && !seg.resolved"
                        class="my-1.5 inline-flex items-center gap-1.5 max-w-full px-2.5 py-1 rounded-[7px] border border-solid border-warn/35 bg-warn-soft/35 text-[11.5px] text-ink"
                      >
                        <Icon icon="lucide:key-round" :width="12" :height="12" class="text-warn flex-none" />
                        <span class="truncate">{{ seg.toolCall?.title || "权限请求" }}</span>
                        <span class="flex-none text-[10.5px] fw-600 text-warn">等待下方确认</span>
                      </div>

                      <!-- Slack Attachment Card for Dispatches -->
                      <div
                        v-else-if="seg.kind === 'dispatch' && seg.dispatches.length"
                        class="my-2 rounded-[9px] border border-solid border-line border-l-[3px] border-l-warn bg-surface/65 overflow-hidden"
                      >
                        <div class="px-3 py-1.5 flex items-center justify-between gap-2 text-[11.5px] fw-580 text-ink-2 border-0 border-b border-solid border-line/80 bg-hover/40">
                          <span class="inline-flex items-center gap-1.5">
                            <Icon icon="lucide:git-branch" :width="12" :height="12" class="text-warn" />
                            <span>任务派发</span>
                          </span>
                          <span class="text-[10.5px] font-mono text-ink-3">{{ seg.dispatches.length }} 项子任务</span>
                        </div>
                        <div class="divide-y divide-line/60">
                          <div
                            v-for="(d, di) in seg.dispatches"
                            :key="d.runId || di"
                            class="px-2.5 py-1.5"
                          >
                            <button
                              type="button"
                              class="w-full flex items-center gap-2 rounded-[6px] border-0 bg-transparent px-1 py-0.5 text-left cursor-pointer transition-colors hover:bg-hover/80"
                              @click="toggleDispatch(d.runId)"
                            >
                              <span class="w-[20px] h-[20px] rounded-[5px] bg-modal border border-solid border-line grid place-items-center flex-none">
                                <BotAvatar :avatar="botAvatarOf(d.botId)" :name="d.botName" :size="17" :halo="false" />
                              </span>
                              <span class="text-[12px] fw-600 text-ink flex-none">@{{ d.botName }}</span>
                              <span class="text-[12px] text-ink-2 min-w-0 flex-1 truncate">{{ d.task }}</span>
                              <span
                                v-if="dispatchRunState(d.runId)"
                                class="flex-none text-[10px] fw-600 px-1.5 py-[1px] rounded-[4px]"
                                :class="
                                  dispatchRunState(d.runId) === 'running'
                                    ? 'text-ok bg-ok-soft'
                                    : dispatchRunState(d.runId) === 'done'
                                      ? 'text-ok bg-ok-soft/60'
                                      : dispatchRunState(d.runId) === 'failed'
                                        ? 'text-err bg-err-soft'
                                        : 'text-ink-3 bg-hover'
                                "
                              >
                                {{ dispatchStateLabel[dispatchRunState(d.runId)!] }}
                              </span>
                              <Icon
                                v-if="dispatchWorkerRun(d.runId)"
                                :icon="d.runId && expandedDispatch[d.runId] ? 'lucide:chevron-down' : 'lucide:chevron-right'"
                                :width="12"
                                :height="12"
                                class="text-ink-3 flex-none"
                              />
                            </button>
                            <div
                              v-if="d.runId && expandedDispatch[d.runId] && dispatchWorkerRun(d.runId)"
                              class="mt-1.5 ml-[28px] pl-2.5 py-1 border-0 border-l-2 border-solid border-line text-[12.5px] leading-relaxed text-ink-2 whitespace-pre-wrap break-words selectable"
                            >
                              {{ workerReplyText(d.runId) || (dispatchRunState(d.runId) === "running" ? "执行中…" : "（无正文输出）") }}
                            </div>
                          </div>
                        </div>
                      </div>

                      <div
                        v-else-if="seg.kind === 'notice'"
                        class="notice flex items-center gap-[7px] text-[12.5px] mt-[6px] mb-[8px]"
                        :class="
                          seg.level === 'error'
                            ? 'text-err bg-err-soft rounded-[8px] px-[10px] py-[7px]'
                            : seg.level === 'warn'
                              ? 'text-warn'
                              : 'text-ink-2'
                        "
                      >
                        {{ seg.text }}
                      </div>
                    </template>

                    <div
                      v-if="isRunStreaming(item) && item.segments.length === 0"
                      class="flex items-center gap-2 text-[13px] text-ink-3 py-1"
                    >
                      <span class="inline-flex gap-[3px]">
                        <i class="w-[4.5px] h-[4.5px] rounded-full bg-ink-3 animate-[oc-pulse_1.2s_ease-in-out_infinite]" />
                        <i class="w-[4.5px] h-[4.5px] rounded-full bg-ink-3 animate-[oc-pulse_1.2s_ease-in-out_infinite] [animation-delay:0.15s]" />
                        <i class="w-[4.5px] h-[4.5px] rounded-full bg-ink-3 animate-[oc-pulse_1.2s_ease-in-out_infinite] [animation-delay:0.3s]" />
                      </span>
                      <span class="shimmer-text">正在思考并准备执行…</span>
                    </div>

                    <div
                      v-if="item.end && item.end.stopReason !== 'end_turn' && item.end.stopReason !== 'cancelled'"
                      class="notice flex items-center gap-[7px] text-[12.5px] mt-[6px] mb-[4px] text-err bg-err-soft rounded-[8px] px-[10px] py-[7px]"
                    >
                      <WarningOutlined />
                      <span>{{ item.end.error || `回合结束：${item.end.stopReason}` }}</span>
                    </div>
                    <div
                      v-else-if="item.end?.stopReason === 'cancelled'"
                      class="notice flex items-center gap-[6px] text-[11.5px] text-ink-3 mt-[4px]"
                    >
                      <Icon icon="lucide:ban" :width="11.5" :height="11.5" />
                      <span>已停止生成</span>
                    </div>
                  </div>
                </div>
              </div>
            </template>
            <div class="h-3 flex-none" />
          </div>
        </MessageScroller>
      </div>

      <!-- Slack-style Bottom Composer Area -->
      <div class="flex-none relative px-4 pb-3 pt-1 bg-transparent z-10">
        <div class="max-w-[960px] mx-auto relative">
          <!-- Pending Permission Requests Deck -->
          <div
            v-if="pendingPerms.length > 0"
            class="mb-2 rounded-[10px] border border-solid border-warn/45 bg-surface-strong glass shadow-card p-2.5 flex flex-col gap-2"
          >
            <div
              v-for="p in pendingPerms"
              :key="p.requestId"
              class="flex items-center justify-between gap-2 flex-wrap"
            >
              <div class="flex items-center gap-2 min-w-0">
                <span class="w-[22px] h-[22px] rounded-[6px] bg-modal border border-solid border-line grid place-items-center flex-none">
                  <BotAvatar :avatar="botAvatarOf(p.botId)" :name="p.botName" :size="18" state="notifying" :halo="false" />
                </span>
                <span class="text-[12px] fw-600 text-ink flex-none">{{ p.botName }}</span>
                <span class="text-[12px] text-ink-2 truncate">请求权限：{{ p.title }}</span>
                <span v-if="p.detail" class="text-[11px] font-mono text-ink-3 truncate max-w-[200px]">{{ p.detail }}</span>
              </div>
              <div class="flex items-center gap-1.5 flex-none">
                <button
                  v-for="opt in p.options"
                  :key="opt.optionId"
                  type="button"
                  class="h-6 px-2.5 rounded-[6px] border border-solid text-[11.5px] cursor-pointer transition-colors"
                  :class="
                    opt.kind.includes('allow')
                      ? 'border-ink-solid bg-ink-solid text-ink-inv hover:opacity-90'
                      : 'border-line-strong bg-transparent text-ink-2 hover:bg-hover hover:text-ink'
                  "
                  @click="onRespondPerm(p, opt.optionId)"
                >
                  {{ opt.name }}
                </button>
                <button
                  type="button"
                  class="h-6 px-2 rounded-[6px] border border-solid border-line bg-transparent text-[11.5px] text-ink-3 cursor-pointer hover:bg-err-soft hover:text-err"
                  @click="onRespondPerm(p, '')"
                >
                  拒绝
                </button>
              </div>
            </div>
          </div>

          <!-- Slack-style Live Typing / Working Strip -->
          <div
            v-if="runningMembers.length > 0"
            class="mb-1.5 px-2.5 py-1 flex items-center justify-between gap-2 text-[11.5px] text-ink-2"
          >
            <div class="flex items-center gap-2 min-w-0">
              <span class="inline-flex items-center gap-[3px] flex-none">
                <i class="w-[4.5px] h-[4.5px] rounded-full bg-ok animate-[oc-pulse_1.2s_ease-in-out_infinite]" />
                <i class="w-[4.5px] h-[4.5px] rounded-full bg-ok animate-[oc-pulse_1.2s_ease-in-out_infinite] [animation-delay:0.15s]" />
                <i class="w-[4.5px] h-[4.5px] rounded-full bg-ok animate-[oc-pulse_1.2s_ease-in-out_infinite] [animation-delay:0.3s]" />
              </span>
              <span class="truncate">
                <span class="fw-580 text-ink">{{ runningMembers.map((m) => m.botName).join("、") }}</span>
                正在协作处理中…
              </span>
            </div>
            <button
              type="button"
              class="inline-flex items-center gap-1 h-[22px] px-2 rounded-[6px] border border-solid border-err/30 bg-err-soft text-err text-[11px] fw-560 cursor-pointer flex-none transition-opacity hover:opacity-85"
              @click="onStopAll"
            >
              <Icon icon="lucide:square" :width="8.5" :height="8.5" />
              <span>停止全部</span>
            </button>
          </div>

          <!-- @ Mention Autocomplete Popup (solid opaque surface) -->
          <div
            v-if="mentionOpen && filteredMentionTargets.length > 0"
            class="absolute left-0 bottom-full mb-2 w-[310px] max-h-[250px] overflow-y-auto rounded-[11px] bg-modal border border-solid border-line-strong shadow-pop p-1.5 z-30 flex flex-col gap-0.5"
          >
            <div class="px-2 py-1 text-[10.5px] text-ink-3 flex items-center justify-between">
              <span>提及空间成员</span>
              <span class="font-mono">↑↓ Enter</span>
            </div>
            <button
              v-for="(t, idx) in filteredMentionTargets"
              :key="t.id"
              type="button"
              class="w-full px-2 py-1.5 rounded-[8px] border-0 flex items-center gap-2.5 text-left cursor-pointer transition-colors"
              :class="idx === mentionIndex ? 'bg-active text-ink' : 'bg-transparent text-ink-2 hover:bg-hover hover:text-ink'"
              @mousedown.prevent="insertMentionName(t.name)"
              @mouseenter="mentionIndex = idx"
            >
              <div class="relative flex-none">
                <span class="w-[26px] h-[26px] rounded-[7px] bg-surface border border-solid border-line grid place-items-center">
                  <BotAvatar :avatar="t.avatar" :name="t.name" :size="22" :halo="false" />
                </span>
                <span
                  class="absolute -right-[1.5px] -bottom-[1.5px] w-[7px] h-[7px] rounded-full border border-solid border-modal"
                  :class="memberStatusOf(t.id) === 'running' || memberStatusOf(t.id) === 'ready' ? 'bg-ok' : 'bg-ink-3/50'"
                />
              </div>
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-1.5">
                  <span class="text-[12.5px] fw-580 truncate">{{ t.name }}</span>
                  <span
                    v-if="t.isLead"
                    class="inline-flex items-center gap-0.5 px-1 h-[15px] rounded-[4px] bg-warn-soft text-warn text-[9.5px] fw-600"
                  >
                    超管
                  </span>
                </div>
                <div v-if="t.description" class="text-[10.5px] text-ink-3 truncate">{{ t.description }}</div>
              </div>
            </button>
          </div>

          <!-- Attached Images Preview -->
          <div v-if="attachedImages.length > 0" class="mb-2 flex items-center gap-2 flex-wrap">
            <div
              v-for="(img, idx) in attachedImages"
              :key="idx"
              class="relative w-14 h-14 rounded-[9px] overflow-hidden border border-solid border-line-strong bg-surface"
            >
              <img :src="`data:${img.mimeType};base64,${img.data}`" class="w-full h-full object-cover block" />
              <button
                type="button"
                class="absolute top-0.5 right-0.5 w-4 h-4 rounded-full border-0 bg-modal/85 text-ink text-[10px] grid place-items-center cursor-pointer"
                @click="attachedImages.splice(idx, 1)"
              >
                ×
              </button>
            </div>
          </div>

          <!-- Composer Box (matching Chat Composer.vue) -->
          <div
            class="relative z-2 border border-solid border-line-strong bg-surface glass rounded-[18px] shadow-composer transition-all duration-180 ease-oc overflow-hidden focus-within:bg-surface-strong focus-within:border-[color-mix(in_srgb,var(--ink)_28%,var(--border-strong))] focus-within:shadow-[var(--shadow-composer),0_0_0_3px_var(--accent-soft)]"
            @keydown.capture="onComposerKeydownCapture"
            @compositionstart.capture="onCompositionStart"
            @compositionend.capture="onCompositionEnd"
          >
            <Sender
              ref="senderRef"
              class="oc-sender oc-space-sender"
              :slot-config="draftSlots"
              :loading="false"
              :placeholder="senderPlaceholder"
              :submit-type="sendKey"
              :auto-size="senderAutoSize"
              :on-change="onDraftChange"
              :on-submit="onSenderSubmit"
              :on-paste-file="onPasteFile"
              :on-key-down="onComposerKeydown"
            >
              <template #suffix><span class="hidden" /></template>
              <template #footer>
                <div class="flex items-center gap-[6px] min-h-8 min-w-0">
                  <Tooltip title="添加图片附件（支持粘贴）" :mouse-enter-delay="0.3">
                    <button
                      type="button"
                      class="inline-grid place-items-center w-7 h-7 border border-solid border-transparent rounded-[8px] bg-transparent text-ink-2 cursor-pointer transition-colors duration-140 hover:bg-hover hover:border-line hover:text-ink p-0 flex-none"
                      aria-label="添加图片附件"
                      @click="imageInput?.click()"
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" class="w-[15px] h-[15px] flex-none">
                        <path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48" />
                      </svg>
                    </button>
                  </Tooltip>
                  <Tooltip title="提及协作成员 (@)" :mouse-enter-delay="0.3">
                    <button
                      type="button"
                      class="inline-grid place-items-center w-7 h-7 border border-solid border-transparent rounded-[8px] bg-transparent text-ink-2 cursor-pointer transition-colors duration-140 hover:bg-hover hover:border-line hover:text-ink p-0 flex-none"
                      aria-label="提及协作成员"
                      @click="openMentionPicker"
                    >
                      <Icon icon="lucide:at-sign" :width="15" :height="15" />
                    </button>
                  </Tooltip>
                  <input
                    ref="imageInput"
                    type="file"
                    accept="image/*"
                    multiple
                    hidden
                    @change="(e) => { const el = e.target as HTMLInputElement; void onImageFiles(el.files); el.value = ''; }"
                  />

                  <span class="flex-1" />

                  <div class="inline-flex items-center gap-[5px] flex-none">
                    <Tooltip v-if="anyRunning && !draft.trim() && attachedImages.length === 0" title="停止全部正在运行的成员" :mouse-enter-delay="0.3">
                      <button
                        type="button"
                        class="w-[30px] h-[30px] rounded-full border-0 p-0 bg-ink-solid text-ink-inv inline-grid place-items-center cursor-pointer flex-none transition-all duration-140 ease-oc hover:scale-[1.04] active:scale-[0.96]"
                        aria-label="停止全部"
                        @click="onStopAll"
                      >
                        <span class="w-[9px] h-[9px] rounded-[2px] bg-ink-inv" />
                      </button>
                    </Tooltip>
                    <Tooltip v-else :title="sendKey === 'enter' ? '发送 (Enter)' : `发送 (${isMac ? '⌘' : 'Ctrl'}↵)`" :mouse-enter-delay="0.3">
                      <button
                        type="button"
                        class="w-[30px] h-[30px] rounded-full border-0 p-0 bg-ink-solid text-ink-inv inline-grid place-items-center cursor-pointer flex-none transition-all duration-140 ease-oc hover:not-disabled:scale-[1.04] active:not-disabled:scale-[0.96] disabled:bg-hover disabled:text-ink-3 disabled:cursor-not-allowed disabled:opacity-65"
                        aria-label="发送"
                        :disabled="!draft.trim() && attachedImages.length === 0"
                        @click="onSendClick"
                      >
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" class="w-[14px] h-[14px]">
                          <line x1="12" y1="19" x2="12" y2="5" />
                          <polyline points="5 12 12 5 19 12" />
                        </svg>
                      </button>
                    </Tooltip>
                  </div>
                </div>
              </template>
            </Sender>
          </div>

        </div>
      </div>
    </div>

    <Modal
      :open="deleteOpen"
      title="删除这个协作空间？"
      :width="380"
      centered
      ok-text="删除"
      cancel-text="取消"
      :ok-button-props="{ danger: true }"
      @ok="confirmDelete"
      @cancel="deleteOpen = false"
    >
      <p class="m-0 text-[13px] text-ink-2">
        将删除「{{ space.name }}」的全部聊天记录与空间目录（SOUL.md / MEMORY.md / ROSTER.md）。
      </p>
    </Modal>

    <Modal
      :open="renameOpen"
      title="重命名会话"
      :width="380"
      centered
      ok-text="确定"
      cancel-text="取消"
      :confirm-loading="renameBusy"
      @ok="submitRename"
      @cancel="renameOpen = false"
    >
      <input
        v-model="renameValue"
        type="text"
        class="w-full mt-1 border border-solid border-line rounded-[8px] bg-surface text-ink text-[13px] px-[10px] py-[7px] outline-none focus:border-ink-solid"
        placeholder="输入会话名称"
        @keydown.enter="submitRename"
      />
    </Modal>

    <Modal
      :open="archiveSessionOpen"
      title="归档当前会话？"
      :width="380"
      centered
      ok-text="归档"
      cancel-text="取消"
      :confirm-loading="sessionActionBusy"
      @ok="confirmArchiveSession"
      @cancel="archiveSessionOpen = false"
    >
      <p class="m-0 text-[13px] text-ink-2">
        归档后「{{ session?.name }}」将从活跃列表隐藏，可随时在侧栏「已归档」中查看或恢复。
      </p>
    </Modal>

    <Modal
      :open="deleteSessionOpen"
      title="删除当前会话？"
      :width="380"
      centered
      ok-text="删除"
      cancel-text="取消"
      :ok-button-props="{ danger: true }"
      :confirm-loading="sessionActionBusy"
      @ok="confirmDeleteSession"
      @cancel="deleteSessionOpen = false"
    >
      <p class="m-0 text-[13px] text-ink-2">
        将删除会话「{{ session?.name }}」及其全部聊天记录，空间成员与共享记忆（MEMORY.md）不受影响。
      </p>
    </Modal>
  </div>
</template>

<style scoped>
/* Compact the expanded activity area: ReasoningBlock/ToolChain carry chat-view
   margins of their own; here the run header already provides the spacing. */
.oc-space-activity > :deep(*) {
  margin-top: 0 !important;
  margin-bottom: 0 !important;
}
.oc-space-activity > :deep(* + *) {
  margin-top: 4px !important;
}
.oc-mention-pill {
  background: color-mix(in srgb, #6366f1 12%, transparent);
  color: #4f46e5;
  transition: background-color 0.14s var(--ease);
}
.oc-mention-pill:hover {
  background: color-mix(in srgb, #6366f1 22%, transparent);
}
:global(:root[data-theme="dark"]) .oc-mention-pill {
  background: color-mix(in srgb, #818cf8 16%, transparent);
  color: #a5b4fc;
}
:global(:root[data-theme="dark"]) .oc-mention-pill:hover {
  background: color-mix(in srgb, #818cf8 26%, transparent);
}
</style>
