<script setup lang="ts">
import ManagerIcon from "../ui/ManagerIcon.vue";

export type ExampleNode = {
  name: string;
  path: string;
  kind: "directory" | "prompt";
  children: ExampleNode[];
};

const props = defineProps<{
  node: ExampleNode;
  current: string;
  selected: string;
  folded: ReadonlySet<string>;
  depth?: number;
}>();
const emit = defineEmits<{
  open: [path: string];
  toggle: [path: string];
  create: [];
  menu: [node: ExampleNode, point: { x: number; y: number }];
}>();

function menu(event: MouseEvent) {
  emit("menu", props.node, { x: event.clientX, y: event.clientY });
}
</script>

<template>
  <div v-if="node.kind === 'directory'" :class="{ 'example-root': !node.path }">
    <button
      type="button" class="example-row"
      :aria-expanded="node.children.length ? !folded.has(node.path) : undefined"
      :style="{ paddingLeft: 8 + (depth ?? 0) * 15 + (node.children.length ? 0 : 21) + 'px' }"
      @click="emit('toggle', node.path)" @contextmenu.prevent="menu"
    >
      <ManagerIcon v-if="node.children.length" class="example-arrow" name="chevron" />
      <ManagerIcon :name="node.path ? 'folder' : 'root'" />
      <span>{{ node.name }}</span>
    </button>
    <button v-if="!node.path" type="button" class="example-add" aria-label="在根目录新建元提示词" @click="emit('create')">
      <ManagerIcon name="plus" />
    </button>
  </div>
  <button
    v-else type="button" class="example-row example-file" :class="{ selected: selected === node.path }"
    :data-example-prompt="node.path" :aria-current="selected === node.path ? 'true' : undefined"
    :style="{ paddingLeft: 15 + (depth ?? 0) * 15 + 'px' }"
    @click="emit('open', node.path)" @contextmenu.prevent="menu"
  >
    <svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linejoin="round">
      <path d="M5 2.75h9l5 5v13.5H5z M14 3v5h5M8 12h8M8 16h6" />
    </svg>
    <span>{{ node.name }}</span>
    <i v-if="node.path === current" class="example-mark" title="使用中">✓</i>
  </button>
  <div v-if="node.children.length" class="example-branch" :inert="folded.has(node.path)">
    <div>
      <ExampleFolder
        v-for="child in node.children" :key="child.path"
        :node="child" :current="current" :selected="selected" :folded="folded" :depth="(depth ?? 0) + 1"
        @open="emit('open', $event)" @toggle="emit('toggle', $event)"
        @menu="(target, point) => emit('menu', target, point)"
      />
    </div>
  </div>
</template>

<style scoped>
.example-root { position: relative; }

.example-row {
  width: 100%;
  height: 34px;
  margin-bottom: 2px;
  gap: 7px;
  border-radius: 10px;
  justify-content: flex-start;
  font-size: 13px;
  text-align: left;
}

.example-row span { flex: 1; overflow: hidden; text-overflow: ellipsis; }
.example-row svg { flex: none; width: 17px; height: 17px; }
.example-row .example-arrow { width: 14px; height: 14px; }
.example-file { color: #465164; }
.example-file.selected { background: linear-gradient(#232833, #141820); color: white; }
.example-root .example-row { padding-right: 40px; font-weight: 600; }
.example-mark { width: 16px; height: 16px; border-radius: 50%; background: linear-gradient(135deg,#20dce7,#4174ef,#893ee5,#ff56ac); color: white; font-size: 12px; text-align: center; font-style: normal; }
.example-add { position: absolute; top: 3px; right: 2px; width: 28px; height: 28px; padding: 0; color: #606d80; }
.example-branch { display: grid; grid-template-rows: 1fr; opacity: 1; transition: grid-template-rows 200ms cubic-bezier(.2, 0, 0, 1), opacity 200ms; }
.example-branch > div { min-height: 0; overflow: hidden; }
.example-branch[inert] { grid-template-rows: 0fr; opacity: 0; }
.example-arrow { transition: transform 200ms cubic-bezier(.2, 0, 0, 1); }
[aria-expanded=true] .example-arrow { transform: rotate(90deg); }

@media (max-height: 800px) {
  .example-row { height: 31px; margin-bottom: 1px; }
  .example-add { top: 2px; }
}
</style>
