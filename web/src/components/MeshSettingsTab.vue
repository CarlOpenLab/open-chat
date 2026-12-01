<script setup lang="ts">
import { DeleteOutlined, FolderOutlined, PlusOutlined } from "@antdv-next/icons";
import { Button, Input, InputNumber, Select, Switch, Tooltip, message } from "antdv-next";
import { computed, ref } from "vue";
import { api, inApp } from "../api";
import { store } from "../store";
import type { MeshConfig } from "../types";
import FolderPicker from "./FolderPicker.vue";

const mesh = defineModel<MeshConfig>("mesh", { required: true });

const folderPickerOpen = ref(false);
const manualDir = ref("");
const pickingNative = ref(false);

const workspaces = computed(() => mesh.value.allowedWorkspaces ?? []);

function normalizePath(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return "";
  if (trimmed === "/" || /^[a-zA-Z]:[\\/]?$/.test(trimmed)) return trimmed;
  return trimmed.replace(/[\\/]+$/, "");
}

function addWorkspace(raw: string) {
  const next = normalizePath(raw);
  if (!next) return;
  const list = mesh.value.allowedWorkspaces ?? [];
  if (list.some((item) => normalizePath(item) === next)) {
    message.info("该目录已在白名单中");
    return;
  }
  mesh.value.allowedWorkspaces = [...list, next];
}

function removeWorkspace(index: number) {
  const list = [...(mesh.value.allowedWorkspaces ?? [])];
  list.splice(index, 1);
  mesh.value.allowedWorkspaces = list;
}

async function pickLocalFolder() {
  if (inApp) {
    if (pickingNative.value) return;
    pickingNative.value = true;
    try {
      const picked = await api.pickFolder();
      if (picked) addWorkspace(picked);
    } catch (e) {
      message.error(e instanceof Error ? e.message : String(e));
    } finally {
      pickingNative.value = false;
    }
    return;
  }
  folderPickerOpen.value = true;
}

function onFolderPicked(path: string) {
  if (path) addWorkspace(path);
}

function addManualDir() {
  const val = manualDir.value.trim();
  if (!val) return;
  addWorkspace(val);
  manualDir.value = "";
}

