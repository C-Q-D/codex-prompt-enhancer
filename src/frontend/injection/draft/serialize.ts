import type { DraftCodeBlock, DraftNodeJSON, DraftReference, DraftSnapshot } from "./types";

const proseBlocks = new Set(["paragraph", "heading"]);
const codeTypes = new Set(["code_block", "codeBlock"]);
const fileTypes = new Set(["atMention", "at_mention"]);
const skillTypes = new Set(["skillMention", "skill_mention"]);

function referencePath(node: DraftNodeJSON): string | undefined {
  const attrs = node.attrs;
  const target = attrs?.path ?? attrs?.filePath ?? attrs?.skillPath;
  if (typeof target !== "string" || !target.trim() || /[\r\n\0]/u.test(target)) return undefined;
  return target;
}

function fencedCode(node: DraftNodeJSON, minimumFenceLength: number): string | undefined {
  const pieces: string[] = [];
  for (const child of node.content ?? []) {
    if (child.type !== "text" || typeof child.text !== "string") return undefined;
    pieces.push(child.text);
  }
  const text = pieces.join("").replace(/\r\n?/gu, "\n");
  let fenceLength = minimumFenceLength;
  for (const run of text.matchAll(/`+/gu)) fenceLength = Math.max(fenceLength, run[0].length + 1);
  const fence = "`".repeat(fenceLength);
  const language = node.attrs?.language ?? node.attrs?.lang;
  const info = typeof language === "string" && /^[a-zA-Z0-9_+#.-]+$/u.test(language) ? language : "";
  return fence + info + "\n" + text + "\n" + fence;
}

type Part = string | { kind: DraftReference["kind"]; path: string; node: DraftNodeJSON };

export function serializeDraft(source: DraftNodeJSON, attachmentStamp = ""): DraftSnapshot | null {
  if (source.type !== "doc") return null;
  const prose = (source.content ?? []).filter(node => proseBlocks.has(node.type))
    .map(node => (node.content ?? []).map(child => child.type === "text" ? child.text ?? "" : "\0").join(""))
    .join("\n");
  let minimumFenceLength = 3;
  for (const run of prose.matchAll(/`+/gu)) minimumFenceLength = Math.max(minimumFenceLength, run[0].length + 1);
  const blocks: Part[][] = [];
  const codeBlocks: DraftCodeBlock[] = [];
  let hasText = false;
  for (const node of source.content ?? []) {
    if (codeTypes.has(node.type)) {
      const markdown = fencedCode(node, minimumFenceLength);
      if (markdown === undefined) return null;
      codeBlocks.push({ markdown, node });
      blocks.push([markdown]);
      continue;
    }
    if (!proseBlocks.has(node.type)) return null;
    const parts: Part[] = [];
    for (const child of node.content ?? []) {
      if (child.type === "text" && typeof child.text === "string") {
        hasText ||= /[^\s\u200B\uFEFF]/u.test(child.text);
        parts.push(child.text);
      } else if (child.type === "hard_break" || child.type === "hardBreak") {
        parts.push("\n");
      } else {
        const kind = fileTypes.has(child.type) ? "file" : skillTypes.has(child.type) ? "skill" : undefined;
        const path = kind && referencePath(child);
        if (!kind || !path) return null;
        parts.push({ kind, path, node: child });
      }
    }
    blocks.push(parts);
  }

  // Include text across mark boundaries when looking for an unused namespace.
  const literal = blocks.map(parts => parts.map(part => typeof part === "string" ? part : "\0").join("")).join("\n\n");
  const usedNamespaces = new Set(Array.from(literal.matchAll(/【优化([1-9][0-9]*)-/gu), match => match[1]));
  let namespace = 1;
  while (usedNamespaces.has(String(namespace))) namespace += 1;
  const markerPrefix = "【优化" + namespace + "-";
  const references: DraftReference[] = [];
  const next = { file: 1, skill: 1 };
  const body = blocks.map(parts => parts.map(part => {
    if (typeof part === "string") return part;
    const marker = markerPrefix + (part.kind === "file" ? "文件" : "技能") + next[part.kind]++ + "】";
    references.push({ marker, ...part });
    return marker;
  }).join("")).join("\n\n");

  return { body, snapshot: source, references, codeBlocks, hasText, markerPrefix, attachmentStamp };
}
