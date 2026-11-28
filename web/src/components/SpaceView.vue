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
import { MessageScroller } from "@antdv-next/x-pro";
import type { MessageScrollerRef } from "@antdv-next/x-pro";
import { Icon } from "@iconify/vue";
import { Dropdown, Image, Modal, Tooltip, message } from "antdv-next";
import { computed, h, nextTick, ref, watch } from "vue";
import { api } from "../api";
import { stateForLiveStatus } from "../botAvatar";
import {
  activeSpace,
  activeSpaceMembers,
  activeSpaceTranscript,
  archiveSpace,
  botById,
  cancelSpace,
  cancelSpaceBot,
  deleteSpace,
  isMac,
  openSpaceDialog,
  pinSpace,
  respondSpace,
  selectSpace,
  sendSpace,
  store,
  summarizeSpaceMemory,
} from "../store";
import {
  spaceBotAnswerText,
  stripSpaceDispatchBlocks,
  userText,
  type Segment,
  type SpaceItem,
} from "../transcript";
import type { Block, PermissionOption, SpaceMemberLive } from "../types";
import BotAvatar from "./BotAvatar.vue";
import PlanCard from "./PlanCard.vue";
import ReasoningBlock from "./ReasoningBlock.vue";
import TextBlock from "./TextBlock.vue";
import ToolChain from "./ToolChain.vue";
import WindowControls from "./WindowControls.vue";

const LEADER_BOT_ID = "__leader__";

const space = computed(() => activeSpace.value!);
const transcript = computed(() => activeSpaceTranscript.value);
const isDedicatedLeaderSpace = computed(
  () => space.value.leaderMode === "agent" || (!space.value.leaderMode && Boolean(space.value.leaderAgentId)),
);
const membersLive = computed<SpaceMemberLive[]>(() => {
  if (activeSpaceMembers.value.length > 0) return activeSpaceMembers.value;
  const out: SpaceMemberLive[] = [];
  if (isDedicatedLeaderSpace.value && space.value.leaderAgentId) {
    const a = store.agents.find((x) => x.id === space.value.leaderAgentId);
    out.push({
      botId: LEADER_BOT_ID,
      botName: space.value.leaderName || "Leader",
      agentId: space.value.leaderAgentId,
      agentName: a?.name || space.value.leaderAgentId,
      isLead: true,
      status: "idle" as const,
    });
  }
  for (const id of space.value.memberBotIds ?? []) {
    const b = botById(id);
    const agent = store.agents.find((a) => a.id === b?.agentId);
    out.push({
      botId: id,
      botName: b?.name || id,
      agentId: b?.agentId || "",
      agentName: agent?.name || b?.agentId || "",
      isLead: !isDedicatedLeaderSpace.value && id === space.value.leadBotId,
      status: "idle" as const,
    });
  }
  return out;
});

const leadMember = computed(() => membersLive.value.find((m) => m.isLead) ?? membersLive.value[0] ?? null);
const workerMembers = computed(() => membersLive.value.filter((m) => !m.isLead));
const runningMembers = computed(() =>
  membersLive.value.filter((m) => m.status === "running" || m.status === "connecting"),
);
const anyRunning = computed(() => runningMembers.value.length > 0);
const loadingHistory = computed(() => Boolean(store.spaceLoading[space.value.id]) && !transcript.value);
const items = computed(() => transcript.value?.items ?? []);

const showMemberBar = ref(true);
const scroller = ref<MessageScrollerRef | null>(null);
const following = ref(true);
const canScroll = ref(false);
const deleteOpen = ref(false);
const summarizing = ref(false);

const draft = computed({
  get: () => store.spaceDrafts[space.value.id] ?? "",
  set: (v: string) => {
    store.spaceDrafts[space.value.id] = v;
  },
});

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

function onDraftChange(val: string) {
  draft.value = val;
  if (!composing.value) {
    updateMentionTrigger(val);
  }
}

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
    await respondSpace(space.value.id, p.botId, p.requestId, optionId);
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
    await sendSpace(space.value.id, blocks);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

