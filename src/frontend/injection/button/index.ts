import { actionHints, actionIcon, actionLabels, manageItem, mouseIcon } from "./appearance";
import css from "./button.css?raw";

export type PromptButtonAction = "optimize" | "cancel" | "restore";
export type PromptButtonState = PromptButtonAction | "disabled";

export interface PromptButtonOptions {
  onAction(action: PromptButtonAction): void | Promise<void>;
  onManage(): void | Promise<void>;
}

export interface PromptButton {
  readonly element: HTMLElement;
  setState(state: PromptButtonState): void;
  setProgressVisible(visible: boolean, message?: string): void;
  showError(message: string): void;
  clearError(): void;
  destroy(): void;
}

const activeButton = Symbol.for("codex-prompt-enhancer.active-button");
type InjectionDocument = Document & { [activeButton]?: PromptButton };

const dictationLabels = new Set([
  "听写", "开始听写", "停止听写", "dictate", "dictation",
  "start dictation", "stop dictation",
]);
const actionLabels = new Set(["发送", "停止", "send", "stop"]);

function findVisibleButtonByLabels(composer: HTMLElement, labels: Set<string>): HTMLButtonElement | null {
  const candidates = Array.from(composer.querySelectorAll<HTMLButtonElement>("button[aria-label]"))
    .filter((button) => labels.has(button.getAttribute("aria-label")!.trim().toLowerCase())
      && button.getClientRects().length > 0
      && button.ownerDocument.defaultView?.getComputedStyle(button).visibility === "visible"
      && !button.closest('[hidden], [inert], [aria-hidden="true"]'));
  return candidates.length === 1 ? candidates[0] : null;
}

export function findDictationButton(composer: HTMLElement): HTMLButtonElement | null {
  return findVisibleButtonByLabels(composer, dictationLabels) ?>
    findVisibleButtonByLabels(composer, actionLabels);
}

function closePopover(popover: HTMLElement): void {
  if (popover.matches(":popover-open")) popover.hidePopover();
}

function positionPopover(popover: HTMLElement, anchor: HTMLElement): void {
  const rect = anchor.getBoundingClientRect();
  const viewport = anchor.ownerDocument.documentElement;
  const margin = 8;
  const gap = 8;
  const width = popover.offsetWidth;
  const height = popover.offsetHeight;
  const above = rect.top - gap - height;
  const aboveFits = above >= margin;
  const left = rect.right + 18 - width;
  const top = aboveFits ? above : rect.bottom + gap;
  popover.dataset.placement = aboveFits ? "above" : "below";
  popover.style.left = `${Math.max(margin, Math.min(left, viewport.clientWidth - width - margin))}px`;
  popover.style.top = `${Math.max(margin, Math.min(top, viewport.clientHeight - height - margin))}px`;
}