function onTagsChange(e: Event) {
  const val = (e.target as HTMLInputElement).value;
  mesh.value.tags = val
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <div class="px-3 py-2.5 rounded-[10px] border border-solid border-line bg-hover flex items-center justify-between gap-3">
      <div class="flex items-center gap-2 min-w-0">
        <i
          class="w-2 h-2 rounded-full flex-none"
          :class="store.meshStatus?.connected ? 'bg-ok' : mesh.enabled ? 'bg-warn' : 'bg-ink-3 opacity-50'"
        />
        <div class="min-w-0">
          <div class="text-[12.5px] fw-550 text-ink truncate">
            {{ store.meshStatus?.connected ? "已连接到中继服务器" : mesh.enabled ? "等待连接 / 重连中" : "未启用多机中继" }}
          </div>
          <div v-if="store.meshStatus?.lastError" class="text-[11px] text-err truncate">
            {{ store.meshStatus.lastError }}
          </div>
          <div v-else class="text-[11px] text-ink-3 truncate">
            在线对端节点：{{ store.meshStatus?.peerCount ?? 0 }} 台
          </div>
        </div>
      </div>
      <Switch v-model:checked="mesh.enabled" size="small" />
    </div>

    <div class="grid grid-cols-2 gap-3">
      <div class="flex flex-col gap-1">
        <label class="text-[12px] fw-540 text-ink-2">中继地址 (relayUrl)</label>
        <Input v-model:value="mesh.relayUrl" size="small" class="font-mono" placeholder="请输入中继 WebSocket 地址" />
      </div>
      <div class="flex flex-col gap-1">
        <label class="text-[12px] fw-540 text-ink-2">集群密钥 (token)</label>
        <Input.Password v-model:value="mesh.token" size="small" class="font-mono" placeholder="请输入集群共享密钥" />
      </div>
      <div class="flex flex-col gap-1">
        <label class="text-[12px] fw-540 text-ink-2">节点 ID (nodeId)</label>
        <Input v-model:value="mesh.nodeId" size="small" class="font-mono" placeholder="留空默认使用本机主机名" />
      </div>
      <div class="flex flex-col gap-1">
        <label class="text-[12px] fw-540 text-ink-2">节点名称 (nodeName)</label>
        <Input v-model:value="mesh.nodeName" size="small" placeholder="节点显示名称" />
      </div>
    </div>

    <div class="grid grid-cols-2 gap-3">
      <div class="flex flex-col gap-1">
        <label class="text-[12px] fw-540 text-ink-2">远程权限策略</label>
        <Select
          v-model:value="mesh.remotePermissionPolicy"
          size="small"
          :options="[
            { label: '回传发起端审批 (delegate_to_caller)', value: 'delegate_to_caller' },
            { label: '仅只读检查 (read_only)', value: 'read_only' },
            { label: '安全命令白名单 (allowlist)', value: 'allowlist' },
            { label: '自动放行 (auto_approve)', value: 'auto_approve' },
          ]"
        />
      </div>
      <div class="flex flex-col gap-1">
        <label class="text-[12px] fw-540 text-ink-2">最大跨机跳数 (maxHops)</label>
        <InputNumber v-model:value="mesh.maxHops" :min="1" :max="6" size="small" class="w-full" />
      </div>
    </div>

    <div class="flex flex-col gap-1">
      <label class="text-[12px] fw-540 text-ink-2">节点标签 (tags，逗号分隔)</label>
      <Input
        size="small"
        class="font-mono"
        placeholder="windows, gpu, render, python"
        :value="(mesh.tags ?? []).join(', ')"
        @change="onTagsChange"
      />
    </div>

    <div class="flex flex-col gap-1.5">
      <div class="flex items-center justify-between gap-2">
        <label class="text-[12px] fw-540 text-ink-2">允许远程访问的工作目录白名单</label>
        <div class="flex items-center gap-1.5 flex-none">
          <Button size="small" :loading="pickingNative" @click="pickLocalFolder">
            <template #icon><FolderOutlined /></template>
            选择本地目录
          </Button>
          <Button v-if="inApp" size="small" type="text" @click="folderPickerOpen = true">
            浏览…
          </Button>
        </div>
      </div>

      <div
        v-if="workspaces.length > 0"
        class="flex flex-col gap-1.5 p-2 rounded-[10px] border border-solid border-line bg-hover/60"
      >
        <div
          v-for="(dir, idx) in workspaces"
          :key="`${dir}-${idx}`"
          class="flex items-center gap-2 px-2.5 py-1.5 rounded-[7px] bg-modal border border-solid border-line text-[12px]"
        >
          <FolderOutlined class="text-ink-3 flex-none text-[12.5px]" />
          <span class="font-mono text-ink truncate flex-1" :title="dir">{{ dir }}</span>
          <Tooltip title="移除目录" :mouse-enter-delay="0.3">
            <button
              type="button"
              class="inline-grid place-items-center w-5 h-5 border-0 p-0 rounded-[5px] bg-transparent text-ink-3 cursor-pointer flex-none transition-colors hover:bg-err-soft hover:text-err"
              aria-label="移除目录"
              @click="removeWorkspace(idx)"
            >
              <DeleteOutlined class="text-[11.5px]" />
            </button>
          </Tooltip>
        </div>
      </div>
      <div
        v-else
        class="px-3 py-3 rounded-[10px] border border-dashed border-line bg-hover/40 text-center text-[12px] text-ink-3"
      >
        尚未添加目录，点击上方「选择本地目录」添加，或在下方手动输入路径
      </div>

      <div class="flex items-center gap-1.5">
        <Input
          v-model:value="manualDir"
          size="small"
          class="font-mono flex-1"
          placeholder="也可手动输入目录绝对路径，按 Enter 添加"
          @press-enter="addManualDir"
        />
        <Button size="small" :disabled="!manualDir.trim()" @click="addManualDir">
          <template #icon><PlusOutlined /></template>
          添加
        </Button>
      </div>
    </div>

    <div v-if="store.meshNodes.length > 0" class="pt-2 border-0 border-t border-solid border-line flex flex-col gap-1.5">
      <div class="text-[12px] fw-550 text-ink-2">
        当前集群在线节点 ({{ store.meshNodes.filter((n) => n.status === "online").length }})
      </div>
      <div
        v-for="n in store.meshNodes"
        :key="n.nodeId"
        class="px-2.5 py-1.5 rounded-[8px] border border-solid border-line bg-hover flex items-center justify-between gap-2 text-[12px]"
      >
        <div class="flex items-center gap-2 min-w-0">
          <i class="w-1.5 h-1.5 rounded-full flex-none" :class="n.status === 'online' ? 'bg-ok' : 'bg-ink-3 opacity-50'" />
          <span class="fw-550 text-ink truncate">{{ n.nodeName || n.nodeId }}</span>
          <span class="font-mono text-[11px] text-ink-3">@{{ n.nodeId }}</span>
        </div>
        <span class="font-mono text-[11px] text-ink-3 flex-none">{{ n.os }}/{{ n.arch }}</span>
      </div>
    </div>

    <FolderPicker v-model:open="folderPickerOpen" @pick="onFolderPicked" />
  </div>
</template>
