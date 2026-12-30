import { toRaw } from "vue";
import { stripInjectedContext } from "./promptContext";
import type { Segment, Turn } from "./transcript";
import { userText } from "./transcript";
import type { ToolCall } from "./types";

export interface FileDiffPatch {
  oldText?: string | null;
  newText: string;
  added: number;
  removed: number;
  toolCallId?: string;
}

export interface UnifiedDiffRow {
  kind: "ctx" | "add" | "del" | "hunk";
  text: string;
  oldNo: number | null;
  newNo: number | null;
}

export interface FileDiffEntry {
  path: string;
  displayPath: string;
  dir: string;
  name: string;
  added: number;
  removed: number;
  patches: FileDiffPatch[];
}

export interface TurnDiffSnapshot {
  turnId: string;
  turnIndex: number;
  title: string;
  startedAt: number;
  files: FileDiffEntry[];
  totalAdded: number;
  totalRemoved: number;
}

const DIFF_COUNT_CACHE_LIMIT = 512;
const diffCountCache = new Map<string, { add: number; del: number }>();

function readDiffCountCache(key: string): { add: number; del: number } | undefined {
  const hit = diffCountCache.get(key);
  if (!hit) return undefined;
  diffCountCache.delete(key);
  diffCountCache.set(key, hit);
  return hit;
}

function writeDiffCountCache(key: string, val: { add: number; del: number }) {
  diffCountCache.delete(key);
  diffCountCache.set(key, val);
  while (diffCountCache.size > DIFF_COUNT_CACHE_LIMIT) {
    const oldest = diffCountCache.keys().next().value;
    if (oldest === undefined) break;
    diffCountCache.delete(oldest);
  }
}

export function diffLineCounts(oldText: string | null | undefined, newText: string): { add: number; del: number } {
  if (!oldText) {
    let lines = 1;
    for (let i = 0; i < newText.length; i++) if (newText.charCodeAt(i) === 10) lines++;
    return { add: lines, del: 0 };
  }
  const cacheable = oldText.length + newText.length <= 65_536;
  const key = cacheable ? `${oldText.length}:${newText.length}\0${oldText}\0${newText}` : "";
  if (cacheable) {
    const cached = readDiffCountCache(key);
    if (cached) return cached;
  }
  const a = oldText.split("\n");
  const b = newText.split("\n");
  let head = 0;
  while (head < a.length && head < b.length && a[head] === b[head]) head++;
  let tail = 0;
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++;

  const n = a.length - head - tail;
  const m = b.length - head - tail;
  let res: { add: number; del: number };
  if (n === 0 && m === 0) {
    res = { add: 0, del: 0 };
  } else if (n === 0) {
    res = { add: m, del: 0 };
  } else if (m === 0) {
    res = { add: 0, del: n };
  } else if (n * m <= 250_000) {
    // Two-row LCS length DP: O(min(n,m)) memory, zero LineOp object allocations.
    const shortA = n <= m;
    const rows = shortA ? m : n;
    const cols = shortA ? n : m;
    let prev = new Uint32Array(cols + 1);
    let curr = new Uint32Array(cols + 1);
    for (let r = 0; r < rows; r++) {
      const rv = shortA ? b[head + r] : a[head + r];
      for (let c = 0; c < cols; c++) {
        const cv = shortA ? a[head + c] : b[head + c];
        if (rv === cv) {
          curr[c + 1] = prev[c] + 1;
        } else {
          const up = prev[c + 1];
          const left = curr[c];
          curr[c + 1] = up >= left ? up : left;
        }
      }
      const tmp = prev;
      prev = curr;
      curr = tmp;
      curr.fill(0);
    }
    const lcs = prev[cols];
    res = { add: m - lcs, del: n - lcs };
  } else {
    res = { add: m, del: n };
  }
  if (cacheable) writeDiffCountCache(key, res);
  return res;
}

type LineOp = { kind: "ctx" | "add" | "del"; text: string; oldNo: number | null; newNo: number | null };

/**
 * Computes line-level diff ops between `a` (old) and `b` (new).
 * Trims common prefix/suffix first, then runs LCS on the changed middle when
 * within a safe size bound, falling back to a simple del+add block for huge diffs.
 */
