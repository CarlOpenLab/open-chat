<script setup lang="ts">
import {
  DeleteOutlined,
  FolderOpenOutlined,
  MenuUnfoldOutlined,
  MoreOutlined,
  PushpinFilled,
  PushpinOutlined,
  SettingOutlined,
  WarningOutlined,
} from "@antdv-next/icons";
import { Actions, ActionsCopy, Bubble, Sender } from "@antdv-next/x";
import type { SenderRef } from "@antdv-next/x";
import type { SlotConfigType } from "@antdv-next/x/dist/sender/interface";
import { MessageScroller } from "@antdv-next/x-pro";
import type { MessageScrollerRef } from "@antdv-next/x-pro";
import { Icon } from "@iconify/vue";
import { Dropdown, Image, Modal, Tooltip, message } from "antdv-next";
import { computed, h, nextTick, ref, watch } from "vue";
import { api } from "../api";
import {
  LEADER_BOT_ID,
  activeSpace,
  activeSpaceMembersLive,
  activeSpaceSession,
  activeSpaceTranscript,
  archiveSpace,
  botById,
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
const anyRunning = computed(() =>
  membersLive.value.some((m) => m.status === "running" || m.status === "connecting"),
);
const loadingHistory = computed(() => Boolean(store.spaceLoading[space.value.id]) && !transcript.value);
const items = computed(() => transcript.value?.items ?? []);

const scroller = ref<MessageScrollerRef | null>(null);
const following = ref(true);
const canScroll = ref(false);
const deleteOpen = ref(false);

const draft = computed({
  get: () => (sessionId.value ? store.spaceDrafts[sessionId.value] ?? "" : ""),
  set: (v: string) => {
    if (sessionId.value) store.spaceDrafts[sessionId.value] = v;
  },
});

// ------------------------------------------------------------ 会话管理

const sessionMenuOpen = ref(false);
const renameOpen = ref(false);
const renameValue = ref("");
const renameBusy = ref(false);

const sessionMenu = computed(() => ({
  items: [
    ...(space.value.sessions ?? []).map((s) => ({
      key: s.id,
      label: s.id === sessionId.value ? `● ${s.name}` : s.name,
    })),
    { type: "divider" as const },
    { key: "__new", label: "新建会话" },
    { key: "__rename", label: "重命名当前会话", disabled: !session.value },
    { key: "__delete", label: "删除当前会话", danger: true, disabled: (space.value.sessions?.length ?? 0) <= 1 },
  ],
  onClick: ({ key }: { key: string }) => {
    if (key === "__new") {
      void newSpaceSession(space.value.id).then(() => message.success("已新建会话"));
    } else if (key === "__rename") {
      renameValue.value = session.value?.name ?? "";
      renameOpen.value = true;
    } else if (key === "__delete") {
      void onDeleteSession();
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

async function onDeleteSession() {
  const sid = sessionId.value;
  if (!sid) return;
  if ((space.value.sessions?.length ?? 0) <= 1) {
    message.warning("空间至少保留一个会话");
    return;
  }
  try {
    await deleteSpaceSession(space.value.id, sid);
    message.success("已删除会话");
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

// Stable Sender props & IME composition guard (matches Composer.vue commit 441da08)
const senderRef = ref<SenderRef | null>(null);
const senderAutoSize = { minRows: 1, maxRows: 7 };
const sendKey = computed(() => (store.settings?.sendKey === "enter" ? "enter" : "shiftEnter"));
const senderPlaceholder = computed(
  () => `直接发给超管「${leadMember.value?.botName || "Leader"}」调度，或输入 @ 指定成员…`,
);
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
      name: space.value.leaderName || "Leader",
      description: `空间超管 Bot · ${a?.name || space.value.leaderAgentId}`,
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
// 编辑器输入经 onDraftChange 直接同步 slots；程序化改动（@提及插入、
// 成员面板 mention、会话切换、发送清空）经 tokenizeDraft 由纯文本重建。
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
    if (pre) segs.push({ type: "text", value: pre });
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
  if (rest) segs.push({ type: "text", value: rest });
  return segs;
}

watch(draft, (val) => {
  if (val === lastEditorValue) {
    lastEditorValue = null;
    return;
  }
  draftSlots.value = tokenizeDraft(val);
});

function insertMentionName(targetName: string) {
  const cur = draft.value;
  const range = mentionRange.value;
  if (range && mentionOpen.value) {
    draft.value = `${cur.slice(0, range.start)}@${targetName} ${cur.slice(range.end)}`;
  } else {
    const sep = cur && !/\s$/.test(cur) ? " " : "";
    draft.value = `${cur}${sep}@${targetName} `;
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

function onComposerKeydown(e: KeyboardEvent): void | false {
  if (isImeComposing(e)) {
    if (e.key === "Enter") return false;
    return;
  }
  if (mentionOpen.value && filteredMentionTargets.value.length > 0) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      mentionIndex.value = (mentionIndex.value + 1) % filteredMentionTargets.value.length;
      return false;
    }
    if (e.key === "ArrowUp") {
      e.preventDefault();
      mentionIndex.value =
        (mentionIndex.value - 1 + filteredMentionTargets.value.length) % filteredMentionTargets.value.length;
      return false;
    }
    if (e.key === "Enter" || e.key === "Tab") {
      e.preventDefault();
      const chosen = filteredMentionTargets.value[mentionIndex.value];
      if (chosen) insertMentionName(chosen.name);
      return false;
    }
    if (e.key === "Escape") {
      e.preventDefault();
      mentionOpen.value = false;
      return false;
    }
  }
  const modKey = isMac.value ? e.metaKey : e.ctrlKey;
  if (store.settings?.sendKey !== "enter" && modKey && e.key === "Enter") {
    e.preventDefault();
    void onSend();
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

const shortCwd = computed(() => {
  const p = space.value.cwd || space.value.dir || "";
  if (!p) return "";
  const home = store.boot?.home;
  if (home && p === home) return "~";
  if (home && p.startsWith(home + "/")) return "~" + p.slice(home.length);
  return p;
});

async function revealCwd() {
  const p = space.value.cwd || space.value.dir || "";
  if (!p) return;
  try {
    await api.reveal(p);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

async function onSend(msgFromSender?: string) {
  if (mentionOpen.value) return;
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
  attachedImages.value = [];
  draft.value = "";
  senderRef.value?.clear?.();
  following.value = true;
  try {
    await sendSpace(space.value.id, store.activeSpaceSessionId ?? "", blocks);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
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
      return run.dispatchedBy ? `${run.dispatchedBy} 派发` : "Lead 派发";
    case "callback":
      return "汇总回报";
    case "summarize":
      return "沉淀记忆";
    default:
      return run.isLead ? "Lead 响应" : "";
  }
}

function botAvatarOf(botId: string): string {
  if (botId === LEADER_BOT_ID) return space.value.leaderAvatar || "";
  return botById(botId)?.avatar || "";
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

/** All thought text of a run merged into one block, so interleaved 3s thoughts don't repeat headers. */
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

function copyActionItems(run: Extract<SpaceItem, { kind: "bot_run" }>) {
  return [
    {
      key: "copy",
      label: "复制回答",
      actionRender: () => h(ActionsCopy, { text: spaceBotAnswerText(run) }),
    },
  ];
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

// ---- Slack-style rows -------------------------------------------------------

const expandedActivity = ref<Record<string, boolean>>({});
const expandedDispatch = ref<Record<string, boolean>>({});

function toggleActivity(runId: string) {
  expandedActivity.value = { ...expandedActivity.value, [runId]: !expandedActivity.value[runId] };
}

function toggleDispatch(runId?: string) {
  if (!runId) return;
  expandedDispatch.value = { ...expandedDispatch.value, [runId]: !expandedDispatch.value[runId] };
}

function timeText(t?: number): string {
  if (!t) return "";
  const d = new Date(t);
  const hm = `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
  return d.toDateString() === new Date().toDateString() ? hm : `${d.getMonth() + 1}/${d.getDate()} ${hm}`;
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
    else parts.push(`执行了 ${calls} 步工具调用`);
  }
  return parts.join(" · ") || "执行活动";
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

/** Splits user text into plain parts and highlighted @mention parts. */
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
      void archiveSpace(space.value.id, !space.value.archived).then(() => {
        if (!space.value.archived) void selectSpace(null, false);
        message.success(space.value.archived ? "已恢复" : "已归档");
      });
    }
    if (key === "delete") deleteOpen.value = true;
  },
}));

/** Compact, agent-friendly diagnostic dump of the space for bug reports. */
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
      <!-- Top Bar -->
      <header class="oc-chat-topbar flex-none h-titlebar flex items-center gap-[10px] pl-[18px] pr-3 bg-sidebar glass border-0 border-b border-solid border-line relative z-12">
        <div class="flex items-center gap-2 min-w-0 flex-1 overflow-hidden drag" :class="{ 'pl-[66px]': isMac && store.sidebarCollapsed }">
          <Tooltip v-if="store.sidebarCollapsed" :title="`展开侧栏 (${isMac ? '⌘' : 'Ctrl'} B)`" :mouse-enter-delay="0.4">
            <button class="icon-btn text-[14px] no-drag" @click="store.sidebarCollapsed = false">
              <MenuUnfoldOutlined />
            </button>
          </Tooltip>

          <div class="flex items-center gap-2 min-w-0 flex-1 overflow-hidden">
            <span class="text-[13.5px] font-semibold tracking-[-0.015em] text-ink truncate no-drag">
              {{ space.name }}
            </span>

            <Dropdown :menu="sessionMenu" :trigger="['click']" placement="bottomLeft">
              <button
                type="button"
                class="inline-flex items-center gap-1 h-[22px] px-[7px] rounded-[6px] border-0 bg-transparent text-[11px] text-ink-3 max-w-[220px] min-w-0 flex-[0_1_auto] cursor-pointer transition-colors hover:bg-hover hover:text-ink no-drag"
                title="切换 / 管理会话"
              >
                <Icon icon="lucide:messages-square" :width="11" :height="11" class="flex-none" />
                <span class="truncate">{{ session?.name || "会话" }}</span>
                <Icon icon="lucide:chevron-down" :width="10" :height="10" class="flex-none opacity-70" />
              </button>
            </Dropdown>

            <Tooltip v-if="shortCwd" :title="`${space.cwd ? '绑定项目目录' : '空间专属目录'}：${space.cwd || space.dir}`" :mouse-enter-delay="0.4">
              <button
                type="button"
                class="inline-flex items-center gap-[5px] h-[22px] px-[7px] rounded-[6px] border-0 bg-transparent text-[11px] text-ink-3 max-w-[220px] min-w-0 flex-[0_1_auto] cursor-pointer font-mono transition-colors hover:bg-hover hover:text-ink-2 no-drag"
                @click="revealCwd"
              >
                <FolderOpenOutlined />
                <span class="truncate">{{ shortCwd }}</span>
              </button>
            </Tooltip>
          </div>
        </div>

        <div class="flex items-center gap-[2px] flex-none no-drag">
          <Tooltip :title="`文件与终端面板 (${isMac ? '⌘' : 'Ctrl'} J)`" :mouse-enter-delay="0.35">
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

      <!-- Messages Timeline -->
      <div class="flex-1 min-h-0 relative flex flex-col">
        <div
          v-if="loadingHistory"
          class="absolute inset-0 z-5 flex items-center justify-center px-5 pointer-events-none"
        >
          <div class="inline-flex items-center gap-2 px-3.5 py-2 rounded-full bg-surface glass-sm border border-solid border-line shadow-card text-[12.5px] text-ink-2">
            <span class="w-3 h-3 rounded-full border-[1.5px] border-solid border-line-strong border-t-ink-solid animate-oc-spin" />
            <span>正在加载协作记录…</span>
          </div>
        </div>

        <!-- Empty Space Intro -->
        <div
          v-else-if="items.length === 0"
          class="absolute inset-0 z-5 flex items-center justify-center px-6 pointer-events-none"
        >
          <div class="max-w-[440px] flex flex-col items-center gap-3.5 -mt-8 text-center animate-oc-bubble-in pointer-events-auto">
            <div class="flex items-center -space-x-2">
              <div
                v-for="m in membersLive.slice(0, 5)"
                :key="m.botId"
                class="relative rounded-full border-2 border-solid border-[var(--bg)] bg-modal"
              >
                <BotAvatar
                  :avatar="botAvatarOf(m.botId)"
                  :name="m.botName"
                  :size="42"
                  state="happy"
                  animated
                  interactive
                  class="rounded-full"
                />
                <span
                  v-if="m.isLead"
                  class="absolute -top-1 -right-1 w-4 h-4 rounded-full bg-modal border border-solid border-warn/60 grid place-items-center text-warn"
                  title="空间超管 Bot（Leader）"
                >
                  <Icon icon="lucide:crown" :width="9" :height="9" />
                </span>
              </div>
            </div>
            <div>
              <div class="text-[16px] font-semibold text-ink">{{ space.name }}</div>
              <div v-if="space.description" class="text-[12.5px] text-ink-2 mt-1">{{ space.description }}</div>
              <div class="text-[12px] text-ink-3 mt-2 leading-[1.6]">
                直接发消息将由 Leader「<span class="text-ink-2 fw-550">{{ leadMember?.botName || "Leader" }}</span>」统筹拆解并派发给成员；<br />
                输入 <code class="px-1 py-0.5 rounded bg-hover text-ink-2 font-mono text-[11px]">@成员名</code> 可直接定向呼叫指定 Bot。
              </div>
            </div>
            <div class="flex flex-wrap items-center justify-center gap-1.5 mt-1">
              <button
                v-for="t in mentionTargets"
                :key="t.id"
                type="button"
                class="inline-flex items-center gap-1 h-7 px-2.5 rounded-full border border-solid text-[12px] cursor-pointer transition-colors"
                :class="
                  t.isLead
                    ? 'border-warn/45 bg-warn-soft/30 text-ink hover:border-warn/70'
                    : 'border-line bg-surface text-ink-2 hover:border-line-strong hover:text-ink'
                "
                @click="insertMentionName(t.name)"
              >
                <Icon v-if="t.isLead" icon="lucide:crown" :width="11" :height="11" class="text-warn" />
                <span>@{{ t.name }}</span>
              </button>
            </div>
          </div>
        </div>

        <MessageScroller
          ref="scroller"
          :key="space.id"
          :follow="following"
          class="flex-1 min-h-0"
          :busy="anyRunning"
          :back-to-bottom="canScroll"
          @update:follow="(v) => (following = v)"
          @scroll="updateScrollable"
        >
          <div class="max-w-content mx-auto px-5 pt-4 pb-2 min-h-full flex flex-col gap-3">
            <template v-for="item in items" :key="item.id">
              <!-- System Notice -->
              <div
                v-if="item.kind === 'notice'"
                class="flex justify-center my-1"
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

              <!-- User Bubble (right) -->
              <div v-else-if="item.kind === 'user'" class="mine animate-oc-bubble-in">
                <Bubble
                  placement="end"
                  variant="filled"
                  shape="corner"
                  class="oc-user-bubble w-full"
                  :content="userText(item.blocks) || ' '"
                >
                  <template #avatar>
                    <div class="mt-[5px] w-8 h-8 rounded-full inline-flex items-center justify-center overflow-hidden flex-none bg-surface glass-sm border border-solid border-line-strong shadow-card text-ink-2">
                      <img v-if="store.userAvatar" :src="store.userAvatar" alt="用户头像" class="w-full h-full object-cover block" />
                      <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" class="w-[15px] h-[15px]">
                        <path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2" />
                        <circle cx="12" cy="7" r="4" />
                      </svg>
                    </div>
                  </template>
                  <template #content>
                    <div class="flex flex-col gap-2">
                      <div
                        v-if="item.blocks.some((b) => b.type === 'image')"
                        class="oc-turn-imgs flex gap-[6px] flex-wrap justify-start"
                      >
                        <Image
                          v-for="(img, idx) in item.blocks.filter((b): b is Extract<Block, { type: 'image' }> => b.type === 'image')"
                          :key="idx"
                          :src="`data:${img.mimeType};base64,${img.data}`"
                          alt="附件图片"
                        />
                      </div>
                      <div v-if="userText(item.blocks)" class="user-text whitespace-pre-wrap break-words">
                        <template v-for="(part, pi) in splitMentionParts(userText(item.blocks), item.mentions)" :key="pi">
                          <span
                            v-if="part.botName"
                            class="inline px-1 rounded-[4px] bg-accent-soft text-accent fw-580"
                          >@{{ part.botName }}</span>
                          <template v-else>{{ part.text }}</template>
                        </template>
                      </div>
                    </div>
                  </template>
                </Bubble>
              </div>

              <!-- Bot Run Bubble (left) -->
              <div v-else-if="item.kind === 'bot_run'" class="group/turn min-w-0 animate-oc-bubble-in">
                <Bubble
                  placement="start"
                  variant="borderless"
                  class="oc-agent-bubble w-full"
                  :content="spaceBotAnswerText(item) || ' '"
                >
                  <template #avatar>
                    <div class="relative flex-none">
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
                      <span
                        v-if="item.isLead"
                        class="absolute -top-1 -right-1 w-3.5 h-3.5 rounded-full bg-modal border border-solid border-line-strong grid place-items-center text-warn shadow-card"
                        title="空间超管 Bot（Leader）"
                      >
                        <Icon icon="lucide:crown" :width="8" :height="8" />
                      </span>
                    </div>
                  </template>

                  <template #header>
                    <div class="flex items-center gap-[6px] h-8 leading-none flex-wrap">
                      <span class="text-[12.5px] fw-600 text-ink">{{ item.botName }}</span>
                      <span
                        v-if="item.isLead"
                        class="inline-flex items-center gap-0.5 px-1.5 h-[17px] rounded-full bg-warn-soft text-warn text-[10px] fw-600"
                      >
                        <Icon icon="lucide:crown" :width="10" :height="10" />
                        Lead
                      </span>
                      <span
                        v-if="item.agentName"
                        class="text-[10.5px] text-ink-3 px-1.5 py-[1px] rounded bg-hover border border-solid border-line"
                      >
                        {{ item.agentName }}
                      </span>
                      <span
                        v-if="sourceLabel(item)"
                        class="text-[10.5px] text-ink-3 px-1.5 py-[1px] rounded bg-hover"
                      >
                        {{ sourceLabel(item) }}
                      </span>
                      <span class="text-[10.5px] text-ink-3 font-mono">{{ timeText(item.startedAt) }}</span>
                      <span v-if="isRunStreaming(item)" class="inline-flex items-center gap-[5px] text-[11px] text-ok">
                        <span class="w-[5px] h-[5px] rounded-full bg-ok animate-[oc-pulse_1.2s_ease-in-out_infinite]" />
                        <span>处理中</span>
                      </span>
                    </div>
                  </template>

                  <template #content>
                    <div class="min-w-0">
                      <!-- Collapsed activity: thought + tool calls fold into one quiet line -->
                      <button
                        v-if="hasActivity(item)"
                        type="button"
                        class="inline-flex items-center gap-1 h-[20px] px-1.5 rounded-[6px] border-0 bg-transparent text-[11px] text-ink-3 cursor-pointer transition-colors hover:bg-hover hover:text-ink-2"
                        @click="toggleActivity(item.id)"
                      >
                        <Icon
                          :icon="expandedActivity[item.id] ? 'lucide:chevron-down' : 'lucide:chevron-right'"
                          :width="11"
                          :height="11"
                        />
                        <Icon icon="lucide:workflow" :width="12" :height="12" />
                        <span>{{ activityLabel(item) }}</span>
                      </button>
                      <!-- Expanded activity: thoughts merged into one block, tools into one chain -->
                      <div
                        v-if="expandedActivity[item.id] && hasActivity(item)"
                        class="oc-space-activity mt-0.5 mb-1.5 flex flex-col items-start"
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

                      <!-- Body: final answer + dispatch / plan / permission blocks -->
                      <div class="min-w-0">
                        <div
                          v-if="item.source === 'dispatch' && item.task"
                          class="mb-2 px-2.5 py-1.5 rounded-[8px] border border-solid border-line bg-hover/70 text-[11.5px] text-ink-2"
                        >
                          <span class="text-ink-3">指派任务：</span>{{ item.task }}
                        </div>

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
                            class="my-1 inline-flex items-center gap-1.5 max-w-full px-2 py-1 rounded-[7px] bg-hover text-[11.5px] text-ink-2"
                          >
                            <Icon icon="lucide:key-round" :width="12" :height="12" class="text-warn flex-none" />
                            <span class="truncate">{{ seg.toolCall?.title || "权限请求" }}</span>
                            <span class="flex-none text-[10.5px] fw-580 text-warn">等待确认</span>
                          </div>

                          <!-- Dispatch: system block with per-worker state & inline reply -->
                          <div
                            v-else-if="seg.kind === 'dispatch' && seg.dispatches.length"
                            class="my-2 rounded-[10px] border border-solid border-line bg-surface-2/50 overflow-hidden"
                          >
                            <div class="px-2.5 py-[6px] flex items-center gap-1.5 text-[11px] fw-580 text-ink-2 border-0 border-b border-solid border-line">
                              <Icon icon="lucide:git-branch" :width="12" :height="12" class="text-warn" />
                              <span>任务派发 · {{ seg.dispatches.length }} 项</span>
                            </div>
                            <div
                              v-for="(d, di) in seg.dispatches"
                              :key="d.runId || di"
                              class="px-2.5 py-1.5"
                            >
                              <button
                                type="button"
                                class="w-full flex items-start gap-2 rounded-[6px] border-0 bg-transparent p-0 text-left cursor-pointer transition-colors hover:bg-hover/70"
                                @click="toggleDispatch(d.runId)"
                              >
                                <BotAvatar
                                  :avatar="botAvatarOf(d.botId)"
                                  :name="d.botName"
                                  :size="18"
                                  class="rounded-full flex-none mt-[1px]"
                                />
                                <span class="text-[12px] fw-580 text-ink flex-none">@{{ d.botName }}</span>
                                <span class="text-[12px] text-ink-2 min-w-0 flex-1 truncate">{{ d.task }}</span>
                                <span
                                  v-if="dispatchRunState(d.runId)"
                                  class="flex-none text-[10px] fw-600 px-1.5 rounded"
                                  :class="
                                    dispatchRunState(d.runId) === 'running'
                                      ? 'text-ok bg-ok-soft'
                                      : dispatchRunState(d.runId) === 'done'
                                        ? 'text-ok'
                                        : dispatchRunState(d.runId) === 'failed'
                                          ? 'text-err bg-err-soft'
                                          : 'text-ink-3'
                                  "
                                >
                                  {{ dispatchStateLabel[dispatchRunState(d.runId)!] }}
                                </span>
                                <Icon
                                  v-if="dispatchWorkerRun(d.runId)"
                                  :icon="d.runId && expandedDispatch[d.runId] ? 'lucide:chevron-down' : 'lucide:chevron-right'"
                                  :width="12"
                                  :height="12"
                                  class="text-ink-3 flex-none mt-[2px]"
                                />
                              </button>
                              <div
                                v-if="d.runId && expandedDispatch[d.runId] && dispatchWorkerRun(d.runId)"
                                class="mt-1.5 ml-[26px] pl-2.5 border-0 border-l-2 border-solid border-line text-[12.5px] leading-relaxed text-ink-2 whitespace-pre-wrap break-words"
                              >
                                {{ workerReplyText(d.runId) || (dispatchRunState(d.runId) === "running" ? "执行中…" : "（无正文输出）") }}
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
                          class="flex items-center gap-2 text-[13px] text-ink-3 pt-[2px] pb-[6px]"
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
                          class="notice flex items-center gap-[7px] text-[12.5px] mt-[6px] mb-[8px] text-err bg-err-soft rounded-[8px] px-[10px] py-[7px]"
                        >
                          <WarningOutlined />
                          <span>{{ item.end.error || `回合结束：${item.end.stopReason}` }}</span>
                        </div>
                        <div
                          v-else-if="item.end?.stopReason === 'cancelled'"
                          class="notice flex items-center gap-[7px] text-[12px] text-ink-3 mt-[4px] mb-[6px]"
                        >
                          已停止生成
                        </div>
                      </div>
                    </div>
                  </template>

                  <template v-if="!isRunStreaming(item) && spaceBotAnswerText(item)" #footer>
                    <div class="flex items-center gap-1 h-[24px] opacity-65 group-hover/turn:opacity-100 transition-opacity">
                      <Actions :items="copyActionItems(item)" variant="borderless" class="oc-actions" />
                      <span v-if="runDurationText(item)" class="text-[11px] text-ink-3 ml-1 font-mono">
                        {{ runDurationText(item) }}
                      </span>
                    </div>
                  </template>
                </Bubble>
              </div>
            </template>
            <div class="h-4 flex-none" />
          </div>
        </MessageScroller>
      </div>

      <!-- Bottom Composer Area -->
      <div class="flex-none relative px-5 pb-[14px] bg-transparent z-10">
        <div class="max-w-content mx-auto relative">
          <!-- Pending Permission Requests Deck -->
          <div
            v-if="pendingPerms.length > 0"
            class="mb-2 rounded-[12px] border border-solid border-warn/45 bg-surface-strong glass shadow-card p-2.5 flex flex-col gap-2"
          >
            <div
              v-for="p in pendingPerms"
              :key="p.requestId"
              class="flex items-center justify-between gap-2 flex-wrap"
            >
              <div class="flex items-center gap-2 min-w-0">
                <BotAvatar :avatar="botAvatarOf(p.botId)" :name="p.botName" :size="20" state="notifying" class="rounded-full flex-none" />
                <span class="text-[12px] fw-580 text-ink flex-none">{{ p.botName }}</span>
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

          <!-- @ Mention Autocomplete Popup -->
          <div
            v-if="mentionOpen && filteredMentionTargets.length > 0"
            class="absolute left-0 bottom-full mb-2 w-[290px] max-h-[240px] overflow-y-auto rounded-[12px] bg-surface-strong glass border border-solid border-line-strong shadow-pop p-1.5 z-30 flex flex-col gap-0.5"
          >
            <div class="px-2 py-1 text-[10.5px] text-ink-3 flex items-center justify-between">
              <span>选择要 @ 呼叫的成员</span>
              <span class="font-mono">↑↓ Enter</span>
            </div>
            <button
              v-for="(t, idx) in filteredMentionTargets"
              :key="t.id"
              type="button"
              class="w-full px-2 py-1.5 rounded-[8px] border-0 flex items-center gap-2 text-left cursor-pointer transition-colors"
              :class="idx === mentionIndex ? 'bg-active text-ink' : 'bg-transparent text-ink-2 hover:bg-hover hover:text-ink'"
              @mousedown.prevent="insertMentionName(t.name)"
              @mouseenter="mentionIndex = idx"
            >
              <BotAvatar :avatar="t.avatar" :name="t.name" :size="22" class="rounded-full flex-none" />
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-1.5">
                  <span class="text-[12.5px] fw-560 truncate">{{ t.name }}</span>
                  <span
                    v-if="t.isLead"
                    class="inline-flex items-center gap-0.5 px-1 h-[15px] rounded bg-warn-soft text-warn text-[9.5px] fw-600"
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

          <div
            class="relative z-2 border border-solid border-line-strong bg-surface glass rounded-[18px] shadow-composer transition-all duration-180 ease-oc overflow-hidden focus-within:bg-surface-strong focus-within:border-[color-mix(in_srgb,var(--ink)_28%,var(--border-strong))] focus-within:shadow-[var(--shadow-composer),0_0_0_3px_var(--accent-soft)]"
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
              :on-submit="onSend"
              :on-paste-file="onPasteFile"
              :on-key-down="onComposerKeydown"
            >
              <template #suffix><span class="hidden" /></template>
              <template #footer>
                <div class="flex items-center justify-between gap-2 min-h-8">
                  <div class="flex items-center gap-1 text-[11.5px] text-ink-3 min-w-0">
                    <Tooltip title="插入 @ 提及成员" :mouse-enter-delay="0.35">
                      <button
                        type="button"
                        class="inline-flex items-center gap-1 h-7 px-2 rounded-[8px] border border-solid border-transparent bg-transparent text-ink-2 text-[11.5px] cursor-pointer transition-colors hover:bg-hover hover:border-line hover:text-ink"
                        @click="openMentionPicker"
                      >
                        <span class="font-mono fw-600">@</span>
                        <span>提及</span>
                      </button>
                    </Tooltip>
                    <Tooltip title="添加图片" :mouse-enter-delay="0.35">
                      <button
                        type="button"
                        class="inline-grid place-items-center w-7 h-7 rounded-[8px] border border-solid border-transparent bg-transparent text-ink-2 cursor-pointer transition-colors hover:bg-hover hover:border-line hover:text-ink p-0"
                        @click="imageInput?.click()"
                      >
                        <Icon icon="lucide:image" :width="14" :height="14" />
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
                    <span class="truncate ml-1 hidden sm:inline">
                      默认调度：<span class="text-ink-2">{{ leadMember?.botName || "未设置" }}</span>
                    </span>
                  </div>

                  <div class="flex items-center gap-1.5 flex-none">
                    <button
                      type="button"
                      class="inline-flex items-center gap-1 h-7 px-3 rounded-[8px] border-0 bg-ink-solid text-ink-inv text-[12px] fw-560 cursor-pointer transition-opacity hover:opacity-90 disabled:opacity-35 disabled:cursor-not-allowed"
                      :disabled="!draft.trim() && attachedImages.length === 0"
                      @click="onSend()"
                    >
                      <Icon icon="lucide:arrow-up" :width="13" :height="13" />
                      <span>发送</span>
                    </button>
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
        placeholder="会话名称"
        @keydown.enter="submitRename"
      />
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
</style>
