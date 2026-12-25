const PROTOCOL_VERSION = 1;
const MAX_MESSAGE_BYTES = 8 * 1024 * 1024;
const IDENTIFIER = /^[A-Za-z0-9._:-]{1,128}$/u;

export interface PageIdentity {
  windowId: string;
  pageId: string;
}

export interface SessionIdentity {
  kind: "thread" | "new";
  id: string;
}

export interface Reference {
  marker: string;
  kind: "file" | "skill";
  path: string;
}

export interface Snapshot {
  doc: { type: string };
  attachmentStamp: string;
}

interface DraftScope {
  session: SessionIdentity;
  draftVersion: number;
}

interface RequestScope extends DraftScope {
  requestId: string;
}

export interface ProgressSnapshot {
  sequence: number;
  phase: "running" | "waiting" | "completed" | "failed";
  durationsUs: number[];
}

export type PageMessage =
  | { type: "page.ready" }
  | { type: "management.open" }
  | ({ type: "session.changed" } & (DraftScope | { session?: never; draftVersion?: never }))
  | ({ type: "draft.changed" } & DraftScope)
  | ({
      type: "optimization.start";
      readUs?: number;
      body: string;
      snapshot: Snapshot;
      references?: ReadonlyArray<Reference>;
      codeBlocks?: ReadonlyArray<string>;
    } & RequestScope)
  | ({ type: "optimization.cancel" | "restore.request" } & RequestScope)
  | ({
      type: "draft.writeAck";
    } & RequestScope & (
      | { operation: "apply"; status: "applied"; writtenVersion: number; writeUs?: number; snapshot: Snapshot }
      | { operation: "restore"; status: "applied"; writtenVersion: number }
      | { operation: "apply" | "restore"; status: "deferred" | "stale" | "failed"; writeUs?: number }
    ));

export type HostMessage =
  | ({ type: "optimization.progress"; progress: ProgressSnapshot } & RequestScope)
  | ({
      type: "optimization.state";
      progress?: ProgressSnapshot;
    } & RequestScope & (
      | { status: "running"; snapshot?: Snapshot }
      | { status: "restorable"; expectedSnapshot?: Snapshot; message?: string }
      | { status: "idle" }
      | { status: "failed"; message: string }
    ))
  | ({
      type: "draft.apply";
      body: string;
      snapshot: Snapshot;
      references?: Reference[];
    } & RequestScope)
  | ({
      type: "draft.restore";
      snapshot: Snapshot;
      expectedSnapshot: Snapshot;
    } & RequestScope);

export interface Bridge {
  readonly identity: Readonly<PageIdentity>;
  send(message: PageMessage): void;
  receive(raw: unknown): boolean;
  subscribe(listener: (message: HostMessage) => void): () => void;
}

export function createID(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("");
}

