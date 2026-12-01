<script setup lang="ts">
import { CloseOutlined, CopyOutlined, ReloadOutlined, SettingOutlined } from "@antdv-next/icons";
import { Icon } from "@iconify/vue";
import { Button, Input, Modal, Select, Tag, Tooltip, message } from "antdv-next";
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { api } from "../api";
import { respondMeshPermission, store } from "../store";
import type { MeshNodeInfo, MeshTaskStatusResult } from "../types";

const props = defineProps<{ open: boolean }>();
const emit = defineEmits<{ "update:open": [boolean] }>();

interface DelegatedTaskRecord extends MeshTaskStatusResult {
  cwd: string;
  prompt: string;
  agent?: string;
  createdAt: number;
}

const refreshing = ref(false);
const selectedNodeId = ref("");
const cwd = ref("");
const selectedAgent = ref("");
const prompt = ref("");
const submitting = ref(false);
const tasks = ref<DelegatedTaskRecord[]>([]);
const pollTimers = new Map<string, ReturnType<typeof setInterval>>();

const localNodeId = computed(() => store.meshStatus?.nodeId || "");

const peerNodes = computed<MeshNodeInfo[]>(() =>
  (store.meshNodes ?? [])
    .filter((n) => n.nodeId && n.nodeId !== localNodeId.value)
    .sort((a, b) => {
      if (a.status !== b.status) return a.status === "online" ? -1 : 1;
      return (a.nodeName || a.nodeId).localeCompare(b.nodeName || b.nodeId);
    }),
);

const onlinePeers = computed(() => peerNodes.value.filter((n) => n.status === "online"));

const selectedNode = computed<MeshNodeInfo | null>(
  () => peerNodes.value.find((n) => n.nodeId === selectedNodeId.value) ?? null,
);

const availableAgents = computed(() =>
  (selectedNode.value?.agents ?? []).filter((a) => a.available !== false),
);

const agentOptions = computed(() => [
  { label: "远端默认 Agent", value: "" },
  ...availableAgents.value.map((a) => ({
    label: a.name || a.id,
    value: a.id,
  })),
]);

function syncSelection(preferNodeId?: string) {
  const list = peerNodes.value;
  if (!list.length) {
    selectedNodeId.value = "";
    return;
  }
  const target =
    (preferNodeId && list.find((n) => n.nodeId === preferNodeId)) ||
    list.find((n) => n.nodeId === selectedNodeId.value) ||
    onlinePeers.value[0] ||
    list[0];
  if (target && target.nodeId !== selectedNodeId.value) {
    selectedNodeId.value = target.nodeId;
  }
}

watch(
  () => props.open,
  (open) => {
    if (open) {
      void refreshNodes();
      syncSelection();
    }
  },
);

watch(peerNodes, () => {
  syncSelection();
});

watch(
  selectedNode,
  (node) => {
    if (!node) return;
    const workspaces = node.allowedWorkspaces ?? [];
    if (workspaces.length > 0 && !workspaces.includes(cwd.value)) {
      cwd.value = workspaces[0];
    } else if (workspaces.length === 0 && !cwd.value) {
      cwd.value = "";
    }
    const validAgents = new Set((node.agents ?? []).map((a) => a.id));
    if (selectedAgent.value && !validAgents.has(selectedAgent.value)) {
      selectedAgent.value = "";
    }
  },
  { immediate: true },
);

async function refreshNodes() {
  if (refreshing.value) return;
  refreshing.value = true;
  try {
    const [status, nodes] = await Promise.all([api.meshStatus(), api.meshNodes()]);
    store.meshStatus = status;
    store.meshNodes = nodes ?? [];
    syncSelection();
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  } finally {
    refreshing.value = false;
  }
}

function openMeshSettings() {
  emit("update:open", false);
  store.settingsTab = "mesh";
  store.settingsOpen = true;
}

function stopPolling(taskId: string) {
  const timer = pollTimers.get(taskId);
  if (timer) {
    clearInterval(timer);
    pollTimers.delete(taskId);
  }
}

function startPolling(nodeId: string, taskId: string) {
  stopPolling(taskId);
  const timer = setInterval(async () => {
    try {
      const res = await api.meshGetTaskStatus(nodeId, taskId);
      const idx = tasks.value.findIndex((t) => t.taskId === taskId);
      if (idx !== -1) {
        tasks.value[idx] = { ...tasks.value[idx], ...res };
      }
      if (res.status !== "running") {
        stopPolling(taskId);
      }
    } catch {
      stopPolling(taskId);
    }
  }, 1500);
  pollTimers.set(taskId, timer);
}

