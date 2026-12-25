// The image preview is inside its Codex composer. Read only the IDs from
// the committed owner's imageAttachments prop, never the source or path fields.
interface ImageFiber {
  stateNode?: unknown;
  memoizedProps?: { imageAttachments?: unknown };
  return?: ImageFiber | null;
  child?: ImageFiber | null;
  sibling?: ImageFiber | null;
  alternate?: ImageFiber | null;
}

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function containsChild(parent: ImageFiber, target: ImageFiber): boolean {
  let child = parent.child;
  for (let index = 0; child && index < 512; index += 1) {
    if (child === target) return true;
    child = child.sibling;
  }
  return false;
}

function committedPath(fiber: ImageFiber): ImageFiber[] | undefined {
  const seen = new Set<ImageFiber>();
  const path: ImageFiber[] = [];
  function walk(node: ImageFiber): boolean {
    // Codex nests the composer beneath more than 400 provider/owner fibers.
    if (seen.size >= 2048 || seen.has(node)) return false;
    seen.add(node);
    path.push(node);
    const parent = node.return;
    if (parent) {
      // A fiber reused during a React bailout can still point to the old
      // parent. Verify membership in the committed parent's child list.
      for (const candidate of [parent, parent.alternate]) {
        if (candidate && containsChild(candidate, node) && walk(candidate)) return true;
      }
    } else {
      const tree = node.stateNode as { current?: ImageFiber } | null | undefined;
      if (tree?.current === node) return true;
    }
    path.pop();
    return false;
  }
  return walk(fiber) ? path : undefined;
}

function catalog(path: ImageFiber[], root: Element, length: number): string[] | undefined {
  const boundary = path.findIndex(fiber => fiber.stateNode === root);
  if (boundary < 0) return undefined;
  let agreedIds: string[] | undefined;
  for (const fiber of path.slice(0, boundary)) {
    const value = fiber.memoizedProps?.imageAttachments;
    if (value === undefined) continue;
    if (!Array.isArray(value) || value.length !== length) return undefined;

    const ids: string[] = [];
    for (const entry of value) {
      if (!entry || typeof entry !== "object") return undefined;
      const id = Object.getOwnPropertyDescriptor(entry, "id")?.value;
      if (typeof id !== "string" || !uuid.test(id)) return undefined;
      ids.push(id.toLowerCase());
    }
    if (new Set(ids).size !== ids.length || agreedIds?.some((id, index) => id !== ids[index])) {
      return undefined;
    }
    agreedIds = ids;
  }
  return agreedIds;
}

export function nativeImageIds(root: Element, images: Element[]): string[] | undefined {
  let common: string[] | undefined;
  for (const image of images) {
    const key = Object.getOwnPropertyNames(image).find(name => name.startsWith("__reactFiber$"));
    if (!key) return undefined;
    const fiber = (image as unknown as Record<string, ImageFiber>)[key];
    const branches = [fiber, fiber?.alternate];
    let matched = false;
    for (const branch of branches) {
      if (branch?.stateNode !== image) continue;
      const path = committedPath(branch);
      if (!path) continue;
      const ids = catalog(path, root, images.length);
      if (!ids || common?.some((id, index) => id !== ids[index])) return undefined;
      common = ids;
      matched = true;
    }
    if (!matched) return undefined;
  }
  return common;
}