function computeLineOps(a: string[], b: string[]): LineOp[] {
  let head = 0;
  while (head < a.length && head < b.length && a[head] === b[head]) head++;
  let tail = 0;
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++;

  const out: LineOp[] = [];
  for (let i = 0; i < head; i++) {
    out.push({ kind: "ctx", text: a[i], oldNo: i + 1, newNo: i + 1 });
  }

  const midA = a.slice(head, a.length - tail);
  const midB = b.slice(head, b.length - tail);

  if (midA.length === 0 && midB.length === 0) {
    // identical
  } else if (midA.length === 0) {
    for (let j = 0; j < midB.length; j++) {
      out.push({ kind: "add", text: midB[j], oldNo: null, newNo: head + j + 1 });
    }
  } else if (midB.length === 0) {
    for (let i = 0; i < midA.length; i++) {
      out.push({ kind: "del", text: midA[i], oldNo: head + i + 1, newNo: null });
    }
  } else if (midA.length * midB.length <= 250_000) {
    // Exact LCS DP on the changed middle slice
    const n = midA.length;
    const m = midB.length;
    const dp = new Uint32Array((n + 1) * (m + 1));
    const stride = m + 1;
    for (let i = n - 1; i >= 0; i--) {
      const row = i * stride;
      const nextRow = (i + 1) * stride;
      for (let j = m - 1; j >= 0; j--) {
        if (midA[i] === midB[j]) {
          dp[row + j] = dp[nextRow + j + 1] + 1;
        } else {
          const down = dp[nextRow + j];
          const right = dp[row + j + 1];
          dp[row + j] = down >= right ? down : right;
        }
      }
    }
    let i = 0;
    let j = 0;
    while (i < n && j < m) {
      if (midA[i] === midB[j]) {
        out.push({ kind: "ctx", text: midA[i], oldNo: head + i + 1, newNo: head + j + 1 });
        i++;
        j++;
      } else if (dp[(i + 1) * stride + j] >= dp[i * stride + j + 1]) {
        out.push({ kind: "del", text: midA[i], oldNo: head + i + 1, newNo: null });
        i++;
      } else {
        out.push({ kind: "add", text: midB[j], oldNo: null, newNo: head + j + 1 });
        j++;
      }
    }
    while (i < n) {
      out.push({ kind: "del", text: midA[i], oldNo: head + i + 1, newNo: null });
      i++;
    }
    while (j < m) {
      out.push({ kind: "add", text: midB[j], oldNo: null, newNo: head + j + 1 });
      j++;
    }
  } else {
    for (let i = 0; i < midA.length; i++) {
      out.push({ kind: "del", text: midA[i], oldNo: head + i + 1, newNo: null });
    }
    for (let j = 0; j < midB.length; j++) {
      out.push({ kind: "add", text: midB[j], oldNo: null, newNo: head + j + 1 });
    }
  }

  for (let k = 0; k < tail; k++) {
    const oldIdx = a.length - tail + k;
    const newIdx = b.length - tail + k;
    out.push({ kind: "ctx", text: b[newIdx], oldNo: oldIdx + 1, newNo: newIdx + 1 });
  }
  return out;
}

/** Collapses unchanged context lines outside `contextLines` around edits into hunk dividers. */
function buildHunkedRows(ops: LineOp[], contextLines = 3): UnifiedDiffRow[] {
  if (ops.length === 0) return [];
  const keep = new Uint8Array(ops.length);
  let hasChange = false;
  for (let i = 0; i < ops.length; i++) {
    if (ops[i].kind !== "ctx") {
      hasChange = true;
      const from = Math.max(0, i - contextLines);
      const to = Math.min(ops.length - 1, i + contextLines);
      for (let k = from; k <= to; k++) keep[k] = 1;
    }
  }
  if (!hasChange) {
    return ops.slice(0, 40);
  }

  const rows: UnifiedDiffRow[] = [];
  let inGap = false;
  let skipped = 0;
  for (let i = 0; i < ops.length; i++) {
    if (keep[i]) {
      if (inGap && skipped > 0) {
        const nextOld = ops[i].oldNo;
        const nextNew = ops[i].newNo;
        const loc = nextOld != null && nextNew != null ? ` · 第 ${nextNew} 行` : "";
        rows.push({
          kind: "hunk",
          text: `⋯ 省略 ${skipped} 行未改动代码${loc}`,
          oldNo: null,
          newNo: null,
        });
      }
      inGap = false;
      skipped = 0;
      rows.push(ops[i]);
    } else {
      inGap = true;
      skipped++;
    }
  }
  if (inGap && skipped > 0) {
    rows.push({
      kind: "hunk",
      text: `⋯ 省略末尾 ${skipped} 行未改动代码`,
      oldNo: null,
      newNo: null,
    });
  }
  return rows;
}