onBeforeUnmount(() => {
  for (const timer of pollTimers.values()) clearInterval(timer);
  pollTimers.clear();
});

async function submitTask() {
  const node = selectedNode.value;
  if (!node) {
    message.warning("请先选择一台在线的远程节点");
    return;
  }
  if (node.status !== "online") {
    message.warning("该节点当前离线，无法派发任务");
    return;
  }
  const text = prompt.value.trim();
  if (!text) {
    message.warning("请输入要发送到远端执行的指令");
    return;
  }
  const targetCwd = cwd.value.trim();
  if (!targetCwd) {
    message.warning("请填写或选择远端工作目录");
    return;
  }

  submitting.value = true;
  try {
    const res = await api.meshDelegateTask({
      nodeId: node.nodeId,
      cwd: targetCwd,
      prompt: text,
      agent: selectedAgent.value || undefined,
      async: true,
    });
    const record: DelegatedTaskRecord = {
      ...res,
      nodeId: res.nodeId || node.nodeId,
      cwd: targetCwd,
      prompt: text,
      agent: selectedAgent.value || undefined,
      createdAt: Date.now(),
    };
    tasks.value = [record, ...tasks.value];
    prompt.value = "";
    if (record.status === "running" && record.taskId) {
      startPolling(record.nodeId, record.taskId);
      message.success(`已派发到 @${node.nodeId}`);
    } else if (record.status === "completed") {
      message.success(`@${node.nodeId} 已执行完成`);
    }
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  } finally {
    submitting.value = false;
  }
}

