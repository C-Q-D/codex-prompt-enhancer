<script setup lang="ts">
import { ref, type Component } from "vue";
import type { PromptEditor } from "./usePromptEditor";

const props = defineProps<{ editor: PromptEditor; dialog: Component }>();
const nameField = ref<HTMLInputElement | null>(null);

async function submitCreate() {
  if (!(await props.editor.create())) nameField.value?.focus();
}
</script>

<template>
  <component
    :is="dialog"
    :open="editor.createDialog.value !== null"
    label="新建元提示词"
    @cancel="editor.closeCreate()"
  >
    <form v-if="editor.createDialog.value" class="editor-dialog editor-create-dialog" @submit.prevent="submitCreate">
      <h3>新建元提示词</h3>
      <p>{{ editor.createDialog.value.label }}</p>
      <input
        ref="nameField"
        v-model="editor.createName.value"
        required
        maxlength="80"
        autofocus
        aria-label="元提示词名称"
        placeholder="元提示词名称"
        :readonly="editor.creating.value"
      />
      <footer>
        <span class="fill" />
        <button type="button" :disabled="editor.creating.value" @click="editor.closeCreate()">取消</button>
        <button type="submit" class="primary" :disabled="editor.creating.value">保存</button>
      </footer>
    </form>
  </component>

  <component
    :is="dialog"
    :open="editor.leaveDialog.value"
    label="保存修改？"
    @cancel="editor.chooseLeave('cancel')"
  >
    <div class="editor-dialog">
      <h3>保存修改？</h3>
      <p>「{{ editor.title.value }}」尚未保存。选择不保存将放弃本次修改。</p>
      <footer>
        <span class="fill" />
        <button type="button" autofocus :disabled="editor.saving.value" @click="editor.chooseLeave('cancel')">取消</button>
        <button type="button" :disabled="editor.saving.value" @click="editor.chooseLeave('discard')">不保存</button>
        <button type="button" class="primary" :disabled="editor.saving.value" @click="editor.chooseLeave('save')">保存</button>
      </footer>
    </div>
  </component>
</template>

<style scoped>
.editor-dialog h3 {
  margin: 0;
  font-size: 17px;
}

form.editor-dialog h3 {
  margin-bottom: 12px;
}

.editor-dialog p,
.editor-dialog h3 {
  overflow-wrap: anywhere;
}

.editor-dialog footer {
  display: flex;
  align-items: center;
  gap: 9px;
}

.editor-create-dialog footer {
  margin-top: 8px;
}

.editor-dialog footer button {
  margin-top: 16px;
  padding: 6px 11px;
  font-size: 13px;
}
</style>
