import { observeSession } from './index.js';
import type { SessionBinding, SessionObserver, SessionState } from './index.js';

const HOME_ID = 'client-new-thread:4b990932-1a41-41a4-bb33-ea6b2d23a7a8';
const OTHER_HOME_ID = 'client-new-thread:9c6853a2-e04f-4ce1-90fe-b225261af8ee';

function assert(condition: unknown, description: string): asserts condition {
  if (!condition) throw new Error(description);
}

async function settle(view: Window) {
  for (let frame = 0; frame < 4; frame++) {
    await new Promise<void>(resolve => view.requestAnimationFrame(() => resolve()));
  }
}

function fixture(document: Document) {
  const app = document.createElement('div');
  app.innerHTML = `
    <aside aria-hidden="true" style="display:none">
      <div data-app-action-sidebar-thread-id="local:thread-a" data-app-action-sidebar-thread-active="true"><button>A</button></div>
      <div data-app-action-sidebar-thread-id="local:thread-b"><button>B</button></div>
    </aside>
    <button type="button">新聊天</button>
    <main>
      <div data-response-update-thread="thread-a">回复</div>
      <section data-codex-composer-root data-composer-placement="thread">
        <div class="ProseMirror" contenteditable="true">草稿 A</div>
      </section>
      <section data-codex-composer-root data-composer-placement="thread" hidden>
        <div class="ProseMirror" contenteditable="true">草稿 B</div>
      </section>
      <section data-codex-composer-root data-composer-placement="home" hidden>
        <div class="ProseMirror" contenteditable="true">新草稿</div>
      </section>
      <div class="ProseMirror" contenteditable="true">其他输入框</div>
    </main>`;
  document.body.append(app);
  const [rowA, rowB] = app.querySelectorAll('[data-app-action-sidebar-thread-id]');
  const response = app.querySelector<HTMLElement>('[data-response-update-thread]')!;
  const [rootA, rootB, initialHome] = app.querySelectorAll<HTMLElement>('[data-codex-composer-root]');
  const newChat = app.querySelector<HTMLButtonElement>(':scope > button')!;
  let home = initialHome;

  function setHomeIdentity(id: string) {
    Object.defineProperty(home, '__reactFiber$fixture', {
      configurable: true,
      value: { return: { memoizedProps: { browserConversationId: id } } },
    });
  }
  setHomeIdentity(HOME_ID);

  function remountHome(id = HOME_ID) {
    const previous = home;
    home = previous.cloneNode(true) as HTMLElement;
    previous.remove();
    app.querySelector('main')!.prepend(home);
    setHomeIdentity(id);
  }

  function showThread(which: 'a' | 'b') {
    rowA.setAttribute('data-app-action-sidebar-thread-active', String(which === 'a'));
    rowB.setAttribute('data-app-action-sidebar-thread-active', String(which === 'b'));
    response.setAttribute('data-response-update-thread', `thread-${which}`);
    response.hidden = false;
    rootA.hidden = which !== 'a';
    rootB.hidden = which !== 'b';
    home.hidden = true;
    newChat.removeAttribute('aria-current');
  }

  function showHome() {
    rowA.setAttribute('data-app-action-sidebar-thread-active', 'false');
    rowB.setAttribute('data-app-action-sidebar-thread-active', 'false');
    response.hidden = true;
    rootA.hidden = true;
    rootB.hidden = true;
    home.hidden = false;
    newChat.setAttribute('aria-current', 'page');
  }

  return {
    app, rootA, rootB, rowA, rowB, response, showThread, showHome, remountHome,
    removeHome: () => home.remove(),
    clickA: () => rowA.querySelector('button')!.click(),
    clickB: () => rowB.querySelector('button')!.click(),
    clickNew: () => newChat.click(),
  };
}

function binding(observer: SessionObserver, kind: 'thread' | 'new', id?: string): SessionBinding {
  const current = observer.current().binding;
  assert(current?.session.kind === kind && (id === undefined || current.session.id === id),
    `expected ${kind} ${id ?? ''}, found ${JSON.stringify(current?.session)}`);
  assert(observer.owns(current), 'current binding must authorize its own composer');
  return current;
}

