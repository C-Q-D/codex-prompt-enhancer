<script setup lang="ts">
import { computed } from "vue";
import type { Directory, RelativePath } from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/models";
import BrowserFile from "./BrowserFile.vue";
import BrowserIcon from "./BrowserIcon.vue";
import { menuAnchor, type LibraryBrowser, type MenuAnchor } from "./useLibraryBrowser";

const props = defineProps<{ browser: LibraryBrowser; entry: Directory; depth: number; selectedPath?: string }>();
const emit = defineEmits<{
  "create-prompt": [];
  "create-directory": [];
  "directory-menu": [path: RelativePath, anchor: MenuAnchor];
  "prompt-menu": [path: RelativePath, anchor: MenuAnchor];
  "open-prompt": [path: RelativePath];
}>();

const isRoot = computed(() => !props.entry.path);
const children = computed(() => props.browser.children.value.get(props.entry.path) ?? []);
const prompts = computed(() => props.browser.files.value.get(props.entry.path) ?? []);
const hasChildren = computed(() => children.value.length + prompts.value.length > 0);
const open = computed(() => props.browser.expanded.value.has(props.entry.path));
const branchId = computed(() => "browser-branch-" + encodeURIComponent(props.entry.path));
const indent = computed(() => 8 + props.depth * 15 + (hasChildren.value ? 0 : 21));
</script>

<template>
  <div :class="{ 'root-row': isRoot }">
    <button type="button" class="browser-tree-row folder" :style="{ paddingLeft: indent + 'px' }"
      :title="entry.name" :aria-expanded="open" :aria-controls="branchId" :data-folder="entry.path"
      @click="browser.toggleDirectory(entry.path)"
      @contextmenu.prevent.stop="emit('directory-menu', entry.path, menuAnchor($event))">
      <span v-if="hasChildren" class="arrow"><BrowserIcon name="chevron" /></span>
      <BrowserIcon :name="isRoot ? 'root' : 'folder'" />
      <span class="name">{{ entry.name }}</span>
    </button>
    <template v-if="isRoot">
      <button type="button" class="root-add add-file" title="在根目录新建元提示词"
        aria-label="在根目录新建元提示词" @click="emit('create-prompt')">
        <BrowserIcon name="add-file" />
      </button>
      <button type="button" class="root-add" title="在根目录新建文件夹"
        aria-label="在根目录新建文件夹" @click="emit('create-directory')">
        <BrowserIcon name="add-folder" />
      </button>
    </template>
  </div>
  <div :id="branchId" class="branch" :inert="!open">
    <div>
      <BrowserFolder v-for="child in children" :key="child.path"
        :browser="browser" :entry="child" :depth="depth + 1" :selected-path="selectedPath"
        @directory-menu="(path, anchor) => emit('directory-menu', path, anchor)"
        @prompt-menu="(path, anchor) => emit('prompt-menu', path, anchor)"
        @open-prompt="(path) => emit('open-prompt', path)" />
      <BrowserFile v-for="file in prompts" :key="file.path" :file="file" :depth="depth + 1"
        :selected="selectedPath === file.path" :active="browser.activeCard.value?.path === file.path"
        :located="browser.locatedPath.value === file.path"
        @open="(path) => emit('open-prompt', path)" @menu="(path, anchor) => emit('prompt-menu', path, anchor)" />
      <div v-if="!hasChildren" class="folder-empty" :style="{ paddingLeft: 29 + (depth + 1) * 15 + 'px' }">
        此文件夹暂无元提示词
      </div>
    </div>
  </div>
</template>

<style scoped>
.name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.arrow { flex: none; transition: transform .2s cubic-bezier(.2, 0, 0, 1); }
.arrow :deep(svg) { display: block; width: 14px; height: 14px; }
[aria-expanded="true"] .arrow { transform: rotate(90deg); }

.root-row { position: relative; }
.root-row .folder { padding-right: 70px; font-weight: 600; }
.root-add {
  display: flex;
  align-items: center;
  justify-content: center;
  position: absolute;
  right: 2px;
  top: 3px;
  width: 28px;
  height: 28px;
  padding: 0;
  border-radius: 8px;
  color: #606d80;
}
.root-add.add-file { right: 32px; }

.branch {
  display: grid;
  grid-template-rows: 1fr;
  opacity: 1;
  transition: grid-template-rows .2s cubic-bezier(.2, 0, 0, 1), opacity .2s;
}
.branch > div { min-height: 0; overflow: hidden; }
.branch[inert] { grid-template-rows: 0fr; opacity: 0; }
.folder-empty { padding: 5px 5px 8px; color: #687487; font-size: 12px; }
@media (max-height: 800px) { .root-add { top: 2px; } }
@media (prefers-reduced-motion: reduce) { .branch, .arrow { transition: none; } }
</style>