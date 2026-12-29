import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  computed,
  createRenderer,
  defineComponent,
  h,
  nextTick,
  provide,
  ref,
  ssrContextKey,
} from "vue";
import { encodeRawImageSrc } from "../markdownImage";
import { markdownImageContextKey } from "../theme-keys";
import MarkdownImage from "./MarkdownImage.vue";

const mocks = vi.hoisted(() => ({
  localImageInfo: vi.fn(),
  openLink: vi.fn(),
  messageError: vi.fn(),
  isRemoteActive: false,
  inApp: false,
}));

vi.mock("antdv-next", () => ({
  Image: {},
  message: { error: mocks.messageError },
}));

vi.mock("@iconify/vue", () => ({ Icon: {} }));

vi.mock("../api", () => ({
  get inApp() {
    return mocks.inApp;
  },
  api: {
    localImageInfo: mocks.localImageInfo,
    openLink: mocks.openLink,
  },
}));

vi.mock("../remote/hosts", () => ({
  isRemoteActive: () => mocks.isRemoteActive,
}));

function setActiveCwd(value: string) {
  (mocks as unknown as { setActiveCwd: (v: string) => void }).setActiveCwd(value);
}

vi.mock("../store", async () => {
  const { computed, ref } = await import("vue");
  const activeCwd = ref("");
  (mocks as unknown as { setActiveCwd: (v: string) => void }).setActiveCwd = (value: string) => {
    activeCwd.value = value;
  };
  return {
    activeWorkspaceCwd: computed(() => activeCwd.value),
    isMac: computed(() => true),
  };
});

interface ImageSetupState {
  rawSrc: string;
  status: "idle" | "loading" | "ready" | "error";
  resolvedUrl: string;
  errorMsg: string;
  resolvedCwd: string;
  altText: string;
  copied: boolean;
  candidateCwds: string[];
  retry: () => void;
  copyPath: () => Promise<void>;
  reveal: () => void;
  onImageError: () => void;
}

interface MockNode {
  kind: string;
  value: string;
}

const noop = () => {};
const renderer = createRenderer<MockNode, MockNode>({
  patchProp: noop,
  insert: noop,
  remove: noop,
  createElement: (tag) => ({ kind: "el", value: tag }),
  createText: (text) => ({ kind: "text", value: text }),
  createComment: (text) => ({ kind: "comment", value: text }),
  setText: noop,
  setElementText: noop,
  parentNode: () => null,
  nextSibling: () => null,
});

async function flush(ms = 0) {
  await vi.advanceTimersByTimeAsync(ms);
  await nextTick();
  await Promise.resolve();
}

const cleanups: Array<() => void> = [];

const MarkdownImageWithRender = { ...MarkdownImage, render: () => null } as unknown as Parameters<
  typeof h
>[0];

function mountImage(
  initialAttrs: Record<string, unknown>,
  opts: { cwd?: string; streaming?: boolean } = {},
) {
  const input = ref({ ...initialAttrs });
  const streaming = ref(opts.streaming ?? false);
  const cwd = ref(opts.cwd ?? "");
  const Host = defineComponent({
    setup() {
      provide(markdownImageContextKey, {
        cwd: computed(() => cwd.value),
        streaming: computed(() => streaming.value),
      });
      return () => h(MarkdownImageWithRender, { ...input.value });
    },
  });
  const app = renderer.createApp(Host);
  app.provide(ssrContextKey, { modules: new Set<string>() });
  app.mount({ kind: "root", value: "" });
  const compVm = app._instance?.subTree.component as unknown as
    | { setupState: ImageSetupState }
    | null;
  if (!compVm) throw new Error("MarkdownImage instance not mounted");
  cleanups.push(() => app.unmount());
  return {
    state: compVm.setupState,
    input,
    streaming,
    cwd,
  };
}

beforeEach(() => {
  vi.useFakeTimers();
  mocks.localImageInfo.mockReset();
  mocks.openLink.mockReset();
  mocks.messageError.mockReset();
  mocks.inApp = false;
  mocks.isRemoteActive = false;
  setActiveCwd("");
});

