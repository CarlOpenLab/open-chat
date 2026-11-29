<script setup lang="ts">
import { CloseOutlined, WarningOutlined } from "@antdv-next/icons";
import { Icon } from "@iconify/vue";
import { Modal, Tooltip, message } from "antdv-next";
import { computed, ref, watch } from "vue";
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
  probeModels,
  store,
} from "../store";
import { stripSpaceDispatchBlocks, type Segment, type SpaceItem } from "../transcript";
import type { ConfigSelectOption, SpaceMemberLive } from "../types";
import BotAvatar from "./BotAvatar.vue";
import PlanCard from "./PlanCard.vue";
import ProviderIcon from "./ProviderIcon.vue";
import ReasoningBlock from "./ReasoningBlock.vue";
import TextBlock from "./TextBlock.vue";
import ToolChain from "./ToolChain.vue";

const space = computed(() => activeSpace.value);
const sessionId = computed(() => store.activeSpaceSessionId);
const leadMember = computed(() => activeSpaceMembersLive.value.find((m) => m.isLead) ?? null);
const workerMembers = computed(() => activeSpaceMembersLive.value.filter((m) => !m.isLead));
const totalCount = computed(() => activeSpaceMembersLive.value.length);
const runningCount = computed(
  () => activeSpaceMembersLive.value.filter((m) => m.status === "running" || m.status === "connecting").length,
);

// Floating live detail modal state (click a Bot to inspect its reasoning chain + tool calls + output)
const inspectBotId = ref<string | null>(null);
const inspectMember = computed<SpaceMemberLive | null>(() =>
  inspectBotId.value
    ? activeSpaceMembersLive.value.find((m) => m.botId === inspectBotId.value) ?? null
    : null,
);

function runOfMember(m: SpaceMemberLive): Extract<SpaceItem, { kind: "bot_run" }> | null {
  const list = activeSpaceTranscript.value?.items ?? [];
  if (m.activeRunId) {
    const active = list.find(
      (it): it is Extract<SpaceItem, { kind: "bot_run" }> => it.kind === "bot_run" && it.id === m.activeRunId,
    );
    if (active) return active;
  }
  for (let i = list.length - 1; i >= 0; i--) {
    const it = list[i];
    if (it.kind === "bot_run" && it.botId === m.botId) return it;
  }
  return null;
}

const inspectRun = computed(() => (inspectMember.value ? runOfMember(inspectMember.value) : null));
const inspectStreaming = computed(() => Boolean(inspectRun.value && !inspectRun.value.end));

function openInspect(m: SpaceMemberLive) {
  if (!runOfMember(m) && m.status !== "running" && m.status !== "connecting") return;
  inspectBotId.value = m.botId;
}

function canInspect(m: SpaceMemberLive): boolean {
  return m.status === "running" || m.status === "connecting" || Boolean(runOfMember(m));
}

function thoughtDurationSec(seg: Extract<Segment, { kind: "thought" }>): number | undefined {
  if (!seg.endedAt) return undefined;
  return Math.max(1, Math.round((seg.endedAt - seg.startedAt) / 1000));
}

function cleanText(seg: Extract<Segment, { kind: "text" }>): string {
  return stripSpaceDispatchBlocks(seg.text);
}

watch(
  () => [space.value?.id, sessionId.value],
  () => {
    inspectBotId.value = null;
  },
);

// Lazily probe model metadata for member agents that have not been cached yet,
// so default model names render cleanly even before a session connects.
watch(
  () => [space.value?.id, activeSpaceMembersLive.value.map((m) => m.agentId).join(",")],
  () => {
    const seen = new Set<string>();
    for (const m of activeSpaceMembersLive.value) {
      if (!m.agentId || seen.has(m.agentId)) continue;
      seen.add(m.agentId);
      if (!store.cachedModels[m.agentId] && !store.probingModels[m.agentId]) {
        void probeModels(m.agentId, space.value?.cwd || "");
      }
    }
  },
  { immediate: true },
);

