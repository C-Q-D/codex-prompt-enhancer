import type { ProgressSnapshot, SessionIdentity } from "../bridge";
import type { PromptButton } from "../button/index";
import { createProgressFrame } from "../progress/model";
import { createProgressView } from "../progress/view";

export interface TimedProgress {
  requestId: string;
  snapshot: ProgressSnapshot;
  receivedAt: number;
  cancelledAt?: number;
  message?: string;
  replayOnly?: boolean;
}

// The bridge listener only stages the latest snapshot. DOM work is coalesced
// into the next animation frame, outside the delivery and writeback path.
export function createProgressDisplay() {
  let target: { composer: HTMLElement; button: PromptButton; kind: SessionIdentity["kind"] } | null = null;
  let data: TimedProgress | undefined;
  let view: ReturnType<typeof createProgressView> | undefined;
  let animation: number | undefined;
  let timer: number | undefined;
  let replay = false;
  let inspecting = false;
  let failedRequest: string | undefined;
  let hideAt = 0;
  let settling = false;

  function cancelUpdates() {
    if (timer !== undefined) window.clearTimeout(timer);
    if (animation !== undefined) cancelAnimationFrame(animation);
    timer = animation = undefined;
  }

  function close() {
    cancelUpdates();
    inspecting = false;
    const old = view;
    view = undefined;
    if (!old) return;
    target?.button.setProgressVisible(false);
    try {
      old.destroy();
    } catch (error) {
      console.warn("Unable to release optimization progress view", error);
    }
  }

  function schedule() {
    if (settling) {
      if (document.hidden) unbind();
      return;
    }
    if (animation !== undefined) return;
    if (timer !== undefined) window.clearTimeout(timer);
    timer = undefined;
    if (!target || !data || document.hidden || failedRequest === data.requestId) {
      close();
      return;
    }
    animation = requestAnimationFrame(paint);
  }

  function hold() {
    inspecting = true;
    schedule();
  }

  function release() {
    inspecting = false;
    hideAt = performance.now() + 250;
    schedule();
  }

  function paint() {
    animation = undefined;
    if (!target || !data || document.hidden || !target.composer.isConnected) {
      close();
      return;
    }
    const { snapshot, receivedAt, message, cancelledAt } = data;
    const now = performance.now();
    const cancelled = cancelledAt !== undefined;
    const autoHide = cancelled || (!replay && !inspecting && (snapshot.phase === "completed" || snapshot.phase === "failed"));
    const deadline = data.replayOnly ? 0 : receivedAt + (snapshot.phase === "failed" ? 8000 : 2000);
    const remaining = (cancelled ? cancelledAt + 1000 : Math.max(hideAt, deadline)) - now;
    if (autoHide && remaining <= 0) {
      close();
      return;
    }
    try {
      if (!view) {
        view = createProgressView(target.composer);
        view.element.addEventListener("pointerenter", hold);
        view.element.addEventListener("pointerleave", release);
        view.element.addEventListener("focusin", hold);
        view.element.addEventListener("focusout", release);
      }
      view.update(createProgressFrame(target.kind, snapshot, (cancelledAt ?? now) - receivedAt, message, cancelled));
      target.button.setProgressVisible(true, message);
      if (autoHide) timer = window.setTimeout(schedule, remaining);
      else if (snapshot.phase === "running") timer = window.setTimeout(schedule, 100);
    } catch (error) {
      // A broken canvas must not prevent applying, restoring or cancelling.
      failedRequest = data.requestId;
      close();
      console.warn("Unable to draw optimization progress", error);
    }
  }

  function enterButton() {
    if (data?.snapshot.phase !== "completed") return;
    replay = true;
    schedule();
  }

  function leaveButton() {
    if (!replay) return;
    replay = false;
    release();
  }

  function unbind() {
    close();
    target?.button.element.removeEventListener("pointerenter", enterButton);
    target?.button.element.removeEventListener("pointerleave", leaveButton);
    target = null;
    data = undefined;
    replay = false;
    hideAt = 0;
    settling = false;
  }

  document.addEventListener("visibilitychange", schedule);
  return {
    sync(composer: HTMLElement | null, button: PromptButton | null, kind?: SessionIdentity["kind"],
        next?: TimedProgress, completing?: string) {
      // The final timings arrive with the write acknowledgement's reply.
      // Freeze the existing panel for one round trip, without holding the write.
      if (view && completing && data?.requestId === completing && target?.composer === composer && target?.button === button) {
        if (!settling) {
          settling = true;
          cancelUpdates();
          timer = window.setTimeout(unbind, 250);
        }
        return;
      }
      settling = false;
      if (target?.composer !== composer || target?.button !== button || data?.requestId !== next?.requestId) unbind();
      if (!composer || !button || !kind || !next || data === next) return;
      if (!target) {
        target = { composer, button, kind };
        button.element.addEventListener("pointerenter", enterButton);
        button.element.addEventListener("pointerleave", leaveButton);
      }
      data = next;
      schedule();
    },
    dispose() {
      document.removeEventListener("visibilitychange", schedule);
      unbind();
    },
  };
}