/**
 * Builds a single unified diff for a file from all its patches in a turn.
 * If consecutive patches form a contiguous chain (`prev.newText === next.oldText`),
 * collapses them into one end-to-end diff (`first.oldText` -> `last.newText`).
 */
export function buildUnifiedFileDiff(patches: FileDiffPatch[], contextLines = 3): {
  rows: UnifiedDiffRow[];
  added: number;
  removed: number;
} {
  if (patches.length === 0) return { rows: [], added: 0, removed: 0 };

  // Merge contiguous chains of patches into minimal segments.
  const merged: Array<{ oldText?: string | null; newText: string }> = [];
  for (const p of patches) {
    const prev = merged[merged.length - 1];
    if (prev && p.oldText != null && prev.newText === p.oldText) {
      prev.newText = p.newText;
    } else {
      merged.push({ oldText: p.oldText, newText: p.newText });
    }
  }

  const rows: UnifiedDiffRow[] = [];
  let added = 0;
  let removed = 0;

  for (let idx = 0; idx < merged.length; idx++) {
    const seg = merged[idx];
    if (merged.length > 1) {
      rows.push({
        kind: "hunk",
        text: `@@ 变更片段 #${idx + 1} @@`,
        oldNo: null,
        newNo: null,
      });
    }
    const b = seg.newText.split("\n");
    if (!seg.oldText) {
      for (let i = 0; i < b.length; i++) {
        rows.push({ kind: "add", text: b[i], oldNo: null, newNo: i + 1 });
      }
      added += b.length;
    } else {
      const a = seg.oldText.split("\n");
      const ops = computeLineOps(a, b);
      for (const op of ops) {
        if (op.kind === "add") added++;
        else if (op.kind === "del") removed++;
      }
      rows.push(...buildHunkedRows(ops, contextLines));
    }
  }

  return { rows, added, removed };
}

function normalizePath(p: string): string {
  return p.replace(/\\/g, "/").replace(/\/+/g, "/");
}

export function toDisplayPath(rawPath: string, cwd?: string): string {
  const norm = normalizePath(rawPath.trim());
  if (!cwd) return norm;
  const base = normalizePath(cwd.trim()).replace(/\/+$/, "");
  if (!base) return norm;
  const prefix = `${base}/`;
  const isWin = /^[a-zA-Z]:\//.test(base);
  if (isWin ? norm.toLowerCase().startsWith(prefix.toLowerCase()) : norm.startsWith(prefix)) {
    return norm.slice(prefix.length);
  }
  return norm;
}

function splitDirAndName(displayPath: string): { dir: string; name: string } {
  const clean = displayPath.replace(/^\/+/, "");
  const idx = clean.lastIndexOf("/");
  if (idx < 0) return { dir: "", name: clean || displayPath };
  return {
    dir: clean.slice(0, idx + 1),
    name: clean.slice(idx + 1),
  };
}

function diffsOfCall(call: ToolCall) {
  return (call.content ?? []).filter(
    (c): c is Extract<NonNullable<ToolCall["content"]>[number], { type: "diff" }> => c.type === "diff",
  );
}

const turnDiffsCache = new WeakMap<
  Segment[],
  { cwd: string; segLen: number; toolCallCount: number; lastCallSig: string; files: FileDiffEntry[] }
>();

