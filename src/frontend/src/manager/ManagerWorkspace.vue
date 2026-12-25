<script setup lang="ts">
import { computed, defineAsyncComponent, onUnmounted, ref, shallowRef } from "vue";
import {
  ActiveStatus, RefreshReason, Service,
  type EntryRef, type LibraryState, type RefreshNotice,
} from "../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager";
import BrowserActiveMark from "./browser/BrowserActiveMark.vue";
import BrowserSidebar from "./browser/BrowserSidebar.vue";
import { useLibraryBrowser, type MenuAnchor } from "./browser/useLibraryBrowser";
import PromptEditorDialogs from "./editor/PromptEditorDialogs.vue";
import PromptEditorToolbar from "./editor/PromptEditorToolbar.vue";
import { usePromptEditor } from "./editor/usePromptEditor";
import FirstUse from "./library/FirstUse.vue";
import { useActivePrompt } from "./active/useActivePrompt";
import type { CheckCanLeave } from "./leave";
import LibraryStorageDialog from "./migration/LibraryStorageDialog.vue";
import OrganizeDialog from "./organize/OrganizeDialog.vue";
import type { OrganizeAction } from "./organize/organize";
import RecycleDialog from "./recycle/RecycleDialog.vue";
import { useRecycleEntry } from "./recycle/useRecycleEntry";
import { useLibrarySync } from "./sync/useLibrarySync";
import ManagerDialog from "./ui/ManagerDialog.vue";
import ManagerIcon from "./ui/ManagerIcon.vue";
import ManagerMenu from "./ui/ManagerMenu.vue";
import ManagerShell from "./ui/ManagerShell.vue";
import { notify } from "./ui/notify";
import { useManagerWindow } from "./useManagerWindow";
import "./ui/manager.css";

const PromptEditorBody = defineAsyncComponent(() => import("./editor/PromptEditorBody.vue"));
const browser = useLibraryBrowser({ scanLibrary: Service.ScanLibrary, notify });
const editor = usePromptEditor({ notify, onCreated: (file) => { void revealCreated(file); } });
const sync = useLibrarySync({ browser, editor });

type OpenIntent = "navigate" | "locate-active";

const firstUse = ref<InstanceType<typeof FirstUse>>();
const library = shallowRef<LibraryState | null>();
const error = ref("");
const loading = ref(true);
const storage = ref<InstanceType<typeof LibraryStorageDialog>>();
const organize = ref<InstanceType<typeof OrganizeDialog>>();
const organizeAction = shallowRef<OrganizeAction>();
const menu = shallowRef<{ anchor: MenuAnchor; kind: "directory" | "prompt"; entry: EntryRef }>();
const openedFile = computed(() => editor.document.value?.file ?? null);
const editorDirectory = computed(() => {
  const path = openedFile.value?.path ?? "";
  const separator = path.lastIndexOf("/");
  return browser.directoryLabel(separator < 0 ? "" : path.slice(0, separator));
});
const noDocumentTitle = computed(() =>
  (browser.active.value ?? library.value?.active)?.status === ActiveStatus.ActiveMissing
    ? "当前元提示词已失效" : "尚未打开元提示词",
);

let refreshRequest = 0;
let checkingRefreshLeave = false;
let initialOpenFor = "";
let latestTreeScan: Promise<boolean> | undefined;

const activePrompt = useActivePrompt({
  browser,
  setActivePrompt: Service.SetActivePrompt,
  onChanged: (state) => {
    if (state.libraryId === library.value?.libraryId) library.value = state;
  },
  notify,
});

const recycle = useRecycleEntry({
  libraryId: () => library.value?.libraryId ?? "",
  activePath: () => browser.active.value?.path,
  editedFile: () => openedFile.value,
  checkCanRecycle: () => editor.checkCanLeave("mutate-entry"),
  recycleEntry: Service.RecycleEntry,
  afterRecycle,
  notify,
});

const checkCanLeave: CheckCanLeave = async (reason) => {
  if (recycle.busy.value || recycle.pending.value || organize.value?.pending || storage.value?.busy) {
    notify("请先完成当前操作。");
    return false;
  }
  return editor.checkCanLeave(reason);
};

function sameFile(left: EntryRef | null, right: EntryRef) {
  return left?.libraryId === right.libraryId && left.path === right.path;
}

async function openDocument(entry: EntryRef, intent: OpenIntent) {
  if (entry.libraryId !== library.value?.libraryId) return false;
  if (!await editor.open(entry, intent)) return false;
  return sameFile(openedFile.value, entry) && entry.libraryId === library.value?.libraryId;
}

async function openPrompt(entry: EntryRef, intent: OpenIntent) {
  if (intent === "locate-active") {
    await activePrompt.locate(entry, openDocument);
    return;
  }
  const openingSearchResult = !!browser.searchTerm.value;
  if (await openDocument(entry, intent) && !openingSearchResult) await browser.reveal(entry.path);
}

