<script setup lang="ts">
import ManagerDialog from "./ManagerDialog.vue";

defineProps<{ open: boolean; path: string; canChange?: boolean }>();
defineEmits<{ cancel: []; create: []; migrate: [] }>();
</script>

<template>
  <ManagerDialog :open="open" label="管理存储目录" variant="library" @cancel="$emit('cancel')">
    <div class="row">
      <h3>管理存储目录</h3>
      <span class="fill" />
      <button type="button" class="close" aria-label="关闭" @click="$emit('cancel')">×</button>
    </div>
    <div class="storage-path">
      <small>当前存储目录</small>
      <div>{{ path }}</div>
    </div>
    <button type="button" class="storage-choice" :disabled="!canChange" @click="$emit('create')">
      <span><b>新建提示词库</b><small>在所选目录启用默认元提示词，保留原提示词库。</small></span>
      <span aria-hidden="true">›</span>
    </button>
    <button type="button" class="storage-choice" :disabled="!canChange" @click="$emit('migrate')">
      <span><b>迁移现有提示词库</b><small>复制到空文件夹，保留原文件和当前使用的元提示词。</small></span>
      <span aria-hidden="true">›</span>
    </button>
  </ManagerDialog>
</template>

<style scoped>
.storage-path {
  margin: 18px 0;
  padding: 13px 15px;
  border-radius: 12px;
  background: #f2f4f7;
  overflow-wrap: anywhere;
}

.storage-path div { margin-top: 6px; font-weight: 500; }

.storage-choice {
  width: 100%;
  justify-content: space-between;
  margin: 10px 0 0;
  padding: 14px;
  border-color: #dfe4eb;
  border-radius: 13px;
  text-align: left;
  white-space: normal;
}

.storage-choice small { display: block; margin-top: 5px; line-height: 1.6; }
</style>
