import { computed, nextTick, ref, shallowRef } from "vue";
import {
  ActiveStatus,
  type Directory, type EntryRef, type LibraryID, type LibrarySnapshot, type LibraryState,
  type PromptCard, type RelativePath, type Result,
} from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/models";

export type MenuAnchor = HTMLElement | { x: number; y: number };
export type OpenIntent = "navigate" | "locate-active";

export interface LibraryBrowserOptions {
  scanLibrary: (libraryId: LibraryID) => Promise<Result<LibrarySnapshot>>;
  notify: (message: string, error?: boolean) => void;
}

const collator = new Intl.Collator("zh-CN");

export function parentDirectory(path: RelativePath): RelativePath {
  const separator = path.lastIndexOf("/");
  return separator === -1 ? "" : path.slice(0, separator);
}

export function menuAnchor(event: MouseEvent): MenuAnchor {
  return event.clientX || event.clientY
    ? { x: event.clientX, y: event.clientY }
    : event.currentTarget as HTMLElement;
}

function compareEntries(left: Directory, right: Directory): number {
  return collator.compare(left.name, right.name) || collator.compare(left.path, right.path);
}

function groupByDirectory<T extends Directory>(entries: readonly T[]) {
  const groups = new Map<RelativePath, T[]>();
  for (const entry of entries) {
    const parent = parentDirectory(entry.path);
    const group = groups.get(parent) ?? [];
    group.push(entry);
    groups.set(parent, group);
  }
  return groups;
}

