<script setup lang="ts">
import { DeleteOutlined, PushpinFilled, PushpinOutlined, PlusOutlined } from "@antdv-next/icons";
import { Button, Checkbox, Input, Segmented, Tag } from "antdv-next";
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import type { PluginHostSDK } from "../../../web/src/plugin/types";

export interface WorkspaceNote {
  id: string;
  cwd: string;
  text: string;
  pinned: boolean;
  done: boolean;
  createdAt: number;
  updatedAt: number;
}

const props = defineProps<{
  sdk: PluginHostSDK;
  cwd?: string;
  conversationId?: string | null;
  compact?: boolean;
}>();

const notes = ref<WorkspaceNote[]>([]);
const loading = ref(false);
const draft = ref("");
const scope = ref<"workspace" | "all">(props.compact ? "workspace" : "all");

const effectiveCwd = computed(() => props.cwd ?? props.sdk.context.activeCwd ?? "");

async function load() {
  loading.value = true;
  try {
    const res = await props.sdk.call<WorkspaceNote[]>("list", {
      cwd: effectiveCwd.value,
      all: scope.value === "all" || !effectiveCwd.value,
    });
    notes.value = Array.isArray(res) ? res : [];
  } catch (err) {
    props.sdk.notify("error", err instanceof Error ? err.message : String(err));
  } finally {
    loading.value = false;
  }
}

async function addNote() {
  const text = draft.value.trim();
  if (!text) return;
  try {
    await props.sdk.call("add", {
      cwd: scope.value === "workspace" ? effectiveCwd.value : effectiveCwd.value,
      text,
      pinned: false,
      conversationId: props.conversationId ?? props.sdk.context.activeConversationId ?? "",
      emitCard: false,
    });
    draft.value = "";
    await load();
  } catch (err) {
    props.sdk.notify("error", err instanceof Error ? err.message : String(err));
  }
}

async function toggleField(note: WorkspaceNote, field: "done" | "pinned") {
  try {
    await props.sdk.call("toggle", { id: note.id, field });
    await load();
  } catch (err) {
    props.sdk.notify("error", err instanceof Error ? err.message : String(err));
  }
}

async function deleteNote(note: WorkspaceNote) {
  try {
    await props.sdk.call("delete", { id: note.id });
    await load();
  } catch (err) {
    props.sdk.notify("error", err instanceof Error ? err.message : String(err));
  }
}

async function clearDone() {
  try {
    await props.sdk.call("clearDone", {
      cwd: scope.value === "workspace" ? effectiveCwd.value : "",
    });
    await load();
  } catch (err) {
    props.sdk.notify("error", err instanceof Error ? err.message : String(err));
  }
}

const doneCount = computed(() => notes.value.filter((n) => n.done).length);
const pinnedCount = computed(() => notes.value.filter((n) => n.pinned && !n.done).length);

let unsub: (() => void) | null = null;
onMounted(() => {
  void load();
  unsub = props.sdk.on("notes_changed", () => {
    void load();
  });
});
onBeforeUnmount(() => {
  unsub?.();
  unsub = null;
});

watch([effectiveCwd, scope], () => {
  void load();
});

function shortPath(p: string): string {
  if (!p) return "全局";
  const parts = p.replace(/\\/g, "/").split("/").filter(Boolean);
  return parts[parts.length - 1] || p;
}
</script>

<template>
  <div class="flex-1 min-h-0 flex flex-col bg-transparent" :class="compact ? 'p-3 gap-2.5' : 'px-6 py-5 gap-4 max-w-[820px] w-full mx-auto'">
    <header class="flex items-center justify-between gap-2 flex-wrap">
      <div class="min-w-0">
        <div class="font-semibold text-ink" :class="compact ? 'text-[13px]' : 'text-[16px]'">工作区便签</div>
        <div class="text-[11.5px] text-ink-3 mt-0.5 truncate">
          输入 <code class="font-mono text-ink-2">/note 内容</code> 可在对话中快速记录并生成回放卡片
        </div>
      </div>
      <div class="flex items-center gap-2 flex-none">
        <Segmented
          v-if="effectiveCwd"
          :value="scope"
          size="small"
          :options="[
            { label: shortPath(effectiveCwd), value: 'workspace' },
            { label: '全部', value: 'all' },
          ]"
          @change="(v) => { scope = v === 'all' ? 'all' : 'workspace'; }"
        />
        <Button v-if="doneCount > 0" size="small" @click="clearDone">清理已完成 ({{ doneCount }})</Button>
      </div>
    </header>

    <div class="flex items-center gap-2">
      <Input
        v-model:value="draft"
        size="small"
        class="flex-1"
        placeholder="记录待办、架构约定或调试线索，回车添加…"
        @press-enter="addNote"
      />
      <Button type="primary" size="small" :disabled="!draft.trim()" @click="addNote">
        <template #icon><PlusOutlined /></template>
        添加
      </Button>
    </div>

    <div v-if="pinnedCount > 0" class="flex items-center gap-2 text-[11px] text-ink-3">
      <Tag color="blue" class="!m-0 !text-[10.5px]">置顶 {{ pinnedCount }}</Tag>
      <span>可在「设置 → 插件」开启自动将置顶便签注入到 Agent 提示词</span>
    </div>

    <div class="flex-1 min-h-0 overflow-y-auto flex flex-col gap-1.5">
      <div
        v-if="!loading && notes.length === 0"
        class="rounded-[10px] border border-dashed border-line bg-hover/40 px-4 py-8 text-center text-[12px] text-ink-3"
      >
        暂无便签。在上方输入或对话中输入 <code class="font-mono">/note ...</code> 添加第一条。
      </div>

      <div
        v-for="n in notes"
        :key="n.id"
        class="group rounded-[10px] border border-solid border-line bg-modal px-3 py-2 flex items-start gap-2.5 transition-colors hover:border-line-strong"
      >
        <Checkbox
          :checked="n.done"
          class="mt-0.5 flex-none"
          @change="() => toggleField(n, 'done')"
        />
        <div class="flex-1 min-w-0">
          <div
            class="text-[12.5px] leading-[1.5] break-words whitespace-pre-wrap selectable"
            :class="n.done ? 'line-through text-ink-3' : 'text-ink'"
          >
            {{ n.text }}
          </div>
          <div v-if="scope === 'all' && n.cwd" class="text-[10.5px] font-mono text-ink-3 mt-1 truncate" :title="n.cwd">
            {{ shortPath(n.cwd) }}
          </div>
        </div>
        <div class="flex items-center gap-1 flex-none">
          <button
            type="button"
            class="inline-grid place-items-center w-6 h-6 rounded-[6px] border-0 bg-transparent cursor-pointer transition-colors hover:bg-hover"
            :class="n.pinned ? 'text-accent' : 'text-ink-3 opacity-60 hover:opacity-100 hover:text-ink'"
            :title="n.pinned ? '取消置顶' : '置顶'"
            @click="toggleField(n, 'pinned')"
          >
            <PushpinFilled v-if="n.pinned" class="text-[12px]" />
            <PushpinOutlined v-else class="text-[12px]" />
          </button>
          <button
            type="button"
            class="inline-grid place-items-center w-6 h-6 rounded-[6px] border-0 bg-transparent text-ink-3 opacity-60 hover:opacity-100 hover:bg-err-soft hover:text-err cursor-pointer transition-colors"
            title="删除"
            @click="deleteNote(n)"
          >
            <DeleteOutlined class="text-[12px]" />
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
