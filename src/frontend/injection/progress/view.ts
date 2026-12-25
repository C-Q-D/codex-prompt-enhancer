import type { ProgressFrame } from "./model";
import { createPainter, colors } from "./paint";
import css from "./view.css?raw";
import inter from "../../src/manager/ui/fonts/inter-400.woff2?inline";

type Group = ProgressFrame["groups"][number];
type Node = Group["items"][number];
const headings = {
  running: "正在优化",
  waiting: "等待写回",
  completed: "优化完成",
  failed: "优化失败",
  cancelled: "已取消",
};
const states = { wait: "等待", now: "执行中", done: "已完成", fail: "失败", halt: "已取消" };
const paths = {
  star: "M10 3Q10 12 2 13Q10 13 10 22Q11 13 19 13Q11 12 10 3Z M19 2V8M16 5H22",
  check: "m5 12 5 5L20 7",
  stop: "M6 6L18 18M18 6L6 18",
};
function symbol(key: keyof typeof paths) {
  return (
    '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="' +
    paths[key] +
    '"/></svg>'
  );
}
function clock(ms: number) {
  return (ms / 1000).toFixed(2) + " s";
}
function stamp(n: Node) {
  return n.status === "wait" ? "—" : n.ms < 1000 ? Math.floor(n.ms) + " ms" : clock(n.ms);
}

// The composer root can span the whole bottom bar. Prefer the rounded surface
// enclosing both the editable area and the toolbar when it exists.
function surface(composer: HTMLElement): HTMLElement {
  const editor = composer.querySelector('.ProseMirror[contenteditable="true"]');
  const toolbar = composer.querySelector("[data-codex-prompt-enhancer-button]");
  for (let el = editor?.parentElement; el && el !== composer; el = el.parentElement) {
    if (!toolbar || !el.contains(toolbar)) continue;
    const style = getComputedStyle(el);
    if (parseFloat(style.borderTopLeftRadius) > 0 && el.getClientRects().length) return el;
  }
  return composer;
}

function centerAt(panel: HTMLElement, mid: number, width: number) {
  const left = Math.max(8, Math.min(panel.ownerDocument.documentElement.clientWidth - width - 8, mid - width / 2));
  panel.style.left = left + "px";
  panel.style.setProperty("--tip", Math.max(18, Math.min(mid - left, width - 18)) + "px");
}

