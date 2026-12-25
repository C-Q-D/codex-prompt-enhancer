<script setup lang="ts">
import { MilkdownProvider } from "@milkdown/vue";
import { ref, watch } from "vue";
import CrepeDocument from "./CrepeDocument.vue";
import type { PromptEditor } from "./usePromptEditor";

const props = defineProps<{ editor: PromptEditor }>();
const surface = ref<HTMLElement | null>(null);

watch(() => props.editor.session.value, (session) => {
  if (!session?.resetScroll) return;
  const article = surface.value?.closest("article");
  if (article) article.scrollTop = 0;
}, { flush: "post" });
</script>

<template>
  <div v-if="editor.session.value" :key="editor.session.value.id" ref="surface" class="prompt-editor">
    <MilkdownProvider>
      <CrepeDocument :editor="editor" :owner="editor.session.value" />
    </MilkdownProvider>
  </div>
</template>

<style scoped>
.prompt-editor {
  --editor-page-margin: 36px;
  display: flex;
  flex-direction: column;
  min-height: 70%;
  max-width: 730px;
  margin: var(--editor-page-margin) auto;
  font-size: 16px;
  line-height: 1.95;
  animation: editor-fade-in 160ms ease-out;
}

@keyframes editor-fade-in {
  from { opacity: 0.25; }
}

@media (max-height: 800px) {
  .prompt-editor { --editor-page-margin: 18px; }
}

@media (prefers-reduced-motion: reduce) {
  .prompt-editor { animation: none; }
}
</style>