async function createPrompt(entry: EntryRef) {
  if (entry.libraryId !== library.value?.libraryId) return;
  await editor.beginCreate(entry, browser.directoryLabel(entry.path));
}

async function revealCreated(file: EntryRef) {
  if (file.libraryId !== library.value?.libraryId) return;
  await refreshAfterChange(file.libraryId);
  if (sameFile(openedFile.value, file) && file.libraryId === library.value?.libraryId) {
    browser.reveal(file.path, { clearSearch: true });
  }
}

async function openInitialActive(id: string) {
  if (initialOpenFor === id || editor.document.value) return;
  initialOpenFor = id;
  const active = browser.activeCard.value;
  if (active) await openPrompt(browser.entryRef(active.path), "navigate");
}

async function scanCurrent(id: string, request: number, refreshDocument: boolean) {
  if (!await refreshTree(id, refreshDocument) ||
      request !== refreshRequest || id !== library.value?.libraryId) return;
  await openInitialActive(id);
}

function replaceLibrary(state: LibraryState | null) {
  if (state?.libraryId !== library.value?.libraryId) {
    sync.invalidate();
    latestTreeScan = undefined;
    editor.dismiss();
    browser.reset(state?.libraryId ?? "");
    initialOpenFor = "";
    menu.value = undefined;
    organizeAction.value = undefined;
  }
  library.value = state;
  error.value = "";
}

async function refresh(notice?: RefreshNotice) {
  // A focus notification must not supersede an outstanding leave decision.
  if (checkingRefreshLeave) return;
  if (notice?.reason === RefreshReason.RefreshMutation) {
    if (notice.libraryId && notice.libraryId === library.value?.libraryId) {
      await refreshTree(notice.libraryId);
    }
    return;
  }

  if (notice?.reason === RefreshReason.RefreshLibraryChange &&
      (storage.value?.busy || notice.libraryId === library.value?.libraryId)) return;

  const request = ++refreshRequest;
  if (library.value === undefined) loading.value = true;
  try {
    const status = await Service.LibraryStatus();
    if (request !== refreshRequest) return;
    if (status.error) throw new Error(status.error.message);

    if (library.value !== undefined && status.value?.libraryId !== library.value?.libraryId) {
      checkingRefreshLeave = true;
      try {
        if (!await checkCanLeave("change-library") || request !== refreshRequest) return;
      } finally {
        checkingRefreshLeave = false;
      }
    }

    replaceLibrary(status.value);
    if (!status.value) return;
    const refreshDocument = notice === undefined || notice.reason === RefreshReason.RefreshOnFocus;
    await scanCurrent(status.value.libraryId, request, refreshDocument);
  } catch (cause) {
    if (request !== refreshRequest) return;
    const message = cause instanceof Error ? cause.message : "无法读取提示词库，请重试。";
    if (library.value === undefined) error.value = message;
    else notify(message, true);
  } finally {
    if (request === refreshRequest) loading.value = false;
  }
}

async function initialize(state: LibraryState) {
  const request = ++refreshRequest;
  replaceLibrary(state);
  loading.value = false;
  await scanCurrent(state.libraryId, request, false);
}

function manageStorage() {
  if (library.value === null) firstUse.value?.show();
  else if (library.value) storage.value?.open();
}

function showMenu(kind: "directory" | "prompt", entry: EntryRef, anchor: MenuAnchor) {
  menu.value = { kind, entry, anchor };
}

const menuItems = computed(() => {
  const target = menu.value;
  if (!target) return [];
  const { entry } = target;
  const directory = target.kind === "directory";
  const kind = directory ? "directory" : "file";
  const reason = recycle.protection(entry, kind);
  const items = directory ? [
    { label: "新建元提示词", icon: "document" as const, action: () => { void createPrompt(entry); } },
    { label: "新建子文件夹", icon: "folderPlus" as const, action: () => createDirectory(entry) },
  ] : [activePrompt.menuItem(entry)];
  if (directory && !entry.path) return items;

  return [
    ...items,
    { label: "重命名", icon: "rename" as const, separator: true,
      action: () => { organizeAction.value = { kind: "rename", entry, directory }; } },
    { label: "移动", icon: "move" as const,
      action: () => { organizeAction.value = { kind: "move", entry, directory }; } },
    {
      label: "删除", icon: "delete" as const, disabled: !!reason, danger: true, title: reason || undefined,
      action: () => { void recycle.request(entry, kind, entryName(entry, directory)); },
    },
  ];
});

function entryName(entry: EntryRef, directory: boolean) {
  if (!directory) return browser.findPrompt(entry.path)?.name ??
    (entry.path.split("/").at(-1) ?? "").replace(/\.md$/i, "");
  return entry.path.split("/").at(-1) || browser.directoryLabel("");
}