export function createBridge(identity: PageIdentity, sendRaw: (raw: string) => void): Bridge {
  const { windowId, pageId } = identity;
  if (!isIdentifier(windowId) || !isIdentifier(pageId)) {
    throw new Error("Invalid bridge page identity");
  }

  const listeners = new Set<(message: HostMessage) => void>();
  const encoder = new TextEncoder();

  return {
    identity: Object.freeze({ windowId, pageId }),
    send(message) {
      const envelope = { ...message, version: PROTOCOL_VERSION, windowId, pageId };
      let raw = JSON.stringify(envelope);
      if (encoder.encode(raw).length <= MAX_MESSAGE_BYTES) {
        sendRaw(raw);
        return;
      }
      // A draft at the size limit must still work without optional telemetry.
      if ("readUs" in envelope) delete envelope.readUs;
      else if ("writeUs" in envelope) delete envelope.writeUs;
      else throw new Error("Bridge message is too large");
      raw = JSON.stringify(envelope);
      if (encoder.encode(raw).length > MAX_MESSAGE_BYTES) {
        throw new Error("Bridge message is too large");
      }
      sendRaw(raw);
    },
    receive(raw) {
      if (!isRecord(raw) ||
          raw.version !== PROTOCOL_VERSION ||
          raw.windowId !== windowId ||
          raw.pageId !== pageId) {
        return false;
      }
      const { version: _version, windowId: _windowId, pageId: _pageId, ...message } = raw;
      if (!isHostMessage(message) || listeners.size === 0) {
        return false;
      }
      for (const listener of [...listeners]) {
        listener(message);
      }
      return true;
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
}

function isProgress(value: unknown, kind: SessionIdentity["kind"], status: unknown): boolean {
  if (!isRecord(value) || !hasFields(value, ["sequence", "phase", "durationsUs"])) return false;
  const { sequence, phase, durationsUs } = value;
  const count = kind === "new" ? 12 : 10;
  if (typeof sequence !== "number" || !Number.isSafeInteger(sequence) || sequence < 1 ||
      !Array.isArray(durationsUs) || durationsUs.length === 0 || durationsUs.length > count ||
      !durationsUs.every(us => Number.isSafeInteger(us) && us >= 0)) return false;
  if (status === "running") return phase === "running" || (phase === "waiting" && durationsUs.length === count);
  if (status === "restorable") return phase === "completed" && durationsUs.length === count;
  return status === "failed" && phase === "failed";
}

function isHostMessage(message: Record<string, unknown>): message is Record<string, unknown> & HostMessage {
  if (!isSession(message.session) ||
      typeof message.draftVersion !== "number" ||
      !Number.isSafeInteger(message.draftVersion) ||
      message.draftVersion < 0 ||
      !isIdentifier(message.requestId)) {
    return false;
  }
  const scope = ["type", "session", "draftVersion", "requestId"];

  switch (message.type) {
    case "optimization.progress":
      return hasFields(message, [...scope, "progress"]) && isProgress(message.progress, message.session.kind, "running");
    case "optimization.state": {
      if (Object.hasOwn(message, "progress") && !isProgress(message.progress, message.session.kind, message.status)) return false;
      const state = Object.hasOwn(message, "progress") ? [...scope, "status", "progress"] : [...scope, "status"];
      switch (message.status) {
        case "running":
          return hasFields(message, state, ["snapshot"]) &&
            (!Object.hasOwn(message, "snapshot") || isSnapshot(message.snapshot));
        case "restorable":
          return hasFields(message, state, ["expectedSnapshot", "message"]) &&
            (!Object.hasOwn(message, "expectedSnapshot") || isSnapshot(message.expectedSnapshot)) &&
            (!Object.hasOwn(message, "message") || isFeedbackMessage(message.message));
        case "idle":
          return hasFields(message, state);
        case "failed":
          return hasFields(message, [...state, "message"]) && isFeedbackMessage(message.message);
        default:
          return false;
      }
    }
    case "draft.apply":
      return hasFields(message, [...scope, "body", "snapshot"], ["references"]) &&
        isNonBlankString(message.body) && isSnapshot(message.snapshot) &&
        (!Object.hasOwn(message, "references") || areReferences(message.references));
    case "draft.restore":
      return hasFields(message, [...scope, "snapshot", "expectedSnapshot"]) &&
        isSnapshot(message.snapshot) && isSnapshot(message.expectedSnapshot);
    default:
      return false;
  }
}

function isIdentifier(value: unknown): value is string {
  return typeof value === "string" && IDENTIFIER.test(value);
}

function isNonBlankString(value: unknown): value is string {
  return typeof value === "string" && value.trim().length > 0;
}

function isFeedbackMessage(value: unknown): value is string {
  return isNonBlankString(value) && [...value].length <= 1024;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function hasFields(value: Record<string, unknown>, required: string[], optional: string[] = []): boolean {
  return required.every((name) => Object.hasOwn(value, name)) &&
    Object.keys(value).every((name) => required.includes(name) || optional.includes(name));
}

function isSession(value: unknown): value is SessionIdentity {
  return isRecord(value) && hasFields(value, ["kind", "id"]) &&
    (value.kind === "thread" || value.kind === "new") &&
    isIdentifier(value.id) && !value.id.includes(":");
}

function isSnapshot(value: unknown): value is Snapshot {
  return isRecord(value) && hasFields(value, ["doc", "attachmentStamp"]) &&
    isRecord(value.doc) && Object.hasOwn(value.doc, "type") && value.doc.type === "doc" &&
    typeof value.attachmentStamp === "string";
}

function areReferences(value: unknown): value is Reference[] {
  if (!Array.isArray(value)) {
    return false;
  }
  const markers = new Set<string>();
  for (const reference of value) {
    if (!isRecord(reference) || !hasFields(reference, ["marker", "kind", "path"]) ||
        !isNonBlankString(reference.marker) || !isNonBlankString(reference.path) ||
        (reference.kind !== "file" && reference.kind !== "skill") ||
        markers.has(reference.marker)) {
      return false;
    }
    markers.add(reference.marker);
  }
  return true;
}
