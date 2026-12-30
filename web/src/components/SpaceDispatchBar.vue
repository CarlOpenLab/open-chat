<script setup lang="ts">
import { Icon } from "@iconify/vue";
import { computed } from "vue";
import type { SpaceDispatchRunState } from "../theme-keys";
import { spaceActorLabel } from "../spaceInstances";
import { activeSpaceNumberedBots } from "../store";
import { spaceActorId } from "../transcript";
import type { SpaceDispatchEntry } from "../types";
import BotAvatar from "./BotAvatar.vue";

const props = defineProps<{
  dispatches: SpaceDispatchEntry[];
  resolveState: (runId?: string) => SpaceDispatchRunState | undefined;
  resolveAvatar: (botId: string) => string;
  resolveDuration?: (runId?: string) => string;
  /** True only when the target run is currently rendered in the main timeline. */
  hasReply: (runId?: string) => boolean;
  /** When false, clicking always opens the sub-agent inspect modal instead of jumping in main stream. */
  canJump?: boolean;
}>();

const emit = defineEmits<{
  jump: [runId: string];
  inspect: [actorId: string, runId?: string];
}>();

const nameOf = (entry: SpaceDispatchEntry) => spaceActorLabel(entry, activeSpaceNumberedBots.value);

interface EnrichedDispatch {
  key: string;
  entry: SpaceDispatchEntry;
  state: SpaceDispatchRunState;
  avatar: string;
  jumpRunId?: string;
  name: string;
  statusText: string;
  duration: string;
}

const rows = computed<EnrichedDispatch[]>(() =>
  props.dispatches.map((d, idx) => {
    const state = props.resolveState(d.runId) ?? "pending";
    const duration = props.resolveDuration?.(d.runId) ?? "";
    const name = nameOf(d);
    const statusText =
      state === "done"
        ? "已完成"
        : state === "running"
          ? "运行中"
          : state === "failed"
            ? "执行失败"
            : "排队中";
    const replyReady = props.canJump !== false && props.hasReply(d.runId);
    return {
      key: d.runId || `${d.botId}-${idx}`,
      entry: d,
      state,
      avatar: props.resolveAvatar(d.botId),
      jumpRunId: replyReady && d.runId ? d.runId : undefined,
      name,
      statusText,
      duration,
    };
  }),
);

function open(r: EnrichedDispatch) {
  if (r.jumpRunId) emit("jump", r.jumpRunId);
  else emit("inspect", spaceActorId(r.entry), r.entry.runId);
}

function dotClass(state: SpaceDispatchRunState): string {
  if (state === "running") return "bg-ok animate-[xc-pulse_1.2s_ease-in-out_infinite]";
  if (state === "done") return "bg-ok";
  if (state === "failed") return "bg-err";
  return "bg-ink-3/65";
}

function pillClass(state: SpaceDispatchRunState): string {
  if (state === "running") {
    return "border-ok/35 bg-ok-soft/35 hover:bg-ok-soft/55 hover:border-ok/50";
  }
  if (state === "failed") {
    return "border-err/35 bg-err-soft/35 hover:bg-err-soft/55 hover:border-err/50";
  }
  return "border-line bg-surface-2/65 hover:bg-hover hover:border-line-strong";
}

function statusClass(state: SpaceDispatchRunState): string {
  if (state === "running") return "text-ok";
  if (state === "failed") return "text-err";
  return "text-ink-3";
}
</script>

<template>
  <div v-if="rows.length > 0" class="mt-2 mb-1 flex items-center gap-1.5 flex-wrap">
    <button
      v-for="r in rows"
      :key="r.key"
      type="button"
      class="inline-flex items-center gap-1.5 max-w-full min-w-0 h-[28px] pl-[5px] pr-2 rounded-[9px] border border-solid text-[12px] leading-[1.35] cursor-pointer transition-colors duration-140 ease-xc"
      :class="pillClass(r.state)"
      :title="r.jumpRunId ? `跳转到 ${r.name} 的回复` : `点击查看 ${r.name} 执行详情`"
      @click="open(r)"
    >
      <span class="relative w-[19px] h-[19px] grid place-items-center flex-none">
        <span class="w-[18px] h-[18px] rounded-full overflow-hidden grid place-items-center">
          <BotAvatar :avatar="r.avatar" :name="r.entry.botName" :size="17" :halo="false" />
        </span>
        <i
          class="absolute -bottom-[1px] -right-[1px] w-[7px] h-[7px] rounded-full border border-solid border-modal"
          :class="dotClass(r.state)"
        />
      </span>

      <span class="flex items-center gap-1 min-w-0 truncate">
        <span class="fw-560 text-ink flex-none">{{ r.name }}</span>
        <span class="text-[11.5px] fw-500 flex-none" :class="statusClass(r.state)">{{ r.statusText }}</span>
        <span v-if="r.duration" class="text-[11px] font-mono text-ink-3 truncate">· {{ r.duration }}</span>
      </span>

      <Icon icon="lucide:chevron-right" :width="12" :height="12" class="text-ink-3/80 flex-none ml-0.5" />
    </button>
  </div>
</template>