export function createProgressView(composer: HTMLElement) {
  const doc = composer.ownerDocument;
  const win = doc.defaultView!;
  const element = doc.createElement("div");
  element.dataset.codexPromptEnhancerProgress = "";
  const root = element.attachShadow({ mode: "open" });
  const sheet = new win.CSSStyleSheet();
  sheet.replaceSync(css);
  root.adoptedStyleSheets = [sheet];
  root.innerHTML = `<div class="panel" role="group" aria-label="优化进度" popover="manual">
 <div class="summary"><div id="status" class="flex" role="status"></div><time id="sum"></time></div>
 <div id="tiles"></div>
 <div class="foot"><span id="position"></span><span id="progress"></span></div>
 <div class="error" id="problem" role="alert"></div>
 </div><div id="details" role="tooltip" popover="manual"></div>`;
  const panel = root.querySelector<HTMLElement>(".panel")!;
  const tip = root.getElementById("details")!;
  const get = (id: string) => root.getElementById(id)!;
  const motion = win.matchMedia("(prefers-reduced-motion: reduce)");
  const events = new AbortController();
  const { signal } = events;
  let frame: ProgressFrame | undefined;
  let hovered = -1;
  let hideTimer: number | undefined;
  let animation = 0;
  let origin = 0;
  let suspended = false;
  const tiles = colors.map((_, index) => {
    const button = doc.createElement("button");
    button.type = "button";
    button.className = "tile";
    const canvas = doc.createElement("canvas");
    canvas.width = 462;
    canvas.height = 340;
    canvas.setAttribute("aria-hidden", "true");
    button.append(canvas);
    button.onpointerenter = (e) => {
      if (e.pointerType !== "touch") show(index);
    };
    button.onpointerleave = (e) => {
      if (e.pointerType !== "touch") deferHide(index);
    };
    button.onfocus = () => {
      if (button.matches(":focus-visible")) show(index);
    };
    button.onblur = () => deferHide(index);
    button.onmousedown = (e) => e.preventDefault();
    button.onclick = (e) => {
      e.stopPropagation();
      if (e.pointerType === "touch" && hovered === index) hide();
      else show(index);
    };
    get("tiles").append(button);
    return { button, paint: createPainter(canvas, index), cache: "" };
  });

  function open(popover: HTMLElement) {
    if (popover.matches(":popover-open")) return;
    try {
      popover.showPopover();
    } catch (error) {
      destroy();
      throw error;
    }
  }

  function placeTip() {
    if (hovered < 0 || !tip.matches(":popover-open")) return;
    const r = tiles[hovered].button.getBoundingClientRect();
    const h = tip.offsetHeight;
    const below = (hovered >= 3 || r.top < h + 20) && r.bottom + h + 20 <= win.innerHeight;
    centerAt(tip, r.left + r.width / 2, tip.offsetWidth);
    tip.classList.toggle("below", below);
    tip.style.top = Math.max(8, Math.min(win.innerHeight - h - 8, below ? r.bottom + 12 : r.top - h - 12)) + "px";
  }
  const anchor = surface(composer);
  function place() {
    if (signal.aborted || !frame || doc.hidden) return;
    const r = (anchor.isConnected ? anchor : composer).getBoundingClientRect();
    const invisible = !r.width || !r.height || r.bottom <= 0 || r.top >= win.innerHeight;
    if (invisible) {
      suspended = true;
      hide();
      if (panel.matches(":popover-open")) panel.hidePopover();
      stopAnimation();
      return;
    }
    open(panel);
    // New chat puts the project picker above the rounded editor, inside the
    // composer. Include nearby header rows but ignore page-sized wrappers.
    const outer = anchor !== composer ? composer.getBoundingClientRect() : r;
    const top = outer.height > 0 && outer.height < win.innerHeight && r.top - outer.top <= 160
      ? Math.min(r.top, outer.top)
      : r.top;
    const above = top - 23,
      below = win.innerHeight - r.bottom - 23,
      // The decorative arrow sticks out below the panel and contributes to scrollHeight.
      h = panel.classList.contains("compact") ? panel.scrollHeight + 2 : panel.offsetHeight;
    const flip = above < h && below > above;
    const space = Math.max(80, flip ? below : above);
    centerAt(panel, r.left + r.width / 2, panel.offsetWidth);
    panel.classList.toggle("below", flip);
    panel.classList.toggle("compact", space < h);
    panel.style.maxHeight = space < h ? space + "px" : "";
    panel.style.top = Math.max(8, flip ? r.bottom + 15 : top - 15 - Math.min(space, h)) + "px";
    placeTip();
    if (suspended) {
      suspended = false;
      sync();
    }
  }

  function renderDetails() {
    if (!frame || hovered < 0) return;
    const g = frame.groups[hovered];
    tip.style.setProperty("--ink", colors[hovered]);
    const header = doc.createElement("div");
    header.className = "detailhead";
    header.textContent = g.label;
    const total = doc.createElement("time");
    total.textContent = stamp(g);
    header.append(total);
    tip.replaceChildren(header);
    for (const n of g.items) {
      const row = doc.createElement("div");
      row.className = "node " + n.status;
      if (n.status === "done") row.innerHTML = symbol("check");
      else {
        const mark = doc.createElement("b");
        mark.textContent = { now: "●", wait: "○", fail: "!", halt: "×" }[n.status];
        row.append(mark);
      }
      const time = doc.createElement("time");
      time.textContent = stamp(n);
      row.append(n.label, time);
      if ((frame.status === "completed" || frame.status === "failed") && n.status !== "wait") {
        const bar = doc.createElement("i");
        bar.style.width = Math.min(100, (100 * n.ms) / Math.max(1, frame.elapsedMs)) + "%";
        row.append(bar);
      }
      tip.append(row);
    }
  }
  function show(index: number) {
    win.clearTimeout(hideTimer);
    if (!frame || hovered === index || signal.aborted) return;
    hovered = index;
    renderDetails();
    open(tip);
    placeTip();
    if (!motion.matches)
      tip.animate(
        [
          { opacity: 0, transform: "translateY(" + (tip.classList.contains("below") ? -4 : 4) + "px)" },
          { opacity: 1, transform: "none" },
        ],
        { duration: 135, easing: "ease-out" },
      );
    sync();
  }
  function hide() {
    win.clearTimeout(hideTimer);
    if (hovered === -1) return;
    hovered = -1;
    if (tip.matches(":popover-open")) tip.hidePopover();
    sync();
  }
  function deferHide(i: number) {
    if (i !== hovered) return;
    win.clearTimeout(hideTimer);
    hideTimer = win.setTimeout(hide, 115);
  }

  let layoutKey = "";
  let activeIndex = -1;
  function stopAnimation() {
    if (animation) win.cancelAnimationFrame(animation);
    animation = 0;
  }
  function animate(now: number) {
    animation = 0;
    if (
      !frame ||
      activeIndex < 0 ||
      motion.matches ||
      doc.hidden ||
      suspended ||
      signal.aborted ||
      frame.status !== "running"
    )
      return;
    const group = frame.groups[activeIndex];
    tiles[activeIndex].paint(
      group,
      stamp(group),
      hovered === activeIndex,
      (Math.max(0, now - origin) / 1000) % 10,
    );
    animation = win.requestAnimationFrame(animate);
  }
  function sync() {
    if (!frame || doc.hidden || suspended || signal.aborted) {
      stopAnimation();
      return;
    }
    activeIndex = -1;
    const { groups, status, current, elapsedMs } = frame;
    const key = [status, current, frame.message].join("/");
    if (layoutKey !== key) {
      layoutKey = key;
      const items = groups.flatMap((g) => g.items);
      const index = groups.findIndex((g) => g.items.includes(items[current]));
      get("status").innerHTML =
        symbol(
          status === "failed" || status === "cancelled" ? "stop" : status === "completed" ? "check" : "star",
        ) + headings[status];
      const waiting = index === 3 && status === "running" && groups[index].items.length === 1;
      get("position").textContent =
        status === "completed"
          ? "6 个阶段已完成"
          : index + 1 + " / 6 · " + (waiting ? "等待模型响应" : items[current].label);
      get("progress").textContent =
        status === "running" || status === "waiting" ? current + 1 + " / " + items.length + " 节点" : "";
      get("problem").textContent = status === "failed" ? (frame.message ?? "优化失败") : "";
      if (hovered !== -1) {
        renderDetails();
        placeTip();
      }
    }
    get("sum").textContent = clock(elapsedMs);
    groups.forEach((group, i) => {
      const tile = tiles[i];
      const chosen = hovered === i,
        elapsed = stamp(group);
      const moving = group.status === "now" && status === "running" && !motion.matches;
      if (moving) activeIndex = i;
      const cache = [group.status, elapsed, chosen, moving].join("/");
      if (cache === tile.cache) return;
      tile.cache = cache;
      tile.button.setAttribute("aria-label", group.label + " " + states[group.status] + " " + elapsed);
      if (chosen) tile.button.setAttribute("aria-describedby", "details");
      else tile.button.removeAttribute("aria-describedby");
      if (!moving || !animation) tile.paint(group, elapsed, chosen, moving ? (elapsedMs / 1000) % 10 : 0);
    });
    if (hovered !== -1) {
      const group = groups[hovered];
      tip.querySelector("time")!.textContent = stamp(group);
      const timer = tip.querySelector(".now time");
      const step = group.items.find((n) => n.status === "now");
      if (timer && step) timer.textContent = stamp(step);
    }
    if (activeIndex < 0) stopAnimation();
    else if (!animation) animation = win.requestAnimationFrame(animate);
  }

  const resize = new win.ResizeObserver(place);
  const font = new win.FontFace("CPE Progress Inter", "url(" + inter + ")");
  function destroy() {
    if (signal.aborted) return;
    events.abort();
    stopAnimation();
    win.clearTimeout(hideTimer);
    resize.disconnect();
    element.remove();
    doc.fonts.delete(font);
  }

  try {
    tip.onpointerenter = () => win.clearTimeout(hideTimer);
    tip.onpointerleave = () => deferHide(hovered);
    panel.addEventListener("scroll", placeTip, { signal });
    doc.addEventListener(
      "pointerdown",
      (e) => {
        if (!e.composedPath().includes(element)) hide();
      },
      { capture: true, signal },
    );
    doc.addEventListener(
      "keydown",
      (e) => {
        if (e.key === "Escape") hide();
      },
      { capture: true, signal },
    );
    win.addEventListener("blur", hide, { signal });
    win.addEventListener("resize", place, { signal });
    doc.addEventListener("scroll", place, { capture: true, signal });
    doc.addEventListener(
      "visibilitychange",
      () => {
        if (doc.hidden) hide();
        else place();
        sync();
      },
      { signal },
    );
    motion.addEventListener("change", sync, { signal });
    resize.observe(anchor);
    resize.observe(panel);
    if (anchor !== composer) resize.observe(composer);
    doc.body.append(element);
    doc.fonts.add(font);
    void font.load().then(
      () => {
        if (signal.aborted) return;
        for (const tile of tiles) tile.cache = "";
        sync();
      },
      () => {
        /* System Inter or Segoe UI remains available when the document restricts fonts. */
      },
    );
  } catch (error) {
    destroy();
    throw error;
  }

  return {
    element,
    update(next: ProgressFrame) {
      if (signal.aborted) return;
      const initial = !frame;
      const moved = frame?.status !== next.status || frame?.message !== next.message;
      frame = next;
      origin = win.performance.now() - next.elapsedMs;
      sync();
      if (moved) place();
      if (initial && !motion.matches)
        panel.animate(
          [
            { transform: "translateY(11px) scale(.98)", opacity: 0.3 },
            { transform: "none", opacity: 1 },
          ],
          { duration: 280, easing: "cubic-bezier(.24,.95,.28,1.18)" },
        );
    },
    destroy,
  };
}
