<script setup lang="ts">
import { ref } from 'vue'
import {
  LibraryChangeMode,
  Service,
  type LibraryState,
} from '../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager'
import ManagerDialog from '../ui/ManagerDialog.vue'

const emit = defineEmits<{
  initialized: [state: LibraryState]
  notify: [message: string, error?: boolean]
}>()

const open = ref(true)
const pending = ref(false)
const error = ref('')

function show() {
  error.value = ''
  open.value = true
}

function close() {
  if (pending.value) return
  open.value = false
  error.value = ''
}

async function chooseFolder() {
  if (pending.value) return
  pending.value = true
  error.value = ''
  try {
    const result = await Service.ChooseLibrary({
      libraryId: '',
      mode: LibraryChangeMode.LibraryInitialize,
    })
    if (result.error) {
      error.value = result.error.message
      return
    }
    if (result.value?.cancelled) return
    if (!result.value?.state) {
      error.value = '未能确认提示词库已初始化，请重试。'
      return
    }
    open.value = false
    emit('initialized', result.value.state)
    emit('notify', '已启用默认元提示词')
  } catch {
    error.value = '无法连接管理程序，请重试。'
  } finally {
    pending.value = false
  }
}

defineExpose({ show })
</script>

<template>
  <div class="first-use-empty">
    <h3>尚未选择存储目录</h3>
    <button class="primary" type="button" @click="show">选择文件夹</button>
  </div>

  <ManagerDialog
    :open="open"
    label="选择存储目录"
    variant="library"
    @cancel="close"
  >
    <section class="first-use-dialog" :aria-busy="pending">
      <div class="first-use-title">
        <h3>选择存储目录</h3>
        <button
          class="first-use-close"
          type="button"
          aria-label="关闭"
          :disabled="pending"
          @click="close"
        >×</button>
      </div>
      <p>将启用默认元提示词。若同名文件比内置版本更早修改且大小不同，将直接覆盖。自定义内容请先另存。</p>
      <label for="first-use-destination">目标文件夹</label>
      <button
        id="first-use-destination"
        class="first-use-destination"
        type="button"
        aria-haspopup="dialog"
        :disabled="pending"
        @click="chooseFolder"
      >请选择文件夹</button>
      <p v-if="error" class="first-use-error" role="alert">{{ error }}</p>
      <footer>
        <button type="button" :disabled="pending" @click="close">取消</button>
      </footer>
    </section>
  </ManagerDialog>
</template>

<style scoped>
.first-use-empty {
  margin: 18vh auto;
  text-align: center;
}

.first-use-empty h3 {
  margin: 0;
  font-size: 17px;
}

.first-use-empty button {
  margin: 18px auto;
}

.first-use-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 9px;
}

.first-use-dialog h3 {
  margin: 0;
  font-size: 19px;
}

.first-use-dialog p {
  line-height: 1.7;
  color: #616b79;
  overflow-wrap: anywhere;
}

.first-use-close {
  margin: 0;
  padding: 3px 9px;
  color: #566173;
  font-size: 19px;
}

.first-use-dialog label {
  display: block;
  margin-top: 16px;
}

.first-use-destination {
  display: flex;
  justify-content: space-between;
  width: 100%;
  margin: 9px 0 0;
  padding: 11px 14px;
  background: #0f172a0a;
  border-color: #0f172a12;
}

.first-use-destination::after {
  width: 6px;
  height: 6px;
  margin: 0 3px 3px;
  border: solid currentColor;
  border-width: 0 1.5px 1.5px 0;
  content: '';
  transform: rotate(45deg);
}

.first-use-destination:focus-visible {
  border-color: #3b82f6a6;
  background: #3b82f614;
  outline: none;
}

.first-use-dialog .first-use-error {
  color: #991b1b;
}

.first-use-dialog footer {
  display: flex;
  justify-content: flex-end;
  gap: 9px;
  margin-top: 20px;
}

.first-use-dialog footer button {
  margin: 0;
  padding: 6px 11px;
  font-size: 13px;
}
</style>
