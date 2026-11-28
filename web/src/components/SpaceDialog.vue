<script setup lang="ts">
import {
  CloseOutlined,
  DeleteOutlined,
  FolderOpenOutlined,
  PlusOutlined,
  ReloadOutlined,
  SmileOutlined,
  SyncOutlined,
} from "@antdv-next/icons";
import { Icon } from "@iconify/vue";
import { Button, Input, Modal, Popover, Select, Tooltip, message } from "antdv-next";
import { computed, ref, watch } from "vue";
import { api, inApp } from "../api";
import { randomBotAvatar, resolveBotAvatar } from "../botAvatar";
import {
  createSpace,
  deleteSpace,
  openBots,
  probeModels,
  refreshAgents,
  store,
  updateSpace,
} from "../store";
import type { Bot, ConfigSelectOption, SpaceFiles, SpaceInput } from "../types";
import BotAvatar from "./BotAvatar.vue";
import BotAvatarPicker from "./BotAvatarPicker.vue";
import FolderPicker from "./FolderPicker.vue";
import ProviderIcon from "./ProviderIcon.vue";

const props = defineProps<{
  open: boolean;
}>();

const emit = defineEmits<{
  "update:open": [boolean];
}>();

type PermPolicy = "inherit" | "allow" | "ask";
type DialogTab = "basic" | "soul" | "memory" | "roster";
type LeaderMode = "agent" | "bot";

const editId = computed(() => store.spaceDialogEditId);
const isEdit = computed(() => Boolean(editId.value && store.spaces[editId.value]));
const activeTab = ref<DialogTab>("basic");

const name = ref("");
const description = ref("");
const cwd = ref("");
const leaderMode = ref<LeaderMode>("agent");
const leaderName = ref("Leader");
const leaderAvatar = ref("");
const leaderAgentId = ref("");
const leaderModelConfigId = ref("");
const leaderModelValue = ref("");
const memberBotIds = ref<string[]>([]);
const leadBotId = ref("");
const permPolicy = ref<PermPolicy>("inherit");

const avatarPickerOpen = ref(false);
const previewAvatarRef = ref<InstanceType<typeof BotAvatar> | null>(null);
const files = ref<SpaceFiles | null>(null);
const draftSoul = ref("");
const draftMemory = ref("");
const loadingFiles = ref(false);
const saving = ref(false);
const folderOpen = ref(false);
const deleteConfirmOpen = ref(false);

const allBots = computed<Bot[]>(() => store.settings?.bots ?? []);
const selectedBots = computed<Bot[]>(() =>
  memberBotIds.value
    .map((id) => allBots.value.find((b) => b.id === id))
    .filter((b): b is Bot => Boolean(b)),
);

const enabledAgents = computed(() =>
  [...store.agents]
    .filter((a) => !a.disabled)
    .sort((a, b) => Number(b.available) - Number(a.available)),
);

function pickDefaultAgentId(): string {
  const pref = store.settings?.defaultAgent;
  if (pref && enabledAgents.value.some((a) => a.id === pref && a.available)) {
    return pref;
  }
  return (
    enabledAgents.value.find((a) => a.available)?.id ||
    (pref && enabledAgents.value.some((a) => a.id === pref) ? pref : "") ||
    enabledAgents.value[0]?.id ||
    ""
  );
}

function flattenModelOptions(agentId: string): { configId: string; options: { value: string; label: string }[] } {
  const cfg = store.cachedModels[agentId];
  if (!cfg?.options?.length) return { configId: cfg?.id ?? "", options: [] };
  const flat: { value: string; label: string }[] = [];
  for (const item of cfg.options) {
    if ("options" in item && Array.isArray(item.options)) {
      for (const opt of item.options as ConfigSelectOption[]) {
        flat.push({ value: opt.value, label: opt.name || opt.value });
      }
    } else {
      const opt = item as ConfigSelectOption;
      flat.push({ value: opt.value, label: opt.name || opt.value });
    }
  }
  return { configId: cfg.id, options: flat };
}

