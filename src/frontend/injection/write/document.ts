import type { DraftNodeJSON, DraftSnapshot } from "../draft/index";

export class InvalidDraftOutput extends Error {}

function normalizeLineEndings(text: string): string {
  return text.replace(/\r\n?/g, "\n");
}

export function rebuildDraftDocument(
  source: DraftSnapshot,
  output: string,
  hardBreakType: string,
): DraftNodeJSON {
  const body = normalizeLineEndings(output);
  if (!body.trim()) throw new InvalidDraftOutput("优化结果为空，原草稿已保留。");

  const originalBody = normalizeLineEndings(source.body);
  if (body === originalBody) return source.snapshot;

  const references = new Map(source.references.map(({ marker, node }) => [marker, node]));
  type NativeBlock = { markdown: string; nodes: DraftNodeJSON[]; written: number };
  const nativeBlocks = new Map<string, NativeBlock>();
  const blocksByFirstLine = new Map<string, NativeBlock[]>();
  for (const { markdown, node } of source.codeBlocks) {
    const key = normalizeLineEndings(markdown);
    const existing = nativeBlocks.get(key);
    if (existing) {
      existing.nodes.push(node);
      continue;
    }
    const block = { markdown: key, nodes: [node], written: 0 };
    nativeBlocks.set(key, block);
    const opening = key.slice(0, key.indexOf("\n"));
    const candidates = blocksByFirstLine.get(opening) ?? [];
    candidates.push(block);
    blocksByFirstLine.set(opening, candidates);
  }
  for (const candidates of blocksByFirstLine.values()) {
    candidates.sort((left, right) => right.markdown.length - left.markdown.length);
  }

  const content: DraftNodeJSON[] = [];

  function addProse(text: string, afterCode: boolean, beforeCode: boolean) {
    if (!text || (afterCode && beforeCode && /^\n{1,2}$/.test(text))) return;
    if (afterCode) text = text.replace(/^\n\n?/, "");
    if (beforeCode) text = text.replace(/\n\n?$/, "");

    for (const paragraph of text.split("\n\n")) {
      const inline: DraftNodeJSON[] = [];
      for (const [index, line] of paragraph.split("\n").entries()) {
        if (index > 0) inline.push({ type: hardBreakType });
        let start = 0;
        let next = line.indexOf(source.markerPrefix, start);
        while (next >= 0) {
          if (start < next) inline.push({ type: "text", text: line.slice(start, next) });
          const end = line.indexOf("】", next) + 1;
          const marker = end ? line.slice(next, end) : "";
          const node = references.get(marker);
          if (!node) throw new InvalidDraftOutput("优化结果包含未知或重复的引用，原草稿已保留。");
          references.delete(marker);
          inline.push(node);
          start = end;
          next = line.indexOf(source.markerPrefix, start);
        }
        if (start < line.length) inline.push({ type: "text", text: line.slice(start) });
      }
      content.push(inline.length ? { type: "paragraph", content: inline } : { type: "paragraph" });
    }
  }

  // Look for exact native blocks at whole-line boundaries. Literal Markdown in
  // ordinary prose can contain an open fence without ending the native code scan.
  let proseStart = 0;
  for (let start = 0; start < body.length;) {
    const newline = body.indexOf("\n", start);
    const firstLineEnd = newline === -1 ? body.length : newline;
    const candidates = blocksByFirstLine.get(body.slice(start, firstLineEnd));
    const block = candidates?.find(({ markdown }) => {
      const end = start + markdown.length;
      return (end === body.length || body[end] === "\n") && body.startsWith(markdown, start);
    });
    if (!block) {
      start = firstLineEnd + 1;
      continue;
    }
    const node = block.nodes[block.written];
    if (!node) throw new InvalidDraftOutput("优化结果重复了草稿中的代码块，原草稿已保留。");
    block.written += 1;
    addProse(body.slice(proseStart, start), proseStart > 0, true);
    content.push(node);
    proseStart = start + block.markdown.length;
    start = proseStart + 1;
  }
  addProse(body.slice(proseStart), proseStart > 0, false);

  if (references.size) throw new InvalidDraftOutput("优化结果缺少草稿中的引用，原草稿已保留。");
  if ([...nativeBlocks.values()].some(({ written, nodes }) => written !== nodes.length)) {
    throw new InvalidDraftOutput("优化结果修改或遗漏了草稿中的代码块，原草稿已保留。");
  }
  return { ...source.snapshot, content };
}
