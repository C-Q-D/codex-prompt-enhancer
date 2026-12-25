<script setup lang="ts">
import { computed, nextTick, ref, shallowRef } from "vue";
import { Events } from "@wailsio/runtime";
import { Service, type LibrarySnapshot, type PromptDocument } from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager";
import { useManagerWindow } from "../useManagerWindow";
import type { CheckCanLeave } from "../leave";
import ManagerDialog from "../ui/ManagerDialog.vue";
import ManagerIcon from "../ui/ManagerIcon.vue";
import ManagerMenu from "../ui/ManagerMenu.vue";
import ManagerShell from "../ui/ManagerShell.vue";
import ManagerStorageDialog from "../ui/ManagerStorageDialog.vue";
import { notify } from "../ui/notify";
import "../ui/manager.css";
import ExampleFolder, { type ExampleNode } from "./ExampleFolder.vue";

const snapshot = shallowRef<LibrarySnapshot>();
const documentFile = shallowRef<PromptDocument>();
const draft = ref("");
const savedDraft = ref("");
const error = ref("");
const loading = ref(true);
const folded = ref(new Set<string>());
const query = ref("");
const search = ref<HTMLInputElement>();
const menu = shallowRef<{ target: ExampleNode; point: { x: number; y: number } }>();
const storageOpen = ref(false);
const leaveOpen = ref(false);
let resolveLeave: ((allow: boolean) => void) | undefined;

const verify = new URLSearchParams(location.search).has("verify-manager");
let verifyDirty = false;
let verifiedCancel = false;
const parent = (path: string) => path.slice(0, Math.max(0, path.lastIndexOf("/")));
const folderName = (path: string) => path.split("/").at(-1) || "我的提示词";
const formatPath = (path: string) => ["我的提示词", ...path.split("/").filter(Boolean)].join(" / ");
const selectedPath = computed(() => documentFile.value?.file.path ?? "");
const activePath = computed(() => snapshot.value?.library.active.path ?? "");
const title = computed(() => folderName(selectedPath.value).replace(/\.md$/i, ""));
const currentName = computed(() => folderName(activePath.value).replace(/\.md$/i, ""));
const dirty = computed(() => draft.value !== savedDraft.value);
const nodes = computed(() => {
  const root: ExampleNode = { path: "", name: "我的提示词", kind: "directory", children: [] };
  const folders: ExampleNode[] = (snapshot.value?.directories ?? []).map(({ name, path }) => ({
    name, path, kind: "directory", children: [],
  }));
  const prompts: ExampleNode[] = (snapshot.value?.prompts ?? []).map(({ name, path }) => ({
    name, path, kind: "prompt", children: [],
  }));
  const index = new Map(folders.map((node) => [node.path, node]));
  for (const node of [...folders, ...prompts]) {
    (index.get(parent(node.path)) ?? root).children.push(node);
  }
  return { root, prompts };
});

const results = computed(() => nodes.value.prompts.filter(({ name }) => name.includes(query.value.trim())));
const menuItems = computed(() => {
  const node = menu.value?.target;
  if (!node) return [];
  const unavailable = () => {};
  const inUse = node.kind === "prompt" && node.path === activePath.value;
  return [
    ...(node.kind === "prompt" ? [{
      label: inUse ? "使用中" : "设为当前", icon: "activate" as const, disabled: true, inUse, action: unavailable,
    }] : []),
    { label: "重命名", icon: "rename" as const, separator: node.kind === "prompt", disabled: true, action: unavailable },
    { label: "移动", icon: "move" as const, disabled: true, action: unavailable },
    { label: "删除", icon: "delete" as const, danger: true, disabled: true, action: unavailable },
  ];
});

async function load() {
  loading.value = true;
  error.value = "";
  try {
    const state = await Service.LibraryStatus();
    if (state.error || !state.value) throw new Error(state.error?.message ?? "没有可用的示例提示词库。");
    const scanned = await Service.ScanLibrary(state.value.libraryId);
    if (scanned.error || !scanned.value) throw new Error(scanned.error?.message ?? "示例提示词库未返回文件。");
    snapshot.value = scanned.value;
    if (activePath.value && !documentFile.value) await openPrompt(activePath.value);
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : "无法读取提示词库。";
  } finally {
    loading.value = false;
  }
}

function saveDraft() {
  savedDraft.value = draft.value;
}

function chooseLeave(allow: boolean, save = false) {
  if (save) saveDraft();
  else if (allow) draft.value = savedDraft.value;
  const resolve = resolveLeave;
  resolveLeave = undefined;
  leaveOpen.value = false;
  resolve?.(allow);
}