const leaderModelMeta = computed(() =>
  leaderAgentId.value ? flattenModelOptions(leaderAgentId.value) : { configId: "", options: [] },
);
const leaderModelOptions = computed(() => [
  { value: "", label: "跟随 Agent 默认模型" },
  ...leaderModelMeta.value.options,
]);
const probingLeaderModel = computed(() => Boolean(leaderAgentId.value && store.probingModels[leaderAgentId.value]));

function botAgentName(agentId: string): string {
  return store.agents.find((a) => a.id === agentId)?.name || agentId;
}

function shortPath(p: string): string {
  if (!p) return "";
  const home = store.boot?.home ?? "";
  if (home && p === home) return "~";
  if (home && p.startsWith(home + "/")) return "~" + p.slice(home.length);
  return p;
}

function rollLeaderAvatar() {
  const resolved = resolveBotAvatar(leaderAvatar.value, leaderName.value || "Leader");
  const currentChar = resolved.kind === "aora" ? resolved.spec.character : undefined;
  leaderAvatar.value = randomBotAvatar(currentChar);
  previewAvatarRef.value?.bounce(0.85);
}

function onSelectLeaderAvatar(nextAvatar: string) {
  leaderAvatar.value = nextAvatar;
  previewAvatarRef.value?.bounce(0.75);
}

watch(leaderAgentId, (agentId, prev) => {
  if (!props.open || !agentId) return;
  if (prev && prev !== agentId) {
    leaderModelConfigId.value = "";
    leaderModelValue.value = "";
  }
  void probeModels(agentId, cwd.value || "");
});

watch(
  () => props.open,
  async (open) => {
    if (!open) return;
    void refreshAgents();
    activeTab.value = "basic";
    avatarPickerOpen.value = false;
    files.value = null;
    draftSoul.value = "";
    draftMemory.value = "";
    if (isEdit.value && editId.value) {
      const sp = store.spaces[editId.value];
      name.value = sp.name;
      description.value = sp.description ?? "";
      cwd.value = sp.cwd ?? "";
      const mode: LeaderMode =
        sp.leaderMode === "agent" || (!sp.leaderMode && Boolean(sp.leaderAgentId)) ? "agent" : "bot";
      leaderMode.value = mode;
      leaderName.value = sp.leaderName || "Leader";
      leaderAvatar.value = sp.leaderAvatar || randomBotAvatar();
      leaderAgentId.value = sp.leaderAgentId || pickDefaultAgentId();
      leaderModelConfigId.value = sp.leaderModelConfigId || "";
      leaderModelValue.value = sp.leaderModelValue || "";
      memberBotIds.value = [...(sp.memberBotIds ?? [])];
      leadBotId.value = sp.leadBotId || memberBotIds.value[0] || "";
      permPolicy.value = sp.autoAllow == null ? "inherit" : sp.autoAllow ? "allow" : "ask";
      if (leaderMode.value === "agent" && leaderAgentId.value) {
        void probeModels(leaderAgentId.value, sp.cwd || "");
      }
      await reloadFiles(sp.id);
    } else {
      name.value = "";
      description.value = "";
      cwd.value = "";
      leaderMode.value = "agent";
      leaderName.value = "Leader";
      leaderAvatar.value = randomBotAvatar();
      leaderAgentId.value = pickDefaultAgentId();
      leaderModelConfigId.value = "";
      leaderModelValue.value = "";
      const initialMembers = allBots.value.slice(0, 3).map((b) => b.id);
      memberBotIds.value = initialMembers;
      leadBotId.value = initialMembers[0] ?? "";
      permPolicy.value = "inherit";
      if (leaderAgentId.value) {
        void probeModels(leaderAgentId.value, "");
      }
    }
  },
);