// Run in an isolated Chromium document. These fixtures exercise the observation contract without launching Codex.
export async function runSessionTests(document: Document = window.document): Promise<string[]> {
  const view = document.defaultView!;
  const scene = fixture(document);
  const changes: SessionState[] = [];
  const tracker = observeSession({ page: { windowId: 'window-1', pageId: 'page-1' }, document, onChange: state => changes.push(state) });
  const results: string[] = [];
  try {
    await settle(view);
    assert(binding(tracker, 'thread', 'thread-a').composer.root === scene.rootA, 'hidden and unrelated editors must be ignored');
    results.push('visible composer and collapsed active sidebar');

    scene.rootA.hidden = true;
    scene.rootB.hidden = false;
    scene.response.hidden = true;
    await settle(view);
    assert(tracker.current().binding === null, 'sidebar A must not bind a different editor that appears before navigation updates the sidebar');
    scene.showThread('a');
    await settle(view);
    const first = binding(tracker, 'thread', 'thread-a');
    results.push('editor arrives ahead of sidebar during passive navigation');

    scene.clickB();
    assert(tracker.current().binding === null && !tracker.owns(first), 'navigation click must immediately fence the old binding');
    await settle(view);
    assert(tracker.current().binding === null, 'old DOM persisted after navigation should remain unbound');
    scene.clickA();
    scene.showThread('b');
    await settle(view);
    assert(tracker.current().binding === null, 'intermediate B must not bind after final A intent');
    scene.showThread('a');
    await settle(view);
    const returned = binding(tracker, 'thread', 'thread-a');
    assert(returned !== first && !tracker.owns(first), 'returning to A must not revive a retired binding');
    results.push('synchronous navigation fence and rapid A/B/A');

    scene.clickB();
    scene.showThread('b');
    await settle(view);
    const second = binding(tracker, 'thread', 'thread-b');
    assert(!tracker.owns(returned), 'hidden original editor cannot independently prove its owner');
    scene.response.setAttribute('data-response-update-thread', 'thread-a');
    assert(!tracker.owns(second), 'ownership check must read the DOM before mutation observer delivery');
    await settle(view);
    assert(tracker.current().composer?.root === scene.rootB && tracker.current().binding === null,
      'ambiguous session must retain its visible composer for management controls');
    scene.response.hidden = true;
    await settle(view);
    binding(tracker, 'thread', 'thread-b');
    results.push('hidden editor, conflicting responses, and legitimate absent response');

    scene.rowB.setAttribute('data-app-action-sidebar-thread-id', 'local:client-new-thread:pending');
    await settle(view);
    assert(tracker.current().binding === null, 'temporary thread must never reach callers');
    scene.rowB.setAttribute('data-app-action-sidebar-thread-id', 'local:thread-c');
    await settle(view);
    assert(tracker.current().binding === null, 'changed sidebar alone cannot reassign an already bound editor');
    const replacement = scene.rootB.firstElementChild!.cloneNode(true);
    scene.rootB.replaceChildren(replacement);
    await settle(view);
    assert(binding(tracker, 'thread', 'thread-c').composer.editor === replacement, 'unique formal thread with fresh editor should bind');
    results.push('temporary ID, recycled composer, and recovery with fresh editor');

    scene.clickNew();
    assert(tracker.current().binding === null, 'new-chat navigation must fence the old thread synchronously');
    scene.showHome();
    await settle(view);
    const home = binding(tracker, 'new');
    scene.clickA();
    scene.showThread('a');
    scene.removeHome();
    await settle(view);
    binding(tracker, 'thread', 'thread-a');
    assert(!tracker.owns(home), 'the inactive home binding must not authorize a write');
    scene.clickNew();
    assert(tracker.current().binding === null, 'visible new-chat text must fence navigation before new nodes appear');
    scene.remountHome();
    scene.showHome();
    await settle(view);
    const resumedHome = binding(tracker, 'new', home.session.id);
    assert(resumedHome.composer.editor !== home.composer.editor && !tracker.owns(home),
      'same native draft slot must resume its request with a fresh editor binding');
    results.push('confirmed home return with destroyed and remounted editor');

    scene.clickA();
    scene.clickNew();
    assert(tracker.current().binding === null, 'both rapid navigation intents must fence the original binding');
    await settle(view);
    const coalescedHome = binding(tracker, 'new', resumedHome.session.id);
    assert(coalescedHome !== resumedHome && !tracker.owns(resumedHome),
      'coalesced rapid return must keep the draft identity and retire the original binding');
    results.push('rapid home return when Codex coalesces the navigation');

    scene.clickA();
    scene.showThread('a');
    scene.removeHome();
    assert(tracker.current().binding === null, 'intermediate visible thread must still be unbound');
    scene.clickNew();
    await settle(view);
    assert(tracker.current().binding === null, 'stale thread must not bind after the request to return home');
    scene.remountHome();
    scene.showHome();
    await settle(view);
    const rapidHome = binding(tracker, 'new', coalescedHome.session.id);
    assert(rapidHome.composer.editor !== coalescedHome.composer.editor && !tracker.owns(coalescedHome),
      'rapid return through an unbound intermediate thread must retain the original draft identity');
    results.push('rapid home return while the destination thread is visible but unbound');

    scene.clickA();
    scene.clickNew();
    await settle(view);
    const earlyHome = binding(tracker, 'new', rapidHome.session.id);
    scene.showThread('a');
    scene.removeHome();
    await settle(view);
    binding(tracker, 'thread', 'thread-a');
    assert(!tracker.owns(earlyHome), 'late intermediate page must not authorize an old home binding');
    scene.remountHome();
    scene.showHome();
    await settle(view);
    const delayedHome = binding(tracker, 'new', rapidHome.session.id);
    assert(delayedHome !== earlyHome && !tracker.owns(earlyHome),
      'a delayed intermediate page must leave the native home identity intact');
    results.push('rapid home return with delayed intermediate thread after initial home confirmation');

    scene.clickNew();
    await settle(view);
    const freshHome = binding(tracker, 'new');
    assert(freshHome.session.id !== home.session.id, 'explicit new draft must receive a distinct identity');
    scene.clickA();
    scene.showThread('a');
    scene.removeHome();
    await settle(view);
    scene.clickNew();
    scene.remountHome(OTHER_HOME_ID);
    scene.showHome();
    await settle(view);
    const differentHome = binding(tracker, 'new');
    assert(differentHome.session.id !== freshHome.session.id, 'identical text in a different native slot must not resume a request');
    scene.showThread('a');
    scene.removeHome();
    await settle(view);
    scene.clickNew();
    scene.remountHome(OTHER_HOME_ID);
    scene.showHome();
    await settle(view);
    assert(binding(tracker, 'new').session.id !== differentHome.session.id,
      'an unobserved departure cannot carry an earlier request into the same native slot');
    results.push('fresh draft, changed native scope and unconfirmed departure');

    const beforeSend = binding(tracker, 'new');
    scene.clickA();
    scene.showThread('a');
    await settle(view);
    scene.clickNew();
    scene.showHome();
    await settle(view);
    binding(tracker, 'new', beforeSend.session.id);
    scene.showThread('a');
    scene.rowA.setAttribute('data-app-action-sidebar-thread-id', `local:${OTHER_HOME_ID}`);
    scene.removeHome();
    await settle(view);
    assert(tracker.current().binding === null, 'a submitted home draft must not bind as a temporary thread');
    scene.remountHome(OTHER_HOME_ID);
    scene.showHome();
    await settle(view);
    assert(binding(tracker, 'new').session.id !== beforeSend.session.id,
      'return after submitting a draft must retire the previous identity even when Codex reuses the slot');
    scene.rowA.setAttribute('data-app-action-sidebar-thread-id', 'local:thread-a');
    results.push('promotion to a temporary thread retires the home identity');

    scene.rootA.hidden = false;
    await settle(view);
    assert(tracker.current().composer === null && tracker.current().binding === null, 'two visible composers must not be guessed');
    scene.rootA.hidden = true;
    await settle(view);
    const restored = binding(tracker, 'new');
    assert(!tracker.owns(home), 're-established home must not authorize the original draft');
    results.push('home and duplicate visible editor');

    const frame = document.createElement('iframe');
    document.body.append(frame);
    const other = frame.contentDocument!;
    const otherScene = fixture(other);
    otherScene.showHome();
    const otherTracker = observeSession({ page: { windowId: 'window-2', pageId: 'page-2' }, document: other, onChange() {} });
    try {
      await settle(other.defaultView!);
      const otherHome = binding(otherTracker, 'new');
      assert(otherHome.page.windowId === 'window-2' && otherHome.session.id !== restored.session.id &&
        !otherTracker.owns(restored) && !tracker.owns(otherHome), 'window and page scopes must be isolated');
      other.defaultView!.dispatchEvent(new Event('pagehide'));
      assert(otherTracker.current().binding === null, 'renderer destruction must retire the current binding');
    } finally {
      otherTracker.dispose();
      frame.remove();
    }
    results.push('per-window isolation and pagehide cleanup');

    scene.rowA.setAttribute('data-app-action-sidebar-thread-id', `local:${HOME_ID}`);
    scene.rowB.setAttribute('data-app-action-sidebar-thread-id', `local:${OTHER_HOME_ID}`);
    const slot = { browserConversationId: HOME_ID };
    const parent = { memoizedProps: { ...slot, conversationId: 'thread-a' } };
    Object.defineProperty(scene.rootA, '__reactFiber$fixture', {
      value: { memoizedProps: { ...parent.memoizedProps }, return: parent },
    });
    const editorB = { browserConversationId: OTHER_HOME_ID, conversationId: 'thread-b' };
    Object.defineProperty(scene.rootB, '__reactFiber$fixture', { value: { memoizedProps: editorB } });
    scene.clickA();
    scene.showThread('a');
    await settle(view);
    const promoted = binding(tracker, 'thread', 'thread-a');
    scene.clickA();
    assert(tracker.owns(promoted), 'clicking the active temporary row must keep its confirmed thread');
    scene.clickB();
    assert(!tracker.owns(promoted), 'temporary navigation must fence the previous thread immediately');
    scene.clickA();
    scene.showThread('b');
    await settle(view);
    assert(!tracker.current().binding, 'an intermediate temporary destination must not bind');
    scene.showThread('a');
    await settle(view);
    const rebound = binding(tracker, 'thread', 'thread-a');
    assert(!tracker.owns(promoted), 'returning to a temporary row must not revive its previous binding');
    results.push('temporary sidebar slot maps to persisted thread across rapid navigation');

    parent.memoizedProps.conversationId = 'thread-b';
    assert(!tracker.owns(rebound), 'conflicting editor thread IDs must fence writes synchronously');
    parent.memoizedProps.conversationId = 'thread-a';
    parent.memoizedProps.browserConversationId = OTHER_HOME_ID;
    scene.response.setAttribute('data-response-update-thread', 'local:thread-a');
    await settle(view);
    assert(!tracker.current().binding, 'conflicting editor slots must not bind');
    parent.memoizedProps.browserConversationId = HOME_ID;
    scene.response.hidden = true;
    await settle(view);
    assert(!tracker.current().binding, 'temporary sidebar without visible reply must not bind');
    scene.response.hidden = false;
    scene.response.setAttribute('data-response-update-thread', 'thread-b');
    await settle(view);
    assert(!tracker.current().binding, 'a different visible reply must not bind');
    scene.response.setAttribute('data-response-update-thread', 'thread-a');
    await settle(view);
    binding(tracker, 'thread', 'thread-a');
    results.push('temporary sidebar rejects ambiguous composer IDs, absent and conflicting replies');

    scene.clickB();
    scene.showHome();
    await settle(view);
    assert(!tracker.current().binding, 'an intermediate home must not consume the temporary thread navigation');
    results.push('temporary navigation rejects an intermediate home');
    scene.showThread('b');
    await new Promise<void>(resolve => view.requestAnimationFrame(() => resolve()));
    assert(!tracker.current().binding, 'temporary slot must not commit after only one frame');
    scene.rowB.setAttribute('data-app-action-sidebar-thread-id', 'local:thread-b');
    await settle(view);
    binding(tracker, 'thread', 'thread-b');
    results.push('temporary click survives promotion to formal sidebar ID between frames');

    scene.clickA();
    scene.showThread('a');
    await settle(view);
    binding(tracker, 'thread', 'thread-a');
    scene.rowB.setAttribute('data-app-action-sidebar-thread-id', `local:${OTHER_HOME_ID}`);
    scene.clickB();
    scene.showThread('b');
    scene.rowB.setAttribute('data-app-action-sidebar-thread-id', 'local:thread-b');
    editorB.browserConversationId = HOME_ID;
    await settle(view);
    assert(!tracker.current().binding, 'promoted thread must match the clicked browser slot');
    editorB.browserConversationId = OTHER_HOME_ID;
    editorB.conversationId = 'thread-a';
    scene.response.setAttribute('data-response-update-thread', 'local:thread-b');
    await settle(view);
    assert(!tracker.current().binding, 'promoted thread must match the editor formal ID');
    editorB.conversationId = 'thread-b';
    scene.response.hidden = true;
    await settle(view);
    assert(!tracker.current().binding, 'promoted thread must have visible reply evidence');
    scene.response.hidden = false;
    scene.response.setAttribute('data-response-update-thread', 'thread-a');
    await settle(view);
    assert(!tracker.current().binding, 'promoted thread must reject conflicting replies');
    scene.response.setAttribute('data-response-update-thread', 'thread-b');
    await settle(view);
    binding(tracker, 'thread', 'thread-b');
    results.push('promoted sidebar requires both editor IDs and matching visible replies');

    assert(changes.some(change => change.composer && !change.binding), 'observer must publish an unready state with mounting anchor');
    const count = changes.length;
    tracker.dispose();
    scene.showThread('a');
    await settle(view);
    assert(tracker.current().composer === null && changes.length === count, 'disposal must release observations and suppress queued updates');
    results.push('state notifications and disposal');
  } finally {
    tracker.dispose();
    scene.app.remove();
  }
  return results;
}