export function useLibraryBrowser(options: LibraryBrowserOptions) {
  const libraryId = ref<LibraryID>("");
  const snapshot = shallowRef<LibrarySnapshot>();
  const query = ref("");
  const searchTerm = computed(() => query.value.trim().toLowerCase());
  const expanded = ref(new Set<RelativePath>([""]));
  const loading = ref(false);
  const error = ref("");
  const locatedPath = ref<RelativePath>();

  let refreshRequest = 0;
  let activeRevision = 0;
  let scrollRequest = 0;
  let sidebar: HTMLElement | null = null;
  let treeScrollTop = 0;
  let locateTimer: ReturnType<typeof setTimeout> | undefined;
  let scrollTimer: ReturnType<typeof setTimeout> | undefined;

  const root = computed<Directory>(() => ({
    path: "",
    name: snapshot.value?.library.root.split(/[\\/]/).filter(Boolean).at(-1) || "我的提示词",
  }));
  const hasSnapshot = computed(() => !!snapshot.value);
  const directories = computed(() => [...(snapshot.value?.directories ?? [])].sort(compareEntries));
  const children = computed(() => groupByDirectory(directories.value));
  const prompts = computed(() => [...(snapshot.value?.prompts ?? [])].sort(compareEntries));
  const files = computed(() => groupByDirectory(prompts.value));
  const promptByPath = computed(() => new Map(prompts.value.map((entry) => [entry.path, entry])));
  const pathsByFoldedPath = computed(() => {
    const paths = new Map<string, PromptCard | null>();
    for (const prompt of prompts.value) {
      const key = prompt.path.toLowerCase();
      paths.set(key, paths.has(key) ? null : prompt);
    }
    return paths;
  });
  const results = computed(() => {
    const term = searchTerm.value;
    return term ? prompts.value.filter((card) => card.name.toLowerCase().includes(term)) : [];
  });
  const active = computed(() => snapshot.value?.library.active);
  const activeCard = computed(() => {
    if (active.value?.status === ActiveStatus.ActiveReady) return findPrompt(active.value.path);
  });

  function findPrompt(path: RelativePath): PromptCard | undefined {
    return promptByPath.value.get(path) ?? pathsByFoldedPath.value.get(path.toLowerCase()) ?? undefined;
  }

  function directoryLabel(path: RelativePath): string {
    return [root.value.name, ...path.split("/").filter(Boolean)].join(" / ");
  }

  function entryRef(path: RelativePath): EntryRef {
    return { libraryId: libraryId.value, path };
  }

  function reset(id: LibraryID = "") {
    refreshRequest++;
    scrollRequest++;
    clearTimeout(locateTimer);
    clearTimeout(scrollTimer);
    libraryId.value = id;
    snapshot.value = undefined;
    query.value = "";
    expanded.value = new Set([""]);
    loading.value = false;
    error.value = "";
    locatedPath.value = undefined;
    treeScrollTop = 0;
    if (sidebar) sidebar.scrollTop = 0;
  }

  async function refresh(id: LibraryID): Promise<boolean> {
    if (id !== libraryId.value) reset(id);
    if (!id) return false;
    const request = ++refreshRequest;
    const activeAtStart = activeRevision;
    loading.value = true;
    try {
      const result = await options.scanLibrary(id);
      if (request !== refreshRequest) return false;
      if (result.error) {
        if (result.error.code === "stale_library") return false;
        throw new Error(result.error.message);
      }
      if (!result.value || result.value.library.libraryId !== id) return false;

      const initial = !snapshot.value;
      const committed = activeAtStart !== activeRevision && snapshot.value?.library;
      snapshot.value = committed
        ? { ...result.value, library: { ...result.value.library, active: committed.active } }
        : result.value;
      error.value = "";
      const validPaths = new Set(["", ...directories.value.map((entry) => entry.path)]);
      expanded.value = new Set([...expanded.value].filter((path) => validPaths.has(path)));
      if (initial && activeCard.value) revealDirectory(parentDirectory(activeCard.value.path));
      return request === refreshRequest;
    } catch (cause) {
      if (request !== refreshRequest) return false;
      error.value = cause instanceof Error ? cause.message : "无法读取提示词库，请刷新后重试。";
      options.notify(error.value, true);
      return false;
    } finally {
      if (request === refreshRequest) loading.value = false;
    }
  }

  function applyActiveState(state: LibraryState) {
    if (!snapshot.value || state.libraryId !== libraryId.value) return;
    activeRevision++;
    snapshot.value = {
      ...snapshot.value,
      library: { ...snapshot.value.library, active: state.active },
    };
  }

  async function setScrollTop(top: number) {
    const request = ++scrollRequest;
    clearTimeout(scrollTimer);
    await nextTick();
    if (request === scrollRequest && sidebar) sidebar.scrollTop = top;
  }

  function setQuery(next: string) {
    if (next === query.value) return;
    const previous = searchTerm.value;
    const nextTerm = next.trim().toLowerCase();
    if (!previous && nextTerm) treeScrollTop = sidebar?.scrollTop ?? 0;
    query.value = next;
    if (nextTerm !== previous) void setScrollTop(nextTerm ? 0 : treeScrollTop);
  }

  function toggleDirectory(path: RelativePath) {
    scrollRequest++;
    clearTimeout(scrollTimer);
    if (!expanded.value.delete(path)) expanded.value.add(path);
  }

  function revealDirectory(path: RelativePath): boolean {
    let directory: RelativePath | null = path;
    let changed = false;
    while (directory !== null) {
      if (!expanded.value.has(directory)) {
        expanded.value.add(directory);
        changed = true;
      }
      directory = directory ? parentDirectory(directory) : null;
    }
    return changed;
  }

  async function scrollToFile(path: RelativePath, opening: boolean) {
    const request = ++scrollRequest;
    clearTimeout(scrollTimer);
    await nextTick();
    const scroll = () => {
      if (request !== scrollRequest || !sidebar) return;
      const target = sidebar.querySelector(`[data-prompt="${CSS.escape(path)}"]`);
      target?.scrollIntoView({ block: "nearest", inline: "nearest" });
    };
    scroll();
    if (opening && sidebar && !window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
      // Grid branches take 200 ms to reach their final height.
      scrollTimer = setTimeout(scroll, 220);
    }
  }

  async function reveal(path: RelativePath, { clearSearch = false } = {}): Promise<boolean> {
    const file = findPrompt(path);
    if (clearSearch) query.value = "";
    else if (searchTerm.value) return !!file;
    // A newly created file can be selected before the next scan lists it.
    const canonical = file?.path ?? path;
    const opened = revealDirectory(parentDirectory(canonical));
    await scrollToFile(canonical, opened);
    return !!file;
  }

  async function locate(path: RelativePath): Promise<boolean> {
    const file = findPrompt(path);
    if (!file) return false;
    const id = libraryId.value;
    query.value = "";
    clearTimeout(locateTimer);
    locatedPath.value = undefined;
    await reveal(file.path);
    if (id !== libraryId.value || searchTerm.value || findPrompt(file.path)?.path !== file.path) return false;
    locatedPath.value = file.path;
    locateTimer = setTimeout(() => { locatedPath.value = undefined; }, 720);
    return true;
  }

  function attachSidebar(element: HTMLElement | null) {
    sidebar = element;
    if (element) return;
    clearTimeout(scrollTimer);
    clearTimeout(locateTimer);
  }

  return {
    active, activeCard, applyActiveState, attachSidebar, children, directories, directoryLabel, entryRef, error, expanded,
    files, findPrompt, hasSnapshot, libraryId, loading, locatedPath, locate, query, refresh,
    reset, results, reveal, revealDirectory, root, searchTerm, setQuery, toggleDirectory,
  };
}

export type LibraryBrowser = ReturnType<typeof useLibraryBrowser>;