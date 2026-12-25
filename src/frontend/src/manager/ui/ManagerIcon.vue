<script setup lang="ts">
import { iconPaths } from "./iconPaths";

defineProps<{ name: keyof typeof iconPaths }>();
</script>

<template>
  <svg class="manager-icon" viewBox="0 0 24 24" aria-hidden="true">
    <path :d="iconPaths[name]" :class="{ 'line-icon': name === 'activate', 'document-icon': name === 'document' }" />
  </svg>
</template>

<style scoped>
.manager-icon {
  width: 17px;
  height: 17px;
  fill: currentColor;
  flex: none;
}
.line-icon {
  fill: none;
  stroke: currentColor;
  stroke-width: 1.8;
  stroke-linecap: round;
  stroke-linejoin: round;
}
.document-icon {
  fill: none;
  stroke: currentColor;
  stroke-width: 1.65;
  stroke-linejoin: round;
}
</style>
