<script setup lang="ts">
import { ref, watchPostEffect } from "vue";
import ManagerIcon from "./ManagerIcon.vue";
import { iconPaths } from "./iconPaths";

type MenuItem = {
  label: string;
  action: () => void;
  disabled?: boolean;
  danger?: boolean;
  icon?: keyof typeof iconPaths;
  separator?: boolean;
  title?: string;
  inUse?: boolean;
};

const props = defineProps<{
  items: MenuItem[];
  anchor: { x: number; y: number } | HTMLElement | null;
}>();
const emit = defineEmits<{ close: [] }>();
const menu = ref<HTMLDivElement>();
let returnFocus: HTMLElement | undefined;

function options() {
  return Array.from(menu.value?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? []);
}

function handleKeys(event: KeyboardEvent) {
  const buttons = options();
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    returnFocus?.focus({ preventScroll: true });
    emit("close");
    return;
  }
  if (event.key === "Tab") {
    emit("close");
    return;
  }
  if (!buttons.length) return;
  const current = buttons.findIndex((button) => button === document.activeElement);
  const last = buttons.length - 1;
  let target: number;
  switch (event.key) {
    case "ArrowDown": target = (current + 1) % buttons.length; break;
    case "ArrowUp": target = current <= 0 ? last : current - 1; break;
    case "Home": target = 0; break;
    case "End": target = last; break;
    default: return;
  }
  event.preventDefault();
  buttons[target]?.focus();
}

watchPostEffect((onCleanup) => {
  const anchor = props.anchor;
  const element = menu.value;
  if (!anchor || !element) return;

  const previous = anchor instanceof HTMLElement ? anchor : document.activeElement;
  returnFocus = previous instanceof HTMLElement ? previous : undefined;
  function place() {
    if (!element || !anchor) return;
    const width = element.offsetWidth;
    const height = element.offsetHeight;
    const bounds = anchor instanceof HTMLElement ? anchor.getBoundingClientRect() : null;
    let x: number;
    let y: number;
    if (bounds) {
      x = bounds.right - width;
      y = bounds.bottom + height + 10 < innerHeight
        ? bounds.bottom + 4 : bounds.top - height - 4;
    } else {
      const point = anchor as { x: number; y: number };
      x = point.x;
      y = point.y;
    }
    element.style.left = Math.max(8, Math.min(innerWidth - width - 8, x)) + "px";
    element.style.top = Math.max(8, Math.min(innerHeight - height - 8, y)) + "px";
  }

  function outside(event: PointerEvent) {
    if (!element?.contains(event.target as Node)) emit("close");
  }

  place();
  element.focus({ preventScroll: true });
  document.addEventListener("pointerdown", outside, true);
  window.addEventListener("resize", place);
  onCleanup(() => {
    document.removeEventListener("pointerdown", outside, true);
    window.removeEventListener("resize", place);
    returnFocus = undefined;
  });
});

function select(item: MenuItem) {
  returnFocus?.focus({ preventScroll: true });
  emit("close");
  item.action();
}
</script>

<template>
  <Teleport to="body">
    <div v-if="anchor" ref="menu" class="manager-menu" role="menu" tabindex="-1" @keydown="handleKeys" @contextmenu.prevent>
      <template v-for="(item, index) in items" :key="item.label">
        <hr v-if="index > 0 && (item.separator || item.danger)" role="separator" />
        <button type="button" role="menuitem" :disabled="item.disabled || item.inUse" :class="{ 'in-use': item.inUse }" :title="item.title" @click="select(item)">
          <slot name="icon" :item="item">
            <ManagerIcon v-if="item.icon" :name="item.icon" />
          </slot>
          {{ item.label }}
        </button>
      </template>
    </div>
  </Teleport>
</template>

<style scoped>
.manager-menu {
  position: fixed;
  z-index: 9;
  width: 172px;
  max-height: calc(100vh - 16px);
  overflow: auto;
  padding: 5px;
  border: 1px solid #dee2ea;
  border-radius: 14px;
  background: white;
  box-shadow: 0 8px 28px #15213122;
  transform-origin: top left;
  animation: manager-appear 150ms cubic-bezier(.2, 0, 0, 1);
}

.manager-menu:focus { outline: none; }
.manager-menu button { width: 100%; justify-content: flex-start; }
.manager-menu .in-use:disabled { opacity: 1; color: #536377; background: #f1f4f8; }
</style>
