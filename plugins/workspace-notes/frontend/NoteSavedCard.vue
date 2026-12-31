<script setup lang="ts">
import { Icon } from "@iconify/vue";
import { Button } from "antdv-next";
import type { PluginHostSDK } from "../../../web/src/plugin/types";

const props = defineProps<{
  sdk: PluginHostSDK;
  card: {
    id: string;
    title?: string;
    data?: Record<string, unknown>;
  };
}>();
</script>

<template>
  <div class="rounded-[11px] border border-solid border-line bg-hover/80 px-3.5 py-2.5 flex items-start justify-between gap-3">
    <div class="flex items-start gap-2.5 min-w-0 flex-1">
      <span class="w-7 h-7 rounded-[8px] bg-modal border border-solid border-line inline-grid place-items-center text-accent flex-none mt-0.5">
        <Icon icon="lucide:sticky-note" :width="14" :height="14" />
      </span>
      <div class="min-w-0 flex-1">
        <div class="text-[12px] fw-600 text-ink">{{ card.title || "已保存到工作区便签" }}</div>
        <div class="text-[12.5px] text-ink-2 mt-0.5 whitespace-pre-wrap break-words selectable">
          {{ String(card.data?.text ?? "") }}
        </div>
      </div>
    </div>
    <Button size="small" class="flex-none" @click="props.sdk.openWorkspaceTab('panel')">
      查看便签
    </Button>
  </div>
</template>