const checkCanLeave: CheckCanLeave = async (reason) => {
  if (!dirty.value) return true;
  if (resolveLeave) return false;
  leaveOpen.value = true;
  const decision = new Promise<boolean>((resolve) => { resolveLeave = resolve; });
  if (verifyDirty && reason === "close-window") {
    if (verifiedCancel) {
      chooseLeave(true);
      return decision;
    }
    await nextTick();
    const original = draft.value;
    const sheet = document.querySelector<HTMLDialogElement>("dialog[open]");
    const cancel = sheet?.querySelector<HTMLButtonElement>("[data-leave-cancel]");
    if (sheet?.getAttribute("aria-label") !== "保存修改？" || !cancel) {
      void Events.Emit("manager-test:failure", "The close prompt did not open");
      chooseLeave(false);
    } else {
      verifiedCancel = true;
      cancel.click();
      if (draft.value !== original || !dirty.value) void Events.Emit("manager-test:failure", "Cancel lost the draft");
    }
  }
  return decision;
};

async function openPrompt(path: string, locate = false) {
  if (!snapshot.value) return;
  if (documentFile.value?.file.path !== path) {
    if (!await checkCanLeave(locate ? "locate-active" : "navigate")) return;
    try {
      const result = await Service.ReadPrompt({ libraryId: snapshot.value.library.libraryId, path });
      if (result.error || !result.value) throw new Error(result.error?.message ?? "示例文件未返回正文。");
      documentFile.value = result.value;
      savedDraft.value = draft.value = result.value.markdown;
    } catch (cause) {
      notify(cause instanceof Error ? cause.message : "无法读取示例文件。", true);
      return;
    }
  }
  for (let folder = parent(path); folder; folder = parent(folder)) folded.value.delete(folder);
  folded.value.delete("");
  if (locate) query.value = "";
}

function toggleFolder(path: string) {
  if (!folded.value.delete(path)) folded.value.add(path);
}

function clearSearch() {
  query.value = "";
  search.value?.focus();
}

async function checkExample() {
  verifyDirty = !!error.value;
  if (verifyDirty) {
    if (!document.querySelector('[role="alert"]')?.textContent?.includes("暂时无法读取示例提示词库")) {
      throw new Error("The binding failure was not displayed");
    }
    await load();
    await nextTick();
  }
  if (!snapshot.value || document.querySelectorAll("[data-example-prompt]").length !== nodes.value.prompts.length ||
      !document.querySelector(".manager-sidebar") || !draft.value.includes("优化要求")) {
    throw new Error("The example binding did not render the workspace and editor");
  }
  if (verifyDirty) {
    const node = nodes.value.prompts.find(({ path }) => path === activePath.value);
    if (!node) throw new Error("The active sample is missing");
    menu.value = { target: node, point: { x: 200, y: 200 } };
    await nextTick();
    const popup = document.querySelector<HTMLElement>('[role="menu"]');
    const reduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (!popup || popup.querySelectorAll('[role="menuitem"]').length !== 4 ||
        !popup.querySelector(".in-use") || getComputedStyle(popup).animationDuration !== (reduced ? "0s" : "0.15s")) {
      throw new Error("The shared menu is missing or its animation is incorrect");
    }
    popup.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    await nextTick();
    if (document.querySelector('[role="menu"]')) throw new Error("Escape did not close the shared menu");
    notify("示例工作台已加载");
    await nextTick();
    const toast = document.querySelector(".manager-toast:popover-open");
    if (!toast?.textContent?.includes("示例工作台已加载")) throw new Error("The shared toast did not open");

    draft.value += "\n\n修改验证";
    await nextTick();
    const status = document.querySelector(".example-status");
    if (status?.textContent?.trim() !== "未保存") throw new Error("The dirty status is missing");
    const previousNotice = toast.textContent;
    saveDraft();
    await nextTick();
    if (status.textContent?.trim() || toast.textContent !== previousNotice) {
      throw new Error("Saving reported a success status or displayed a notification");
    }
    draft.value += "\n\n待验证草稿";
  }
  await Events.Emit("manager-test:ready");
}

let started = false;
useManagerWindow(checkCanLeave, (notice) => {
  if (notice.reason !== "window_open" || started) return;
  started = true;
  void load().then(async () => {
    if (verify) {
      await nextTick();
      await checkExample();
    }
  }).catch((cause) => Events.Emit("manager-test:failure", String(cause)));
});
</script>

