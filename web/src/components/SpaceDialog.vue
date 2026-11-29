<script setup lang="ts">
import {
  CloseOutlined,
  FolderOpenOutlined,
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
  openBots,
  probeModels,
  refreshAgents,
  saveSettings,
  store,
  updateSpace,
} from "../store";
import type { Bot, ConfigSelectOption, SpaceFiles, SpaceInput } from "../types";
import BotAvatar from "./BotAvatar.vue";
import BotAvatarPicker from "./BotAvatarPicker.vue";
import ProviderIcon from "./ProviderIcon.vue";

const props = defineProps<{
  open: boolean;
}>();

const emit = defineEmits<{
  "update:open": [boolean];
}>();

type PermPolicy = "inherit" | "allow" | "ask";
type DialogTab = "basic" | "soul" | "memory" | "roster" | "bot";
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

const allBots = computed<Bot[]>(() => store.settings?.bots ?? []);
const selectedBots = computed<Bot[]>(() =>
  memberBotIds.value
    .map((id) => allBots.value.find((b) => b.id === id))
    .filter((b): b is Bot => Boolean(b)),
);

// Member area: BotsDialog-style vertical list on the left + detail pane on the right.
const LEADER_ROW_ID = "__space_leader__";
const memberDetailId = ref("");

// Dedicated space Leader (agent mode) has no Bot record; synthesize a rail row for it.
const leaderDraftBot = computed<Bot | null>(() => {
  if (leaderMode.value !== "agent") return null;
  return {
    id: LEADER_ROW_ID,
    name: leaderName.value || "Leader",
    description: "空间专属超管 Bot",
    avatar: leaderAvatar.value,
    agentId: leaderAgentId.value,
    modelConfigId: leaderModelConfigId.value,
    modelValue: leaderModelValue.value,
    enabled: true,
  };
});

const railBots = computed<Bot[]>(() => {
  const members = allBots.value.filter((b) => memberBotIds.value.includes(b.id));
  return leaderDraftBot.value ? [leaderDraftBot.value, ...members] : members;
});
const addableBots = computed<Bot[]>(() => allBots.value.filter((b) => !memberBotIds.value.includes(b.id)));

const detailBot = computed<Bot | null>(() => {
  if (memberDetailId.value === LEADER_ROW_ID) return leaderDraftBot.value;
  return allBots.value.find((b) => b.id === memberDetailId.value) ?? null;
});
const detailAgent = computed(() =>
  detailBot.value ? store.agents.find((a) => a.id === detailBot.value!.agentId) ?? null : null,
);
const memberModelMeta = computed(() =>
  detailBot.value && detailBot.value.id !== LEADER_ROW_ID
    ? flattenModelOptions(detailBot.value.agentId)
    : { configId: "", options: [] },
);
const memberModelOptions = computed(() => [
  { value: "", label: "跟随 Agent 默认模型" },
  ...memberModelMeta.value.options,
]);
const probingMemberModel = computed(() =>
  Boolean(
    detailBot.value &&
      detailBot.value.id !== LEADER_ROW_ID &&
      store.probingModels[detailBot.value.agentId],
  ),
);

