<script setup lang="ts">
import { ref, watchPostEffect } from "vue";

const props = defineProps<{
  open: boolean;
  label: string;
  variant?: "default" | "library";
}>();
const emit = defineEmits<{ cancel: [] }>();
const dialog = ref<HTMLDialogElement>();

watchPostEffect(() => {
  const element = dialog.value;
  if (!element) return;
  if (props.open && !element.open) element.showModal();
  if (!props.open && element.open) element.close();
});

function onClose() {
  if (props.open && !dialog.value?.open) emit("cancel");
}
</script>

<template>
  <dialog
    ref="dialog"
    class="manager-dialog"
    :class="{ 'manager-library-dialog': variant === 'library' }"
    :aria-label="label"
    @cancel.prevent="emit('cancel')"
    @close="onClose"
  >
    <slot />
  </dialog>
</template>

<style>
.manager-dialog {
  width: 370px;
  border: 0;
  border-radius: 18px;
  padding: 26px;
  color: inherit;
}

.manager-dialog[open] {
  box-shadow: 0 20px 70px #15213930;
  animation: manager-appear 150ms cubic-bezier(.2, 0, 0, 1);
}

.manager-dialog::backdrop { background: #18223230; }
.manager-dialog button { margin-top: 16px; }
.manager-dialog :is(h3, p) { overflow-wrap: anywhere; }
.manager-dialog form h3 { margin-bottom: 12px; }

.manager-library-dialog {
  width: 468px;
  color: #232c39;
  border-radius: 20px;
}

.manager-library-dialog[open] { box-shadow: 0 20px 70px #15213922; }
.manager-library-dialog h3 { font-size: 19px; }
.manager-library-dialog p { line-height: 1.7; color: #616b79; }
.manager-library-dialog label { display: block; margin-top: 16px; }
.manager-library-dialog footer { margin-top: 20px; justify-content: flex-end; }
.manager-library-dialog :is(footer button, .close) { margin: 0; }
.manager-library-dialog .close { padding: 3px 9px; font-size: 19px; color: #566173; }
.manager-library-dialog .warning { color: #991b1b; }
</style>