<template>
  <ManagerShell @storage="storageOpen = true">
    <template #sidebar>
      <button v-if="snapshot" type="button" class="example-current" @click="openPrompt(activePath, true)">
        <i><ManagerIcon name="current" /></i>
        <span><small>当前使用</small><b>{{ currentName }}</b></span>
        <ManagerIcon name="locate" />
      </button>
      <div v-if="snapshot" class="example-search">
        <ManagerIcon name="search" />
        <input ref="search" v-model="query" aria-label="搜索全部元提示词" placeholder="搜索全部元提示词" @keydown.esc="clearSearch">
        <button v-show="query" type="button" aria-label="清空搜索" @click="clearSearch">×</button>
      </div>
      <nav aria-label="提示词目录" class="example-nav">
        <template v-if="snapshot && query.trim()">
          <small class="example-matches">找到 {{ results.length }} 个结果</small>
          <ExampleFolder
            v-for="node in results" :key="node.path" :node="node" :current="activePath" :selected="selectedPath" :folded="folded"
            @open="openPrompt" @menu="(target, point) => { menu = { target, point }; }"
          />
        </template>
        <ExampleFolder
          v-else-if="snapshot" :node="nodes.root" :current="activePath" :selected="selectedPath" :folded="folded"
          @open="openPrompt" @toggle="toggleFolder" @menu="(target, point) => { menu = { target, point }; }"
          @create="notify('示例工作台使用内存样本。')"
        />
      </nav>
    </template>

    <template #header>
      <template v-if="documentFile">
        <div class="example-crumb"><small>{{ formatPath(parent(selectedPath)) }} /</small><b>{{ title }}</b></div>
        <small class="example-status" role="status">{{ dirty ? "未保存" : "" }}</small>
        <button type="button" class="primary example-save" @click="saveDraft">保存</button>
      </template>
      <b v-else>元提示词管理</b>
    </template>

    <div v-if="loading" class="example-empty" role="status">正在读取提示词库…</div>
    <div v-else-if="error" class="example-empty">
      <h3 role="alert">{{ error }}</h3>
      <button type="button" class="primary" @click="load">重试</button>
    </div>
    <textarea v-else-if="documentFile" :key="selectedPath" v-model="draft" class="example-editor" aria-label="元提示词正文" spellcheck="false" />

    <ManagerMenu :anchor="menu?.point ?? null" :items="menuItems" @close="menu = undefined" />
    <ManagerStorageDialog :open="storageOpen" :path="snapshot?.library.root ?? '尚未选择'" @cancel="storageOpen = false" />
    <ManagerDialog :open="leaveOpen" label="保存修改？" @cancel="chooseLeave(false)">
      <h3>保存修改？</h3>
      <p>「{{ title }}」尚未保存。选择不保存将放弃本次修改。</p>
      <footer>
        <span class="fill" />
        <button type="button" data-leave-cancel @click="chooseLeave(false)">取消</button>
        <button type="button" @click="chooseLeave(true)">不保存</button>
        <button type="button" class="primary" @click="chooseLeave(true, true)">保存</button>
      </footer>
    </ManagerDialog>
  </ManagerShell>
</template>

<style scoped>
.example-nav { flex: 1; min-height: 0; overflow: auto; scrollbar-width: thin; scrollbar-color: #cdd4df transparent; }
.example-current {
  width: 100%;
  margin-bottom: 12px;
  border-color: #e2e6eb;
  border-radius: 15px;
  justify-content: flex-start;
  padding: 12px 14px;
  flex: none;
  background: white;
  box-shadow: 0 2px 4px #22334b08;
  text-align: left;
}

.example-current:hover { background: #f5f7fb; border-color: #bec7d3; }
.example-current i { display: grid; place-items: center; width: 34px; height: 34px; background: #e9edf4; border-radius: 10px; flex: none; }
.example-current span { display: grid; gap: 4px; min-width: 0; flex: 1; }
.example-current small { font-size: 12px; }
.example-current b { overflow: hidden; text-overflow: ellipsis; }
.example-current > svg { color: #646e7d; }
.example-search { position: relative; flex: none; margin-bottom: 13px; }
.example-search svg { position: absolute; left: 12px; top: 11px; color: #747d89; pointer-events: none; }
.example-search input { padding-inline: 38px 34px; }
.example-search button { position: absolute; right: 4px; top: 4px; padding: 1px 7px; height: 29px; font-size: 18px; }
.example-matches { display: block; padding: 6px 10px 10px; }
.example-crumb { display: flex; align-items: center; gap: 8px; flex: 1; min-width: 0; white-space: nowrap; }
.example-crumb > * { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.example-status { width: 45px; flex: none; text-align: center; }
.example-save { flex: none; height: 34px; padding: 0 14px; font-size: 13px; font-weight: 600; }
.example-empty { margin: 18vh auto; text-align: center; }
.example-empty button { margin: 18px auto; }
.example-editor { display: block; width: 100%; max-width: 730px; min-height: 70%; margin: 36px auto; padding: 0; font-size: 16px; line-height: 1.95; border: 0; outline: 0; resize: vertical; animation: example-fade 160ms ease-out; }
@keyframes example-fade { from { opacity: .25; } }

@media (max-height: 800px) {
  .example-editor { margin-block: 18px; }
}
</style>
