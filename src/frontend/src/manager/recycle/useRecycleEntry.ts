import { ref, shallowRef } from "vue";
import type { EntryRef, Result } from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/models";

type RecycleKind = "file" | "directory";

export interface RecycleTarget {
  entry: EntryRef;
  kind: RecycleKind;
  label: string;
}

interface RecycleOptions {
  libraryId: () => string;
  activePath: () => string | undefined;
  editedFile: () => EntryRef | null | undefined;
  checkCanRecycle: () => Promise<boolean>;
  recycleEntry: (entry: EntryRef) => Promise<Result<EntryRef>>;
  afterRecycle: (entry: EntryRef, affectedEditor: boolean) => Promise<void>;
  notify: (message: string, error?: boolean) => void;
}

function includesPath(entry: EntryRef, kind: RecycleKind, otherPath: string) {
  const path = entry.path.toLowerCase();
  const other = otherPath.toLowerCase();
  return other === path || kind === "directory" && other.startsWith(path + "/");
}

export function useRecycleEntry(options: RecycleOptions) {
  const pending = shallowRef<RecycleTarget | null>(null);
  const busy = ref(false);
  const error = ref("");

  function protection(entry: EntryRef, kind: RecycleKind): string {
    if (!entry.path) return "提示词库根目录不能删除。";
    const active = options.activePath();
    if (!active || !includesPath(entry, kind, active)) return "";
    return kind === "directory"
      ? "包含使用中的元提示词，请先切换到此文件夹之外的元提示词。"
      : "此元提示词正在使用，请先切换到另一份元提示词。";
  }

  function affectedEditor(entry: EntryRef, kind: RecycleKind): boolean {
    const edited = options.editedFile();
    return edited?.libraryId === entry.libraryId && includesPath(entry, kind, edited.path);
  }

  async function request(entry: EntryRef, kind: RecycleKind, label: string) {
    if (pending.value || busy.value || entry.libraryId !== options.libraryId()) return;

    const reason = protection(entry, kind);
    if (reason) {
      options.notify(reason, true);
      return;
    }

    busy.value = true;
    try {
      if (affectedEditor(entry, kind) && !(await options.checkCanRecycle())) return;
      if (entry.libraryId !== options.libraryId()) return;
      error.value = "";
      pending.value = { entry, kind, label };
    } finally {
      busy.value = false;
    }
  }

  function cancel() {
    if (busy.value) return;
    pending.value = null;
    error.value = "";
  }

  async function confirm() {
    const target = pending.value;
    if (!target || busy.value) return;

    busy.value = true;
    error.value = "";
    try {
      const affected = affectedEditor(target.entry, target.kind);
      const result = await options.recycleEntry(target.entry);
      if (result.error || !result.value) {
        error.value = result.error?.message ?? "无法移入 Windows 回收站，请重试。";
        return;
      }
      pending.value = null;
      options.notify("已移入回收站");
      try {
        await options.afterRecycle(result.value, affected);
      } catch {
        options.notify("已移入回收站，但无法刷新提示词库，请重新读取。", true);
      }
    } catch {
      error.value = "无法确认回收结果，请刷新提示词库后检查。";
    } finally {
      busy.value = false;
    }
  }

  return { pending, busy, error, protection, request, cancel, confirm };
}
