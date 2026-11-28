<script setup lang="ts">
import { MenuUnfoldOutlined, PlusOutlined } from "@antdv-next/icons";
import { Icon } from "@iconify/vue";
import { Button, Tooltip } from "antdv-next";
import { computed } from "vue";
import { botById, isMac, openBots, openSpaceDialog, selectSpace, sortedSpaces, store } from "../store";
import BotAvatar from "./BotAvatar.vue";
import WindowControls from "./WindowControls.vue";

const spaces = computed(() => sortedSpaces.value.filter((s) => !s.archived));
const hasBots = computed(() => (store.settings?.bots?.length ?? 0) > 0);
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
      <div class="max-w-[520px] w-full flex flex-col items-center text-center gap-5 animate-oc-bubble-in">
        <div class="w-14 h-14 rounded-[16px] bg-surface glass border border-solid border-line-strong shadow-card grid place-items-center text-ink">
          <Icon icon="lucide:orbit" :width="26" :height="26" />
        </div>

        <div>
          <h1 class="m-0 text-[20px] font-semibold tracking-[-0.02em] text-ink">协作空间</h1>
          <p class="m-0 mt-2 text-[13px] text-ink-2 leading-[1.65]">
            创建一个多 Bot 协作群聊，指定 1 位 <span class="text-ink fw-560">Lead Agent</span> 负责任务拆解与记忆沉淀，或用 <code class="px-1.5 py-0.5 rounded bg-hover text-ink font-mono text-[11.5px]">@成员</code> 直接呼叫指定专家。
          </p>
        </div>

        <div class="grid grid-cols-3 gap-2.5 w-full text-left">
          <div class="p-3 rounded-[12px] bg-surface glass-sm border border-solid border-line shadow-card">
            <div class="inline-flex items-center gap-1.5 text-[12px] fw-580 text-ink">
              <Icon icon="lucide:crown" :width="13" :height="13" class="text-warn" />
              Lead 统筹调度
            </div>
            <p class="m-0 mt-1 text-[11px] text-ink-3 leading-[1.5]">未 @ 时默认由 Lead 拆解子任务、派发成员并汇总结果。</p>
          </div>
          <div class="p-3 rounded-[12px] bg-surface glass-sm border border-solid border-line shadow-card">
            <div class="inline-flex items-center gap-1.5 text-[12px] fw-580 text-ink">
              <Icon icon="lucide:at-sign" :width="13" :height="13" class="text-ok" />
              显式 @ 定向
            </div>
            <p class="m-0 mt-1 text-[11px] text-ink-3 leading-[1.5]">精准呼叫一个或多个 Bot 并行回答，不打扰其他成员。</p>
          </div>
          <div class="p-3 rounded-[12px] bg-surface glass-sm border border-solid border-line shadow-card">
            <div class="inline-flex items-center gap-1.5 text-[12px] fw-580 text-ink">
              <Icon icon="lucide:folder-git-2" :width="13" :height="13" class="text-ink-2" />
              独立记忆目录
            </div>
            <p class="m-0 mt-1 text-[11px] text-ink-3 leading-[1.5]">内置 SOUL / MEMORY / ROSTER 三文件，增量懒同步上下文。</p>
          </div>
        </div>

        <div class="flex items-center gap-2.5">
          <Button type="primary" @click="openSpaceDialog(null)">
            <template #icon><PlusOutlined /></template>
            新建协作空间
          </Button>
          <Button v-if="!hasBots" @click="openBots('create')">
            先创建一个 Bot
          </Button>
        </div>

        <div v-if="spaces.length > 0" class="w-full pt-2 flex flex-col gap-1.5 text-left">
          <div class="text-[11px] text-ink-3 px-1">最近的协作空间</div>
          <button
            v-for="sp in spaces.slice(0, 4)"
            :key="sp.id"
            type="button"
            class="w-full px-3 py-2.5 rounded-[11px] border border-solid border-line bg-surface/80 flex items-center gap-3 text-left cursor-pointer transition-all hover:bg-surface hover:border-line-strong"
            @click="selectSpace(sp.id)"
          >
            <div class="flex items-center -space-x-1.5 flex-none">
              <BotAvatar
                v-for="bid in sp.memberBotIds.slice(0, 3)"
                :key="bid"
                :avatar="botById(bid)?.avatar"
                :name="botById(bid)?.name || bid"
                :size="22"
                class="rounded-full border border-solid border-[var(--bg)]"
              />
            </div>
            <div class="min-w-0 flex-1">
              <div class="text-[13px] fw-560 text-ink truncate">{{ sp.name }}</div>
              <div class="text-[11.5px] text-ink-3 truncate">{{ sp.preview || sp.description || `${sp.memberBotIds.length} 位成员` }}</div>
            </div>
            <Icon icon="lucide:chevron-right" :width="14" :height="14" class="text-ink-3 flex-none" />
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
