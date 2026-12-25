<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";
import type { Directory, EntryRef, MoveEntryRequest, Result } from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/models";
import { parentDirectory } from "../browser/useLibraryBrowser";
import ManagerDialog from "../ui/ManagerDialog.vue";
import ManagerIcon from "../ui/ManagerIcon.vue";
import type { OrganizeAction } from "./organize";

const props = defineProps<{
  action?: OrganizeAction | null;
  directories: Directory[];
  directoryLabel: (path: string) => string;
  createDirectory: (parent: EntryRef, name: string) => Promise<Result<EntryRef>>;
  moveEntry: (request: MoveEntryRequest) => Promise<Result<EntryRef>>;
  notify: (message: string, error?: boolean) => void;
}>();
const emit = defineEmits<{
  close: [];
  created: [entry: EntryRef];
  moved: [before: EntryRef, after: EntryRef];
  recheck: [libraryId: string];
}>();

const input = ref<HTMLInputElement>();
const name = ref("");
const pending = ref(false);
defineExpose({ pending });
const isFile = computed(() => props.action?.directory === false);
const parent = computed(() => {
  const action = props.action;
  if (!action) return "";
  return action.kind === "create-directory" ? action.entry.path : parentDirectory(action.entry.path);
});
const title = computed(() => {
  const action = props.action;
  if (!action) return "";
  if (action.kind === "create-directory") return "新建子文件夹";
  if (action.kind === "move") return `移动「${displayName(action)}」`;
  return action.directory ? "重命名" : "重命名元提示词";
});
const targets = computed(() => {
  const action = props.action;
  if (action?.kind !== "move") return [];
  const source = action.entry.path.toLowerCase();
  const currentParent = parent.value.toLowerCase();
  const children = new Map<string, Directory[]>();
  for (const directory of props.directories) {
    const parentPath = parentDirectory(directory.path);
    const siblings = children.get(parentPath) ?? [];
    siblings.push(directory);
    children.set(parentPath, siblings);
  }
  const options: string[] = [];
  function include(path: string) {
    const folded = path.toLowerCase();
    if (action?.directory && (folded === source || folded.startsWith(source + "/"))) return;
    if (folded !== currentParent) options.push(path);
    for (const child of children.get(path) ?? []) include(child.path);
  }
  include("");
  return options;
});

function baseName(path: string): string {
  return path.slice(path.lastIndexOf("/") + 1);
}

function join(directory: string, leaf: string): string {
  return directory ? directory + "/" + leaf : leaf;
}

function displayName(action: OrganizeAction): string {
  const leaf = baseName(action.entry.path);
  return action.directory ? leaf : leaf.replace(/\.md$/i, "");
}

watch(() => props.action, async (action) => {
  name.value = action?.kind === "rename" ? displayName(action) : "";
  if (!action || action.kind === "move") return;
  await nextTick();
  input.value?.focus();
  input.value?.select();
});

function close() {
  if (!pending.value) emit("close");
}

async function apply(action: OrganizeAction, request: () => Promise<Result<EntryRef>>, successMessage?: string) {
  if (pending.value) return;
  pending.value = true;
  try {
    const result = await request();
    if (props.action !== action) return;
    if (result.error) {
      let message = result.error.message;
      if (result.error.code === "already_exists") {
        const item = action.directory ? "文件夹" : "文件";
        message = action.kind === "move" ? `目标位置已有同名${item}` : `此处已有同名${item}，请更换名称`;
      }
      props.notify(message, true);
      if (result.value && action.kind !== "create-directory") {
        emit("moved", action.entry, result.value);
        emit("close");
      } else {
        if (result.error.code === "config_write_failed") emit("recheck", action.entry.libraryId);
        input.value?.focus();
      }
      return;
    }
    if (!result.value) {
      props.notify("无法确认操作结果，请刷新提示词库后重试。", true);
      emit("recheck", action.entry.libraryId);
      return;
    }
    if (action.kind === "create-directory") emit("created", result.value);
    else emit("moved", action.entry, result.value);
    if (successMessage) props.notify(successMessage);
    emit("close");
  } catch {
    if (props.action !== action) return;
    props.notify("无法确认操作结果，请刷新提示词库后重试。", true);
    emit("recheck", action.entry.libraryId);
  } finally {
    pending.value = false;
  }
}

function submit() {
  const action = props.action;
  if (!action || action.kind === "move" || pending.value) return;
  let leaf = name.value.trim();
  if (!action.directory) leaf = leaf.replace(/\.md$/i, "").trim();
  if (!leaf || /[\\/:*?"<>|\x00-\x1F]/.test(leaf) || leaf.endsWith(".")) {
    props.notify(action.directory ? "请输入有效的文件夹名称" : "请输入有效的名称", true);
    input.value?.focus();
    return;
  }
  if (action.kind === "create-directory") {
    void apply(action, () => props.createDirectory(action.entry, leaf));
    return;
  }
  const extension = action.directory ? "" : baseName(action.entry.path).slice(-3);
  const newPath = join(parent.value, leaf + extension);
  void apply(action, () => props.moveEntry({ entry: action.entry, newPath }), `已重命名为「${leaf}」`);
}

function moveTo(directory: string) {
  const action = props.action;
  if (action?.kind !== "move") return;
  const newPath = join(directory, baseName(action.entry.path));
  const destination = directory ? baseName(directory) : props.directoryLabel("");
  void apply(action, () => props.moveEntry({ entry: action.entry, newPath }), `已移动到「${destination}」`);
}
</script>

<template>
  <ManagerDialog :open="!!action" :label="title" @cancel="close">
    <template v-if="action?.kind === 'move'">
      <h3>{{ title }}</h3>
      <p>选择目标文件夹</p>
      <div class="move-targets">
        <button v-for="target in targets" :key="target" type="button" :disabled="pending" @click="moveTo(target)">
          <ManagerIcon name="folder" />
          {{ directoryLabel(target) }}
        </button>
        <template v-if="!targets.length">暂无其他可用文件夹</template>
      </div>
      <footer>
        <span class="fill"></span>
        <button type="button" :disabled="pending" @click="close">取消</button>
      </footer>
    </template>
    <form v-else-if="action" @submit.prevent="submit">
      <h3>{{ title }}</h3>
      <p>{{ directoryLabel(parent) }}</p>
      <input ref="input" v-model="name" required maxlength="80" :readonly="pending"
        :placeholder="isFile ? '元提示词名称' : '文件夹名称'"
        :aria-label="isFile ? '元提示词名称' : '文件夹名称'" />
      <footer>
        <span class="fill"></span>
        <button type="button" :disabled="pending" @click="close">取消</button>
        <button type="submit" class="primary" :disabled="pending">{{ action.kind === "rename" ? "保存" : "新建" }}</button>
      </footer>
    </form>
  </ManagerDialog>
</template>

<style scoped>
form > footer > button {
  margin-top: 24px;
}

.move-targets {
  max-height: 50vh;
  overflow: auto;
  margin: 12px 0;
}

.move-targets button {
  width: 100%;
  justify-content: flex-start;
  margin: 2px 0;
  white-space: normal;
  text-align: left;
  overflow-wrap: anywhere;
}
</style>
