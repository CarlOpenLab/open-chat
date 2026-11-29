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
      <div class="max-w-[580px] w-full flex flex-col gap-6 animate-oc-bubble-in">
        <!-- Hero -->
        <div class="flex items-start justify-between gap-4">
          <div class="flex items-center gap-3.5 min-w-0">
            <div class="w-12 h-12 rounded-[14px] bg-surface glass border border-solid border-line-strong shadow-card grid place-items-center text-ink flex-none">
              <Icon icon="lucide:hash" :width="22" :height="22" />
            </div>
            <div class="min-w-0">
              <h1 class="m-0 text-[20px] font-semibold tracking-[-0.02em] text-ink">协作空间</h1>
              <p class="m-0 mt-1 text-[13px] text-ink-2 leading-[1.55]">
                多 Bot 协作空间：由 <span class="text-ink fw-580">超管</span> 统筹拆解任务，或直接 <code class="px-1.5 py-[1px] rounded bg-hover text-ink font-mono text-[11.5px]">@成员</code> 定向呼叫专家。
              </p>
            </div>
          </div>

          <div class="flex items-center gap-2 flex-none pt-1">
            <Button type="primary" @click="openSpaceDialog(null)">
              <template #icon><PlusOutlined /></template>
              新建空间
            </Button>
            <Button v-if="!hasBots" @click="openBots('create')">先建 Bot</Button>
          </div>
        </div>

        <!-- 3 Compact Capability Highlights -->
        <div class="grid grid-cols-3 gap-2.5">
          <div class="p-3 rounded-[11px] bg-surface/80 glass-sm border border-solid border-line">
            <div class="inline-flex items-center gap-1.5 text-[12px] fw-600 text-ink">
              <Icon icon="lucide:crown" :width="13" :height="13" class="text-warn" />
              超管统筹调度
            </div>
            <p class="m-0 mt-1 text-[11px] text-ink-3 leading-[1.5]">未 @ 时自动拆解子任务、派发成员并汇总结果。</p>
          </div>
          <div class="p-3 rounded-[11px] bg-surface/80 glass-sm border border-solid border-line">
            <div class="inline-flex items-center gap-1.5 text-[12px] fw-600 text-ink">
              <Icon icon="lucide:at-sign" :width="13" :height="13" class="text-ok" />
              精准 @ 呼叫
            </div>
            <p class="m-0 mt-1 text-[11px] text-ink-3 leading-[1.5]">并行呼叫一个或多个专家 Bot，支持子任务展开查看。</p>
          </div>
          <div class="p-3 rounded-[11px] bg-surface/80 glass-sm border border-solid border-line">
            <div class="inline-flex items-center gap-1.5 text-[12px] fw-600 text-ink">
              <Icon icon="lucide:folder-git-2" :width="13" :height="13" class="text-ink-2" />
              共享记忆上下文
            </div>
            <p class="m-0 mt-1 text-[11px] text-ink-3 leading-[1.5]">内置 SOUL / MEMORY / ROSTER，支持多话题频道切换。</p>
          </div>
        </div>

        <!-- Channel Directory List -->
        <div v-if="spaces.length > 0" class="flex flex-col gap-2">
          <div class="flex items-center justify-between px-1">
            <span class="text-[11.5px] fw-600 text-ink-3 uppercase tracking-[0.04em]">全部协作频道 · {{ spaces.length }}</span>
          </div>
          <div class="rounded-[12px] border border-solid border-line bg-surface/75 glass-sm overflow-hidden divide-y divide-line">
            <button
              v-for="sp in spaces.slice(0, 6)"
              :key="sp.id"
              type="button"
              class="w-full px-3.5 py-2.5 border-0 bg-transparent flex items-center gap-3 text-left cursor-pointer transition-colors hover:bg-hover"
              @click="selectSpace(sp.id)"
            >
              <div class="w-8 h-8 rounded-[9px] bg-hover border border-solid border-line grid place-items-center text-ink-2 flex-none">
                <Icon icon="lucide:hash" :width="15" :height="15" />
              </div>

              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-2 min-w-0">
                  <span class="text-[13.5px] fw-600 text-ink truncate">{{ sp.name }}</span>
                  <span v-if="sp.sessions?.length" class="text-[10.5px] font-mono text-ink-3 flex-none">
                    {{ sp.sessions.length }} 话题
                  </span>
                </div>
                <div class="text-[11.5px] text-ink-3 truncate mt-0.5">
                  {{ sp.preview || sp.description || `${sp.memberBotIds.length} 位协作成员` }}
                </div>
              </div>

              <div class="flex items-center -space-x-1.5 flex-none">
                <span
                  v-for="bid in sp.memberBotIds.slice(0, 3)"
                  :key="bid"
                  class="w-[22px] h-[22px] rounded-[6px] bg-modal border border-solid border-[var(--bg)] grid place-items-center overflow-hidden"
                >
                  <BotAvatar
                    :avatar="botById(bid)?.avatar"
                    :name="botById(bid)?.name || bid"
                    :size="18"
                    :halo="false"
                  />
                </span>
              </div>

              <Icon icon="lucide:chevron-right" :width="14" :height="14" class="text-ink-3 flex-none" />
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
