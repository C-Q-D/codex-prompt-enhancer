export interface DraftNodeJSON {
  type: string;
  attrs?: Record<string, unknown>;
  marks?: { type: string; attrs?: Record<string, unknown> }[];
  text?: string;
  content?: DraftNodeJSON[];
}

export interface DraftEditorNode {
  content: { size: number };
  toJSON(): DraftNodeJSON;
  eq(other: DraftEditorNode): boolean;
  check(): void;
}

export interface DraftEditorTransaction {
  doc: DraftEditorNode;
  replaceWith(from: number, to: number, content: DraftEditorNode["content"]): DraftEditorTransaction;
  setMeta(key: string, value: unknown): DraftEditorTransaction;
}

export interface DraftEditorState {
  doc: DraftEditorNode;
  schema: { nodeFromJSON(json: DraftNodeJSON): DraftEditorNode };
  tr: DraftEditorTransaction;
}

export interface DraftEditorView {
  dom: HTMLElement;
  state: DraftEditorState;
  isDestroyed?: boolean;
  composing?: boolean;
  dispatch(transaction: DraftEditorTransaction): void;
  updateState(state: DraftEditorState): void;
}

export interface DraftReference {
  marker: string;
  kind: "file" | "skill";
  path: string;
  node: DraftNodeJSON;
}

export interface DraftCodeBlock {
  markdown: string;
  node: DraftNodeJSON;
}

export interface DraftSnapshot {
  body: string;
  snapshot: DraftNodeJSON;
  references: DraftReference[];
  codeBlocks: DraftCodeBlock[];
  hasText: boolean;
  markerPrefix: string;
  attachmentStamp: string;
}
