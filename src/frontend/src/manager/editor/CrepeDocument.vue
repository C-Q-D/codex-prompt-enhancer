<script setup lang="ts">
import { Crepe } from "@milkdown/crepe";
import { editorViewCtx } from "@milkdown/kit/core";
import { listenerConfigCtx } from "@milkdown/kit/plugin/listener";
import { Milkdown, useEditor } from "@milkdown/vue";
import { onBeforeUnmount, ref } from "vue";
import "@milkdown/crepe/theme/common/style.css";
import "@milkdown/crepe/theme/frame.css";
import type { PromptEditor } from "./usePromptEditor";

const props = defineProps<{
  editor: PromptEditor;
  owner: NonNullable<PromptEditor["session"]["value"]>;
}>();

const failed = ref(false);
const editor = props.editor;
const owner = props.owner;
let mounted = true;
onBeforeUnmount(() => {
  mounted = false;
});

useEditor((root) => {
  const crepe = new Crepe({
    root,
    defaultValue: owner.markdown,
    preserveSource: true,
    ariaLabelledBy: "prompt-editor-title",
    features: {
      [Crepe.Feature.TopBar]: false,
      [Crepe.Feature.BlockEdit]: false,
      [Crepe.Feature.Placeholder]: false,
    },
    locale: {
      "format.bold": "加粗",
      "format.italic": "斜体",
      "format.strikethrough": "删除线",
      "format.inlineCode": "行内代码",
      "format.inlineMath": "行内公式",
      "format.link": "链接",
      "link.placeholder": "粘贴链接",
      "link.copy": "复制链接",
      "link.edit": "编辑链接",
      "link.remove": "移除链接",
      "code.searchLanguage": "搜索语言",
      "code.noResult": "没有匹配的语言",
      "code.noLanguage": "纯文本",
      "code.copy": "复制",
      "code.edit": "编辑",
      "code.hide": "隐藏",
      "code.preview": "预览",
    },
    featureConfigs: {
      [Crepe.Feature.ListItem]: { orderedListMarkers: ["decimal"] },
      [Crepe.Feature.ImageBlock]: {
        onUpload: (file) => new Promise((resolve, reject) => {
          const reader = new FileReader();
          reader.onload = () => resolve(String(reader.result));
          reader.onerror = () => reject(reader.error);
          reader.readAsDataURL(file);
        }),
      },
    },
  });

  // Keep the save indicator current even when a menu or native close request
  // immediately follows a transaction.
  crepe.editor.config((ctx) => ctx.set(listenerConfigCtx, { debounce: 0 }));
  crepe.on((listener) => listener.markdownUpdated((_ctx, markdown) => {
    if (mounted) editor.updateDraft(owner, markdown);
  }));

  return {
    async create() {
      try {
        const instance = await crepe.create();
        if (mounted) {
          editor.attachView(owner, {
            getMarkdown: crepe.getMarkdown,
            setReadonly: crepe.setReadonly,
            isComposing: () => instance.action((ctx) => ctx.get(editorViewCtx).composing),
          });
        }
        return instance;
      } catch (error) {
        if (mounted) failed.value = true;
        throw error;
      }
    },
    destroy: crepe.destroy,
  };
});
</script>

<template>
  <div class="editor-surface">
    <p v-if="failed" role="alert">无法打开 Markdown 编辑器，请关闭并重新打开管理窗口。</p>
    <Milkdown />
  </div>
</template>

<style scoped>
.editor-surface,
.editor-surface :deep([data-milkdown-root]),
.editor-surface :deep(.milkdown) {
  display: flex;
  flex: 1;
  flex-direction: column;
}
.editor-surface :deep(.milkdown) {
  --crepe-color-background: transparent;
  --crepe-color-on-background: #202531;
  --crepe-color-primary: #34445c;
  --crepe-font-title: var(--lumno-font-sans, inherit);
  --crepe-font-default: var(--lumno-font-sans, inherit);
  background: transparent;
  font-family: inherit;
}

.editor-surface :deep(.milkdown .ProseMirror) {
  flex: 1;
  padding: 0;
  color: inherit;
  font: inherit;
  min-height: 160px;
  overflow-wrap: anywhere;
}

.editor-surface :deep(.milkdown .ProseMirror :is(h1, h2, h3, h4, h5, h6, p, ol, ul)) {
  font-family: inherit;
  line-height: inherit;
}

.editor-surface :deep(.milkdown .ProseMirror > :is(p, ol, ul)) {
  --editor-block-start: 1em;
  margin-block: var(--editor-block-start);
}

.editor-surface :deep(.milkdown .ProseMirror ol) {
  padding-inline-start: 6px;
}

.editor-surface :deep(.milkdown .ProseMirror ul) {
  padding-inline-start: 6px;
}

.editor-surface :deep(.milkdown .ProseMirror :is(h1, h2, p)) {
  padding-block: 0;
}

.editor-surface :deep(.milkdown .milkdown-list-item-block .label-wrapper) {
  --crepe-color-outline: #202531;
  height: 1lh;
}

.editor-surface :deep(.milkdown .milkdown-list-item-block .label-wrapper .label) {
  height: 100%;
  padding: 0;
}

.editor-surface :deep(.milkdown ol > .milkdown-list-item-block > .list-item:has(> .label-wrapper > .label.ordered)) {
  gap: 5px;
}

.editor-surface :deep(.milkdown .label-wrapper:has(> .label.ordered)) {
  width: 29px;
  flex-shrink: 0;
}

.editor-surface :deep(.milkdown .label-wrapper .label.ordered) {
  width: 100%;
  justify-content: flex-end;
}

.editor-surface :deep(.milkdown .ProseMirror h1) {
  font-size: 27px;
  font-weight: 700;
  --editor-block-start: 0.67em;
  margin-block: var(--editor-block-start);
}

.editor-surface :deep(.milkdown .ProseMirror h2) {
  font-size: 19px;
  font-weight: 700;
  --editor-block-start: 30px;
  margin-block: var(--editor-block-start) 0.83em;
}

/* The Crepe flex wrappers prevent the page and first text block margins
   from collapsing. Use their larger margin, as the prototype does. */
.editor-surface :deep(.milkdown .ProseMirror > :is(h1, h2, p, ol, ul):nth-child(1 of :not(.ProseMirror-widget, .prosemirror-virtual-cursor))) {
  margin-block-start: max(0px, calc(var(--editor-block-start) - var(--editor-page-margin)));
}
</style>
