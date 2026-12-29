/**
 * Pure helpers for rendering local images referenced from Markdown / raw HTML
 * inside XMarkdown. Kept free of store/api imports so they are trivial to test
 * and safe to import from markdown.ts without circular dependencies.
 */

const REMOTE_IMAGE_RE = /^(?:https?:|data:image\/|blob:)/i;
// DOMPurify keeps src on <img> only for these schemes (blob: and file: get stripped).
const DOMPURIFY_SAFE_IMG_SRC_RE = /^(?:https?:|data:image\/)/i;

export function isRemoteImageSrc(src: string): boolean {
  return REMOTE_IMAGE_RE.test(src.trim());
}

/** True for paths that do not depend on a cwd to resolve (absolute, file:, ~, Windows drive). */
export function isPathIndependentImageSrc(src: string): boolean {
  const s = src.trim().replace(/^<|>$/g, "");
  if (/^file:/i.test(s) || s.startsWith("/") || s.startsWith("~")) return true;
  return /^[a-zA-Z]:[\\/]/.test(s);
}

function toWellFormedString(s: string): string {
  if (typeof (s as { toWellFormed?: unknown }).toWellFormed === "function") {
    return (s as unknown as { toWellFormed(): string }).toWellFormed();
  }
  return s.replace(/[\uD800-\uDFFF]/g, (ch) => {
    const code = ch.charCodeAt(0);
    return code >= 0xd800 && code <= 0xdbff ? "\uFFFD" : "\uFFFD";
  });
}

export function encodeRawImageSrc(src: string): string {
  try {
    return encodeURIComponent(toWellFormedString(src));
  } catch {
    return encodeURIComponent(src.replace(/[\uD800-\uDFFF]/g, "�"));
  }
}

export function decodeRawImageSrc(raw: unknown): string {
  if (typeof raw !== "string" || !raw) return "";
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

/**
 * Raw HTML `<img src="...">` tags pass through marked's html renderer into
 * DOMPurify, which strips `file:` from src (and non-root absolute paths would
 * otherwise resolve against the app origin). Rewrite local src attributes to
 * `data-raw` (explicitly allowed by x-markdown's sanitizer) so MarkdownImage
 * receives the exact original reference and never requests a bogus URL.
 */
export function rewriteLocalHtmlImgTags(html: string): string {
  if (!/<img\b/i.test(html)) return html;
  return html.replace(/<img\b[^>]*>/gi, (tag) => {
    if (/\bdata-raw\s*=/i.test(tag)) return tag;
    const m = /(\s)src\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+))/i.exec(tag);
    if (!m) return tag;
    const value = (m[2] ?? m[3] ?? m[4] ?? "").trim();
    if (!value || value.startsWith("#") || DOMPURIFY_SAFE_IMG_SRC_RE.test(value)) return tag;
    const replacement = `${m[1]}data-raw="${encodeRawImageSrc(value)}"`;
    return tag.slice(0, m.index) + replacement + tag.slice(m.index + m[0].length);
  });
}