function avatarOf(botId: string): string {
  if (botId === LEADER_BOT_ID) return space.value?.leaderAvatar || "";
  return botById(botId)?.avatar || "";
}

function providerNameOf(m: SpaceMemberLive): string {
  if (m.agentName) return m.agentName;
  if (!m.agentId) return "";
  return store.agents.find((a) => a.id === m.agentId)?.name || m.agentId;
}

function findModelDisplayName(agentId: string, value: string): string {
  const cfg = store.cachedModels[agentId];
  if (!cfg?.options?.length) return value;
  for (const item of cfg.options) {
    if ("options" in item && Array.isArray(item.options)) {
      for (const opt of item.options as ConfigSelectOption[]) {
        if (opt.value === value) return opt.name || opt.value;
      }
    } else {
      const opt = item as ConfigSelectOption;
      if (opt.value === value) return opt.name || opt.value;
    }
  }
  return value;
}

function modelLabelOf(m: SpaceMemberLive): string {
  const configured =
    m.botId === LEADER_BOT_ID
      ? space.value?.leaderModelValue || ""
      : botById(m.botId)?.modelValue || "";
  const raw = m.model || configured;
  if (raw) {
    return m.agentId ? findModelDisplayName(m.agentId, raw) : raw;
  }
  const cachedCur = m.agentId ? store.cachedModels[m.agentId]?.currentValue : undefined;
  if (typeof cachedCur === "string" && cachedCur) {
    return findModelDisplayName(m.agentId, cachedCur);
  }
  return "默认模型";
}

function presenceDotClass(m: SpaceMemberLive): string {
  if (m.pending && m.pending > 0) return "bg-warn animate-oc-pulse";
  if (m.status === "running" || m.status === "connecting") return "bg-ok animate-oc-pulse";
  if (m.status === "error") return "bg-err";
  if (m.status === "ready") return "bg-ok";
  return "bg-ink-3/50";
}

