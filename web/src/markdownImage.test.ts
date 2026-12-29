import { describe, expect, it, vi } from "vitest";
import {
  ImageInfoCache,
  decodeRawImageSrc,
  encodeRawImageSrc,
  imageDisplayName,
  isPathIndependentImageSrc,
  isRemoteImageSrc,
  rewriteLocalHtmlImgTags,
} from "./markdownImage";

describe("markdownImage helpers", () => {
  it("classifies remote image schemes vs local references", () => {
    expect(isRemoteImageSrc("https://example.com/a.png")).toBe(true);
    expect(isRemoteImageSrc("HTTP://example.com/a.png")).toBe(true);
    expect(isRemoteImageSrc("data:image/png;base64,AAAA")).toBe(true);
    expect(isRemoteImageSrc("blob:https://app/id")).toBe(true);
    expect(isRemoteImageSrc("/Users/carl/a.png")).toBe(false);
    expect(isRemoteImageSrc("file:///Users/carl/a.png")).toBe(false);
    expect(isRemoteImageSrc("out/a.png")).toBe(false);
  });

  it("detects path-independent references", () => {
    expect(isPathIndependentImageSrc("/Users/carl/a.png")).toBe(true);
    expect(isPathIndependentImageSrc("~/Desktop/a.png")).toBe(true);
    expect(isPathIndependentImageSrc("file:///tmp/a.png")).toBe(true);
    expect(isPathIndependentImageSrc("C:\\pics\\a.png")).toBe(true);
    expect(isPathIndependentImageSrc("out/a.png")).toBe(false);
    expect(isPathIndependentImageSrc("./a.png")).toBe(false);
  });

  it("round-trips raw src strings with CJK, spaces and special characters", () => {
    for (const src of [
      "/Users/carl/Desktop/product-blogger-1-筛选与合计与新增列.png",
      'file:///tmp/a "b" \'c\'.png',
      "https://example.com/a.png?x=1&y=2#frag",
      "/tmp/emoji-🚀.png",
    ]) {
      expect(decodeRawImageSrc(encodeRawImageSrc(src))).toBe(src);
      // encodeURIComponent output never contains a ':' that DOMPurify could flag.
      expect(encodeRawImageSrc(src)).not.toContain(":");
    }
  });

  it("replaces local src with data-raw while keeping attributes and safe remote src", () => {
    const out = rewriteLocalHtmlImgTags(
      '<div><img class="a" src="/Users/carl/a b.png" alt="x"><img src="https://e.com/1.png"><img src=rel/pic.png></div>',
    );
    expect(out).toBe(
      `<div><img class="a" data-raw="${encodeRawImageSrc("/Users/carl/a b.png")}" alt="x">` +
        '<img src="https://e.com/1.png">' +
        `<img data-raw="${encodeRawImageSrc("rel/pic.png")}"></div>`,
    );
  });

  it("rewrites blob: and file: src (which DOMPurify strips) and skips idempotency/hash cases", () => {
    const withFileAndBlob = rewriteLocalHtmlImgTags(
      '<img src="file:///tmp/a.png"><img src="blob:app/1"><img src="#icon"><img data-raw="abc" src="/x.png">',
    );
    expect(withFileAndBlob).toContain(`data-raw="${encodeRawImageSrc("file:///tmp/a.png")}"`);
    expect(withFileAndBlob).not.toContain('src="file:');
    expect(withFileAndBlob).not.toContain('src="blob:');
    expect(withFileAndBlob).toContain('<img src="#icon">');
    expect(withFileAndBlob).toContain('<img data-raw="abc" src="/x.png">');
  });

  it("extracts display names from paths, file URLs and percent-encoded strings", () => {
    expect(imageDisplayName("/Users/carl/Desktop/图 片.png")).toBe("图 片.png");
    expect(imageDisplayName("file:///Users/carl/a%20b.png")).toBe("a b.png");
    expect(imageDisplayName("out/pic.png?raw=1")).toBe("pic.png");
    expect(imageDisplayName("C:\\Users\\carl\\shot.png")).toBe("shot.png");
  });

  it("ImageInfoCache coalesces only concurrent in-flight requests and evicts on settle", async () => {
    const cache = new ImageInfoCache<number>();
    const loader = vi.fn().mockResolvedValue(42);
    const [a, b] = await Promise.all([cache.get("k", loader), cache.get("k", loader)]);
    expect(a).toBe(42);
    expect(b).toBe(42);
    expect(loader).toHaveBeenCalledTimes(1);

    // After settling, a later lookup calls the loader again so rewritten files get fresh modTime.
    await cache.get("k", loader);
    expect(loader).toHaveBeenCalledTimes(2);

    // Failures are also evicted immediately so retries hit the loader again.
    const failing = vi.fn().mockRejectedValueOnce(new Error("not yet")).mockResolvedValueOnce(7);
    await expect(cache.get("f", failing)).rejects.toThrow("not yet");
    await expect(cache.get("f", failing)).resolves.toBe(7);
    expect(failing).toHaveBeenCalledTimes(2);
  });
});