async function reloadFiles(spaceId: string) {
  loadingFiles.value = true;
  try {
    const f = await api.getSpaceFiles(spaceId);
    if (editId.value !== spaceId) return;
    files.value = f;
    draftSoul.value = f.soul;
    draftMemory.value = f.memory;
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  } finally {
    loadingFiles.value = false;
  }
}

function toggleMember(botId: string) {
  const exists = memberBotIds.value.includes(botId);
  if (exists) {
    memberBotIds.value = memberBotIds.value.filter((id) => id !== botId);
    if (leadBotId.value === botId) {
      leadBotId.value = memberBotIds.value[0] ?? "";
    }
  } else {
    memberBotIds.value = [...memberBotIds.value, botId];
    if (!leadBotId.value) {
      leadBotId.value = botId;
    }
  }
}

function setLeadBot(botId: string) {
  if (!memberBotIds.value.includes(botId)) {
    memberBotIds.value = [...memberBotIds.value, botId];
  }
  leadBotId.value = botId;
}

function onPickLeaderModel(value: string) {
  leaderModelValue.value = value || "";
  leaderModelConfigId.value = value ? leaderModelMeta.value.configId : "";
}

async function pickFolder() {
  if (inApp) {
    try {
      const picked = await api.pickFolder();
      if (picked) cwd.value = picked;
      return;
    } catch {
      /* fallback to in-page folder picker */
    }
  }
  folderOpen.value = true;
}

