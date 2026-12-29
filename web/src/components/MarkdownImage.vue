<script setup lang="ts">
import { Icon } from "@iconify/vue";
import { Image, message } from "antdv-next";
import { computed, inject, onBeforeUnmount, ref, useAttrs, watch } from "vue";
import { api, inApp } from "../api";
import {
  ImageInfoCache,
  decodeRawImageSrc,
  imageDisplayName,
  isPathIndependentImageSrc,
  isRemoteImageSrc,
} from "../markdownImage";
import { isRemoteActive } from "../remote/hosts";
import { activeWorkspaceCwd, isMac } from "../store";
import { markdownImageContextKey } from "../theme-keys";
import type { WorkspaceFileInfo } from "../types";

defineOptions({ name: "MarkdownImage", inheritAttrs: false });

const attrs = useAttrs();
const imageCtx = inject(markdownImageContextKey, null);

const STREAM_DEBOUNCE_MS = 350;
const STREAM_RETRY_DELAYS = [1000, 2500];
const inFlightInfo = new ImageInfoCache<WorkspaceFileInfo>();

const imageStyles = {
  root: { maxWidth: "100%", display: "inline-block", lineHeight: "0", verticalAlign: "top" },
  image: {
    width: "auto",
    maxWidth: "100%",
    height: "auto",
    maxHeight: "420px",
    display: "block",
    borderRadius: "10px",
    border: "1px solid var(--border)",
  },
};

const rawSrc = computed(() => {
  const fromData = decodeRawImageSrc(attrs["data-raw"]);
  if (fromData) return fromData;
  return typeof attrs.src === "string" ? attrs.src.trim() : "";
});

const isInlineHtml = computed(() => !("data-md-img" in attrs));
const isRemote = computed(() => isRemoteImageSrc(rawSrc.value));
const pathIndependent = computed(() => isPathIndependentImageSrc(rawSrc.value));
const isStreaming = computed(() => Boolean(imageCtx?.streaming.value));
const canReveal = computed(() => inApp && !isRemoteActive());
const revealLabel = computed(() => (isMac.value ? "在访达中显示" : "打开所在文件夹"));

const displayName = computed(() => imageDisplayName(rawSrc.value));
const altText = computed(() => {
  const alt = typeof attrs.alt === "string" ? attrs.alt.trim() : "";
  return alt || displayName.value;
});
const titleText = computed(() => (typeof attrs.title === "string" ? attrs.title : ""));

const explicitCwd = computed(() => {
  const ctxCwd = imageCtx?.cwd.value;
  if (typeof ctxCwd === "string" && ctxCwd.trim()) return ctxCwd.trim();
  return (activeWorkspaceCwd.value || "").trim();
});

const candidateCwds = computed<string[]>(() => {
  if (isRemote.value || pathIndependent.value) return [explicitCwd.value];
  const first = explicitCwd.value;
  const fallback = (activeWorkspaceCwd.value || "").trim();
  const list = first ? [first] : [];
  if (fallback && !list.includes(fallback)) list.push(fallback);
  return list.length ? list : [""];
});
const cwdKey = computed(() => candidateCwds.value.join("\u0000"));

type Status = "idle" | "loading" | "ready" | "error";
const status = ref<Status>("idle");
const resolvedUrl = ref("");
const errorMsg = ref("");
const resolvedCwd = ref("");
const copied = ref(false);

let debounceTimer: ReturnType<typeof setTimeout> | null = null;
let streamRetryTimer: ReturnType<typeof setTimeout> | null = null;
let copyTimer: ReturnType<typeof setTimeout> | null = null;
let requestSeq = 0;
let streamRetries = 0;

function clearLookupTimers() {
  if (debounceTimer !== null) {
    clearTimeout(debounceTimer);
    debounceTimer = null;
  }
  if (streamRetryTimer !== null) {
    clearTimeout(streamRetryTimer);
    streamRetryTimer = null;
  }
}

function cleanError(err: unknown): string {
  const raw = err instanceof Error ? err.message : String(err || "");
  const line = raw.replace(/^Error:\s*/i, "").split("\n")[0].trim();
  return (line || "图片加载失败").slice(0, 120);
}

async function lookupLocal(src: string, cwds: string[], bypassCache: boolean) {
  let lastErr: unknown = new Error("图片文件不存在或路径无效");
  for (const cwd of cwds) {
    try {
      const info = bypassCache
        ? await api.localImageInfo(cwd, src)
        : await inFlightInfo.get(`${cwd}\u0000${src}`, () => api.localImageInfo(cwd, src));
      return { info, cwd };
    } catch (err) {
      lastErr = err;
    }
  }
  throw lastErr;
}

async function runLookup(bypassCache = false) {
  clearLookupTimers();
  const seq = ++requestSeq;
  const src = rawSrc.value;
  if (!src || src.startsWith("#")) {
    resolvedUrl.value = "";
    status.value = "idle";
    return;
  }
  if (isRemote.value) {
    resolvedUrl.value = src;
    resolvedCwd.value = explicitCwd.value;
    errorMsg.value = "";
    status.value = "ready";
    return;
  }

  if (status.value !== "ready") status.value = "loading";
  try {
    const { info, cwd } = await lookupLocal(src, candidateCwds.value, bypassCache);
    if (seq !== requestSeq) return;
    streamRetries = 0;
    resolvedUrl.value = info.url;
    resolvedCwd.value = cwd;
    errorMsg.value = "";
    status.value = "ready";
  } catch (err) {
    if (seq !== requestSeq) return;
    errorMsg.value = cleanError(err);
    // During streaming, incomplete paths or still-writing screenshots should not
    // flash error cards: retry briefly and settle definitively on stream end.
    if (isStreaming.value) {
      const delay = STREAM_RETRY_DELAYS[streamRetries];
      streamRetries += 1;
      status.value = "loading";
      if (delay !== undefined) {
        streamRetryTimer = setTimeout(() => {
          streamRetryTimer = null;
          if (seq === requestSeq) void runLookup(true);
        }, delay);
      }
      return;
    }
    resolvedUrl.value = "";
    status.value = "error";
  }
}

