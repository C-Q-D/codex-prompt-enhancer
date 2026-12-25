<script setup lang="ts">
import { computed, nextTick, ref } from "vue";
import {
  LibraryChangeMode,
  type LibraryChange,
  type LibraryChangeRequest,
  type LibraryState,
  type Result,
} from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager";
import type { CheckCanLeave } from "../leave";
import ManagerDialog from "../ui/ManagerDialog.vue";
import ManagerStorageDialog from "../ui/ManagerStorageDialog.vue";
import { notify } from "../ui/notify";

type ChangeMode = LibraryChangeMode.LibraryNew | LibraryChangeMode.LibraryMigrate;

const props = defineProps<{
  root: string;
  libraryId: string;
  checkCanLeave: CheckCanLeave;
  chooseLibrary: (request: LibraryChangeRequest) => Promise<Result<LibraryChange>>;
}>();
const emit = defineEmits<{ changed: [state: LibraryState] }>();

const showChoices = ref(false);
const mode = ref<ChangeMode>();
const checking = ref(false);
const busy = ref(false);
const error = ref("");

const migrating = computed(() => mode.value === LibraryChangeMode.LibraryMigrate);
const title = computed(() => migrating.value ? "迁移现有提示词库" : "新建提示词库");

function open() {
  if (busy.value || checking.value) return;
  mode.value = undefined;
  error.value = "";
  showChoices.value = true;
}

function selectMode(choice: ChangeMode) {
  showChoices.value = false;
  mode.value = choice;
}

function close() {
  if (busy.value || checking.value) return;
  showChoices.value = false;
  mode.value = undefined;
  error.value = "";
}

async function chooseFolder() {
  const choice = mode.value;
  if (!choice || busy.value || checking.value) return;
  const libraryId = props.libraryId;
  checking.value = true;
  error.value = "";
  try {
    // Close the storage modal before opening the editor's leave dialog.
    await nextTick();
    if (!await props.checkCanLeave("change-library") || libraryId !== props.libraryId) {
      mode.value = undefined;
      return;
    }
    busy.value = true;
    checking.value = false;
    await nextTick();
    const result = await props.chooseLibrary({ libraryId, mode: choice });
    if (result.error) {
      error.value = result.error.message;
      return;
    }
    if (result.value?.cancelled) return;
    const state = result.value?.state;
    if (!state) {
      error.value = "未能确认存储目录已切换，请重试。";
      return;
    }
    mode.value = undefined;
    emit("changed", state);
    notify(choice === LibraryChangeMode.LibraryMigrate
      ? "已全部复制并切换目录，原文件已保留。"
      : "已启用默认元提示词");
  } catch {
    error.value = "无法确认存储目录是否已切换，请检查当前存储目录。";
  } finally {
    checking.value = false;
    busy.value = false;
  }
}

defineExpose({ open, busy });
</script>

<template>
  <ManagerStorageDialog
    :open="showChoices"
    :path="root"
    can-change
    @cancel="close"
    @create="selectMode(LibraryChangeMode.LibraryNew)"
    @migrate="selectMode(LibraryChangeMode.LibraryMigrate)"
  />
  <ManagerDialog :open="!!mode && !checking" :label="title" variant="library" @cancel="close">
    <div class="row">
      <h3>{{ title }}</h3>
      <span class="fill" />
      <button type="button" class="close" aria-label="关闭" :disabled="busy" @click="close">×</button>
    </div>
    <div class="storage-path">
      <small>当前存储目录</small>
      <div>{{ root }}</div>
    </div>
    <p v-if="migrating">请选择空文件夹。复制完成后将切换到新目录。</p>
    <p v-else>将启用默认元提示词。若同名文件比内置版本更早修改且大小不同，将直接覆盖。自定义内容请先另存。</p>
    <p v-if="error" class="warning" role="alert">{{ error }}</p>
    <footer>
      <button type="button" :disabled="busy" @click="open">返回</button>
      <button type="button" class="primary" aria-haspopup="dialog" :disabled="busy" @click="chooseFolder">
        {{ busy ? "正在处理…" : migrating ? "复制并切换" : "选择并启用" }}
      </button>
    </footer>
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
</style>