async function cancelTask(task: DelegatedTaskRecord) {
  try {
    await api.meshCancelTask(task.nodeId, task.taskId);
    stopPolling(task.taskId);
    const idx = tasks.value.findIndex((t) => t.taskId === task.taskId);
    if (idx !== -1) {
      tasks.value[idx] = { ...tasks.value[idx], status: "cancelled" };
    }
    message.success("已发送取消指令");
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

async function copyOutput(text: string) {
  if (!text) return;
  try {
    await navigator.clipboard.writeText(text);
    message.success("已复制输出内容");
  } catch {
    message.error("复制失败");
  }
}

async function onRespondPerm(requestId: string, optionId: string) {
  try {
    await respondMeshPermission(requestId, optionId);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

function onPromptKeydown(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
    e.preventDefault();
    void submitTask();
  }
}

function policyLabel(policy?: string): string {
  switch (policy) {
    case "delegate_to_caller":
      return "发起方确认";
    case "read_only":
      return "仅只读";
    case "allowlist":
      return "工具白名单";
    case "auto_approve":
      return "自动放行";
    default:
      return policy || "默认策略";
  }
}

function formatDuration(ms?: number): string {
  if (!ms || ms < 1000) return ms ? `${ms}ms` : "";
  const s = Math.round(ms / 1000);
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${s % 60}s`;
}
</script>

<template>
  <Modal
    :open="props.open"
    :width="860"
    :footer="null"
    :closable="false"
    wrap-class-name="oc-settings-modal"
    centered
    @cancel="emit('update:open', false)"
  >
    <div class="flex h-[min(78dvh,620px)] min-h-[480px] w-full overflow-hidden">
      <!-- Left Sidebar: Peer Machines -->
      <aside class="w-[230px] flex-none bg-hover border-0 border-r border-solid border-line flex flex-col p-3 select-none">
        <div class="flex items-center justify-between gap-1 px-1.5 pt-0.5 pb-2.5">
          <div class="flex items-center gap-1.5 min-w-0">
            <Icon icon="lucide:network" :width="14.5" :height="14.5" class="text-ink-2 flex-none" />
            <span class="text-[13.5px] font-semibold text-ink truncate">远程节点</span>
          </div>
          <div class="flex items-center gap-0.5 flex-none">
            <Tooltip title="刷新在线节点">
              <button
                type="button"
                class="inline-grid place-items-center w-6 h-6 border-0 p-0 rounded-[6px] bg-transparent text-ink-3 cursor-pointer hover:bg-active hover:text-ink"
                @click="refreshNodes"
              >
                <ReloadOutlined :spin="refreshing" class="text-[12px]" />
              </button>
            </Tooltip>
            <Tooltip title="多机中继设置">
              <button
                type="button"
                class="inline-grid place-items-center w-6 h-6 border-0 p-0 rounded-[6px] bg-transparent text-ink-3 cursor-pointer hover:bg-active hover:text-ink"
                @click="openMeshSettings"
              >
                <SettingOutlined class="text-[12px]" />
              </button>
            </Tooltip>
          </div>
        </div>

        <!-- Local Node Connection Banner -->
        <div class="mb-2.5 px-2.5 py-2 rounded-[9px] bg-modal border border-solid border-line flex items-center gap-2">
          <span
            class="w-[7px] h-[7px] rounded-full flex-none"
            :class="store.meshStatus?.connected ? 'bg-ok' : 'bg-ink-3/50'"
          />
          <div class="min-w-0 flex-1">
            <div class="text-[11.5px] fw-560 text-ink truncate">
              {{ store.meshStatus?.connected ? "本机已连入中继" : "未连入中继" }}
            </div>
            <div v-if="store.meshStatus?.nodeId" class="text-[10.5px] font-mono text-ink-3 truncate">
              @{{ store.meshStatus.nodeId }}
            </div>
          </div>
        </div>

        <!-- Peer List -->
        <div class="flex-1 min-h-0 overflow-y-auto flex flex-col gap-1">
          <div v-if="peerNodes.length > 0" class="px-1.5 pb-1 text-[10.5px] fw-560 text-ink-3">
            可用机器 ({{ onlinePeers.length }}/{{ peerNodes.length }})
          </div>
          <button
            v-for="node in peerNodes"
            :key="node.nodeId"
            type="button"
            class="w-full px-2.5 py-2 border border-solid rounded-[9px] text-left cursor-pointer transition-all duration-140 flex flex-col gap-1"
            :class="
              selectedNodeId === node.nodeId
                ? 'bg-modal border-line-strong text-ink shadow-card'
                : 'bg-transparent border-transparent text-ink-2 hover:bg-active hover:text-ink'
            "
            @click="selectedNodeId = node.nodeId"
          >
            <div class="flex items-center gap-1.5 min-w-0">
              <span
                class="w-[6.5px] h-[6.5px] rounded-full flex-none"
                :class="node.status === 'online' ? 'bg-ok' : 'bg-ink-3/45'"
              />
              <span class="text-[12.5px] fw-580 truncate flex-1">{{ node.nodeName || node.nodeId }}</span>
            </div>
            <div class="flex items-center justify-between gap-1 text-[10.5px] text-ink-3">
              <span class="font-mono truncate">@{{ node.nodeId }}</span>
              <span class="font-mono flex-none">{{ node.os }}/{{ node.arch }}</span>
            </div>
          </button>

          <div
            v-if="peerNodes.length === 0"
            class="flex-1 flex flex-col items-center justify-center text-center px-2 py-8 gap-2"
          >
            <Icon icon="lucide:server-off" :width="20" :height="20" class="text-ink-3 opacity-55" />
            <div class="text-[12px] text-ink-3 leading-relaxed">
              {{ store.meshStatus?.connected ? "暂无其他在线节点" : "请先在设置中启用多机中继" }}
            </div>
            <Button size="small" @click="openMeshSettings">多机中继设置</Button>
          </div>
        </div>
      </aside>

      <!-- Right Main Pane -->
      <div class="flex-1 min-w-0 flex flex-col bg-modal">
        <header class="flex-none h-[54px] px-5 border-0 border-b border-solid border-line flex items-center justify-between gap-3">
          <div v-if="selectedNode" class="min-w-0 flex items-center gap-2 flex-wrap">
            <span class="text-[14px] font-semibold text-ink truncate">
              {{ selectedNode.nodeName || selectedNode.nodeId }}
            </span>
            <Tag :bordered="false" class="m-0 font-mono text-[11px]">@{{ selectedNode.nodeId }}</Tag>
            <Tag
              :bordered="false"
              :color="selectedNode.status === 'online' ? 'success' : 'default'"
              class="m-0 text-[11px]"
            >
              {{ selectedNode.status === "online" ? "在线" : "离线" }}
            </Tag>
            <span class="text-[11.5px] text-ink-3">{{ policyLabel(selectedNode.permissionPolicy) }}</span>
          </div>
          <div v-else class="text-[14px] font-semibold text-ink">跨机操作台</div>
          <button
            type="button"
            class="inline-grid place-items-center w-7 h-7 border-0 p-0 rounded-[7px] bg-transparent text-ink-3 cursor-pointer flex-none transition-colors hover:bg-hover hover:text-ink"
            aria-label="关闭"
            @click="emit('update:open', false)"
          >
            <CloseOutlined class="text-[12.5px]" />
          </button>
        </header>

        <div class="flex-1 min-h-0 overflow-y-auto px-5 py-4 flex flex-col gap-4">
          <!-- Pending Cross-Machine Permission Approvals -->
          <div
            v-if="store.meshPendingPerms.length > 0"
            class="rounded-[10px] border border-solid border-warn/45 bg-warn-soft/30 p-3 flex flex-col gap-2"
          >
            <div class="flex items-center gap-1.5 text-[12px] fw-600 text-warn">
              <Icon icon="lucide:shield-alert" :width="14" :height="14" />
              <span>远程节点权限确认 ({{ store.meshPendingPerms.length }})</span>
            </div>
            <div
              v-for="p in store.meshPendingPerms"
              :key="p.requestId"
              class="rounded-[8px] bg-modal border border-solid border-line p-2.5 flex items-center justify-between gap-2 flex-wrap"
            >
              <div class="min-w-0 flex-1">
                <div class="text-[12px] fw-580 text-ink">
                  <span class="font-mono">@{{ p.fromNode }}</span> · {{ p.toolTitle || p.toolKind || "请求执行操作" }}
                </div>
                <div v-if="p.toolInput" class="text-[11px] font-mono text-ink-3 truncate mt-0.5">
                  {{ typeof p.toolInput === "string" ? p.toolInput : JSON.stringify(p.toolInput) }}
                </div>
              </div>
              <div class="flex items-center gap-1.5 flex-none">
                <Button
                  v-for="opt in p.options ?? []"
                  :key="opt.optionId"
                  size="small"
                  :type="opt.kind?.includes('allow') ? 'primary' : 'default'"
                  @click="onRespondPerm(p.requestId, opt.optionId)"
                >
                  {{ opt.name }}
                </Button>
                <Button size="small" danger @click="onRespondPerm(p.requestId, '')">拒绝</Button>
              </div>
            </div>
          </div>

          <!-- Delegation Form -->
          <template v-if="selectedNode">
            <div class="rounded-[11px] border border-solid border-line bg-hover/60 p-3.5 flex flex-col gap-3">
              <div class="grid grid-cols-1 sm:grid-cols-[1fr_190px] gap-2.5">
                <div class="flex flex-col gap-1">
                  <label class="text-[11.5px] fw-560 text-ink-2">远端工作目录（cwd）</label>
                  <Input
                    v-model:value="cwd"
                    size="small"
                    class="font-mono"
                    placeholder="填写远端机器允许访问的目录绝对路径"
                  />
                </div>
                <div class="flex flex-col gap-1">
                  <label class="text-[11.5px] fw-560 text-ink-2">远端 Agent</label>
                  <Select
                    v-model:value="selectedAgent"
                    size="small"
                    :options="agentOptions"
                  />
                </div>
              </div>

              <!-- Quick workspace chips -->
              <div
                v-if="selectedNode.allowedWorkspaces && selectedNode.allowedWorkspaces.length > 0"
                class="flex items-center gap-1.5 flex-wrap"
              >
                <span class="text-[11px] text-ink-3">允许目录：</span>
                <button
                  v-for="ws in selectedNode.allowedWorkspaces"
                  :key="ws"
                  type="button"
                  class="px-2 py-0.5 rounded-[6px] border border-solid text-[11px] font-mono cursor-pointer transition-colors"
                  :class="
                    cwd === ws
                      ? 'bg-ink-solid text-ink-inv border-ink-solid'
                      : 'bg-modal text-ink-2 border-line hover:border-line-strong hover:text-ink'
                  "
                  @click="cwd = ws"
                >
                  {{ ws }}
                </button>
              </div>

              <div class="flex flex-col gap-1">
                <label class="text-[11.5px] fw-560 text-ink-2">任务指令</label>
                <Input.TextArea
                  v-model:value="prompt"
                  :rows="3"
                  placeholder="输入要让远端机器执行的任务，例如：检查 git status 并运行测试，总结失败原因（⌘/Ctrl + Enter 发送）"
                  @keydown="onPromptKeydown"
                />
              </div>

              <div class="flex items-center justify-between gap-2">
                <span class="text-[11px] text-ink-3">
                  也可以在协作空间（Space）里直接输入 <code class="font-mono text-ink-2">@{{ selectedNode.nodeId }}</code> 指派任务
                </span>
                <Button
                  type="primary"
                  size="small"
                  :loading="submitting"
                  :disabled="selectedNode.status !== 'online' || !prompt.trim() || !cwd.trim()"
                  @click="submitTask"
                >
                  发送到远端执行
                </Button>
              </div>
            </div>

            <!-- Delegated Task History -->
            <div class="flex flex-col gap-2">
              <div class="text-[12px] fw-560 text-ink-2">本次跨机任务记录</div>

              <div v-if="tasks.length === 0" class="rounded-[10px] border border-dashed border-line py-8 text-center text-[12px] text-ink-3">
                还没有向远端节点发送过任务
              </div>

              <div
                v-for="t in tasks"
                :key="t.taskId"
                class="rounded-[10px] border border-solid border-line bg-hover/40 p-3 flex flex-col gap-2"
              >
                <div class="flex items-center justify-between gap-2 flex-wrap">
                  <div class="flex items-center gap-1.5 min-w-0">
                    <Tag
                      :bordered="false"
                      :color="
                        t.status === 'completed'
                          ? 'success'
                          : t.status === 'running'
                            ? 'processing'
                            : t.status === 'failed'
                              ? 'error'
                              : 'default'
                      "
                      class="m-0 text-[11px]"
                    >
                      {{
                        t.status === "running"
                          ? "执行中"
                          : t.status === "completed"
                            ? "已完成"
                            : t.status === "failed"
                              ? "失败"
                              : "已取消"
                      }}
                    </Tag>
                    <span class="font-mono text-[11.5px] fw-560 text-ink">@{{ t.nodeId }}</span>
                    <span class="font-mono text-[11px] text-ink-3 truncate max-w-[260px]">{{ t.cwd }}</span>
                    <span v-if="t.durationMs" class="font-mono text-[10.5px] text-ink-3">{{ formatDuration(t.durationMs) }}</span>
                  </div>
                  <div class="flex items-center gap-1 flex-none">
                    <Button v-if="t.status === 'running'" size="small" danger @click="cancelTask(t)">
                      取消
                    </Button>
                    <Tooltip v-if="t.output" title="复制输出">
                      <button
                        type="button"
                        class="inline-grid place-items-center w-6 h-6 border-0 p-0 rounded-[6px] bg-transparent text-ink-3 cursor-pointer hover:bg-active hover:text-ink"
                        @click="copyOutput(t.output)"
                      >
                        <CopyOutlined class="text-[12px]" />
                      </button>
                    </Tooltip>
                  </div>
                </div>

                <div class="text-[12px] text-ink-2 whitespace-pre-wrap break-words">{{ t.prompt }}</div>

                <pre
                  v-if="t.output"
                  class="m-0 p-2.5 rounded-[8px] bg-modal border border-solid border-line text-[11.5px] font-mono text-ink whitespace-pre-wrap break-words max-h-[220px] overflow-y-auto"
                >{{ t.output }}</pre>

                <div
                  v-if="t.error"
                  class="px-2.5 py-1.5 rounded-[7px] bg-err-soft text-err text-[11.5px] break-words"
                >
                  {{ t.error }}
                </div>
              </div>
            </div>
          </template>

          <div v-else class="flex-1 flex flex-col items-center justify-center text-center gap-2.5 py-12">
            <Icon icon="lucide:network" :width="28" :height="28" class="text-ink-3 opacity-50" />
            <div class="text-[13.5px] fw-560 text-ink">还没有发现其他在线机器</div>
            <div class="text-[12px] text-ink-3 max-w-[360px] leading-relaxed">
              确保另一台机器的 open-chat 也已配置相同的中继地址与密钥并启动连接，点击左上角刷新即可看到在线节点。
            </div>
            <div class="flex items-center gap-2 mt-1">
              <Button size="small" :loading="refreshing" @click="refreshNodes">刷新节点</Button>
              <Button size="small" type="primary" @click="openMeshSettings">打开多机中继设置</Button>
            </div>
          </div>
        </div>
      </div>
    </div>
  </Modal>
</template>