watch(
  [rawSrc, cwdKey],
  () => {
    clearLookupTimers();
    requestSeq += 1;
    streamRetries = 0;
    resolvedUrl.value = "";
    errorMsg.value = "";
    if (!rawSrc.value || rawSrc.value.startsWith("#")) {
      status.value = "idle";
      return;
    }
    if (isRemote.value) {
      void runLookup();
      return;
    }
    if (isStreaming.value) {
      status.value = "loading";
      debounceTimer = setTimeout(() => {
        debounceTimer = null;
        void runLookup();
      }, STREAM_DEBOUNCE_MS);
    } else {
      void runLookup();
    }
  },
  { immediate: true },
);

watch(isStreaming, (now, before) => {
  if (before && !now && !isRemote.value) {
    streamRetries = 0;
    void runLookup();
  }
});

onBeforeUnmount(() => {
  requestSeq += 1;
  clearLookupTimers();
  if (copyTimer !== null) clearTimeout(copyTimer);
});

function onImageError() {
  if (status.value !== "ready") return;
  resolvedUrl.value = "";
  errorMsg.value = "图片加载失败，文件可能已被移动或删除";
  status.value = "error";
}

function retry() {
  streamRetries = 0;
  resolvedUrl.value = "";
  void runLookup(true);
}

async function copyPath() {
  try {
    await navigator.clipboard.writeText(rawSrc.value);
    copied.value = true;
    if (copyTimer !== null) clearTimeout(copyTimer);
    copyTimer = setTimeout(() => {
      copied.value = false;
      copyTimer = null;
    }, 1800);
  } catch {
    message.error("复制路径失败");
  }
}

function reveal() {
  api.openLink(rawSrc.value, resolvedCwd.value || explicitCwd.value).catch((err) => {
    message.error(cleanError(err));
  });
}
</script>

<template>
  <span
    v-if="rawSrc && !rawSrc.startsWith('#')"
    class="xc-md-image"
    :class="{ 'xc-md-image-inline': isInlineHtml }"
    :data-state="status"
  >
    <Image
      v-if="status === 'ready' && resolvedUrl"
      :src="resolvedUrl"
      :alt="altText"
      :title="titleText || undefined"
      :preview="true"
      :styles="imageStyles"
      @error="onImageError"
    />
    <span
      v-else-if="status === 'loading' || status === 'idle'"
      class="xc-md-image-skeleton"
      :title="titleText || rawSrc"
      aria-hidden="true"
    />
    <span v-else class="xc-md-image-error" :title="rawSrc">
      <span class="xc-md-image-error-head">
        <Icon icon="lucide:image-off" :width="14" :height="14" class="xc-md-image-error-icon" />
        <span class="xc-md-image-error-name">{{ displayName }}</span>
        <span class="xc-md-image-error-reason">{{ errorMsg }}</span>
      </span>
      <code class="xc-md-image-error-path">{{ rawSrc }}</code>
      <span class="xc-md-image-error-actions">
        <button type="button" class="xc-md-image-btn" @click.stop="retry">重试</button>
        <button type="button" class="xc-md-image-btn" @click.stop="copyPath">{{ copied ? "已复制" : "复制路径" }}</button>
        <button v-if="canReveal" type="button" class="xc-md-image-btn" @click.stop="reveal">{{ revealLabel }}</button>
      </span>
    </span>
  </span>
</template>

<style scoped>
.xc-md-image {
  display: block;
  max-width: 100%;
  margin: 4px 0;
}
.xc-md-image-inline {
  display: inline-block;
  vertical-align: middle;
  margin: 2px 4px;
}
.xc-md-image :deep(.ant-image-mask) {
  border-radius: 10px;
}
.xc-md-image-skeleton {
  display: block;
  width: min(320px, 100%);
  height: 120px;
  border-radius: 10px;
  border: 1px solid var(--border);
  background: var(--surface-2);
  animation: xc-md-image-pulse 1.6s ease-in-out infinite;
}
.xc-md-image-error {
  display: flex;
  flex-direction: column;
  gap: 6px;
  max-width: 100%;
  padding: 10px 12px;
  border-radius: 10px;
  border: 1px solid var(--border);
  background: var(--surface-2);
  font-size: 12px;
  line-height: 1.45;
  color: var(--text-2);
}
.xc-md-image-error-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}
.xc-md-image-error-icon {
  flex: none;
  color: var(--text-3);
}
.xc-md-image-error-name {
  font-weight: 500;
  color: var(--text);
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.xc-md-image-error-reason {
  color: var(--text-3);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 100%;
}
.xc-md-image .xc-md-image-error .xc-md-image-error-path {
  display: block;
  padding: 0;
  border: 0;
  border-radius: 0;
  background: transparent;
  font-family: var(--mono);
  font-size: 11px;
  color: var(--text-3);
  word-break: break-all;
  white-space: pre-wrap;
}
.xc-md-image-error-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 2px;
}
.xc-md-image-btn {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: transparent;
  font-size: 11px;
  font-weight: 500;
  line-height: 1.5;
  color: var(--text-2);
  cursor: pointer;
  transition:
    background 0.15s ease,
    color 0.15s ease;
}
.xc-md-image-btn:hover {
  background: var(--accent-soft);
  color: var(--text);
}
@keyframes xc-md-image-pulse {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0.5;
  }
}
</style>
