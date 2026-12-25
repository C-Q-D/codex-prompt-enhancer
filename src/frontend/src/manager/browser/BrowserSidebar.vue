<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { ActiveStatus, type EntryRef } from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/models";
import BrowserFile from "./BrowserFile.vue";
import BrowserFolder from "./BrowserFolder.vue";
import BrowserIcon from "./BrowserIcon.vue";
import { parentDirectory, type LibraryBrowser, type MenuAnchor, type OpenIntent } from "./useLibraryBrowser";

const props = defineProps<{ browser: LibraryBrowser; selected?: EntryRef | null }>();
const emit = defineEmits<{
  "create-prompt": [entry: EntryRef];
  "create-directory": [entry: EntryRef];
  "directory-menu": [entry: EntryRef, anchor: MenuAnchor];
  "open-prompt": [entry: EntryRef, intent: OpenIntent];
  "prompt-menu": [entry: EntryRef, anchor: MenuAnchor];
  "locate-missing": [entry: EntryRef];
  retry: [];
}>();

const nav = ref<HTMLElement | null>(null);
const input = ref<HTMLInputElement | null>(null);
const selectedPath = computed(() => {
  const selection = props.selected;
  if (selection?.libraryId === props.browser.libraryId.value) {
    return props.browser.findPrompt(selection.path)?.path ?? selection.path;
  }
});
const activeName = computed(() => {
  const { active, activeCard } = props.browser;
  if (activeCard.value) return activeCard.value.name;
  if (active.value?.path) return active.value.path.split("/").at(-1)?.replace(/\.md$/i, "") ?? "";
  return "未设置";
});
const isMissing = computed(() => props.browser.active.value?.status === ActiveStatus.ActiveMissing);
const title = computed(() => {
  const card = props.browser.activeCard.value;
  if (card) return "定位到 " + props.browser.directoryLabel(parentDirectory(card.path)) + " / " + card.name;
  if (isMissing.value) return "当前元提示词已失效，请重新选择";
  return activeName.value;
});

onMounted(() => props.browser.attachSidebar(nav.value));
onBeforeUnmount(() => props.browser.attachSidebar(null));

function updateQuery(event: Event) {
  if (!(event as InputEvent).isComposing) props.browser.setQuery((event.target as HTMLInputElement).value);
}

function clearSearch() {
  props.browser.setQuery("");
  input.value?.focus();
}

function onEscape(event: KeyboardEvent) {
  if (!event.isComposing && props.browser.query.value) clearSearch();
}

function openPrompt(path: string) {
  emit("open-prompt", props.browser.entryRef(path), "navigate");
}

function openPromptMenu(path: string, anchor: MenuAnchor) {
  emit("prompt-menu", props.browser.entryRef(path), anchor);
}

function locateCurrent() {
  const { active, activeCard } = props.browser;
  if (activeCard.value) {
    emit("open-prompt", props.browser.entryRef(activeCard.value.path), "locate-active");
  } else if (isMissing.value && active.value) {
    emit("locate-missing", props.browser.entryRef(active.value.path));
  }
}
</script>

<template>
  <button type="button" class="current" :title="title" :aria-label="title"
    :disabled="!browser.activeCard.value && !isMissing" @click="locateCurrent">
    <i><BrowserIcon name="file" /></i>
    <span>
      <small>{{ isMissing ? "当前使用 · 已失效" : "当前使用" }}</small>
      <b>{{ activeName }}</b>
      <small v-if="isMissing">右键文件重新选择</small>
    </span>
    <BrowserIcon name="target" />
  </button>
  <div class="search">
    <BrowserIcon name="search" />
    <input ref="input" :value="browser.query.value" placeholder="搜索全部元提示词"
      aria-label="搜索全部元提示词" @input="updateQuery" @compositionend="updateQuery" @keydown.esc="onEscape" />
    <button v-show="browser.query.value" type="button" title="清空搜索" aria-label="清空搜索"
      @click="clearSearch">×</button>
  </div>
  <nav ref="nav" class="browser-tree" aria-label="元提示词文件树">
    <div v-if="browser.error.value" class="matches read-error" role="alert">
      <div>{{ browser.error.value }}</div>
      <button type="button" class="outline" :disabled="browser.loading.value"
        @click="emit('retry')">重新读取</button>
    </div>
    <div v-if="browser.loading.value && !browser.hasSnapshot.value && !browser.error.value"
      class="matches" role="status">正在读取提示词库…</div>
    <template v-if="browser.hasSnapshot.value && browser.searchTerm.value">
      <div v-if="!browser.error.value" class="matches" role="status">
        {{ browser.results.value.length ? '全库搜索 · ' + browser.results.value.length + ' 个结果' : '没有找到匹配的元提示词' }}
      </div>
      <BrowserFile v-for="file in browser.results.value" :key="file.path" :file="file"
        :selected="selectedPath === file.path" :active="browser.activeCard.value?.path === file.path"
        :located="false" :location="browser.directoryLabel(parentDirectory(file.path))"
        @open="openPrompt" @menu="openPromptMenu" />
    </template>
    <BrowserFolder v-else-if="browser.hasSnapshot.value" :browser="browser" :entry="browser.root.value" :depth="0"
      :selected-path="selectedPath" @open-prompt="openPrompt" @prompt-menu="openPromptMenu"
      @create-prompt="emit('create-prompt', browser.entryRef(''))"
      @create-directory="emit('create-directory', browser.entryRef(''))"
      @directory-menu="(path, anchor) => emit('directory-menu', browser.entryRef(path), anchor)" />
  </nav>
</template>

<style scoped>
.current {
  display: flex;
  align-items: center;
  gap: 9px;
  width: 100%;
  margin-bottom: 12px;
  padding: 12px 14px;
  border-radius: 15px;
  justify-content: flex-start;
  text-align: left;
  flex: none;
  background: white;
  border-color: #e2e6eb;
  box-shadow: 0 2px 4px #22334b08;
}
.current:hover:not(:disabled) { background: #f5f7fb; border-color: #bec7d3; }
.current i {
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  flex: none;
  background: #e9edf4;
  border-radius: 10px;
}
.current span { display: grid; gap: 4px; min-width: 0; flex: 1; }
.current small { color: #727b89; font-size: 12px; }
.current b { overflow: hidden; text-overflow: ellipsis; }
.current > :deep(svg) { color: #646e7d; }

.search { position: relative; width: 100%; margin-bottom: 13px; flex: none; }
.search :deep(svg) { position: absolute; left: 12px; top: 11px; color: #747d89; pointer-events: none; }
.search input { padding-left: 38px; padding-right: 34px; }
.search button { position: absolute; right: 4px; top: 4px; padding: 1px 7px; height: 29px; font-size: 18px; }

.browser-tree { overflow: auto; flex: 1; min-height: 0; scrollbar-width: thin; scrollbar-color: #cdd4df transparent; }
.browser-tree :deep(.browser-tree-row) {
  display: flex;
  align-items: center;
  width: 100%;
  height: 34px;
  margin: 0 0 2px;
  gap: 7px;
  justify-content: flex-start;
  border-radius: 10px;
  font-size: 13px;
}
.browser-tree :deep(.file.result) { height: 51px; }
.matches { padding: 6px 10px 10px; color: #687487; font-size: 12px; }
.read-error { color: #991b1b; overflow-wrap: anywhere; }
.read-error button { margin-top: 8px; }
@media (max-height: 800px) {
  .browser-tree :deep(.browser-tree-row) { height: 31px; margin-bottom: 1px; }
  .browser-tree :deep(.file.result) { height: 51px; }
}
</style>