function statusText(m: SpaceMemberLive): string {
  if (m.pending && m.pending > 0) return "待确认权限";
  switch (m.status) {
    case "running":
      return "执行中";
    case "connecting":
      return "连接中";
    case "error":
      return "执行出错";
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
</script>

<template>
  <div v-if="space" class="flex-1 min-h-0 flex flex-col">
    <!-- Header -->
    <div class="flex-none flex items-center gap-2 px-3.5 py-2.5 border-0 border-b border-solid border-line">
      <div class="flex items-center gap-1.5 min-w-0">
        <span class="text-[12.5px] fw-600 text-ink">频道成员</span>
        <span class="text-[11px] font-mono text-ink-3 px-1.5 py-[1px] rounded-full bg-hover">{{ totalCount }}</span>
      </div>
      <span class="flex-1" />
      <button
        v-if="runningCount > 0"
        type="button"
        class="inline-flex items-center gap-1 h-[24px] px-2 rounded-[7px] border border-solid border-err/30 bg-err-soft text-err text-[11px] fw-560 cursor-pointer transition-opacity hover:opacity-85"
        @click="onStopAll"
      >
        <Icon icon="lucide:square" :width="9" :height="9" />
        <span>停止全部 ({{ runningCount }})</span>
      </button>
    </div>

    <!-- Grouped Member List -->
    <div class="flex-1 min-h-0 overflow-y-auto px-2.5 py-2 flex flex-col gap-3">
      <!-- Lead Section -->
      <div v-if="leadMember" class="flex flex-col gap-1">
        <div class="px-1.5 flex items-center gap-1.5 text-[10.5px] fw-600 uppercase tracking-[0.04em] text-ink-3">
          <Icon icon="lucide:crown" :width="11" :height="11" class="text-warn" />
          <span>空间超管</span>
        </div>
        <div
          class="group/card flex items-start gap-2.5 px-2 py-2 rounded-[10px] border border-solid transition-colors duration-130"
          :class="[
            canStop(leadMember)
              ? 'bg-ok-soft/35 border-ok/25 hover:border-ok/45'
              : 'bg-surface/55 border-line/70 hover:bg-hover/70',
            canInspect(leadMember) ? 'cursor-pointer' : '',
          ]"
          :title="canInspect(leadMember) ? '点击查看思维链与详细输出' : undefined"
          @click="openInspect(leadMember)"
        >
          <div class="relative flex-none mt-[1px]">
            <div class="w-[32px] h-[32px] rounded-[9px] bg-modal border border-solid border-line grid place-items-center overflow-visible">
              <BotAvatar
                :avatar="avatarOf(leadMember.botId)"
                :name="leadMember.botName"
                :size="28"
                :state="stateForLiveStatus(leadMember.status, (leadMember.pending ?? 0) > 0)"
                :halo="false"
              />
            </div>
            <span
              class="absolute -right-[2px] -bottom-[2px] w-[9px] h-[9px] rounded-full border-2 border-solid border-[var(--bg-sidebar)]"
              :class="presenceDotClass(leadMember)"
            />
          </div>

          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1.5 min-w-0">
              <span class="text-[13px] fw-600 text-ink truncate">{{ leadMember.botName }}</span>
              <span class="px-1.5 h-[16px] rounded-[4px] bg-warn-soft text-warn text-[9.5px] fw-600 inline-flex items-center flex-none">
                超管
              </span>
            </div>
            <div class="flex items-center gap-1.5 mt-0.5 text-[11px] leading-[15px] min-w-0">
              <span :class="statusTone(leadMember)" class="flex-none fw-520">{{ statusText(leadMember) }}</span>
              <span v-if="(leadMember.queued ?? 0) > 0" class="text-ink-3 flex-none">· 排队 {{ leadMember.queued }}</span>
            </div>
            <div
              class="flex items-center gap-1.5 mt-1 text-[11px] leading-[15px] text-ink-3 min-w-0"
              :title="`${providerNameOf(leadMember)} · ${modelLabelOf(leadMember)}`"
            >
              <ProviderIcon
                v-if="leadMember.agentId"
                :id="leadMember.agentId"
                :name="providerNameOf(leadMember)"
                :size="12"
                class="flex-none opacity-85"
              />
              <span class="flex-none text-ink-2">{{ providerNameOf(leadMember) }}</span>
              <span class="opacity-50 flex-none">·</span>
              <span class="font-mono text-[10.5px] text-ink-3 truncate">{{ modelLabelOf(leadMember) }}</span>
            </div>
          </div>

          <div class="flex items-center gap-1 flex-none mt-0.5">
            <Tooltip v-if="canInspect(leadMember)" title="查看思维链与详细输出" :mouse-enter-delay="0.3">
              <span class="inline-grid place-items-center w-[22px] h-[22px] rounded-[6px] text-ink-3 opacity-0 group-hover/card:opacity-100 transition-opacity hover:bg-hover hover:text-ink">
                <Icon icon="lucide:eye" :width="12.5" :height="12.5" />
              </span>
            </Tooltip>
            <Tooltip
              v-if="canStop(leadMember)"
              :title="`停止 ${leadMember.botName}${(leadMember.queued ?? 0) > 0 ? '（含排队任务）' : ''}`"
              :mouse-enter-delay="0.35"
            >
              <button
                type="button"
                class="inline-grid place-items-center w-[24px] h-[24px] rounded-[7px] border-0 p-0 bg-err-soft text-err cursor-pointer flex-none transition-colors hover:bg-err hover:text-white"
                @click.stop="onStopBot(leadMember.botId, leadMember.botName)"
              >
                <Icon icon="lucide:square" :width="9" :height="9" />
              </button>
            </Tooltip>
          </div>
        </div>
      </div>

      <!-- Worker Members Section -->
      <div class="flex flex-col gap-1">
        <div class="px-1.5 flex items-center justify-between text-[10.5px] fw-600 uppercase tracking-[0.04em] text-ink-3">
          <span>协作成员 · {{ workerMembers.length }}</span>
        </div>

        <div
          v-for="m in workerMembers"
          :key="m.botId"
          class="group/card flex items-start gap-2.5 px-2 py-2 rounded-[10px] border border-solid transition-colors duration-130"
          :class="[
            canStop(m)
              ? 'bg-ok-soft/35 border-ok/25 hover:border-ok/45'
              : 'border-transparent hover:bg-hover/60',
            canInspect(m) ? 'cursor-pointer' : '',
          ]"
          :title="canInspect(m) ? '点击查看思维链与详细输出' : undefined"
          @click="openInspect(m)"
        >
          <div class="relative flex-none mt-[1px]">
            <div class="w-[30px] h-[30px] rounded-[8px] bg-surface border border-solid border-line grid place-items-center overflow-visible">
              <BotAvatar
                :avatar="avatarOf(m.botId)"
                :name="m.botName"
                :size="26"
                :state="stateForLiveStatus(m.status, (m.pending ?? 0) > 0)"
                :halo="false"
              />
            </div>
            <span
              class="absolute -right-[2px] -bottom-[2px] w-[8.5px] h-[8.5px] rounded-full border-2 border-solid border-[var(--bg-sidebar)]"
              :class="presenceDotClass(m)"
            />
          </div>

          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1.5 min-w-0">
              <span class="text-[12.5px] fw-580 text-ink truncate">{{ m.botName }}</span>
              <span class="px-1 h-[15px] rounded-[4px] bg-hover text-ink-3 text-[9.5px] fw-560 inline-flex items-center flex-none">
                BOT
              </span>
            </div>
            <div class="flex items-center gap-1.5 mt-0.5 text-[11px] leading-[15px] min-w-0">
              <span :class="statusTone(m)" class="flex-none fw-520">{{ statusText(m) }}</span>
              <span v-if="(m.queued ?? 0) > 0" class="text-ink-3 flex-none">· 排队 {{ m.queued }}</span>
            </div>
            <div
              class="flex items-center gap-1.5 mt-1 text-[11px] leading-[15px] text-ink-3 min-w-0"
              :title="`${providerNameOf(m)} · ${modelLabelOf(m)}`"
            >
              <ProviderIcon
                v-if="m.agentId"
                :id="m.agentId"
                :name="providerNameOf(m)"
                :size="12"
                class="flex-none opacity-85"
              />
              <span class="flex-none text-ink-2">{{ providerNameOf(m) }}</span>
              <span class="opacity-50 flex-none">·</span>
              <span class="font-mono text-[10.5px] text-ink-3 truncate">{{ modelLabelOf(m) }}</span>
            </div>
          </div>

          <div class="flex items-center gap-1 flex-none mt-0.5">
            <Tooltip v-if="canInspect(m)" title="查看思维链与详细输出" :mouse-enter-delay="0.3">
              <span class="inline-grid place-items-center w-[22px] h-[22px] rounded-[6px] text-ink-3 opacity-0 group-hover/card:opacity-100 transition-opacity hover:bg-hover hover:text-ink">
                <Icon icon="lucide:eye" :width="12.5" :height="12.5" />
              </span>
            </Tooltip>
            <Tooltip
              v-if="canStop(m)"
              :title="`停止 ${m.botName}${(m.queued ?? 0) > 0 ? '（含排队任务）' : ''}`"
              :mouse-enter-delay="0.35"
            >
              <button
                type="button"
                class="inline-grid place-items-center w-[24px] h-[24px] rounded-[7px] border-0 p-0 bg-err-soft text-err cursor-pointer flex-none transition-colors hover:bg-err hover:text-white"
                @click.stop="onStopBot(m.botId, m.botName)"
              >
                <Icon icon="lucide:square" :width="9" :height="9" />
              </button>
            </Tooltip>
          </div>
        </div>

        <div
          v-if="workerMembers.length === 0"
          class="rounded-[10px] border border-dashed border-line px-3 py-4 text-center text-[11.5px] text-ink-3"
        >
          暂无其他协作成员，点击下方管理按钮邀请 Bot 加入空间
        </div>
      </div>
    </div>

    <!-- Footer -->
    <div class="flex-none px-3 py-2 border-0 border-t border-solid border-line flex items-center justify-end gap-2">
      <button
        type="button"
        class="inline-flex items-center gap-1 h-[26px] px-2.5 rounded-[7px] border border-solid border-line bg-surface/70 text-[11.5px] fw-530 text-ink-2 cursor-pointer transition-colors hover:bg-surface hover:border-line-strong hover:text-ink flex-none"
        @click="openSpaceDialog(space.id)"
      >
        <Icon icon="lucide:user-plus" :width="12" :height="12" />
        <span>管理成员</span>
      </button>
    </div>

    <!-- Floating Bot Execution Detail Dialog (Reasoning Chain + Tool Calls + Live Output) -->
    <Modal
      :open="Boolean(inspectMember)"
      :width="680"
      :footer="null"
      :closable="false"
      wrap-class-name="oc-settings-modal"
      centered
      @cancel="inspectBotId = null"
    >
      <div v-if="inspectMember" class="flex flex-col max-h-[min(80dvh,640px)] bg-modal overflow-hidden">
        <!-- Modal Header -->
        <header class="flex-none px-5 py-3.5 border-0 border-b border-solid border-line flex items-center justify-between gap-3">
          <div class="flex items-center gap-2.5 min-w-0">
            <div class="w-[34px] h-[34px] rounded-[9px] bg-hover border border-solid border-line grid place-items-center flex-none">
              <BotAvatar
                :avatar="avatarOf(inspectMember.botId)"
                :name="inspectMember.botName"
                :size="28"
                :state="stateForLiveStatus(inspectMember.status, (inspectMember.pending ?? 0) > 0)"
                :animated="inspectStreaming"
                :halo="false"
              />
            </div>
            <div class="min-w-0">
              <div class="flex items-center gap-1.5">
                <span class="text-[14px] fw-600 text-ink truncate">{{ inspectMember.botName }}</span>
                <span
                  v-if="inspectMember.isLead"
                  class="px-1.5 h-[16px] rounded-[4px] bg-warn-soft text-warn text-[9.5px] fw-600 inline-flex items-center flex-none"
                >
                  超管
                </span>
                <span
                  v-else
                  class="px-1 h-[15px] rounded-[4px] bg-hover text-ink-3 text-[9.5px] fw-560 inline-flex items-center flex-none"
                >
                  BOT
                </span>
                <span
                  class="inline-flex items-center gap-1 text-[11px] fw-530 ml-1"
                  :class="statusTone(inspectMember)"
                >
                  <i class="w-[5.5px] h-[5.5px] rounded-full" :class="presenceDotClass(inspectMember)" />
                  <span>{{ statusText(inspectMember) }}</span>
                </span>
              </div>
              <div class="flex items-center gap-1.5 mt-0.5 text-[11px] text-ink-3">
                <ProviderIcon
                  v-if="inspectMember.agentId"
                  :id="inspectMember.agentId"
                  :name="providerNameOf(inspectMember)"
                  :size="11.5"
                  class="flex-none opacity-85"
                />
                <span class="text-ink-2">{{ providerNameOf(inspectMember) }}</span>
                <span class="opacity-45">·</span>
                <span class="font-mono text-[10.5px]">{{ modelLabelOf(inspectMember) }}</span>
              </div>
            </div>
          </div>

          <div class="flex items-center gap-1.5 flex-none">
            <button
              v-if="canStop(inspectMember)"
              type="button"
              class="inline-flex items-center gap-1 h-[26px] px-2.5 rounded-[7px] border border-solid border-err/30 bg-err-soft text-err text-[11.5px] fw-560 cursor-pointer transition-opacity hover:opacity-85"
              @click="onStopBot(inspectMember.botId, inspectMember.botName)"
            >
              <Icon icon="lucide:square" :width="9" :height="9" />
              <span>停止</span>
            </button>
            <button
              type="button"
              class="inline-grid place-items-center w-7 h-7 border-0 p-0 rounded-[7px] bg-transparent text-ink-3 cursor-pointer transition-colors hover:bg-hover hover:text-ink"
              aria-label="关闭"
              @click="inspectBotId = null"
            >
              <CloseOutlined class="text-[12.5px]" />
            </button>
          </div>
        </header>

        <!-- Modal Body: Live Reasoning Chain + Tool Calls + Output -->
        <div class="flex-1 min-h-0 overflow-y-auto px-5 py-4 flex flex-col gap-2">
          <template v-if="inspectRun">
            <div
              v-if="inspectRun.task"
              class="mb-1 pl-2.5 py-1.5 border-0 border-l-[3px] border-solid border-l-line-strong bg-hover/40 rounded-r-[6px] text-[12px] text-ink-2 leading-relaxed"
            >
              <span class="text-ink-3 fw-560">当前任务：</span>{{ inspectRun.task }}
            </div>

            <template v-for="(seg, si) in inspectRun.segments" :key="seg.id">
              <ReasoningBlock
                v-if="seg.kind === 'thought'"
                :text="seg.text"
                :live="inspectStreaming && !seg.endedAt"
                :duration-sec="thoughtDurationSec(seg)"
              />
              <ToolChain
                v-else-if="seg.kind === 'tools'"
                :calls="seg.calls"
                :live="inspectStreaming"
              />
              <PlanCard v-else-if="seg.kind === 'plan'" :entries="seg.entries" />
              <div v-else-if="seg.kind === 'text' && cleanText(seg)" class="mt-1">
                <TextBlock
                  :content="cleanText(seg)"
                  :streaming="inspectStreaming && si === inspectRun.segments.length - 1"
                />
              </div>
              <div
                v-else-if="seg.kind === 'notice'"
                class="flex items-center gap-[7px] text-[12px] my-1"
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
              v-if="inspectStreaming && inspectRun.segments.length === 0"
              class="flex items-center gap-2 text-[13px] text-ink-3 py-4"
            >
              <span class="inline-flex gap-[3px]">
                <i class="w-[4.5px] h-[4.5px] rounded-full bg-ink-3 animate-[oc-pulse_1.2s_ease-in-out_infinite]" />
                <i class="w-[4.5px] h-[4.5px] rounded-full bg-ink-3 animate-[oc-pulse_1.2s_ease-in-out_infinite] [animation-delay:0.15s]" />
                <i class="w-[4.5px] h-[4.5px] rounded-full bg-ink-3 animate-[oc-pulse_1.2s_ease-in-out_infinite] [animation-delay:0.3s]" />
              </span>
              <span class="shimmer-text">正在思考并准备执行…</span>
            </div>

            <div
              v-if="inspectRun.end && inspectRun.end.stopReason !== 'end_turn' && inspectRun.end.stopReason !== 'cancelled'"
              class="flex items-center gap-[7px] text-[12.5px] mt-1 text-err bg-err-soft rounded-[8px] px-[10px] py-[7px]"
            >
              <WarningOutlined />
              <span>{{ inspectRun.end.error || `回合结束：${inspectRun.end.stopReason}` }}</span>
            </div>
            <div
              v-else-if="inspectRun.end?.stopReason === 'cancelled'"
              class="flex items-center gap-[6px] text-[11.5px] text-ink-3 mt-1"
            >
              <Icon icon="lucide:ban" :width="11.5" :height="11.5" />
              <span>已停止生成</span>
            </div>
          </template>

          <div
            v-else
            class="flex items-center justify-center gap-2 text-[13px] text-ink-3 py-8"
          >
            <span class="inline-flex gap-[3px]">
              <i class="w-[4.5px] h-[4.5px] rounded-full bg-ink-3 animate-[oc-pulse_1.2s_ease-in-out_infinite]" />
              <i class="w-[4.5px] h-[4.5px] rounded-full bg-ink-3 animate-[oc-pulse_1.2s_ease-in-out_infinite] [animation-delay:0.15s]" />
              <i class="w-[4.5px] h-[4.5px] rounded-full bg-ink-3 animate-[oc-pulse_1.2s_ease-in-out_infinite] [animation-delay:0.3s]" />
            </span>
            <span class="shimmer-text">正在建立连接…</span>
          </div>
        </div>
      </div>
    </Modal>
  </div>
</template>
