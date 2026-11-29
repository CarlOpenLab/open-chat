<script setup lang="ts">
import { Icon } from "@iconify/vue";
import { Tooltip, message } from "antdv-next";
import { computed } from "vue";
import { stateForLiveStatus } from "../botAvatar";
import {
  LEADER_BOT_ID,
  activeSpace,
  activeSpaceMembersLive,
  activeSpaceTranscript,
  botById,
  cancelSpaceBot,
  cancelSpaceSession,
  openSpaceDialog,
  store,
} from "../store";
import { stripSpaceDispatchBlocks, type SpaceItem } from "../transcript";
import type { SpaceMemberLive } from "../types";
import BotAvatar from "./BotAvatar.vue";

const space = computed(() => activeSpace.value);
const sessionId = computed(() => store.activeSpaceSessionId);
const leadMember = computed(() => activeSpaceMembersLive.value.find((m) => m.isLead) ?? null);
const workerMembers = computed(() => activeSpaceMembersLive.value.filter((m) => !m.isLead));
const sortedMembers = computed(() => {
  const lead = leadMember.value;
  return lead ? [lead, ...workerMembers.value] : workerMembers.value;
});
const runningCount = computed(
  () => activeSpaceMembersLive.value.filter((m) => m.status === "running" || m.status === "connecting").length,
);

function avatarOf(botId: string): string {
  if (botId === LEADER_BOT_ID) return space.value?.leaderAvatar || "";
  return botById(botId)?.avatar || "";
}

function statusText(m: SpaceMemberLive): string {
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

function statusTone(m: SpaceMemberLive): string {
  if (m.pending && m.pending > 0) return "text-warn";
  if (m.status === "running" || m.status === "connecting") return "text-ok";
  if (m.status === "error") return "text-err";
  return "text-ink-3";
}

// 当前正在执行的任务摘要：dispatch 有 task 字段，lead/mention 回退取首个文本段。
function currentTask(m: SpaceMemberLive): string {
  if (m.status !== "running" || !m.activeRunId) return "";
  const run = (activeSpaceTranscript.value?.items ?? []).find(
    (it): it is Extract<SpaceItem, { kind: "bot_run" }> => it.kind === "bot_run" && it.id === m.activeRunId,
  );
  if (!run) return "";
  const task = run.task?.trim();
  if (task) return task;
  for (const seg of run.segments) {
    if (seg.kind === "text" && seg.text.trim()) {
      return stripSpaceDispatchBlocks(seg.text).replace(/\s+/g, " ");
    }
  }
  return "";
}

function canStop(m: SpaceMemberLive): boolean {
  return m.status === "running" || m.status === "connecting" || (m.queued ?? 0) > 0;
}

async function onStopBot(botId: string, name: string) {
  if (!space.value || !sessionId.value) return;
  try {
    await cancelSpaceBot(space.value.id, sessionId.value, botId);
    message.success(`已停止 @${name}`);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

async function onStopAll() {
  if (!space.value || !sessionId.value) return;
  try {
    await cancelSpaceSession(space.value.id, sessionId.value);
    message.success("已停止全部成员");
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

// 点击行 = 把该 Bot 以 @ 插入空间输入框。
function mention(name: string) {
  if (!space.value || !sessionId.value) return;
  const cur = store.spaceDrafts[sessionId.value] ?? "";
  const sep = cur && !/\s$/.test(cur) ? " " : "";
  store.spaceDrafts[sessionId.value] = `${cur}${sep}@${name} `;
}
</script>

<template>
  <div v-if="space" class="flex-1 min-h-0 flex flex-col">
    <div class="flex-none flex items-center gap-2 px-3 py-2 border-0 border-b border-solid border-line">
      <span class="text-[12px] fw-600 text-ink">协作成员</span>
      <span class="text-[11px] text-ink-3">{{ sortedMembers.length }}</span>
      <span class="flex-1" />
      <button
        v-if="runningCount > 0"
        type="button"
        class="inline-flex items-center gap-1 h-[24px] px-2 rounded-[7px] border border-solid border-err/35 bg-err-soft text-err text-[11px] fw-560 cursor-pointer transition-opacity hover:opacity-85"
        @click="onStopAll"
      >
        <Icon icon="lucide:square" :width="9" :height="9" />
        <span>停止全部 ({{ runningCount }})</span>
      </button>
    </div>

    <div class="flex-1 min-h-0 overflow-y-auto px-2 py-1.5 flex flex-col gap-[2px]">
      <div
        v-for="m in sortedMembers"
        :key="m.botId"
        class="group/row flex items-center gap-2.5 px-2 py-[7px] rounded-[10px] cursor-pointer transition-colors duration-120"
        :class="canStop(m) ? 'bg-ok-soft/40' : 'hover:bg-hover'"
        :title="`点击 @${m.botName}`"
        @click="mention(m.botName)"
      >
        <BotAvatar
          :avatar="avatarOf(m.botId)"
          :name="m.botName"
          :size="28"
          :state="stateForLiveStatus(m.status, (m.pending ?? 0) > 0)"
          class="rounded-full flex-none"
        />
        <div class="min-w-0 flex-1">
          <div class="flex items-center gap-1.5 min-w-0">
            <span class="text-[13px] fw-580 text-ink truncate max-w-[150px]">{{ m.botName }}</span>
            <span
              v-if="m.isLead"
              class="inline-flex items-center gap-0.5 flex-none text-[9.5px] fw-600 text-warn"
            >
              <Icon icon="lucide:crown" :width="10" :height="10" />
              超管
            </span>
          </div>
          <div class="text-[11px] leading-[15px] truncate" :class="statusTone(m)">
            {{ statusText(m) }}<template v-if="(m.queued ?? 0) > 0"> · 排队 {{ m.queued }}</template>
          </div>
          <div v-if="currentTask(m)" class="text-[11px] leading-[15px] text-ink-3 truncate" :title="currentTask(m)">
            {{ currentTask(m) }}
          </div>
        </div>
        <Tooltip
          v-if="canStop(m)"
          :title="`停止 @${m.botName}${(m.queued ?? 0) > 0 ? '（含排队任务）' : ''}`"
          :mouse-enter-delay="0.35"
        >
          <button
            type="button"
            class="inline-grid place-items-center w-[22px] h-[22px] rounded-full border-0 p-0 bg-err-soft text-err cursor-pointer flex-none transition-colors hover:bg-err hover:text-white"
            @click.stop="onStopBot(m.botId, m.botName)"
          >
            <Icon icon="lucide:square" :width="9" :height="9" />
          </button>
        </Tooltip>
      </div>

      <div v-if="sortedMembers.length === 0" class="flex-1 flex items-center justify-center text-[12px] text-ink-3 p-4 text-center">
        还没有成员，先添加协作 Bot
      </div>
    </div>

    <div class="flex-none px-3 py-2 border-0 border-t border-solid border-line flex items-center justify-between gap-2">
      <span class="text-[10.5px] text-ink-3 truncate">点击成员可插入 @ 提及</span>
      <button
        type="button"
        class="inline-flex items-center gap-1 h-[24px] px-2 rounded-[7px] border-0 bg-transparent text-[11px] text-ink-3 cursor-pointer transition-colors hover:bg-hover hover:text-ink flex-none"
        @click="openSpaceDialog(space.id)"
      >
        <Icon icon="lucide:user-plus" :width="11" :height="11" />
        <span>管理</span>
      </button>
    </div>
  </div>
</template>
