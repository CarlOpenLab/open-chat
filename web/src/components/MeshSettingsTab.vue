<script setup lang="ts">
import { Input, InputNumber, Select, Switch } from "antdv-next";
import { store } from "../store";
import type { MeshConfig } from "../types";

const mesh = defineModel<MeshConfig>("mesh", { required: true });

function onTagsChange(e: Event) {
  const val = (e.target as HTMLInputElement).value;
  mesh.value.tags = val
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
}

function onWorkspacesChange(e: Event) {
  const val = (e.target as HTMLTextAreaElement).value;
  mesh.value.allowedWorkspaces = val
    .split(/\r?\n/)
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

    <div class="flex flex-col gap-1">
      <label class="text-[12px] fw-540 text-ink-2">允许远程访问的工作目录白名单（每行一个绝对路径）</label>
      <Input.TextArea
        :rows="3"
        class="font-mono text-[12px]"
        placeholder="每行输入一个允许远程访问的绝对路径"
        :value="(mesh.allowedWorkspaces ?? []).join('\n')"
        @change="onWorkspacesChange"
      />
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
  </div>
</template>
