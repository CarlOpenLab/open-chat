<script setup lang="ts">
import { Button, Input, InputNumber, Select, Switch, Tag, message } from "antdv-next";
import { computed, reactive, ref } from "vue";
import type { PluginConfigProperty, PluginInfo } from "../types";
import PluginSlot from "./PluginSlot.vue";
import {
  allPluginInfos,
  getPluginSettingsComponent,
  savePluginConfig,
  setPluginEnabled,
} from "./registry";

const toggling = reactive<Record<string, boolean>>({});
const saving = reactive<Record<string, boolean>>({});
const expandedId = ref<string | null>(null);
const drafts = reactive<Record<string, Record<string, unknown>>>({});

const plugins = computed(() => allPluginInfos.value);

function hasConfig(p: PluginInfo): boolean {
  if (getPluginSettingsComponent(p.manifest.id)) return true;
  const props = p.manifest.configSchema?.properties;
  return Boolean(props && Object.keys(props).length > 0);
}

function schemaEntries(p: PluginInfo): Array<[string, PluginConfigProperty]> {
  const props = p.manifest.configSchema?.properties;
  if (!props) return [];
  return Object.entries(props);
}

function toggleExpand(p: PluginInfo) {
  const id = p.manifest.id;
  if (expandedId.value === id) {
    expandedId.value = null;
    return;
  }
  drafts[id] = { ...(p.config ?? {}) };
  expandedId.value = id;
}

async function onToggleEnabled(p: PluginInfo, checked: boolean) {
  const id = p.manifest.id;
  toggling[id] = true;
  try {
    await setPluginEnabled(id, checked);
    message.success(checked ? `已启用插件「${p.manifest.name}」` : `已停用插件「${p.manifest.name}」`);
  } catch (err) {
    message.error(err instanceof Error ? err.message : String(err));
  } finally {
    toggling[id] = false;
  }
}

async function onSaveConfig(p: PluginInfo) {
  const id = p.manifest.id;
  saving[id] = true;
  try {
    const saved = await savePluginConfig(id, drafts[id] ?? {});
    drafts[id] = { ...saved };
    message.success(`已保存「${p.manifest.name}」配置`);
  } catch (err) {
    message.error(err instanceof Error ? err.message : String(err));
  } finally {
    saving[id] = false;
  }
}

