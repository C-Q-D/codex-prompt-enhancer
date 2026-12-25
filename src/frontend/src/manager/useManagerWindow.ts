import { onMounted, onUnmounted } from "vue";
import { Events } from "@wailsio/runtime";
import { ManagerRefresh } from "../../bindings/events";
import type { RefreshNotice } from "../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager";
import type { CheckCanLeave } from "./leave";
import { notify } from "./ui/notify";

export function useManagerWindow(checkCanLeave: CheckCanLeave, refresh: (notice: RefreshNotice) => void) {
  let checking = false;
  let stopClose: (() => void) | undefined;
  let stopRefresh: (() => void) | undefined;

  onMounted(() => {
    stopClose = Events.On("manager:close-request", async (event) => {
      if (checking || typeof event.data !== "string") return;
      checking = true;
      let allowed = false;
      try {
        allowed = await checkCanLeave("close-window");
      } catch {
        notify("无法确认未保存的修改。请重试。", true);
      }
      try {
        await Events.Emit(allowed ? "manager:close-allowed" : "manager:close-cancelled", event.data);
      } catch {
        notify("无法完成关窗操作。请重试。", true);
      } finally {
        checking = false;
      }
    });
    stopRefresh = Events.On(ManagerRefresh, (event) => refresh(event.data));
    void Events.Emit("manager:mounted").catch(() => notify("无法连接管理窗口。请重新打开窗口。", true));
  });

  onUnmounted(() => {
    stopClose?.();
    stopRefresh?.();
  });
}
