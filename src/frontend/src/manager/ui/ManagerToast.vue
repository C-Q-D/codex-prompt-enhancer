<script setup lang="ts">
import { ref, watch } from "vue";
import { notification } from "./notify";

const toast = ref<HTMLElement>();
const sequence = ref(0);

watch(notification, (item, _, onCleanup) => {
  if (!item) return;
  sequence.value++;
  const element = toast.value;
  if (element) {
    // A modal opened since the previous notice may now be above the toast.
    if (element.matches(":popover-open")) element.hidePopover();
    element.showPopover();
  }
  const timer = window.setTimeout(() => {
    toast.value?.hidePopover();
    notification.value = undefined;
  }, item.error ? 3600 : 2200);
  onCleanup(() => clearTimeout(timer));
}, { flush: "post" });
</script>

<template>
  <div ref="toast" class="manager-toast" popover="manual" role="status" aria-live="polite">
    <span v-if="notification" :key="sequence" :class="{ fail: notification.error }">
      {{ notification.message }}
    </span>
  </div>
</template>

<style scoped>
.manager-toast:popover-open {
  position: fixed;
  inset: 22px auto auto 50%;
  width: fit-content;
  max-width: 75vw;
  margin: 0;
  padding: 0;
  transform: translateX(-50%);
  border: 0;
  background: transparent;
  pointer-events: none;
  overflow: visible;
}

span {
  display: block;
  padding: 12px 22px;
  border-radius: 24px;
  corner-shape: round;
  background: #242b37;
  color: white;
  overflow-wrap: anywhere;
  animation: notice 180ms ease-out;
}

span.fail { background: #991b1b; }

@keyframes notice {
  from { opacity: 0; transform: translateY(-8px); }
}
</style>
