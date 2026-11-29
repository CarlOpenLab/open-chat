<script setup lang="ts">
import { MenuUnfoldOutlined, PlusOutlined } from "@antdv-next/icons";
import { Icon } from "@iconify/vue";
import { Button, Tooltip, message } from "antdv-next";
import { computed } from "vue";
import { describeSchedule } from "../botSchedule";
import { isMac, openBotChat, openBots, store } from "../store";
import BotAvatar from "./BotAvatar.vue";
import ProviderIcon from "./ProviderIcon.vue";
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
      <div class="max-w-[600px] w-full flex flex-col gap-6 animate-oc-bubble-in">
        <!-- Hero Header -->
        <div class="flex items-start justify-between gap-4">
          <div class="flex items-center gap-3.5 min-w-0">
            <div class="w-12 h-12 rounded-[14px] bg-surface glass border border-solid border-line-strong shadow-card grid place-items-center text-ink flex-none">
              <Icon icon="lucide:bot" :width="22" :height="22" />
            </div>
            <div class="min-w-0">
              <h1 class="m-0 text-[20px] font-semibold tracking-[-0.02em] text-ink">AI Bots</h1>
              <p class="m-0 mt-1 text-[13px] text-ink-2 leading-[1.55]">
                拥有独立 <code class="px-1.5 py-[1px] rounded bg-hover text-ink font-mono text-[11.5px]">SOUL.md</code> 人设与 <code class="px-1.5 py-[1px] rounded bg-hover text-ink font-mono text-[11.5px]">MEMORY.md</code> 记忆，支持 1v1 对话、定时巡检，也可编排进协作空间。
              </p>
            </div>
          </div>

          <div class="flex items-center gap-2 flex-none pt-1">
            <Button type="primary" @click="openBots('create')">
              <template #icon><PlusOutlined /></template>
              新建 Bot
            </Button>
            <Button v-if="bots.length > 0" @click="openBots('list')">管理</Button>
          </div>
        </div>

        <!-- Bot Directory Grid -->
        <div v-if="bots.length > 0" class="flex flex-col gap-2">
          <div class="text-[11.5px] fw-600 text-ink-3 uppercase tracking-[0.04em] px-1">
            我的 Bots · {{ bots.length }}
          </div>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
            <div
              v-for="b in bots"
              :key="b.id"
              role="button"
              tabindex="0"
              class="group p-3.5 rounded-[12px] bg-surface/85 glass-sm border border-solid border-line shadow-card flex items-start gap-3 cursor-pointer transition-all duration-140 hover:bg-surface hover:border-line-strong"
              @click="chatWith(b.id)"
              @keydown.enter.prevent="chatWith(b.id)"
            >
              <div class="w-[42px] h-[42px] rounded-[11px] bg-modal border border-solid border-line grid place-items-center flex-none">
                <BotAvatar :avatar="b.avatar" :name="b.name" :size="36" state="happy" interactive :halo="false" />
              </div>

              <div class="min-w-0 flex-1">
                <div class="flex items-center justify-between gap-1.5">
                  <span class="text-[13.5px] fw-600 text-ink truncate">{{ b.name }}</span>
                  <Tooltip title="配置 Bot">
                    <button
                      type="button"
                      class="w-6 h-6 -mr-1 rounded-[6px] border-0 p-0 bg-transparent text-ink-3 inline-grid place-items-center cursor-pointer opacity-0 group-hover:opacity-100 transition-opacity hover:bg-hover hover:text-ink flex-none"
                      @click.stop="openBots('list', b.id)"
                    >
                      <Icon icon="lucide:sliders-horizontal" :width="13" :height="13" />
                    </button>
                  </Tooltip>
                </div>

                <div class="text-[11.5px] text-ink-3 line-clamp-1 mt-0.5">
                  {{ b.description || "点击立即发起一对一对话" }}
                </div>

                <div class="flex items-center gap-1.5 mt-2 flex-wrap">
                  <span class="inline-flex items-center gap-1 px-1.5 h-[18px] rounded-[5px] bg-hover text-[10.5px] text-ink-2">
                    <ProviderIcon :id="b.agentId" :name="agentNameOf(b.agentId)" :size="11" />
                    <span>{{ agentNameOf(b.agentId) }}</span>
                  </span>
                  <span
                    v-if="b.enabled && b.schedule"
                    class="inline-flex items-center gap-1 px-1.5 h-[18px] rounded-[5px] bg-ok-soft text-ok text-[10.5px] fw-530"
                  >
                    <Icon icon="lucide:clock" :width="10" :height="10" />
                    <span>{{ describeSchedule(b.schedule) }}</span>
                  </span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