function contributionLabels(p: PluginInfo): string[] {
  const c = p.manifest.contributes;
  if (!c) return [];
  const labels: string[] = [];
  if (c.navViews?.length) labels.push(`主视图 ×${c.navViews.length}`);
  if (c.workspaceTabs?.length) labels.push(`工作区面板 ×${c.workspaceTabs.length}`);
  if (c.slashCommands?.length) labels.push(`命令 ×${c.slashCommands.length}`);
  if (c.settingsTab) labels.push("独立设置页");
  return labels;
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <div class="rounded-[11px] border border-solid border-line bg-hover px-3.5 py-2.5 text-[12px] text-ink-2 leading-[1.6]">
      open-chat 采用 <strong>Infra + Plugin</strong> 架构：内建插件随应用一同加载，外部插件目录位于
      <code class="font-mono text-ink">~/.config/open-chat/plugins/</code>。停用插件会立即卸载其界面入口、命令与后台 Hook。
    </div>

    <div
      v-if="plugins.length === 0"
      class="rounded-[11px] border border-dashed border-line bg-hover/50 px-4 py-8 text-center text-[12.5px] text-ink-3"
    >
      暂无已注册插件
    </div>

    <div
      v-for="p in plugins"
      :key="p.manifest.id"
      class="rounded-[12px] border border-solid border-line bg-hover/60 overflow-hidden"
    >
      <div class="px-3.5 py-3 flex items-start justify-between gap-3">
        <div class="min-w-0 flex-1">
          <div class="flex items-center gap-2 flex-wrap">
            <span class="text-[13.5px] fw-600 text-ink">{{ p.manifest.name }}</span>
            <span class="text-[11px] font-mono text-ink-3">v{{ p.manifest.version }}</span>
            <Tag :color="p.source === 'external' ? 'blue' : 'default'" class="!m-0 !text-[10.5px]">
              {{ p.source === "external" ? "外部插件" : "内建插件" }}
            </Tag>
            <Tag
              :color="p.status === 'active' ? 'green' : p.status === 'error' ? 'red' : 'default'"
              class="!m-0 !text-[10.5px]"
            >
              {{ p.status === "active" ? "运行中" : p.status === "error" ? "异常" : "已停用" }}
            </Tag>
          </div>
          <div v-if="p.manifest.description" class="text-[12px] text-ink-2 mt-1 leading-[1.5]">
            {{ p.manifest.description }}
          </div>
          <div v-if="p.error" class="text-[11.5px] text-err mt-1.5 rounded-[7px] bg-err-soft px-2.5 py-1">
            {{ p.error }}
          </div>
          <div class="flex items-center gap-1.5 flex-wrap mt-2">
            <span
              v-for="label in contributionLabels(p)"
              :key="label"
              class="px-2 py-0.5 rounded-full bg-modal border border-solid border-line text-[10.5px] text-ink-2"
            >
              {{ label }}
            </span>
            <span
              v-for="perm in p.manifest.permissions ?? []"
              :key="perm"
              class="px-2 py-0.5 rounded-full bg-surface-2 text-[10.5px] font-mono text-ink-3"
              title="插件声明的权限"
            >
              {{ perm }}
            </span>
          </div>
        </div>

        <div class="flex items-center gap-2 flex-none">
          <Button v-if="hasConfig(p)" size="small" @click="toggleExpand(p)">
            {{ expandedId === p.manifest.id ? "收起配置" : "配置" }}
          </Button>
          <Switch
            :checked="p.enabled"
            size="small"
            :loading="Boolean(toggling[p.manifest.id])"
            @change="(v) => onToggleEnabled(p, Boolean(v))"
          />
        </div>
      </div>

      <div
        v-if="expandedId === p.manifest.id && hasConfig(p)"
        class="px-3.5 py-3 border-0 border-t border-solid border-line bg-modal flex flex-col gap-3"
      >
        <PluginSlot
          v-if="getPluginSettingsComponent(p.manifest.id)"
          :plugin-id="p.manifest.id"
          :component="getPluginSettingsComponent(p.manifest.id)!"
        />
        <template v-else>
          <div
            v-for="[key, prop] in schemaEntries(p)"
            :key="key"
            class="flex items-center justify-between gap-3"
          >
            <div class="min-w-0 flex-1">
              <div class="text-[12.5px] fw-530 text-ink">{{ prop.title || key }}</div>
              <div v-if="prop.description" class="text-[11px] text-ink-3 mt-0.5">{{ prop.description }}</div>
            </div>
            <div class="flex-none w-[220px] flex justify-end">
              <Switch
                v-if="prop.type === 'boolean'"
                :checked="Boolean(drafts[p.manifest.id]?.[key])"
                size="small"
                @change="(v) => { drafts[p.manifest.id] = { ...(drafts[p.manifest.id] ?? {}), [key]: Boolean(v) }; }"
              />
              <InputNumber
                v-else-if="prop.type === 'number'"
                :value="Number(drafts[p.manifest.id]?.[key] ?? 0)"
                size="small"
                class="w-full"
                @change="(v) => { drafts[p.manifest.id] = { ...(drafts[p.manifest.id] ?? {}), [key]: Number(v ?? 0) }; }"
              />
              <Select
                v-else-if="prop.type === 'select' || (prop.enum && prop.enum.length > 0)"
                :value="String(drafts[p.manifest.id]?.[key] ?? '')"
                size="small"
                class="w-full"
                :options="(prop.enum ?? []).map((item) => ({ label: item, value: item }))"
                @change="(v) => { drafts[p.manifest.id] = { ...(drafts[p.manifest.id] ?? {}), [key]: String(v ?? '') }; }"
              />
              <Input
                v-else
                :value="String(drafts[p.manifest.id]?.[key] ?? '')"
                :type="prop.secret ? 'password' : 'text'"
                :placeholder="prop.placeholder"
                size="small"
                class="w-full"
                @update:value="(v) => { drafts[p.manifest.id] = { ...(drafts[p.manifest.id] ?? {}), [key]: v }; }"
              />
            </div>
          </div>
          <div class="flex justify-end pt-1">
            <Button
              size="small"
              type="primary"
              :loading="Boolean(saving[p.manifest.id])"
              @click="onSaveConfig(p)"
            >
              保存配置
            </Button>
          </div>
        </template>
      </div>
    </div>
  </div>
</template>