async function revealSpaceDir() {
  if (!files.value?.dir) return;
  try {
    await api.reveal(files.value.dir);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

async function submit() {
  if (saving.value) return;
  const trimmedName = name.value.trim();
  if (!trimmedName) {
    message.warning("请填写协作空间名称");
    activeTab.value = "basic";
    return;
  }
  if (leaderMode.value === "agent" && !leaderAgentId.value) {
    message.warning("请为空间超管 Bot 选择底层 Agent");
    activeTab.value = "basic";
    return;
  }
  if (leaderMode.value === "bot" && memberBotIds.value.length === 0) {
    message.warning("请至少选择 1 个成员 Bot 担任超管，或使用空间专属超管 Bot");
    activeTab.value = "basic";
    return;
  }

  const input: SpaceInput = {
    name: trimmedName,
    description: description.value.trim(),
    cwd: cwd.value.trim(),
    leaderMode: leaderMode.value,
    leaderName: leaderMode.value === "agent" ? leaderName.value.trim() || "Leader" : "",
    leaderAvatar: leaderMode.value === "agent" ? leaderAvatar.value : "",
    leaderAgentId: leaderMode.value === "agent" ? leaderAgentId.value : "",
    leaderModelConfigId: leaderMode.value === "agent" && leaderModelValue.value ? leaderModelConfigId.value : "",
    leaderModelValue: leaderMode.value === "agent" ? leaderModelValue.value : "",
    leadBotId: leaderMode.value === "bot" ? leadBotId.value || memberBotIds.value[0] || "" : "",
    memberBotIds: [...memberBotIds.value],
    autoAllow: permPolicy.value === "inherit" ? null : permPolicy.value === "allow",
  };
  saving.value = true;
  try {
    if (isEdit.value && editId.value) {
      await updateSpace(editId.value, input);
      if (files.value) {
        const savedFiles = await api.saveSpaceFiles(editId.value, draftSoul.value, draftMemory.value);
        files.value = savedFiles;
      }
      message.success("协作空间已更新");
    } else {
      await createSpace(input);
      message.success("协作空间已创建");
    }
    emit("update:open", false);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  } finally {
    saving.value = false;
  }
}

async function confirmDeleteSpace() {
  if (!editId.value) return;
  const id = editId.value;
  deleteConfirmOpen.value = false;
  try {
    await deleteSpace(id);
    emit("update:open", false);
    message.success("协作空间已删除");
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

function goCreateBot() {
  emit("update:open", false);
  openBots("create");
}
</script>

<template>
  <Modal
    :open="props.open"
    :width="isEdit ? 680 : 580"
    :footer="null"
    :closable="false"
    wrap-class-name="oc-settings-modal"
    centered
    @cancel="emit('update:open', false)"
  >
    <div class="flex flex-col max-h-[min(84dvh,680px)] bg-modal overflow-hidden">
      <!-- Header -->
      <header class="flex-none h-[52px] px-5 border-0 border-b border-solid border-line flex items-center justify-between gap-3">
        <div class="min-w-0">
          <div class="text-[14px] font-semibold text-ink leading-tight">
            {{ isEdit ? "协作空间设定" : "新建协作空间" }}
          </div>
          <div class="text-[11.5px] text-ink-3 mt-[1px]">
            每个空间内置专属超管 Bot（Leader）统筹调度，并拥有独立 SOUL / MEMORY 目录
          </div>
        </div>

        <div class="flex items-center gap-1 flex-none">
          <Tooltip v-if="isEdit" title="删除协作空间">
            <button
              type="button"
              class="inline-grid place-items-center w-7 h-7 border-0 rounded-[7px] bg-transparent text-ink-3 cursor-pointer transition-colors hover:bg-err-soft hover:text-err"
              aria-label="删除协作空间"
              @click="deleteConfirmOpen = true"
            >
              <DeleteOutlined class="text-[13px]" />
            </button>
          </Tooltip>
          <button
            type="button"
            class="inline-grid place-items-center w-7 h-7 border-0 rounded-[7px] bg-transparent text-ink-3 cursor-pointer transition-colors hover:bg-hover hover:text-ink"
            aria-label="关闭"
            @click="emit('update:open', false)"
          >
            <CloseOutlined class="text-[12.5px]" />
          </button>
        </div>
      </header>

      <!-- Edit Mode Document Tabs -->
      <div
        v-if="isEdit"
        class="flex-none px-5 pt-2 pb-0 border-0 border-b border-solid border-line flex items-center gap-1"
      >
        <button
          v-for="tab in ([
            { key: 'basic', label: '基础与成员' },
            { key: 'soul', label: 'SOUL.md' },
            { key: 'memory', label: 'MEMORY.md' },
            { key: 'roster', label: 'ROSTER.md' },
          ] as const)"
          :key="tab.key"
          type="button"
          class="relative h-8 px-3 border-0 bg-transparent text-[12.5px] cursor-pointer rounded-t-[7px] transition-colors"
          :class="
            activeTab === tab.key
              ? 'text-ink fw-580 after:content-[\'\'] after:absolute after:left-2 after:right-2 after:bottom-0 after:h-[2px] after:rounded-full after:bg-ink-solid'
              : 'text-ink-3 hover:text-ink-2'
          "
          @click="activeTab = tab.key"
        >
          {{ tab.label }}
        </button>

        <div class="ml-auto flex items-center gap-1 pb-1.5">
          <Tooltip v-if="files?.dir && inApp" :title="`在访达中打开：${files.dir}`">
            <button
              type="button"
              class="inline-flex items-center gap-1 h-6 px-2 rounded-[6px] border-0 bg-transparent text-[11px] text-ink-3 cursor-pointer hover:bg-hover hover:text-ink"
              @click="revealSpaceDir"
            >
              <FolderOpenOutlined />
              <span>打开目录</span>
            </button>
          </Tooltip>
          <Tooltip v-if="editId" title="重新加载文件">
            <button
              type="button"
              class="inline-grid place-items-center w-6 h-6 rounded-[6px] border-0 bg-transparent text-ink-3 cursor-pointer hover:bg-hover hover:text-ink"
              :disabled="loadingFiles"
              @click="reloadFiles(editId)"
            >
              <ReloadOutlined :spin="loadingFiles" class="text-[11px]" />
            </button>
          </Tooltip>
        </div>
      </div>

      <!-- Body -->
      <div class="flex-1 min-h-0 overflow-y-auto px-5 py-4 flex flex-col gap-4">
        <template v-if="activeTab === 'basic'">
          <!-- Space Basic Info -->
          <div class="flex flex-col gap-2.5">
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
              <div class="flex flex-col gap-1">
                <label class="text-[12px] fw-560 text-ink-2">
                  空间名称 <span class="text-err">*</span>
                </label>
                <Input
                  v-model:value="name"
                  :maxlength="48"
                  placeholder="例如：核心研发群、架构评审组…"
                />
              </div>

              <div class="flex flex-col gap-1">
                <label class="text-[12px] fw-560 text-ink-2">空间简介</label>
                <Input
                  v-model:value="description"
                  :maxlength="120"
                  placeholder="可选：说明这个空间负责什么目标"
                />
              </div>
            </div>

            <!-- Compact Working Directory Row -->
            <div class="flex items-center gap-2">
              <div
                class="flex-1 min-w-0 h-8 px-2.5 rounded-[8px] border border-solid border-line bg-hover/60 flex items-center gap-2 text-[12px] font-mono"
                :class="cwd ? 'text-ink' : 'text-ink-3'"
              >
                <FolderOpenOutlined class="flex-none text-ink-3" />
                <span class="truncate">{{ cwd ? shortPath(cwd) : "工作目录：默认使用空间专属文件夹（可选绑定代码仓）" }}</span>
              </div>
              <Button size="small" @click="pickFolder">绑定目录</Button>
              <Button v-if="cwd" size="small" @click="cwd = ''">清除</Button>
            </div>
          </div>

          <div class="h-[1px] bg-line" />

          <!-- Space Super-Admin Leader Bot Section (Clean BotsDialog-native style) -->
          <div class="flex flex-col gap-3">
            <div class="flex items-center justify-between gap-2">
              <div class="flex items-center gap-1.5">
                <span class="text-[12.5px] fw-600 text-ink">空间超管 Bot（Leader）</span>
                <span class="px-1.5 h-[17px] rounded-full bg-hover border border-solid border-line text-[10px] text-ink-2 inline-flex items-center">
                  超级管理员
                </span>
              </div>
              <button
                v-if="allBots.length > 0"
                type="button"
                class="border-0 bg-transparent p-0 text-[11.5px] text-ink-3 cursor-pointer transition-colors hover:text-ink"
                @click="leaderMode = leaderMode === 'agent' ? 'bot' : 'agent'"
              >
                {{ leaderMode === "agent" ? "改从已有 Bot 指定 →" : "← 使用空间专属超管 Bot" }}
              </button>
            </div>

            <!-- Mode A: Dedicated Space Super-Admin Bot (Default) -->
            <div
              v-if="leaderMode === 'agent'"
              class="rounded-[12px] border border-solid border-line bg-hover/40 p-3.5 flex flex-col gap-3"
            >
              <!-- Avatar + Leader Bot Name (exact BotsDialog rhythm) -->
              <div class="flex items-center gap-3.5">
                <Popover
                  v-model:open="avatarPickerOpen"
                  trigger="click"
                  placement="bottomLeft"
                  :arrow="false"
                >
                  <template #content>
                    <BotAvatarPicker
                      :avatar="leaderAvatar"
                      :name="leaderName || 'Leader'"
                      @select="onSelectLeaderAvatar"
                    />
                  </template>
                  <Tooltip title="点击定制超管 Bot 形象" :mouse-enter-delay="0.35">
                    <button
                      type="button"
                      class="relative w-[54px] h-[54px] rounded-full border-0 bg-transparent inline-flex items-center justify-center cursor-pointer overflow-visible p-0 transition-transform duration-150 hover:scale-[1.04]"
                      aria-label="定制超管 Bot 头像"
                    >
                      <BotAvatar
                        ref="previewAvatarRef"
                        :avatar="leaderAvatar"
                        :name="leaderName || 'Leader'"
                        :size="54"
                        state="happy"
                        animated
                        interactive
                      />
                      <span
                        class="absolute -right-0.5 -bottom-0.5 w-[18px] h-[18px] rounded-full bg-modal border border-solid border-line-strong grid place-items-center text-warn shadow-card"
                      >
                        <Icon icon="lucide:crown" :width="10" :height="10" />
                      </span>
                    </button>
                  </Tooltip>
                </Popover>

                <div class="flex-1 min-w-0 flex flex-col gap-1.5">
                  <div class="flex items-center gap-2">
                    <Input
                      v-model:value="leaderName"
                      :maxlength="24"
                      placeholder="Leader"
                      class="flex-1 !text-[13px] fw-560"
                    />
                    <button
                      type="button"
                      class="inline-flex items-center gap-1 h-7 px-2 rounded-[7px] border border-solid border-line bg-modal text-[11px] text-ink-2 cursor-pointer flex-none transition-colors hover:border-line-strong hover:text-ink"
                      @click="rollLeaderAvatar"
                    >
                      <SyncOutlined class="text-[11px]" />
                      <span>随机</span>
                    </button>
                    <button
                      type="button"
                      class="inline-flex items-center gap-1 h-7 px-2 rounded-[7px] border border-solid border-line bg-modal text-[11px] text-ink-2 cursor-pointer flex-none transition-colors hover:border-line-strong hover:text-ink"
                      @click="avatarPickerOpen = !avatarPickerOpen"
                    >
                      <SmileOutlined class="text-[11px]" />
                      <span>定制</span>
                    </button>
                  </div>
                  <div class="text-[11px] text-ink-3">
                    属于本空间的专属 Bot：未 @ 时默认响应、拆解派发给成员、维护空间 MEMORY.md
                  </div>
                </div>
              </div>

              <!-- Agent chips + Model Select -->
              <div class="flex flex-col gap-2">
                <div class="flex flex-wrap gap-1.5">
                  <button
                    v-for="a in enabledAgents"
                    :key="a.id"
                    type="button"
                    class="inline-flex items-center gap-1.5 h-[28px] px-2.5 rounded-[8px] border border-solid text-[12px] cursor-pointer transition-all duration-130"
                    :class="
                      leaderAgentId === a.id
                        ? 'border-ink-solid bg-modal text-ink fw-580 shadow-card'
                        : a.available
                          ? 'border-line bg-modal/60 text-ink-2 hover:border-line-strong hover:text-ink'
                          : 'border-dashed border-line bg-transparent text-ink-3 opacity-55 hover:opacity-100'
                    "
                    @click="leaderAgentId = a.id"
                  >
                    <ProviderIcon :id="a.id" :name="a.name" :size="13.5" />
                    <span>{{ a.name }}</span>
                  </button>
                </div>

                <div class="flex items-center gap-2">
                  <span class="text-[11.5px] text-ink-3 flex-none">模型</span>
                  <Select
                    size="small"
                    :value="leaderModelValue"
                    :options="leaderModelOptions"
                    :loading="probingLeaderModel"
                    class="w-[220px]"
                    @change="(v) => onPickLeaderModel(String(v ?? ''))"
                  />
                </div>
              </div>
            </div>

            <!-- Mode B: Appoint an Existing Member Bot as Leader -->
            <div
              v-else
              class="rounded-[12px] border border-solid border-line bg-hover/40 p-3 flex flex-col gap-2"
            >
              <div v-if="selectedBots.length > 0" class="flex flex-wrap gap-1.5">
                <button
                  v-for="b in selectedBots"
                  :key="b.id"
                  type="button"
                  class="inline-flex items-center gap-1.5 h-[30px] pl-1.5 pr-2.5 rounded-full border border-solid text-[12px] cursor-pointer transition-all duration-130"
                  :class="
                    leadBotId === b.id
                      ? 'border-ink-solid bg-modal text-ink fw-580 shadow-card'
                      : 'border-line bg-modal/60 text-ink-2 hover:border-line-strong hover:text-ink'
                  "
                  @click="setLeadBot(b.id)"
                >
                  <BotAvatar :avatar="b.avatar" :name="b.name" :size="18" class="rounded-full" />
                  <span>{{ b.name }}</span>
                  <Icon v-if="leadBotId === b.id" icon="lucide:crown" :width="11" :height="11" class="text-warn" />
                </button>
              </div>
              <div v-else class="text-[12px] text-ink-3">
                请先在下方选择至少 1 个成员 Bot，再指定其中一位担任本空间超管。
              </div>
            </div>
          </div>

          <!-- Worker Member Bots -->
          <div class="flex flex-col gap-2">
            <div class="flex items-center justify-between">
              <label class="text-[12.5px] fw-600 text-ink">
                拉入协作 Bot
                <span class="text-[11.5px] fw-400 text-ink-3 ml-1">（已选 {{ memberBotIds.length }}）</span>
              </label>
              <button
                type="button"
                class="inline-flex items-center gap-1 border-0 bg-transparent text-[11.5px] text-ink-2 cursor-pointer px-1.5 py-0.5 rounded-[6px] hover:bg-hover hover:text-ink"
                @click="goCreateBot"
              >
                <PlusOutlined class="text-[11px]" />
                <span>新建 Bot</span>
              </button>
            </div>

            <div
              v-if="allBots.length === 0"
              class="rounded-[10px] border border-dashed border-line-strong bg-hover/40 p-3.5 flex items-center justify-between gap-3"
            >
              <div class="flex items-center gap-2 min-w-0 text-[12px] text-ink-3">
                <Icon icon="lucide:bot" :width="16" :height="16" class="flex-none" />
                <span>暂无其他 Bot，可以先直接创建空间，后续随时再拉专长 Bot 进来</span>
              </div>
              <Button size="small" @click="goCreateBot">新建 Bot</Button>
            </div>

            <div v-else class="grid grid-cols-2 gap-2">
              <div
                v-for="b in allBots"
                :key="b.id"
                role="button"
                tabindex="0"
                class="group relative p-2.5 rounded-[10px] border border-solid flex items-center gap-2.5 cursor-pointer transition-all duration-140 select-none"
                :class="
                  memberBotIds.includes(b.id)
                    ? 'border-ink-solid bg-active/65 shadow-card'
                    : 'border-line bg-hover/45 hover:border-line-strong hover:bg-hover'
                "
                @click="toggleMember(b.id)"
                @keydown.enter.prevent="toggleMember(b.id)"
              >
                <BotAvatar :avatar="b.avatar" :name="b.name" :size="28" class="rounded-full flex-none" />
                <div class="min-w-0 flex-1">
                  <div class="flex items-center gap-1.5">
                    <span class="text-[12.5px] fw-560 text-ink truncate">{{ b.name }}</span>
                    <Icon
                      v-if="leaderMode === 'bot' && leadBotId === b.id && memberBotIds.includes(b.id)"
                      icon="lucide:crown"
                      :width="11"
                      :height="11"
                      class="text-warn flex-none"
                    />
                  </div>
                  <div class="text-[11px] text-ink-3 truncate mt-[1px]">
                    {{ b.description || botAgentName(b.agentId) }}
                  </div>
                </div>
                <span
                  class="w-4 h-4 rounded-full border border-solid inline-grid place-items-center flex-none transition-colors"
                  :class="
                    memberBotIds.includes(b.id)
                      ? 'border-ink-solid bg-ink-solid text-ink-inv'
                      : 'border-line-strong bg-transparent'
                  "
                >
                  <Icon v-if="memberBotIds.includes(b.id)" icon="lucide:check" :width="10" :height="10" />
                </span>
              </div>
            </div>
          </div>

          <!-- Compact Permission Policy Row -->
          <div class="flex items-center justify-between gap-3 pt-1">
            <span class="text-[12px] fw-560 text-ink-2 flex-none">空间权限策略</span>
            <div class="inline-flex items-center p-[2px] rounded-[8px] bg-hover border border-solid border-line">
              <button
                v-for="opt in ([
                  { key: 'inherit', label: '跟随各自' },
                  { key: 'allow', label: '自动放行' },
                  { key: 'ask', label: '人工确认' },
                ] as const)"
                :key="opt.key"
                type="button"
                class="h-6 px-2.5 rounded-[6px] border-0 text-[11.5px] cursor-pointer transition-all"
                :class="
                  permPolicy === opt.key
                    ? 'bg-modal text-ink fw-580 shadow-card'
                    : 'bg-transparent text-ink-3 hover:text-ink-2'
                "
                @click="permPolicy = opt.key"
              >
                {{ opt.label }}
              </button>
            </div>
          </div>
        </template>

        <!-- SOUL.md Editor -->
        <template v-else-if="activeTab === 'soul'">
          <div class="flex flex-col gap-2 flex-1">
            <div class="text-[11.5px] text-ink-3">
              定义空间目标、协作规范与超管 Bot 职责。成员更新不会覆盖此文件；内容变动时会自动增量同步。
            </div>
            <Input.TextArea
              v-model:value="draftSoul"
              :rows="14"
              class="font-mono !text-[12px]"
              placeholder="# 协作空间章程"
            />
          </div>
        </template>

        <!-- MEMORY.md Editor -->
        <template v-else-if="activeTab === 'memory'">
          <div class="flex flex-col gap-2 flex-1">
            <div class="text-[11.5px] text-ink-3">
              空间共享长期记忆：由空间超管 Bot（Leader）统一维护，你也可以直接在这里编辑。
            </div>
            <Input.TextArea
              v-model:value="draftMemory"
              :rows="14"
              class="font-mono !text-[12px]"
              placeholder="# 共享长期记忆"
            />
          </div>
        </template>

        <!-- ROSTER.md Read-only Preview -->
        <template v-else-if="activeTab === 'roster'">
          <div class="flex flex-col gap-2 flex-1">
            <div class="text-[11.5px] text-ink-3">
              系统自动维护的成员花名册：记录空间超管 Bot 与全部协作成员，变更时自动落盘并懒同步。
            </div>
            <pre
              class="m-0 p-3.5 rounded-[10px] border border-solid border-line bg-hover text-[12px] font-mono text-ink-2 whitespace-pre-wrap break-words leading-[1.6] max-h-[340px] overflow-y-auto selectable"
            >{{ files?.roster || "（加载中…）" }}</pre>
          </div>
        </template>
      </div>

      <!-- Footer -->
      <footer class="flex-none px-5 py-3 border-0 border-t border-solid border-line flex items-center justify-end gap-2">
        <Button @click="emit('update:open', false)">取消</Button>
        <Button type="primary" :loading="saving" @click="submit">
          {{ isEdit ? "保存修改" : "创建协作空间" }}
        </Button>
      </footer>
    </div>
  </Modal>

  <FolderPicker
    v-model:open="folderOpen"
    :path="cwd || store.currentCwd || ''"
    @pick="(dir) => { cwd = dir; folderOpen = false; }"
  />

  <Modal
    :open="deleteConfirmOpen"
    title="删除这个协作空间？"
    :width="380"
    centered
    ok-text="删除"
    cancel-text="取消"
    :ok-button-props="{ danger: true }"
    @ok="confirmDeleteSpace"
    @cancel="deleteConfirmOpen = false"
  >
    <p class="m-0 text-[13px] text-ink-2">
      将删除「{{ name }}」的聊天记录以及空间文件夹（SOUL.md / MEMORY.md / ROSTER.md），各个成员 Bot 本身不受影响。
    </p>
  </Modal>
</template>
