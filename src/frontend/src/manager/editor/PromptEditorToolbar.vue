<script setup lang="ts">
import type { PromptEditor } from "./usePromptEditor";

defineProps<{
  editor: PromptEditor;
  directoryLabel: string;
}>();
</script>

<template>
  <template v-if="editor.document.value">
    <div class="editor-path">
      <small :title="directoryLabel">{{ directoryLabel }} /</small>
      <b id="prompt-editor-title" :title="editor.title.value">{{ editor.title.value }}</b>
    </div>
    <small class="editor-save-status" role="status">
      {{ editor.dirty.value ? "未保存" : "" }}
    </small>
    <button
      type="button"
      class="primary editor-save"
      title="保存"
      :disabled="!editor.ready.value || editor.busy.value"
      @click="editor.save()"
    >
      <svg aria-hidden="true" viewBox="0 0 24 24">
        <path d="M4 3.5h12l4.5 4.6V19a1.5 1.5 0 0 1-1.5 1.5H5A1.5 1.5 0 0 1 3.5 19V5q0-1.5.5-1.5ZM8 4v5h7V4M8 20v-7h8v7" />
      </svg>
      <span>保存</span>
    </button>
  </template>
</template>

<style scoped>
.editor-path {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 8px;
}

.editor-path small,
.editor-path b {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.editor-path small,
.editor-save-status {
  color: #727b89;
  font-size: 13px;
}

.editor-save-status {
  width: 45px;
  flex: none;
  text-align: center;
  white-space: nowrap;
}

.editor-save {
  --save-sheen: inset 0 1px 0 #ffffff2e, inset 0 1px 3px #ffffff1a, inset 0 -1px 0 #00000038;
  display: flex;
  flex: none;
  align-items: center;
  height: 34px;
  padding: 0 14px;
  gap: 7px;
  border-radius: 9px;
  font-size: 13px;
  font-weight: 600;
  box-shadow: var(--save-sheen), 0 1px 2px #0f172a2e, 0 3px 6px -2px #0f172a3d;
}

.editor-save:not(:disabled):hover {
  filter: none;
  background: linear-gradient(#4a5467, #2f3a4f);
  box-shadow: var(--save-sheen), 0 2px 3px #0f172a33, 0 6px 12px -4px #0f172a4d;
}

.editor-save:not(:disabled):active {
  background: linear-gradient(#273042, #404859);
  box-shadow: inset 0 1px 2px #0006, 0 1px 1px #0f172a24;
}

.editor-save svg {
  width: 16px;
  height: 16px;
  flex: none;
  fill: none;
  stroke: currentColor;
  stroke-width: 1.8;
  stroke-linejoin: round;
  stroke-linecap: round;
}
</style>