function createDirectory(entry: EntryRef) {
  organizeAction.value = { kind: "create-directory", entry, directory: true };
}

function refreshTree(id: string, refreshDocument = false): Promise<boolean> {
  if (id !== library.value?.libraryId) return Promise.resolve(false);
  const request = sync.refresh(id, { refreshDocument });
  latestTreeScan = request;
  return request;
}

async function refreshAfterChange(id: string) {
  let request = refreshTree(id);
  while (id === library.value?.libraryId) {
    if (await request) return id === library.value?.libraryId;
    const newer = latestTreeScan;
    if (!newer || newer === request) return false;
    request = newer;
  }
  return false;
}

async function directoryCreated(entry: EntryRef) {
  if (await refreshAfterChange(entry.libraryId)) browser.revealDirectory(entry.path);
}

async function entryMoved(before: EntryRef, after: EntryRef) {
  if (before.libraryId !== library.value?.libraryId) return;
  const directory = organizeAction.value?.directory;
  const followedEdit = editor.relocateEntry(before, after);
  if (!await refreshAfterChange(after.libraryId)) return;
  if (followedEdit && openedFile.value?.libraryId === after.libraryId) {
    await browser.reveal(openedFile.value.path);
  } else if (directory) {
    browser.revealDirectory(after.path);
  } else {
    await browser.reveal(after.path);
  }
}

async function afterRecycle(entry: EntryRef, affectedEditor: boolean) {
  if (entry.libraryId !== library.value?.libraryId) return;
  if (affectedEditor) editor.dismiss();
  if (!await refreshAfterChange(entry.libraryId)) return;
  if (affectedEditor && !openedFile.value && browser.activeCard.value) {
    await openPrompt(browser.entryRef(browser.activeCard.value.path), "navigate");
  }
}

useManagerWindow(checkCanLeave, (notice) => { void refresh(notice); });
onUnmounted(() => {
  refreshRequest++;
  sync.invalidate();
  browser.reset();
});
</script>

<template>
  <ManagerShell @storage="manageStorage">
    <template v-if="library" #sidebar>
      <BrowserSidebar
        :browser="browser" :selected="openedFile"
        @open-prompt="openPrompt" @create-prompt="createPrompt"
        @create-directory="createDirectory"
        @directory-menu="(entry, anchor) => showMenu('directory', entry, anchor)"
        @prompt-menu="(entry, anchor) => showMenu('prompt', entry, anchor)"
        @locate-missing="activePrompt.showMissing()"
        @retry="refresh()"
      />
    </template>

    <template #header>
      <PromptEditorToolbar v-if="openedFile" :editor="editor" :directory-label="editorDirectory" />
      <b v-else>元提示词管理</b>
    </template>

    <PromptEditorBody v-if="library && openedFile" :editor="editor" />
    <div v-else-if="library" class="workspace-status">
      <h3>{{ noDocumentTitle }}</h3>
    </div>
    <FirstUse v-else-if="library === null" ref="firstUse" @initialized="initialize" @notify="notify" />
    <div v-else-if="loading" class="workspace-status" role="status">正在读取提示词库…</div>
    <div v-else class="workspace-status">
      <h3 role="alert">{{ error }}</h3>
      <button type="button" class="primary" @click="refresh()">重试</button>
    </div>

    <PromptEditorDialogs :editor="editor" :dialog="ManagerDialog" />
    <ManagerMenu :anchor="menu?.anchor ?? null" :items="menuItems" @close="menu = undefined">
      <template #icon="{ item }">
        <BrowserActiveMark v-if="item.inUse" />
        <ManagerIcon v-else-if="item.icon" :name="item.icon" />
      </template>
    </ManagerMenu>
    <OrganizeDialog ref="organize" :action="organizeAction" :directories="browser.directories.value"
      :directory-label="browser.directoryLabel" :notify="notify"
      :create-directory="Service.CreateDirectory" :move-entry="Service.MoveEntry"
      @close="organizeAction = undefined" @created="directoryCreated" @moved="entryMoved" @recheck="refreshTree" />
    <RecycleDialog :target="recycle.pending.value" :busy="recycle.busy.value" :error="recycle.error.value"
      @cancel="recycle.cancel" @confirm="recycle.confirm" />
    <LibraryStorageDialog v-if="library" ref="storage"
      :root="library.root" :library-id="library.libraryId"
      :check-can-leave="editor.checkCanLeave" :choose-library="Service.ChooseLibrary"
      @changed="initialize" />
  </ManagerShell>
</template>

<style scoped>
.workspace-status { margin: 18vh auto; text-align: center; }
.workspace-status button { margin: 18px auto; }
</style>