export function mountPromptButton(dictation: HTMLButtonElement, options: PromptButtonOptions): PromptButton {
  const doc: InjectionDocument = dictation.ownerDocument;
  if (!doc.defaultView || !dictation.isConnected) throw new Error("听写按钮尚未就绪。");
  const view = doc.defaultView;
  doc[activeButton]?.destroy();

  const host = doc.createElement("span");
  host.dataset.codexPromptEnhancerButton = "";
  const root = host.attachShadow({ mode: "open" });
  const stylesheet = new view.CSSStyleSheet();
  stylesheet.replaceSync(css);
  root.adoptedStyleSheets = [stylesheet];
  root.innerHTML = `
    <button class="action" type="button" aria-haspopup="menu" aria-expanded="false" aria-controls="menu"></button>
    <div class="hint" popover="manual" aria-hidden="true">
      <span>${mouseIcon(false)}<bdi></bdi></span>
      <span>${mouseIcon(true)}管理元提示词</span>
    </div>
    <div class="menu" id="menu" popover="manual" role="menu" aria-label="元提示词">
      <button type="button" role="menuitem" tabindex="-1">${manageItem}</button>
    </div>
    <div class="error" popover="manual" aria-hidden="true"></div>
    <div class="announcement" role="status"></div>`;
  const trigger = root.querySelector<HTMLButtonElement>(".action")!;
  const hint = root.querySelector<HTMLElement>(".hint")!;
  const hintText = hint.querySelector("bdi")!;
  const menu = root.querySelector<HTMLElement>(".menu")!;
  const manage = menu.querySelector<HTMLButtonElement>("button")!;
  const error = root.querySelector<HTMLElement>(".error")!;
  const announcement = root.querySelector<HTMLElement>(".announcement")!;
  dictation.before(host);

  const events = new AbortController();
  const { signal } = events;
  let state: PromptButtonState | undefined;
  let progressVisible = false;
  let hintTimer = 0;
  let errorTimer = 0;
  let positionFrame: number | null = null;
  let actionVersion = 0;
  let focusBeforeMenu: HTMLElement | null = null;

  function hideHint(): void {
    view.clearTimeout(hintTimer);
    closePopover(hint);
  }

  function scheduleHint(): void {
    hideHint();
    if (progressVisible || menu.matches(":popover-open") || error.matches(":popover-open")) return;
    hintTimer = view.setTimeout(() => {
      if (!host.isConnected || !trigger.matches(":hover, :focus-visible")) return;
      hint.showPopover();
      positionPopover(hint, trigger);
    }, 320);
  }

  function closeMenu(restoreFocus = false): void {
    const previousFocus = focusBeforeMenu;
    focusBeforeMenu = null;
    closePopover(menu);
    trigger.setAttribute("aria-expanded", "false");
    if (restoreFocus) {
      (previousFocus?.isConnected ? previousFocus : trigger).focus({ preventScroll: true });
    }
    hideHint();
  }

  function openMenu(input: "mouse" | "keyboard"): void {
    hideHint();
    menu.dataset.input = input;
    if (!menu.matches(":popover-open")) {
      const active = root.activeElement ?? doc.activeElement;
      focusBeforeMenu = active instanceof view.HTMLElement && active !== doc.body ? active : trigger;
      menu.showPopover();
    }
    positionPopover(menu, trigger);
    trigger.setAttribute("aria-expanded", "true");
    manage.focus({ preventScroll: true });
  }

  function clearError(): void {
    view.clearTimeout(errorTimer);
    closePopover(error);
    error.textContent = "";
    announcement.textContent = "";
  }

  function showError(message: string): void {
    if (!host.isConnected || signal.aborted) return;
    clearError();
    if (!message.trim()) return;
    hideHint();
    error.textContent = message;
    announcement.textContent = message;
    error.showPopover();
    positionPopover(error, trigger);
    errorTimer = view.setTimeout(clearError, 8_000);
  }

  async function invoke(callback: () => void | Promise<void>, failure: string): Promise<void> {
    const version = ++actionVersion;
    clearError();
    try {
      await callback();
    } catch {
      if (version === actionVersion) showError(failure);
    }
  }

  trigger.addEventListener("pointerenter", scheduleHint, { signal });
  trigger.addEventListener("pointerleave", () => {
    if (!trigger.matches(":focus-visible")) hideHint();
  }, { signal });
  trigger.addEventListener("focus", () => {
    if (trigger.matches(":focus-visible")) scheduleHint();
  }, { signal });
  trigger.addEventListener("blur", () => {
    if (!trigger.matches(":hover")) hideHint();
  }, { signal });
  function preserveFocus(event: PointerEvent): void {
    // Suppress the mouse focus change while allowing the subsequent click.
    event.preventDefault();
    event.stopPropagation();
  }

  trigger.addEventListener("pointerdown", preserveFocus, { signal });
  trigger.addEventListener("click", (event) => {
    event.stopPropagation();
    if (menu.matches(":popover-open")) {
      closeMenu(true);
      return;
    }
    const action = state;
    if (action && action !== "disabled") {
      void invoke(() => options.onAction(action), `${actionLabels[action]}失败，请重试。`);
    }
  }, { signal });
  trigger.addEventListener("contextmenu", (event) => {
    event.preventDefault();
    event.stopPropagation();
    openMenu("mouse");
  }, { signal });
  trigger.addEventListener("keydown", (event) => {
    if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) {
      event.preventDefault();
      event.stopPropagation();
      openMenu("keyboard");
    } else if (event.key === "Enter" || event.key === " ") {
      if (event.repeat) event.preventDefault();
      event.stopPropagation();
    }
  }, { signal });
  trigger.addEventListener("keyup", (event) => {
    if (event.key === "Enter" || event.key === " ") event.stopPropagation();
  }, { signal });
  manage.addEventListener("pointerdown", preserveFocus, { signal });
  manage.addEventListener("click", (event) => {
    event.stopPropagation();
    closeMenu(true);
    void invoke(() => options.onManage(), "无法打开元提示词管理，请重试。");
  }, { signal });
  manage.addEventListener("keydown", (event) => {
    menu.dataset.input = "keyboard";
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      closeMenu(true);
    } else if (["ArrowUp", "ArrowDown", "Home", "End"].includes(event.key)) {
      event.preventDefault();
      event.stopPropagation();
    } else if (event.key === "Enter" || event.key === " ") {
      event.stopPropagation();
    }
  }, { signal });
  manage.addEventListener("keyup", (event) => {
    if (event.key === "Enter" || event.key === " ") event.stopPropagation();
  }, { signal });
  manage.addEventListener("focusout", () => queueMicrotask(() => {
    if (root.activeElement !== manage) closeMenu();
  }), { signal });
  doc.addEventListener("pointerdown", (event) => {
    if (!event.composedPath().includes(host)) closeMenu();
  }, { capture: true, signal });
  doc.addEventListener("keydown", (event) => {
    if (event.key === "Escape") hideHint();
  }, { capture: true, signal });
  view.addEventListener("blur", () => closeMenu(), { signal });

  function viewportChanged(event: Event): void {
    if (menu.matches(":popover-open")) closeMenu();
    if (positionFrame !== null) return;
    const target = event.target;
    if (event.type === "scroll" && target !== doc
      && !(target instanceof view.Element && target.contains(host))) return;
    if (!hint.matches(":popover-open") && !error.matches(":popover-open")) return;
    positionFrame = view.requestAnimationFrame(() => {
      positionFrame = null;
      if (hint.matches(":popover-open")) {
        if (trigger.matches(":hover, :focus-visible")) positionPopover(hint, trigger);
        else hideHint();
      }
      if (error.matches(":popover-open")) positionPopover(error, trigger);
    });
  }

  doc.addEventListener("scroll", viewportChanged, { capture: true, passive: true, signal });
  view.addEventListener("resize", viewportChanged, { signal });

  const handle: PromptButton = {
    element: host,
    setState(next) {
      if (next === state || signal.aborted) return;
      state = next;
      trigger.dataset.state = next;
      trigger.setAttribute("aria-label", actionLabels[next]);
      trigger.setAttribute("aria-disabled", String(next === "disabled"));
      trigger.setAttribute("aria-description", `${actionHints[next]}\u3002\u53ef\u6253\u5f00\u7ba1\u7406\u5143\u63同\u63d\u7684\u83dc\u5355\u3002`);
      trigger.innerHTML = actionIcon(next);
      hintText.textContent = actionHints[next];
      if (hint.matches(":popover-open")) positionPopover(hint, trigger);
    },
    setProgressVisible(visible, message) {
      if (visible && !progressVisible) hideHint();
      progressVisible = visible;
      if (visible && message !== undefined && message === error.textContent) closePopover(error);
    },
    showError,
    clearError,
    destroy() {
      if (signal.aborted) return;
      events.abort();
      if (positionFrame !== null) view.cancelAnimationFrame(positionFrame);
      closeMenu();
      clearError();
      host.remove();
      if (doc[activeButton] === handle) delete doc[activeButton];
    },
  };
  handle.setState("disabled");
  doc[activeButton] = handle;
  return handle;
}
