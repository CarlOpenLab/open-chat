<script setup lang="ts">
import { Icon } from "@iconify/vue";
import { Tooltip } from "antdv-next";
import type { PluginHostSDK } from "../../../web/src/plugin/types";

const props = defineProps<{
  sdk: PluginHostSDK;
}>();
</script>

<template>
  <Tooltip title="打开工作区便签（也可用 /note 快速记录）" :mouse-enter-delay="0.35">
    <button
      type="button"
      class="inline-flex items-center gap-1 h-[24px] px-1.5 rounded-[6px] border border-solid border-transparent bg-transparent text-ink-2 text-[11.5px] cursor-pointer transition-colors hover:bg-surface-2 hover:border-line hover:text-ink"
      @click="props.sdk.openWorkspaceTab('panel')"
    >
      <Icon icon="lucide:sticky-note" :width="13" :height="13" class="flex-none" />
      <span>便签</span>
    </button>
  </Tooltip>
</template>