// Per-member model override persists on the Bot itself (global setting, same as BotsDialog).
async function onPickMemberModel(value: string) {
  const b = detailBot.value;
  if (!b || b.id === LEADER_ROW_ID) return;
  const modelValue = value || "";
  const next = (store.settings?.bots ?? []).map((x) =>
    x.id === b.id
      ? { ...x, modelConfigId: modelValue ? memberModelMeta.value.configId || "model" : "", modelValue }
      : x,
  );
  try {
    await saveSettings({ bots: next });
    message.success(`已更新「${b.name}」的默认模型`);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}

function selectMemberDetail(b: Bot) {
  memberDetailId.value = b.id;
  activeTab.value = "bot";
  void probeModels(b.agentId, cwd.value || "");
}

const railNav = computed<{ key: DialogTab; label: string; icon: string }[]>(() => {
  const items: { key: DialogTab; label: string; icon: string }[] = [
    { key: "basic", label: "基础与成员", icon: "lucide:settings-2" },
  ];
  if (isEdit.value) {
    items.push(
      { key: "soul", label: "SOUL.md", icon: "lucide:file-text" },
      { key: "memory", label: "MEMORY.md", icon: "lucide:brain" },
      { key: "roster", label: "ROSTER.md", icon: "lucide:users-round" },
    );
  }
  return items;
});

function editDetailBot() {
  if (!detailBot.value) return;
  emit("update:open", false);
  openBots("list", detailBot.value.id);
}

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
    memberDetailId.value = leaderDraftBot.value?.id ?? allBots.value.find((b) => memberBotIds.value.includes(b.id))?.id ?? "";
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


</script>

<template>
  <Modal
    :open="props.open"
    :width="isEdit ? 720 : 640"
    :footer="null"
    :closable="false"
    wrap-class-name="oc-settings-modal"
    centered
    @cancel="emit('update:open', false)"
  >
    <div class="flex flex-col max-h-[min(84dvh,680px)] bg-modal overflow-hidden">
      <!-- Header -->
      <header class="flex-none h-[52px] px-5 border-0 border-b border-solid border-line flex items-center justify-between gap-3">
        <div class="min-w-0 text-[14px] font-semibold text-ink">
          {{ isEdit ? "协作空间设定" : "新建协作空间" }}
        </div>

        <div class="flex items-center gap-1 flex-none">
          <button
            type="button"
            class="inline-grid place-items-center w-7 h-7 border-0 p-0 rounded-[7px] bg-transparent text-ink-3 cursor-pointer transition-colors hover:bg-hover hover:text-ink"
            aria-label="关闭"
            @click="emit('update:open', false)"
          >
            <CloseOutlined class="text-[12.5px]" />
          </button>
        </div>
      </header>

      <!-- Body: left rail (pages + bots) / right content -->
      <div class="flex-1 min-h-0 flex">
        <!-- Left rail -->
        <aside class="w-[176px] flex-none min-h-0 border-0 border-r border-solid border-line bg-hover/25 flex flex-col">
          <nav class="flex-none px-2 pt-3 pb-1.5 flex flex-col gap-[2px]">
            <button
              v-for="item in railNav"
              :key="item.key"
              type="button"
              class="h-[30px] px-2.5 rounded-[8px] border-0 flex items-center gap-2 text-[12.5px] text-left cursor-pointer transition-colors duration-120"
              :class="activeTab === item.key ? 'bg-active text-ink fw-580' : 'bg-transparent text-ink-2 hover:bg-hover hover:text-ink'"
              @click="activeTab = item.key"
            >
              <Icon :icon="item.icon" :width="13" :height="13" class="flex-none opacity-80" />
              <span class="truncate">{{ item.label }}</span>
            </button>
          </nav>

          <div class="flex-none mx-3 my-1 h-[1px] bg-line" />
          <div class="flex-none px-3 pb-1 text-[10.5px] text-ink-3 flex items-center justify-between">
            <span>协作 Bot</span>
            <span class="inline-flex items-center gap-1.5">
              <Popover trigger="click" placement="bottomRight" :arrow="false">
                <template #content>
                  <div class="w-[208px] max-h-[240px] overflow-y-auto flex flex-col gap-[2px] -mx-2 -my-1 py-1">
                    <button
                      v-for="b in addableBots"
                      :key="b.id"
                      type="button"
                      class="mx-2 min-w-0 px-1.5 py-1.5 rounded-[8px] border-0 flex items-center gap-2 text-left cursor-pointer transition-colors duration-120 bg-transparent hover:bg-hover"
                      @click="toggleMember(b.id)"
                    >
                      <BotAvatar :avatar="b.avatar" :name="b.name" :size="22" class="rounded-full flex-none" />
                      <span class="min-w-0 flex-1 flex flex-col">
                        <span class="text-[12px] fw-500 text-ink-2 truncate">{{ b.name }}</span>
                        <span class="text-[10.5px] text-ink-3 truncate">{{ botAgentName(b.agentId) }}</span>
                      </span>
                      <Icon icon="lucide:plus" :width="12" :height="12" class="text-ink-3 flex-none" />
                    </button>
                    <div v-if="addableBots.length === 0" class="px-3 py-3 text-[11.5px] text-ink-3 text-center">
                      全部 Bot 都已加入空间
                    </div>
                  </div>
                </template>
                <Tooltip title="添加 Bot 到空间">
                  <button
                    type="button"
                    class="w-[18px] h-[18px] rounded-[5px] border-0 p-0 bg-transparent text-ink-3 inline-grid place-items-center cursor-pointer transition-colors hover:bg-active hover:text-ink"
                    aria-label="添加 Bot 到空间"
                  >
                    <Icon icon="lucide:plus" :width="12" :height="12" />
                  </button>
                </Tooltip>
              </Popover>
            </span>
          </div>

          <div class="flex-1 min-h-0 overflow-y-auto px-2 pb-2 flex flex-col gap-[2px]">
            <template v-if="railBots.length > 0">
              <button
                v-for="b in railBots"
                :key="b.id"
                type="button"
                class="group/row w-full min-w-0 px-1.5 py-1.5 rounded-[8px] border-0 flex items-center gap-2 text-left cursor-pointer transition-colors duration-120"
                :class="activeTab === 'bot' && memberDetailId === b.id ? 'bg-active/80' : 'bg-transparent hover:bg-hover'"
                @click="selectMemberDetail(b)"
              >
                <BotAvatar :avatar="b.avatar" :name="b.name" :size="24" class="rounded-full flex-none" />
                <span class="min-w-0 flex-1 flex flex-col">
                  <span class="flex items-center gap-1 min-w-0">
                    <span
                      class="text-[12px] truncate"
                      :class="activeTab === 'bot' && memberDetailId === b.id ? 'fw-580 text-ink' : 'fw-500 text-ink-2'"
                    >
                      {{ b.name }}
                    </span>
                    <Icon
                      v-if="b.id === LEADER_ROW_ID || (leaderMode === 'bot' && leadBotId === b.id)"
                      icon="lucide:crown"
                      :width="10"
                      :height="10"
                      class="text-warn flex-none"
                    />
                  </span>
                  <span class="text-[10.5px] text-ink-3 truncate">{{ botAgentName(b.agentId) }}</span>
                </span>
                <span
                  v-if="b.id !== LEADER_ROW_ID"
                  title="移出空间"
                  class="w-[18px] h-[18px] rounded-[5px] border-0 bg-transparent text-ink-3 inline-grid place-items-center flex-none opacity-0 group-hover/row:opacity-100 hover:bg-err-soft hover:text-err transition-opacity duration-120"
                  @click.stop="toggleMember(b.id)"
                >
                  <Icon icon="lucide:x" :width="10" :height="10" />
                </span>
              </button>
            </template>
            <div v-else class="px-2 py-2 text-[11px] text-ink-3 leading-[1.55]">
              还没有成员 Bot，点右上角 + 从 Bot 列表添加
            </div>
          </div>
        </aside>

        <!-- Right content pane -->
        <div class="flex-1 min-w-0 min-h-0 flex flex-col">
          <div
            v-if="isEdit && (activeTab === 'soul' || activeTab === 'memory' || activeTab === 'roster')"
            class="flex-none flex items-center justify-end gap-1 px-5 pt-3"
          >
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
                class="inline-grid place-items-center w-6 h-6 rounded-[6px] border-0 p-0 bg-transparent text-ink-3 cursor-pointer hover:bg-hover hover:text-ink"
                :disabled="loadingFiles"
                @click="reloadFiles(editId)"
              >
                <ReloadOutlined :spin="loadingFiles" class="text-[11px]" />
              </button>
            </Tooltip>
          </div>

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
          </div>

          <div class="h-[1px] bg-line" />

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

        <!-- Member Bot Detail -->
        <template v-else-if="activeTab === 'bot'">
          <!-- Leader config (moved from 基础与成员) -->
          <template v-if="detailBot && detailBot.id === LEADER_ROW_ID">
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

            <!-- Mode A: dedicated space super-admin bot -->
            <div v-if="leaderMode === 'agent'" class="rounded-[12px] border border-solid border-line bg-hover/40 p-3.5 flex flex-col gap-3">
              <div class="flex items-center gap-3.5">
                <Popover v-model:open="avatarPickerOpen" trigger="click" placement="bottomLeft" :arrow="false">
                  <template #content>
                    <BotAvatarPicker :avatar="leaderAvatar" :name="leaderName || 'Leader'" @select="onSelectLeaderAvatar" />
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
                      <span class="absolute -right-0.5 -bottom-0.5 w-[18px] h-[18px] rounded-full bg-modal border border-solid border-line-strong grid place-items-center text-warn shadow-card">
                        <Icon icon="lucide:crown" :width="10" :height="10" />
                      </span>
                    </button>
                  </Tooltip>
                </Popover>

                <div class="flex-1 min-w-0 flex flex-col gap-1.5">
                  <div class="flex items-center gap-2">
                    <Input v-model:value="leaderName" :maxlength="24" placeholder="Leader" class="flex-1 !text-[13px] fw-560" />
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

            <!-- Mode B: appoint an existing member bot as leader -->
            <div v-else class="rounded-[12px] border border-solid border-line bg-hover/40 p-3 flex flex-col gap-2">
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
                请先点右上角 + 添加成员 Bot，再指定其中一位担任本空间超管。
              </div>
            </div>
          </template>

          <!-- Member bot detail -->
          <div v-else-if="detailBot" class="flex flex-col gap-3">
            <div class="flex items-center gap-2.5 min-w-0">
              <BotAvatar :avatar="detailBot.avatar" :name="detailBot.name" :size="40" class="rounded-full flex-none" />
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-1.5">
                  <span class="text-[14px] fw-580 text-ink truncate">{{ detailBot.name }}</span>
                  <Icon
                    v-if="leaderMode === 'bot' && leadBotId === detailBot.id && memberBotIds.includes(detailBot.id)"
                    icon="lucide:crown"
                    :width="13"
                    :height="13"
                    class="text-warn flex-none"
                  />
                  <span
                    v-if="detailAgent && !detailAgent.available"
                    class="text-[10px] text-ink-3 px-1 h-[15px] rounded-[4px] bg-hover border border-solid border-line inline-flex items-center flex-none"
                  >
                    未安装
                  </span>
                </div>
                <div v-if="detailBot.description" class="text-[11.5px] text-ink-3 truncate mt-[1px]">
                  {{ detailBot.description }}
                </div>
              </div>
            </div>

            <div class="rounded-[10px] border border-solid border-line bg-hover/45 flex flex-col overflow-hidden">
              <div class="flex items-center gap-2 px-3 py-2">
                <span class="text-[11px] text-ink-3 w-[52px] flex-none">供应商</span>
                <ProviderIcon v-if="detailAgent" :id="detailAgent.id" :name="detailAgent.name" :size="14" />
                <span class="text-[12.5px] text-ink-2 truncate">{{ detailAgent?.name || botAgentName(detailBot.agentId) }}</span>
              </div>
              <div class="flex items-center gap-2 px-3 py-2 border-0 border-t border-solid border-line">
                <span class="text-[11px] text-ink-3 w-[52px] flex-none">模型</span>
                <Select
                  size="small"
                  class="flex-1 min-w-0"
                  :value="detailBot.modelValue || ''"
                  :options="memberModelOptions"
                  :loading="probingMemberModel"
                  placeholder="跟随 Agent 默认模型"
                  @change="(v) => onPickMemberModel(String(v ?? ''))"
                />
              </div>
            </div>

            <div class="flex items-center gap-1.5 flex-wrap">
              <Button size="small" @click="toggleMember(detailBot.id)">移出空间</Button>
              <Button
                v-if="leaderMode === 'bot' && leadBotId !== detailBot.id"
                size="small"
                @click="setLeadBot(detailBot.id)"
              >
                设为超管
              </Button>
              <Button size="small" @click="editDetailBot">编辑 Bot</Button>
            </div>
          </div>
          <div v-else class="flex-1 grid place-items-center text-[12px] text-ink-3 py-10">
            在左侧选择一个 Bot，查看它的供应商与模型
          </div>
        </template>
      </div>
        </div>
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
</template>
