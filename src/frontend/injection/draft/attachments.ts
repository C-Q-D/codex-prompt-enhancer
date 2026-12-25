import { nativeImageIds } from "./imageAttachments";

// Native attachment identifiers survive preview remounts and are metadata.
// Anonymous previews retain only a renderer-local identity. In particular,
// reading an image URL could read the attachment itself when it is a data URL.
const attachmentSelector = "img,[data-attachment-id],[data-testid*='attachment-preview'],[data-testid*='attachment-chip']";
export const attachmentAttributes = ["src", "srcset", "data-attachment-id", "data-testid", "title", "aria-label"];

interface Preview {
  id: number;
  revision: number;
}

const previews = new WeakMap<Element, Preview>();
let nextPreviewId = 0;
let rendererId: string | undefined;

function preview(element: Element): Preview {
  let existing = previews.get(element);
  if (!existing) {
    existing = { id: ++nextPreviewId, revision: 0 };
    previews.set(element, existing);
  }
  return existing;
}

function nativeId(element: Element): string | undefined {
  const id = element.getAttribute("data-attachment-id");
  if (!id || id.length > 512 || /^data:/i.test(id) || !id.trim()) return undefined;
  return id;
}

export function attachmentStamp(root: Element, editor: HTMLElement, mutations: MutationRecord[]): string {
  const elements = Array.from(root.querySelectorAll(attachmentSelector)).filter(element =>
    !editor.contains(element)
    && !element.contains(editor)
    && element.closest("[data-codex-composer-root]") === root
  );
  if (elements.length === 0) return "";

  const identified = new Map<Element, string>();
  for (const element of elements) {
    const id = nativeId(element);
    if (id) identified.set(element, id);
  }
  const stableElements = [...identified.keys()];
  const images = elements.filter(element => element.tagName === "IMG"
    && !stableElements.some(stable => stable.contains(element) || element.contains(stable)));
  const imageIds = nativeImageIds(root, images);
  const tokens: [string, string][] = [];
  let imageIndex = 0;
  for (const element of elements) {
    const id = identified.get(element);
    if (id) {
      // The image and its enclosing chip can both represent the same attachment.
      if (!stableElements.some(parent => parent !== element && parent.contains(element) && identified.get(parent) === id)) {
        tokens.push(["id", id]);
      }
      continue;
    }
    if (stableElements.some(stable => stable.contains(element) || element.contains(stable))) continue;

    if (imageIds && element === images[imageIndex]) {
      tokens.push(["image", imageIds[imageIndex]]);
      imageIndex += 1;
      continue;
    }

    const local = preview(element);
    for (const mutation of mutations) {
      if (element.contains(mutation.target)) local.revision += 1;
    }
    rendererId ??= Array.from(crypto.getRandomValues(new Uint32Array(4)), word => word.toString(16)).join("-");
    tokens.push(["preview", rendererId + ":" + local.id + "." + local.revision]);
  }
  return JSON.stringify(tokens);
}
