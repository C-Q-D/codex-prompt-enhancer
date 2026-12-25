<script setup lang="ts">
import { nextTick, onMounted, ref, shallowRef } from "vue";
import { Events } from "@wailsio/runtime";
import {
  ErrorCode,
  Service,
  type LibrarySnapshot,
  type PromptDocument,
  type Result,
} from "../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager";

const library = shallowRef<LibrarySnapshot>();
const document = shallowRef<PromptDocument>();
const preview = ref<HTMLElement>();
const error = ref("");
const loading = ref(false);

function requireValue<T>(result: Result<T>): T {
  if (result.error) {
    throw new Error(result.error.message);
  }
  if (result.value === null) {
    throw new Error("示例数据为空。");
  }
  return result.value;
}

async function loadExample() {
  loading.value = true;
  error.value = "";

  try {
    const status = requireValue(await Service.LibraryStatus());
    library.value = requireValue(await Service.ScanLibrary(status.libraryId));
    document.value = requireValue(await Service.ReadPrompt({
      libraryId: status.libraryId,
      path: status.active.path,
    }));
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : "无法读取工程示例。";
  } finally {
    loading.value = false;
  }
}

onMounted(async () => {
  await loadExample();

  if (!new URLSearchParams(location.search).has("verify-example")) {
    return;
  }

  try {
    await nextTick();
    if (error.value || !library.value || !document.value || !preview.value) {
      throw new Error(error.value || "示例文件未呈现。");
    }
    if (preview.value.textContent !== document.value.markdown ||
        !library.value.prompts?.some((prompt) => prompt.path === document.value?.file.path)) {
      throw new Error("示例视图与 Go 返回的内容不一致。");
    }
    const active = requireValue(await Service.ReadActivePrompt());
    if (active.file.path !== document.value.file.path || active.version !== document.value.version) {
      throw new Error("读取当前文件时返回了不同的文件或版本。");
    }
    const missing = await Service.ReadPrompt({
      libraryId: library.value.library.libraryId,
      path: "不存在.md",
    });
    if (missing.value !== null || missing.error?.code !== ErrorCode.ErrorNotFound) {
      throw new Error("读取不存在的文件时未返回预期的错误。");
    }
    await Events.Emit("manager-example:verified", "ok");
  } catch (cause) {
    await Events.Emit("manager-example:verified", String(cause));
  }
});
</script>

<template>
  <header>
    <h1>提示词库工程示例</h1>
    <p v-if="library">{{ library.library.root }}</p>
  </header>
  <p v-if="loading" role="status">正在读取示例…</p>
  <div v-else-if="error" role="alert">
    <p>{{ error }}</p>
    <button type="button" @click="loadExample">重试</button>
  </div>
  <main v-else-if="library">
    <aside aria-label="示例目录">
      <ul>
        <li v-for="directory in library.directories" :key="directory.path">{{ directory.name }}</li>
      </ul>
    </aside>
    <section aria-label="示例内容">
      <ul>
        <li v-for="prompt in library.prompts" :key="prompt.path">{{ prompt.name }}</li>
      </ul>
      <pre v-if="document" ref="preview">{{ document.markdown }}</pre>
    </section>
  </main>
</template>

<style scoped>
header,
main {
  padding: 1rem;
}

main {
  display: grid;
  grid-template-columns: minmax(8rem, 1fr) 3fr;
  gap: 1rem;
}

aside {
  border-inline-end: 1px solid currentColor;
}

pre {
  white-space: pre-wrap;
}
</style>
