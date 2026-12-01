<script setup lang="ts">
import { Button, Input, Modal, TextArea, message } from "antdv-next";
import { ref, watch } from "vue";
import { api } from "../api";
import { store } from "../store";
import type { BundlePreview, BundleSource } from "../types";

const url = ref("");
const payload = ref("");
const preview = ref<BundlePreview | null>(null);
const sourceLabel = ref("");
const error = ref("");
const busy = ref(false);
const fileInput = ref<HTMLInputElement | null>(null);

function reset() {
  url.value = "";
  payload.value = "";
  preview.value = null;
  sourceLabel.value = "";
  error.value = "";
  busy.value = false;
}

function messageOf(e: unknown) {
  return e instanceof Error ? e.message : String(e);
}

function showPreview(p: BundlePreview) {
  preview.value = p;
  payload.value = p.payload;
}

async function previewPayload() {
  if (!payload.value.trim() || busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    showPreview(await api.previewBundle(payload.value));
  } catch (e) {
    preview.value = null;
    error.value = messageOf(e);
  } finally {
    busy.value = false;
  }
}

async function fetchSource(src: BundleSource) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  preview.value = null;
  sourceLabel.value = src.url || src.path || "";
  try {
    showPreview(await api.previewBundleSource(src));
  } catch (e) {
    error.value = messageOf(e);
  } finally {
    busy.value = false;
  }
}

function fetchUrl() {
  const target = url.value.trim();
  if (!target) return;
  void fetchSource({ url: target });
}

function onFile(e: Event) {
  const input = e.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  if (file.size > 4 << 20) {
    error.value = "文件超过 4 MB";
    return;
  }
  sourceLabel.value = file.name;
  void file.text().then((text) => {
    payload.value = text;
    void previewPayload();
  });
}

async function apply() {
  const p = preview.value;
  if (!p || busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    const res = await api.importBundle(p.payload, sourceLabel.value);
    const bots = res.bots.length;
    const spaces = res.spaces.length;
    message.success(
      spaces > 0 ? `已导入 ${bots} 个 Bot、${spaces} 个协作空间` : `已导入 ${bots} 个 Bot`,
    );
    store.importOpen = false;
  } catch (e) {
    error.value = messageOf(e);
  } finally {
    busy.value = false;
  }
}

watch(
  () => store.importOpen,
  (open) => {
    if (!open) return;
    reset();
    const src = store.importSource;
    store.importSource = null;
    if (src) void fetchSource(src);
  },
);

watch(
  () => store.importSource,
  (src) => {
    if (!store.importOpen || !src) return;
    store.importSource = null;
    reset();
    void fetchSource(src);
  },
);

watch(payload, (value) => {
  if (preview.value && preview.value.payload !== value) preview.value = null;
});
</script>

<template>
  <Modal
    :open="store.importOpen"
    title="导入物料"
    :width="620"
    centered
    :footer="null"
    @cancel="store.importOpen = false"
  >
    <div class="flex flex-col gap-3 pt-1">
      <p class="m-0 text-[12.5px] leading-[1.55] text-ink-3">
        支持 .ocbundle 文件、粘贴 JSON，或从链接读取。导入只创建 Bot 与协作空间，不会自动运行或设置定时任务。
      </p>

      <div class="flex items-center gap-2">
        <Input
          v-model:value="url"
          size="small"
          placeholder="https://…/bundle.json"
          class="font-mono"
          @press-enter="fetchUrl"
        />
        <Button size="small" :loading="busy && !preview" @click="fetchUrl">从链接读取</Button>
      </div>

      <div class="flex items-center gap-2">
        <Button size="small" @click="fileInput?.click()">选择 .ocbundle</Button>
        <span class="min-w-0 truncate text-[11.5px] text-ink-3">{{ sourceLabel }}</span>
        <input
          ref="fileInput"
          type="file"
          accept=".ocbundle,application/json"
          hidden
          @change="onFile"
        />
      </div>

      <TextArea
        v-model:value="payload"
        :rows="8"
        class="font-mono"
        placeholder='或粘贴 JSON：{"bots":[{"name":"…","agentId":"…"}]}'
      />

      <div class="flex justify-end">
        <Button size="small" :loading="busy" :disabled="!payload.trim()" @click="previewPayload">
          预览
        </Button>
      </div>

      <div v-if="error" class="text-[12px] text-err">{{ error }}</div>

      <div
        v-if="preview"
        class="flex max-h-[340px] flex-col gap-2 overflow-auto rounded-[10px] border border-solid border-line bg-surface-2 p-3"
      >
        <div class="text-[12.5px] fw-600 text-ink">
          将导入 {{ preview.bots.length }} 个 Bot、{{ preview.spaces.length }} 个协作空间
        </div>

        <div
          v-for="b in preview.bots"
          :key="b.key"
          class="flex flex-col gap-1 rounded-[8px] border border-solid border-line bg-modal px-2.5 py-2"
        >
          <div class="flex min-w-0 items-center gap-2 text-[12.5px] text-ink">
            <span class="truncate fw-560">{{ b.name }}</span>
            <span class="flex-none font-mono text-[11px] text-ink-3">{{ b.agentId }}</span>
            <span v-if="!b.agentAvailable" class="flex-none text-[11px] text-warn">本机不可用</span>
          </div>
          <div v-if="b.description" class="text-[11.5px] text-ink-3">{{ b.description }}</div>
          <div v-if="b.soul" class="whitespace-pre-wrap text-[11px] leading-[1.5] text-ink-3 line-clamp-3">
            {{ b.soul }}
          </div>
        </div>

        <div
          v-for="s in preview.spaces"
          :key="s.key"
          class="flex flex-col gap-1 rounded-[8px] border border-solid border-line bg-modal px-2.5 py-2"
        >
          <div class="flex min-w-0 items-center gap-2 text-[12.5px] text-ink">
            <span class="truncate fw-560">{{ s.name }}</span>
            <span class="flex-none text-[11px] text-ink-3">协作空间</span>
          </div>
          <div class="text-[11.5px] text-ink-3">
            成员：{{ s.members.join("、") || "无" }}
            <template v-if="s.leaderName || s.leaderAgentId">
              · 主导：{{ s.leaderName || s.leaderAgentId }}
            </template>
          </div>
        </div>

        <div v-if="preview.warnings.length" class="flex flex-col gap-1 text-[11.5px] text-warn">
          <div v-for="w in preview.warnings" :key="w">· {{ w }}</div>
        </div>
      </div>

      <div class="flex justify-end gap-2 pt-1">
        <Button @click="store.importOpen = false">取消</Button>
        <Button type="primary" :loading="busy" :disabled="!preview" @click="apply">导入</Button>
      </div>
    </div>
  </Modal>
</template>
