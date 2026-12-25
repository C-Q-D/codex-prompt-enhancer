<script setup lang="ts">
import { computed } from "vue";
import ManagerDialog from "../ui/ManagerDialog.vue";
import type { RecycleTarget } from "./useRecycleEntry";

const props = defineProps<{ target: RecycleTarget | null; busy: boolean; error: string }>();
const emit = defineEmits<{ cancel: []; confirm: [] }>();
const title = computed(() => props.target ? "删除「" + props.target.label + "」？" : "确认删除");
</script>

<template>
  <ManagerDialog :open="target !== null" :label="title" @cancel="emit('cancel')">
    <form v-if="target" :aria-busy="busy" @submit.prevent="emit('confirm')">
      <h3>{{ title }}</h3>
      <p>{{ target.kind === "directory" ? "分类及其中的子文件夹和文件将一并移入回收站。" : "文件将移入回收站。" }}</p>
      <small class="recycle-hint">可在 Windows 回收站还原。</small>
      <small v-if="error" class="recycle-error" role="alert">{{ error }}</small>
      <footer>
        <span class="fill"></span>
        <button type="button" :disabled="busy" autofocus @click="emit('cancel')">取消</button>
        <button type="submit" class="primary" :disabled="busy">{{ busy ? "正在回收…" : "确认删除" }}</button>
      </footer>
    </form>
  </ManagerDialog>
</template>

<style scoped>
form > footer > button {
  margin-top: 24px;
}

.recycle-error {
  display: block;
  margin-top: 8px;
  color: #991b1b;
  overflow-wrap: anywhere;
}
</style>
