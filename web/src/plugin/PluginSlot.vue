<script setup lang="ts">
import { computed, onErrorCaptured, ref, watch } from "vue";
import type { Component } from "vue";
import { createPluginSDK } from "./registry";

const props = defineProps<{
  pluginId: string;
  component: Component;
  componentProps?: Record<string, unknown>;
}>();

const errorMessage = ref<string | null>(null);
const sdk = computed(() => createPluginSDK(props.pluginId));

watch(
  () => [props.pluginId, props.component],
  () => {
    errorMessage.value = null;
  },
);

onErrorCaptured((err) => {
  errorMessage.value = err instanceof Error ? err.message : String(err);
  console.error(`[plugin:${props.pluginId}] component render error`, err);
  return false;
});
</script>

<template>
  <div v-if="errorMessage" class="rounded-[10px] border border-solid border-err/30 bg-err-soft px-3 py-2 text-[12px] text-err">
    <div class="font-medium">插件渲染异常（{{ pluginId }}）</div>
    <div class="text-[11px] opacity-85 mt-0.5 break-all">{{ errorMessage }}</div>
  </div>
  <component :is="component" v-else :sdk="sdk" v-bind="componentProps" />
</template>
