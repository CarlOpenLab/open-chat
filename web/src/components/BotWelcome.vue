<script setup lang="ts">
import { MenuUnfoldOutlined, PlusOutlined } from "@antdv-next/icons";
import { Icon } from "@iconify/vue";
import { Button, Tooltip, message } from "antdv-next";
import { computed } from "vue";
import { isMac, openBotChat, openBots, store } from "../store";
import BotAvatar from "./BotAvatar.vue";
import WindowControls from "./WindowControls.vue";

const bots = computed(() => store.settings?.bots ?? []);

function agentNameOf(agentId: string): string {
  return store.agents.find((a) => a.id === agentId)?.name || agentId;
}

async function chatWith(botId: string) {
  try {
    await openBotChat(botId);
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e));
  }
}
</script>

<template>
  <div class="flex-1 min-w-0 flex flex-col h-full min-h-0">
    <header class="flex-none h-titlebar flex items-center justify-between px-3 bg-transparent drag">
      <div class="flex items-center gap-2 no-drag" :class="{ 'pl-[66px]': isMac && store.sidebarCollapsed }">
        <Tooltip v-if="store.sidebarCollapsed" :title="`展开侧栏 (${isMac ? '⌘' : 'Ctrl'} B)`" :mouse-enter-delay="0.4">
          <button class="icon-btn text-[14px]" @click="store.sidebarCollapsed = false">
            <MenuUnfoldOutlined />
          </button>
        </Tooltip>
      </div>
      <div class="no-drag">
        <WindowControls />
      </div>
    </header>

    <div class="flex-1 min-h-0 overflow-y-auto flex items-center justify-center px-6 pb-12">
      <div class="max-w-[540px] w-full flex flex-col items-center text-center gap-5 animate-oc-bubble-in">
        <div class="w-14 h-14 rounded-[16px] bg-surface glass border border-solid border-line-strong shadow-card grid place-items-center text-ink">
          <Icon icon="lucide:bot" :width="26" :height="26" />
        </div>

        <div>
          <h1 class="m-0 text-[20px] font-semibold tracking-[-0.02em] text-ink">AI Bot</h1>
          <p class="m-0 mt-2 text-[13px] text-ink-2 leading-[1.65]">
            每个 Bot 拥有独立的 <code class="px-1.5 py-0.5 rounded bg-hover text-ink font-mono text-[11.5px]">SOUL.md</code> 人设与 <code class="px-1.5 py-0.5 rounded bg-hover text-ink font-mono text-[11.5px]">MEMORY.md</code> 长期记忆，支持一对一随时对话、定时巡检，也可拉进协作空间组队干活。
          </p>
        </div>

        <div v-if="bots.length > 0" class="w-full grid grid-cols-2 gap-2.5 text-left">
          <div
            v-for="b in bots"
            :key="b.id"
            role="button"
            tabindex="0"
            class="group p-3 rounded-[12px] bg-surface/85 glass-sm border border-solid border-line shadow-card flex items-center gap-3 cursor-pointer transition-all hover:bg-surface hover:border-line-strong"
            @click="chatWith(b.id)"
            @keydown.enter.prevent="chatWith(b.id)"
          >
            <BotAvatar :avatar="b.avatar" :name="b.name" :size="36" state="happy" interactive class="rounded-full flex-none" />
            <div class="min-w-0 flex-1">
              <div class="text-[13px] fw-580 text-ink truncate">{{ b.name }}</div>
              <div class="text-[11px] text-ink-3 truncate mt-0.5">{{ b.description || agentNameOf(b.agentId) }}</div>
            </div>
            <Tooltip title="配置 Bot">
              <button
                type="button"
                class="w-7 h-7 rounded-[7px] border-0 p-0 bg-transparent text-ink-3 inline-grid place-items-center cursor-pointer opacity-0 group-hover:opacity-100 transition-opacity hover:bg-hover hover:text-ink"
                @click.stop="openBots('list', b.id)"
              >
                <Icon icon="lucide:sliders-horizontal" :width="13" :height="13" />
              </button>
            </Tooltip>
          </div>
        </div>

        <div class="flex items-center gap-2">
          <Button type="primary" @click="openBots('create')">
            <template #icon><PlusOutlined /></template>
            新建 Bot
          </Button>
          <Button v-if="bots.length > 0" @click="openBots('list')">管理全部 Bots</Button>
        </div>
      </div>
    </div>
  </div>
</template>