export function extractTurnDiffs(segments: Segment[], cwd?: string): FileDiffEntry[] {
  const rawSegments = toRaw(segments);
  const normCwd = cwd ?? "";
  let toolCallCount = 0;
  let lastCallSig = "";
  for (const seg of rawSegments) {
    if (seg.kind !== "tools") continue;
    toolCallCount += seg.calls.length;
    const last = seg.calls[seg.calls.length - 1];
    if (last) lastCallSig = `${last.toolCallId}:${last.status ?? ""}:${last.content?.length ?? 0}`;
  }
  const cached = turnDiffsCache.get(rawSegments);
  if (
    cached &&
    cached.cwd === normCwd &&
    cached.segLen === rawSegments.length &&
    cached.toolCallCount === toolCallCount &&
    cached.lastCallSig === lastCallSig
  ) {
    return cached.files;
  }

  const map = new Map<string, FileDiffEntry>();
  for (const seg of rawSegments) {
    if (seg.kind !== "tools") continue;
    for (const call of seg.calls) {
      for (const d of diffsOfCall(call)) {
        const rawKey = (d.path || call.locations?.[0]?.path || "").trim();
        if (!rawKey) continue;
        const displayPath = toDisplayPath(rawKey, cwd);
        // Key by normalized displayPath so relative vs absolute paths to the same file merge cleanly.
        const mapKey = displayPath;
        const { add, del } = diffLineCounts(d.oldText, d.newText);
        const patch: FileDiffPatch = {
          oldText: d.oldText,
          newText: d.newText,
          added: add,
          removed: del,
          toolCallId: call.toolCallId,
        };
        const existing = map.get(mapKey);
        if (existing) {
          existing.patches.push(patch);
        } else {
          const { dir, name } = splitDirAndName(displayPath);
          map.set(mapKey, {
            path: rawKey,
            displayPath,
            dir,
            name,
            added: add,
            removed: del,
            patches: [patch],
          });
        }
      }
    }
  }

  // Recompute accurate merged stats for files edited multiple times in the same turn.
  for (const entry of map.values()) {
    if (entry.patches.length > 1) {
      const merged: Array<{ oldText?: string | null; newText: string }> = [];
      for (const p of entry.patches) {
        const prev = merged[merged.length - 1];
        if (prev && p.oldText != null && prev.newText === p.oldText) {
          prev.newText = p.newText;
        } else {
          merged.push({ oldText: p.oldText, newText: p.newText });
        }
      }
      let added = 0;
      let removed = 0;
      for (const seg of merged) {
        const c = diffLineCounts(seg.oldText, seg.newText);
        added += c.add;
        removed += c.del;
      }
      entry.added = added;
      entry.removed = removed;
    }
  }

  const files = [...map.values()];
  turnDiffsCache.set(rawSegments, {
    cwd: normCwd,
    segLen: rawSegments.length,
    toolCallCount,
    lastCallSig,
    files,
  });
  return files;
}

function turnSummaryTitle(turn: Turn, turnIndex: number): string {
  const raw = turn.user ? userText(turn.user.blocks).trim() : "";
  const cleaned = stripInjectedContext(raw).replace(/\s+/g, " ").trim();
  if (!cleaned) return `第 ${turnIndex + 1} 轮改动`;
  return cleaned.length > 26 ? `${cleaned.slice(0, 26)}…` : cleaned;
}

export function extractConversationDiffSnapshots(turns: Turn[], cwd?: string): TurnDiffSnapshot[] {
  const out: TurnDiffSnapshot[] = [];
  for (let i = 0; i < turns.length; i++) {
    const turn = turns[i];
    const files = extractTurnDiffs(turn.segments, cwd);
    if (files.length === 0) continue;
    let totalAdded = 0;
    let totalRemoved = 0;
    for (const f of files) {
      totalAdded += f.added;
      totalRemoved += f.removed;
    }
    out.push({
      turnId: turn.id,
      turnIndex: i,
      title: turnSummaryTitle(turn, i),
      startedAt: turn.startedAt,
      files,
      totalAdded,
      totalRemoved,
    });
  }
  return out;
}
