<script setup lang="ts">
import { Icon } from "@iconify/vue";
import { Tooltip, message } from "antdv-next";
import { computed, watch } from "vue";
import { stateForLiveStatus } from "../botAvatar";
import {
  LEADER_BOT_ID,
  activeSpace,
  activeSpaceMembersLive,
  botById,
  cancelSpaceBot,
  cancelSpaceSession,
  openSpaceDialog,
  probeModels,
  store,
} from "../store";
import type { ConfigSelectOption, SpaceMemberLive } from "../types";
import BotAvatar from "./BotAvatar.vue";
import ProviderIcon from "./ProviderIcon.vue";

const space = computed(() => activeSpace.value);
const sessionId = computed(() => store.activeSpaceSessionId);
const leadMember = computed(() => activeSpaceMembersLive.value.find((m) => m.isLead) ?? null);
const workerMembers = computed(() => activeSpaceMembersLive.value.filter((m) => !m.isLead));
const totalCount = computed(() => activeSpaceMembersLive.value.length);
const runningCount = computed(
  () => activeSpaceMembersLive.value.filter((m) => m.status === "running" || m.status === "connecting").length,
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
          class="flex items-start gap-2.5 px-2 py-2 rounded-[10px] border border-solid transition-colors duration-130"
          :class="
            canStop(leadMember)
              ? 'bg-ok-soft/35 border-ok/25'
              : 'bg-surface/55 border-line/70'
          "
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

          <div v-if="canStop(leadMember)" class="flex items-center gap-1 flex-none mt-0.5">
            <Tooltip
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
          class="flex items-start gap-2.5 px-2 py-2 rounded-[10px] border border-solid transition-colors duration-130"
          :class="
            canStop(m)
              ? 'bg-ok-soft/35 border-ok/25'
              : 'border-transparent hover:bg-hover/60'
          "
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

          <div v-if="canStop(m)" class="flex items-center gap-1 flex-none mt-0.5">
            <Tooltip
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
  </div>
</template>
