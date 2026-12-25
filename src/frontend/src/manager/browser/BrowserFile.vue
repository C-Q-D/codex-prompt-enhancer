<script setup lang="ts">
import BrowserActiveMark from "./BrowserActiveMark.vue";
import BrowserIcon from "./BrowserIcon.vue";
import type { PromptCard } from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/models";
import { menuAnchor, type MenuAnchor } from "./useLibraryBrowser";

defineProps<{
  file: PromptCard;
  selected: boolean;
  active: boolean;
  located: boolean;
  depth?: number;
  location?: string;
}>();
const emit = defineEmits<{ open: [path: string]; menu: [path: string, anchor: MenuAnchor] }>();
</script>

<template>
  <button type="button" class="browser-tree-row file" :class="{ dark: selected, result: location, located }"
    :style="{ paddingLeft: (location ? 9 : 30 + (depth ?? 0) * 15) + 'px' }"
    :aria-current="selected ? 'true' : undefined" :data-prompt="file.path"
    @click="emit('open', file.path)" @contextmenu.prevent.stop="emit('menu', file.path, menuAnchor($event))">
    <BrowserIcon name="document" />
    <span class="name">
      <span :title="file.name">{{ file.name }}</span>
      <small v-if="location" :title="location">{{ location }}</small>
    </span>
    <BrowserActiveMark v-if="active" :bright="selected" />
  </button>
</template>

<style scoped>
.file { color: #465164; }
.file.dark { background: linear-gradient(#232833, #141820); color: white; }
.file > :deep(.browser-icon) { color: #818c9d; }
.file.dark > :deep(.browser-icon), .file.dark small { color: #d3dce9; }
.file .name { text-align: left; flex: 1; min-width: 0; display: grid; gap: 3px; }
.file .name span, .file small { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.file small { color: #727b89; font-size: 11px; }
.file.result { height: 51px; }
.file.located { animation: locate .72s ease-out; }
@keyframes locate { 0%, 35% { background: #dfebf9; color: #202531; box-shadow: 0 0 0 3px #6e8fba; } }
@media (prefers-reduced-motion: reduce) {
  .file.located { animation: none; outline: 3px solid #6e8fba; outline-offset: -3px; }
}
</style>