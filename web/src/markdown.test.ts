import { Parser } from "@antdv-next/x-markdown";
import { describe, expect, it } from "vitest";
import { createSpaceMarkdownConfig, markdownConfig } from "./markdown";
import { decodeRawImageSrc } from "./markdownImage";

function renderWithConfig(md: string, config = markdownConfig): string {
  return new Parser({ config }).parse(md);
}

function extractDataRaws(html: string): string[] {
  return [...html.matchAll(/<img\b[^>]*\bdata-raw="([^"]*)"/g)].map((m) =>
    decodeRawImageSrc(m[1].replace(/&#39;/g, "'").replace(/&quot;/g, '"').replace(/&amp;/g, "&")),
  );
}

type TokenizerExt = {
  name: string;
  start?: (src: string) => number | undefined;
  tokenizer?: (src: string, tokens: unknown[]) => unknown;
};

function getExtension(cfg: typeof markdownConfig, name: string): TokenizerExt {
  const ext = cfg.extensions?.find((e) => e.name === name);
  if (!ext || !("tokenizer" in ext)) throw new Error(`missing tokenizer extension ${name}`);
  return ext as unknown as TokenizerExt;
}

describe("markdown extensions", () => {
  it("stops bare URLs at CJK punctuation and unbalanced ASCII punctuation", () => {
    const ext = getExtension(markdownConfig, "cjkBareLink");
    expect(ext.start?.("请看 https://example.com/a（说明）")).toBe(3);

    const tok1 = ext.tokenizer?.("https://example.com/path（说明）", []);
    expect(tok1).toMatchObject({
      type: "link",
      raw: "https://example.com/path",
      href: "https://example.com/path",
    });

    const tok2 = ext.tokenizer?.("https://en.wikipedia.org/wiki/Foo_(bar)).", []);
    expect(tok2).toMatchObject({
      type: "link",
      raw: "https://en.wikipedia.org/wiki/Foo_(bar)",
      href: "https://en.wikipedia.org/wiki/Foo_(bar)",
    });

    const tok3 = ext.tokenizer?.("www.example.com，测试", []);
    expect(tok3).toMatchObject({
      type: "link",
      raw: "www.example.com",
      href: "http://www.example.com",
    });
  });

  it("highlights Space @mentions while ignoring scoped packages and false prefixes", () => {
    const cfg = createSpaceMarkdownConfig(["Alice", "架构师"]);
    const ext = getExtension(cfg, "spaceMention");

    expect(ext.tokenizer?.("@Alice 请看下", [])).toMatchObject({ type: "spaceMention", text: "Alice" });
    expect(ext.tokenizer?.("@架构师，帮审一下", [])).toMatchObject({ type: "spaceMention", text: "架构师" });
    expect(ext.tokenizer?.("@你 请确认", [])).toMatchObject({ type: "spaceMention", text: "你" });

    // Must not match scoped packages, word prefixes, or prose like "@你们"
    expect(ext.tokenizer?.("@Alice/pkg", [])).toBeUndefined();
    expect(ext.tokenizer?.("@Alice123", [])).toBeUndefined();
    expect(ext.tokenizer?.("@你们好", [])).toBeUndefined();
  });

  it("renders local and remote markdown images via data-raw without a raw src", () => {
    const md = [
      "![筛选结果](/Users/carl/Desktop/product-blogger-1-筛选与合计与新增列.png)",
      "",
      "![file](file:///Users/carl/Desktop/a%20b.png)",
      "",
      "![web](https://example.com/pic.png)",
    ].join("\n\n");
    const html = renderWithConfig(md);
    expect(html).not.toContain(" src=");
    expect(html.match(/data-md-img="1"/g)).toHaveLength(3);
    expect(extractDataRaws(html)).toEqual([
      "/Users/carl/Desktop/product-blogger-1-筛选与合计与新增列.png",
      "file:///Users/carl/Desktop/a%20b.png",
      "https://example.com/pic.png",
    ]);
  });

  it("supports unescaped spaces, shell-escaped spaces, titles and angle-bracket paths", () => {
    const md = [
      "![a](/Users/carl/Desktop/my pic.png)",
      "",
      String.raw`![b](/Users/carl/Desktop/shell\ file.png)`,
      "",
      '![c](/Users/carl/Desktop/pic (1) copy.png "标题")',
      "",
      '![d](<out/rel pic.png> "rel")',
    ].join("\n\n");
    const raws = extractDataRaws(renderWithConfig(md));
    expect(raws).toEqual([
      "/Users/carl/Desktop/my pic.png",
      "/Users/carl/Desktop/shell file.png",
      "/Users/carl/Desktop/pic (1) copy.png",
      "out/rel pic.png",
    ]);
    expect(renderWithConfig("![c](/a b.png \"标题\")")).toContain('title="标题"');
  });

  it("rewrites local raw HTML <img> src (block and inline) but leaves code and http src alone", () => {
    const md = [
      '<div class="wrap"><img src="/tmp/out.png" alt="raw" width="200"></div>',
      "",
      '正文 <img src="./rel.png"> 图片',
      "",
      '<p><img src="https://example.com/a.png"></p>',
      "",
      '<p><img src="file:///tmp/b.png"></p>',
      "",
      '<p><img src="blob:https://app/123"></p>',
      "",
      '```html\n<img src="/tmp/in-code.png">\n```',
      "",
      '行内代码 `<img src="/tmp/in-span.png">`',
    ].join("\n\n");
    const html = renderWithConfig(md);
    const raws = extractDataRaws(html);
    expect(raws).toEqual(["/tmp/out.png", "./rel.png", "file:///tmp/b.png", "blob:https://app/123"]);
    // https src survives DOMPurify untouched in HTML output.
    expect(html).toContain('<img src="https://example.com/a.png">');
    expect(html).not.toContain("data-md-img");
    // Code block and inline code keep escaped literal src text without data-raw.
    expect(html).toContain("src=&quot;/tmp/in-code.png&quot;");
    expect(html).toContain("src=&quot;/tmp/in-span.png&quot;");
    const preBlock = html.slice(html.indexOf("<pre>"), html.indexOf("</pre>"));
    expect(preBlock).not.toContain("data-raw");
  });

  it("keeps local image rendering active inside Space markdown config alongside mentions", () => {
    const html = renderWithConfig("![截图](shots/a.png) 请 @Alice 看一下", createSpaceMarkdownConfig(["Alice"]));
    expect(extractDataRaws(html)).toEqual(["shots/a.png"]);
    expect(html).toContain("xc-mention");
  });
});