async function onStopAll() {
  try {
    await cancelSpace(space.value.id);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

async function onStopBot(botId: string) {
  try {
    await cancelSpaceBot(space.value.id, botId);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

async function onSummarizeMemory() {
  if (summarizing.value) return;
  summarizing.value = true;
  try {
    await summarizeSpaceMemory(space.value.id);
    message.success("已请 Lead Agent 整理并沉淀群共享 MEMORY.md");
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  } finally {
    summarizing.value = false;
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
  const th = run.segments.find((s) => s.kind === "thought");
  if (!th || th.kind !== "thought" || !th.endedAt) return undefined;
  return Math.max(1, Math.round((th.endedAt - th.startedAt) / 1000));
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

function memberStatusLabel(m: SpaceMemberLive): string {
  if (m.pending && m.pending > 0) return "待确认";
  switch (m.status) {
    case "running":
      return "执行中";
    case "connecting":
      return "连接中";
    case "error":
      return "出错";
    case "ready":
      return "在线";
    default:
      return "待命";
  }
}

const moreMenu = computed(() => ({
  items: [
    {
      key: "settings",
      label: "空间成员与 SOUL / MEMORY 设定",
      icon: h(SettingOutlined),
    },
    {
      key: "pin",
      label: space.value.pinned ? "取消置顶" : "置顶空间",
      icon: space.value.pinned ? h(PushpinFilled) : h(PushpinOutlined),
    },
    {
      key: "archive",
      label: space.value.archived ? "取消归档" : "归档空间",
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

            <!-- Stacked Member Avatars Trigger -->
            <Tooltip :title="showMemberBar ? '收起成员栏' : '展开成员栏'" :mouse-enter-delay="0.35">
              <button
                type="button"
                class="inline-flex items-center gap-1.5 h-[24px] pl-1 pr-2 rounded-full bg-hover border border-solid border-line text-[11px] text-ink-2 cursor-pointer flex-none transition-colors hover:bg-active hover:text-ink no-drag"
                @click="showMemberBar = !showMemberBar"
              >
                <span class="inline-flex items-center -space-x-[5px]">
                  <BotAvatar
                    v-for="m in membersLive.slice(0, 4)"
                    :key="m.botId"
                    :avatar="botAvatarOf(m.botId)"
                    :name="m.botName"
                    :size="16"
                    :state="stateForLiveStatus(m.status, (m.pending ?? 0) > 0)"
                    class="rounded-full border border-solid border-[var(--bg)]"
                  />
                </span>
                <span class="font-mono">{{ membersLive.length }}</span>
              </button>
            </Tooltip>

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
          <Tooltip title="请 Lead 总结近期决策并写入群 MEMORY.md" :mouse-enter-delay="0.35">
            <button
              type="button"
              class="inline-flex items-center gap-1 h-7 px-2 rounded-[7px] border-0 bg-transparent text-ink-3 text-[11.5px] cursor-pointer transition-colors hover:bg-hover hover:text-ink disabled:opacity-45"
              :disabled="summarizing || anyRunning"
              @click="onSummarizeMemory"
            >
              <Icon icon="lucide:brain" :width="13.5" :height="13.5" />
              <span class="hidden sm:inline">沉淀记忆</span>
            </button>
          </Tooltip>
          <Tooltip title="空间成员与 SOUL / MEMORY 设定" :mouse-enter-delay="0.35">
            <button class="icon-btn text-[14px]" aria-label="空间设定" @click="openSpaceDialog(space.id)">
              <SettingOutlined />
            </button>
          </Tooltip>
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

      <!-- Live Member Bar (Leader Agent pinned first, separated from Worker Bots) -->
      <div
        v-if="showMemberBar"
        class="flex-none px-4 py-2 bg-surface-2/60 border-0 border-b border-solid border-line flex items-center gap-2 overflow-x-auto"
      >
        <div
          v-if="leadMember"
          class="group/mem inline-flex items-center gap-1.5 h-[28px] pl-1.5 pr-2.5 rounded-full border border-solid text-[11.5px] flex-none transition-all duration-130"
          :class="
            (leadMember.pending ?? 0) > 0
              ? 'border-warn/70 bg-warn-soft text-ink'
              : leadMember.status === 'running' || leadMember.status === 'connecting'
                ? 'border-ok/60 bg-ok-soft/70 text-ink'
                : 'border-warn/45 bg-warn-soft/35 text-ink hover:border-warn/70'
          "
        >
          <button
            type="button"
            class="inline-flex items-center gap-1.5 border-0 bg-transparent p-0 text-inherit cursor-pointer"
            :title="`空间超管 Bot · 点击 @${leadMember.botName}`"
            @click="insertMentionName(leadMember.botName)"
          >
            <BotAvatar
              :avatar="botAvatarOf(leadMember.botId)"
              :name="leadMember.botName"
              :size="18"
              :state="stateForLiveStatus(leadMember.status, (leadMember.pending ?? 0) > 0)"
              class="rounded-full"
            />
            <span class="fw-600 max-w-[110px] truncate">{{ leadMember.botName }}</span>
            <span class="inline-flex items-center gap-0.5 text-[10px] fw-600 text-warn">
              <Icon icon="lucide:crown" :width="10.5" :height="10.5" />
              超管
            </span>
            <span
              v-if="leadMember.agentName && leadMember.botId === LEADER_BOT_ID"
              class="text-[10px] text-ink-3"
            >
              · {{ leadMember.agentName }}
            </span>
            <span
              v-if="leadMember.status !== 'idle'"
              class="text-[10px] px-1 rounded"
              :class="
                (leadMember.pending ?? 0) > 0
                  ? 'text-warn fw-580'
                  : leadMember.status === 'running' || leadMember.status === 'connecting'
                    ? 'text-ok fw-580'
                    : leadMember.status === 'error'
                      ? 'text-err'
                      : 'text-ink-3'
              "
            >
              {{ memberStatusLabel(leadMember) }}
            </span>
          </button>
          <Tooltip v-if="leadMember.status === 'running'" :title="`停止 @${leadMember.botName}`">
            <button
              type="button"
              class="inline-grid place-items-center w-4 h-4 rounded-full border-0 bg-err-soft text-err cursor-pointer ml-0.5 hover:bg-err hover:text-white transition-colors"
              @click.stop="onStopBot(leadMember.botId)"
            >
              <Icon icon="lucide:square" :width="8" :height="8" />
            </button>
          </Tooltip>
        </div>

        <span v-if="leadMember && workerMembers.length > 0" class="w-[1px] h-4 bg-line flex-none" aria-hidden="true" />

        <div
          v-for="m in workerMembers"
          :key="m.botId"
          class="group/mem inline-flex items-center gap-1.5 h-[28px] pl-1.5 pr-2 rounded-full border border-solid text-[11.5px] flex-none transition-all duration-130"
          :class="
            (m.pending ?? 0) > 0
              ? 'border-warn/60 bg-warn-soft/70 text-ink'
              : m.status === 'running' || m.status === 'connecting'
                ? 'border-ok/50 bg-ok-soft/60 text-ink'
                : 'border-line bg-surface/70 text-ink-2 hover:border-line-strong hover:text-ink'
          "
        >
          <button
            type="button"
            class="inline-flex items-center gap-1.5 border-0 bg-transparent p-0 text-inherit cursor-pointer"
            :title="`点击 @${m.botName} 提问`"
            @click="insertMentionName(m.botName)"
          >
            <BotAvatar
              :avatar="botAvatarOf(m.botId)"
              :name="m.botName"
              :size="18"
              :state="stateForLiveStatus(m.status, (m.pending ?? 0) > 0)"
              class="rounded-full"
            />
            <span class="fw-540 max-w-[100px] truncate">{{ m.botName }}</span>
            <span
              class="text-[10px] px-1 rounded"
              :class="
                (m.pending ?? 0) > 0
                  ? 'text-warn fw-580'
                  : m.status === 'running' || m.status === 'connecting'
                    ? 'text-ok fw-580'
                    : m.status === 'error'
                      ? 'text-err'
                      : 'text-ink-3'
              "
            >
              {{ memberStatusLabel(m) }}
            </span>
          </button>
          <Tooltip v-if="m.status === 'running'" :title="`停止 @${m.botName}`">
            <button
              type="button"
              class="inline-grid place-items-center w-4 h-4 rounded-full border-0 bg-err-soft text-err cursor-pointer ml-0.5 hover:bg-err hover:text-white transition-colors"
              @click.stop="onStopBot(m.botId)"
            >
              <Icon icon="lucide:square" :width="8" :height="8" />
            </button>
          </Tooltip>
        </div>

        <button
          type="button"
          class="inline-flex items-center gap-1 h-[28px] px-2.5 rounded-full border border-dashed border-line-strong bg-transparent text-[11.5px] text-ink-3 cursor-pointer flex-none transition-colors hover:border-ink-solid hover:text-ink"
          @click="openSpaceDialog(space.id)"
        >
          <Icon icon="lucide:user-plus" :width="12" :height="12" />
          <span>管理 Leader 与成员</span>
        </button>
      </div>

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

              <!-- User Bubble -->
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
                        {{ userText(item.blocks) }}
                      </div>
                      <div v-if="item.mentions?.length" class="flex flex-wrap gap-1 pt-0.5">
                        <span
                          v-for="m in item.mentions"
                          :key="m.botId"
                          class="inline-flex items-center gap-1 px-1.5 h-[18px] rounded bg-active text-[10.5px] text-ink-2"
                        >
                          @{{ m.botName }}
                        </span>
                      </div>
                    </div>
                  </template>
                </Bubble>
              </div>

              <!-- Bot Run Bubble -->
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
                      <span v-if="isRunStreaming(item)" class="inline-flex items-center gap-[5px] text-[11px] text-ok">
                        <span class="w-[5px] h-[5px] rounded-full bg-ok animate-[oc-pulse_1.2s_ease-in-out_infinite]" />
                        <span>处理中</span>
                      </span>
                    </div>
                  </template>

                  <template #content>
                    <div class="min-w-0">
                      <!-- Dispatched task context banner -->
                      <div
                        v-if="item.source === 'dispatch' && item.task"
                        class="mb-2 px-2.5 py-1.5 rounded-[8px] border border-solid border-line bg-hover/70 text-[11.5px] text-ink-2"
                      >
                        <span class="text-ink-3">指派任务：</span>{{ item.task }}
                      </div>

                      <template v-for="(seg, si) in item.segments" :key="seg.id">
                        <ReasoningBlock
                          v-if="seg.kind === 'thought'"
                          :text="seg.text"
                          :live="isRunStreaming(item) && !seg.endedAt"
                          :duration-sec="runReasoningSec(item)"
                        />
                        <PlanCard v-else-if="seg.kind === 'plan'" :entries="seg.entries" />
                        <ToolChain v-else-if="seg.kind === 'tools'" :calls="seg.calls" :live="isRunStreaming(item)" />

                        <!-- Structured Lead Dispatch Cards -->
                        <div
                          v-else-if="seg.kind === 'dispatch' && seg.dispatches.length"
                          class="my-2 rounded-[10px] border border-solid border-line bg-surface glass-sm p-2.5 flex flex-col gap-1.5"
                        >
                          <div class="flex items-center gap-1.5 text-[11px] fw-580 text-ink-2">
                            <Icon icon="lucide:git-branch" :width="12" :height="12" class="text-warn" />
                            <span>任务派发（{{ seg.dispatches.length }} 项）</span>
                          </div>
                          <div
                            v-for="(d, di) in seg.dispatches"
                            :key="di"
                            class="flex items-start gap-2 px-2 py-1.5 rounded-[7px] bg-hover/80 text-[12px]"
                          >
                            <BotAvatar
                              :avatar="botAvatarOf(d.botId)"
                              :name="d.botName"
                              :size="18"
                              class="rounded-full flex-none mt-0.5"
                            />
                            <div class="min-w-0 flex-1">
                              <span class="fw-580 text-ink">@{{ d.botName }}</span>
                              <span class="text-ink-2 ml-1.5">{{ d.task }}</span>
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

                        <div
                          v-else-if="seg.kind === 'text' && cleanSegmentText(seg)"
                          class="mb-[6px]"
                        >
                          <TextBlock
                            :content="cleanSegmentText(seg)"
                            :streaming="isRunStreaming(item) && si === item.segments.length - 1"
                          />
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
              :value="draft"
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
                        class="inline-grid place-items-center w-7 h-7 rounded-[8px] border border-solid border-transparent bg-transparent text-ink-2 cursor-pointer transition-colors hover:bg-hover hover:border-line hover:text-ink"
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
                      v-if="anyRunning"
                      type="button"
                      class="inline-flex items-center gap-1 h-7 px-2.5 rounded-[8px] border border-solid border-err/35 bg-err-soft text-err text-[11.5px] fw-540 cursor-pointer transition-opacity hover:opacity-85"
                      @click="onStopAll"
                    >
                      <Icon icon="lucide:square" :width="10" :height="10" />
                      <span>停止全群 ({{ runningMembers.length }})</span>
                    </button>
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
  </div>
</template>