export function escapeImageAttr(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

interface MarkdownImageTokenLike {
  href?: string;
  title?: string | null;
  text?: string;
}

/**
 * Emits `<img>` without a `src` attribute so local paths are never requested
 * against the app origin (mygo://localhost/...) and file:/blob: URIs survive
 * DOMPurify. MarkdownImage resolves `data-raw` on mount.
 */
export function renderMarkdownImageToken(token: MarkdownImageTokenLike): string {
  const href = typeof token.href === "string" ? token.href.trim() : "";
  if (!href) return token.text ? escapeImageAttr(token.text) : "";
  const alt = typeof token.text === "string" ? token.text : "";
  const title = typeof token.title === "string" ? token.title : "";
  const titleAttr = title ? ` title="${escapeImageAttr(title)}"` : "";
  return `<img data-raw="${escapeImageAttr(encodeRawImageSrc(href))}" data-md-img="1" alt="${escapeImageAttr(alt)}"${titleAttr}>`;
}

/** Rewrites local src attributes on raw block/inline HTML `<img>` tokens only (never code blocks/spans). */
export function walkMarkdownImageTokens(token: { type?: string; text?: unknown }): void {
  if (token.type === "html" && typeof token.text === "string") {
    token.text = rewriteLocalHtmlImgTags(token.text);
  }
}

const IMAGE_OPEN_RE = /^!\[((?:\\[\s\S]|[^\]])*)\]\(/;

/**
 * CommonMark forbids unescaped spaces in `(...)` destinations, so agents writing
 * `![图](/Users/a b/截图 1.png)` get raw `![...]` text. Handle those (plus shell
 * `\\ ` escapes and balanced `(1)` parens); leave standard images and `<...>`
 * destinations to marked's native tokenizer.
 */
export const spaceImagePathExtension = {
  name: "spaceImagePath",
  level: "inline" as const,
  start(src: string): number | undefined {
    const i = src.indexOf("![");
    return i < 0 ? undefined : i;
  },
  tokenizer(src: string) {
    const m = IMAGE_OPEN_RE.exec(src);
    if (!m) return;
    let pos = m[0].length;
    while (pos < src.length && (src[pos] === " " || src[pos] === "\t")) pos++;
    if (src[pos] === "<") return;

    const start = pos;
    let depth = 0;
    let hasSpace = false;
    while (pos < src.length) {
      const ch = src[pos];
      if (ch === "\\") {
        if (src[pos + 1] === " " || src[pos + 1] === "\t") hasSpace = true;
        pos += 2;
        continue;
      }
      if (ch === "\n") return;
      if (/\s/.test(ch)) hasSpace = true;
      if (ch === "(") depth++;
      else if (ch === ")") {
        if (depth === 0) break;
        depth--;
      }
      pos++;
    }
    if (src[pos] !== ")") return;

    const inner = src.slice(start, pos).trim();
    const raw = src.slice(0, pos + 1);
    if (!hasSpace || !inner) return;

    let dest = inner;
    let title = "";
    const tm = /^([\s\S]*?)\s+("([^"]*)"|'([^']*)')$/.exec(inner);
    if (tm) {
      dest = tm[1].trim();
      title = tm[3] ?? tm[4] ?? "";
    }
    const href = dest.replace(/\\([()\\ ])/g, "$1");
    if (!href) return;
    return {
      type: "image",
      raw,
      href,
      text: m[1].replace(/\\([[\]])/g, "$1"),
      title,
      tokens: [] as never[],
    };
  },
};

/** Best-effort human-readable file name from a local image reference. */
export function imageDisplayName(src: string): string {
  let s = src.trim();
  if (/^file:/i.test(s)) {
    try {
      s = new URL(s).pathname;
    } catch {
      s = s.replace(/^file:\/\//i, "");
    }
  }
  s = s.split(/[?#]/)[0];
  try {
    s = decodeURIComponent(s);
  } catch {
    // keep raw
  }
  const parts = s.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] || s || "图片";
}

/**
 * Coalesces only concurrent in-flight lookups for the same key. Entries are
 * removed as soon as the request settles so rewritten screenshots get a fresh
 * modTime cache-buster and failed lookups never negatively cache.
 */
export class ImageInfoCache<T> {
  private entries = new Map<string, Promise<T>>();

  constructor(private readonly maxEntries = 256) {}

  get(key: string, loader: () => Promise<T>): Promise<T> {
    const hit = this.entries.get(key);
    if (hit) return hit;
    const p = loader();
    this.entries.set(key, p);
    if (this.entries.size > this.maxEntries) {
      const oldest = this.entries.keys().next().value;
      if (oldest !== undefined) this.entries.delete(oldest);
    }
    const done = () => {
      if (this.entries.get(key) === p) this.entries.delete(key);
    };
    void p.then(done, done);
    return p;
  }

  clear(): void {
    this.entries.clear();
  }
}