afterEach(() => {
  for (const fn of cleanups.splice(0)) fn();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("MarkdownImage", () => {
  it("resolves local absolute paths via LocalImageInfo and exposes the resolved URL", async () => {
    mocks.localImageInfo.mockResolvedValue({
      url: "http://127.0.0.1:4321/api/local-image?cwd=%2Frepo&path=x&v=1",
      mimeType: "image/png",
      size: 68,
      modTime: 1,
    });
    const src = "/Users/carl/Desktop/product-blogger-1-筛选与合计与新增列.png";
    const { state } = mountImage({ "data-raw": encodeRawImageSrc(src), alt: "结果" }, { cwd: "/repo" });
    await flush();

    expect(mocks.localImageInfo).toHaveBeenCalledTimes(1);
    expect(mocks.localImageInfo).toHaveBeenCalledWith("/repo", src);
    expect(state.status).toBe("ready");
    expect(state.resolvedUrl).toContain("http://127.0.0.1:4321/api/local-image?");
    expect(state.altText).toBe("结果");
  });

  it("tries explicit cwd first and falls back to activeWorkspaceCwd for relative paths", async () => {
    setActiveCwd("/fallback-project");
    mocks.localImageInfo.mockImplementation(async (cwd: string) => {
      if (cwd !== "/fallback-project") throw new Error("图片文件不存在或路径无效");
      return { url: "http://127.0.0.1:4321/api/local-image?ok=1", mimeType: "image/png", size: 1, modTime: 2 };
    });
    const { state } = mountImage({ "data-raw": encodeRawImageSrc("./shots/a.png") }, { cwd: "/wrong-cwd" });
    await flush();

    expect(mocks.localImageInfo.mock.calls.map((c) => c[0])).toEqual(["/wrong-cwd", "/fallback-project"]);
    expect(state.status).toBe("ready");
    expect(state.candidateCwds).toEqual(["/wrong-cwd", "/fallback-project"]);
  });

  it("renders remote URLs and src-only raw HTML images directly without calling LocalImageInfo", async () => {
    const first = mountImage({ "data-raw": encodeRawImageSrc("https://example.com/a.png") });
    await flush();
    expect(first.state.status).toBe("ready");
    expect(first.state.resolvedUrl).toBe("https://example.com/a.png");

    const second = mountImage({ src: "https://example.com/raw.png" });
    await flush();
    expect(second.state.resolvedUrl).toBe("https://example.com/raw.png");
    expect(mocks.localImageInfo).not.toHaveBeenCalled();
  });

  it("debounces streaming lookups, suppresses error cards mid-stream, and settles on stream end", async () => {
    mocks.localImageInfo.mockRejectedValue(new Error("图片文件不存在或路径无效"));
    const { state, streaming } = mountImage(
      { "data-raw": encodeRawImageSrc("/Users/carl/Desktop/still-writing.png") },
      { cwd: "/repo", streaming: true },
    );

    await flush(100);
    expect(mocks.localImageInfo).not.toHaveBeenCalled();

    await flush(300);
    expect(mocks.localImageInfo).toHaveBeenCalledTimes(1);
    expect(state.status).toBe("loading");

    streaming.value = false;
    await flush();
    expect(mocks.localImageInfo.mock.calls.length).toBeGreaterThanOrEqual(2);
    expect(state.status).toBe("error");
    expect(state.errorMsg).toBe("图片文件不存在或路径无效");
    expect(state.rawSrc).toBe("/Users/carl/Desktop/still-writing.png");
  });

  it("re-resolves when data-raw changes during streaming instead of showing a stale path", async () => {
    mocks.localImageInfo.mockImplementation(async (_cwd: string, src: string) => {
      if (src.endsWith("partial")) throw new Error("not yet");
      return { url: `http://127.0.0.1:4321/img?p=${encodeURIComponent(src)}`, mimeType: "image/png", size: 1, modTime: 1 };
    });
    const { state, input } = mountImage(
      { "data-raw": encodeRawImageSrc("/tmp/partial") },
      { streaming: true },
    );
    input.value = { "data-raw": encodeRawImageSrc("/tmp/complete-final.png") };
    await flush(350);
    expect(mocks.localImageInfo).toHaveBeenCalledTimes(1);
    expect(mocks.localImageInfo).toHaveBeenCalledWith("", "/tmp/complete-final.png");
    expect(state.status).toBe("ready");
  });

  it("recovers and resolves when the file appears during stream retry", async () => {
    mocks.localImageInfo
      .mockRejectedValueOnce(new Error("图片文件不存在或路径无效"))
      .mockResolvedValueOnce({ url: "http://127.0.0.1:4321/api/local-image?late=1", mimeType: "image/png", size: 1, modTime: 3 });
    const { state } = mountImage({ "data-raw": encodeRawImageSrc("/tmp/late.png") }, { streaming: true });
    await flush(350);
    expect(state.status).toBe("loading");

    await flush(1000);
    expect(state.status).toBe("ready");
    expect(state.resolvedUrl).toBe("http://127.0.0.1:4321/api/local-image?late=1");
  });

  it("supports manual retry, copy path and reveal from the error state", async () => {
    mocks.inApp = true;
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    mocks.openLink.mockResolvedValue(undefined);
    mocks.localImageInfo
      .mockRejectedValueOnce(new Error("图片文件不存在或路径无效"))
      .mockResolvedValueOnce({ url: "http://127.0.0.1:4321/api/local-image?retry=1", mimeType: "image/png", size: 1, modTime: 4 });

    const src = "/Users/carl/Desktop/missing.png";
    const { state } = mountImage({ "data-raw": encodeRawImageSrc(src) }, { cwd: "/repo" });
    await flush();
    expect(state.status).toBe("error");

    await state.copyPath();
    expect(writeText).toHaveBeenCalledWith(src);
    expect(state.copied).toBe(true);

    state.reveal();
    expect(mocks.openLink).toHaveBeenCalledWith(src, "/repo");

    state.retry();
    await flush();
    expect(mocks.localImageInfo).toHaveBeenCalledTimes(2);
    expect(state.status).toBe("ready");
    expect(state.resolvedUrl).toContain("retry=1");
  });

  it("falls back to error state when the browser fails to load the resolved URL", async () => {
    mocks.localImageInfo.mockResolvedValue({
      url: "http://127.0.0.1:4321/api/local-image?gone=1",
      mimeType: "image/png",
      size: 1,
      modTime: 5,
    });
    const { state } = mountImage({ "data-raw": encodeRawImageSrc("/tmp/deleted.png") });
    await flush();
    expect(state.status).toBe("ready");

    state.onImageError();
    await nextTick();
    expect(state.status).toBe("error");
    expect(state.resolvedUrl).toBe("");
    expect(state.errorMsg).toContain("图片加载失败");
  });
});
