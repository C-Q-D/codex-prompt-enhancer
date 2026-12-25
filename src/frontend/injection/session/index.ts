const EDITOR = '.ProseMirror[contenteditable="true"]';
const ROOT = '[data-codex-composer-root]';
const PLACEMENT = 'data-composer-placement';
const SIDEBAR_ID = 'data-app-action-sidebar-thread-id';
const SIDEBAR_ACTIVE = 'data-app-action-sidebar-thread-active';
const RESPONSE_ID = 'data-response-update-thread';
const NEW_CHAT = [
  '[data-app-action-new-thread]',
  '[data-app-action-sidebar-new-thread]',
  ':is(button,[role="button"])[aria-label="新聊天"]',
  ':is(button,[role="button"])[aria-label="新建聊天"]',
  ':is(button,[role="button"])[aria-label="New chat" i]',
  ':is(button,[role="button"])[aria-label="New thread" i]',
].join(',');

export interface Composer {
  readonly root: HTMLElement;
  readonly editor: HTMLElement;
}

export interface PageIdentity {
  readonly windowId: string;
  readonly pageId: string;
}

export type SessionIdentity =
  | { readonly kind: 'thread'; readonly id: string }
  | { readonly kind: 'new'; readonly id: string };

export interface SessionBinding {
  readonly page: PageIdentity;
  readonly composer: Composer;
  readonly session: SessionIdentity;
}

export interface SessionState {
  readonly composer: Composer | null;
  readonly binding: SessionBinding | null;
}

export interface SessionObserver {
  current(): SessionState;
  owns(binding: SessionBinding): boolean;
  dispose(): void;
}

interface Observation {
  composer: Composer | null;
  placement: string | null;
  sidebar: { row: Element; id: string | null }[];
  responses: string[];
}

type Candidate = { composer: Composer; threadId: string | null };
type Navigation = { target: string | null | undefined; before: Observation; departed: boolean };
type NewSession = Extract<SessionIdentity, { kind: 'new' }>;

interface HomeDraft {
  session: NewSession;
  nativeId: string | null;
  editor: HTMLElement;
  retainAcrossNavigation: boolean;
}

interface ComposerFiber {
  memoizedProps?: { browserConversationId?: unknown; conversationId?: unknown };
  return?: ComposerFiber | null;
}

const emptyState: SessionState = { composer: null, binding: null };

function isVisible(element: Element): boolean {
  return !element.closest('[hidden],[inert],[aria-hidden="true"]') &&
    element.checkVisibility({ checkVisibilityCSS: true, checkOpacity: true, contentVisibilityAuto: true }) &&
    Array.from(element.getClientRects()).some(rect => rect.width > 0 && rect.height > 0);
}

function observeDOM(document: Document, previous: Composer | null): Observation {
  const editors = Array.from(document.querySelectorAll<HTMLElement>(EDITOR))
    .flatMap(editor => {
      const root = editor.closest<HTMLElement>(ROOT);
      return root && isVisible(editor) ? [{ root, editor }] : [];
    });
  const match = editors.length === 1 ? editors[0] : null;
  const composer = match && previous?.editor === match.editor && previous.root === match.root ? previous : match;
  return {
    composer,
    placement: composer?.editor.closest(`[${PLACEMENT}]`)?.getAttribute(PLACEMENT) ?? null,
    sidebar: Array.from(document.querySelectorAll(`[${SIDEBAR_ACTIVE}="true"]`), row => ({
      row,
      id: row.getAttribute(SIDEBAR_ID),
    })),
    responses: Array.from(document.querySelectorAll(`[${RESPONSE_ID}]`))
      .filter(isVisible)
      .map(response => response.getAttribute(RESPONSE_ID) ?? ''),
  };
}

function persistedId(raw: string, requireLocal: boolean): string | null {
  if (requireLocal && !raw.startsWith('local:')) return null;
  const id = raw.startsWith('local:') ? raw.slice('local:'.length) : raw;
  return !id.startsWith('client-new-thread:') && /^[A-Za-z0-9_.-]{1,128}$/.test(id) ? id : null;
}

function sidebarId(observation: Observation): string | null {
  return observation.sidebar.length === 1 ? observation.sidebar[0].id : null;
}

const temporaryId = /^client-new-thread:[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;

function sidebarTarget(raw: string | null | undefined): string | null {
  if (!raw?.startsWith('local:')) return null;
  const id = raw.slice('local:'.length);
  return temporaryId.test(id) ? id : persistedId(raw, true);
}

function candidateFrom(observation: Observation, previousThread?: string, clickedSlot?: string): Candidate | null {
  const { composer, placement, responses, sidebar } = observation;
  if (!composer) return null;
  if (!clickedSlot && placement === 'home' && sidebar.length === 0 && responses.length === 0) {
    return { composer, threadId: null };
  }
  const target = sidebarTarget(sidebarId(observation));
  if (placement !== 'thread' || !target) return null;
  let id = target;
  const sidebarSlot = temporaryId.test(target) ? target : undefined;
  if (sidebarSlot || clickedSlot) {
    // A submitted thread can keep its browser slot in the sidebar indefinitely.
    // The editor must link that slot to the same persisted ID as every visible reply.
    if (!responses.length) return null;
    const { browserId, threadId } = composerIds(composer);
    if (!threadId || (sidebarSlot && browserId !== sidebarSlot) || (clickedSlot && browserId !== clickedSlot)) return null;
    // The clicked slot can be promoted to its formal sidebar ID before the second frame.
    if (!sidebarSlot && threadId !== target) return null;
    id = threadId;
  }
  if (responses.some(response => persistedId(response, false) !== id)) return null;
  // A sidebar change alone cannot establish ownership of a reused editor.
  if (!responses.length && previousThread && previousThread !== id) return null;
  return { composer, threadId: id };
}

function newDraftId(view: Window): string {
  const bytes = view.crypto.getRandomValues(new Uint8Array(16));
  return Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('');
}

function composerIds({ editor, root }: Composer) {
  // ProseMirror can create the editable node outside React. Start at the nearest
  // React-owned node inside the same composer.
  let fiber: ComposerFiber | null | undefined;
  for (let element: HTMLElement | null = editor; element; element = element.parentElement) {
    const reactKey = Object.getOwnPropertyNames(element).find(name => name.startsWith('__reactFiber$'));
    if (reactKey) {
      const properties = element as unknown as Record<string, ComposerFiber>;
      fiber = properties[reactKey];
      break;
    }
    if (element === root) break;
  }
  const browserIds = new Set<string>();
  const threadIds = new Set<string>();
  for (let level = 0; fiber && level < 90; fiber = fiber.return, level++) {
    const { browserConversationId, conversationId } = fiber.memoizedProps ?? {};
    if (typeof browserConversationId === 'string') browserIds.add(browserConversationId);
    if (typeof conversationId === 'string') threadIds.add(conversationId);
  }
  const [browserId] = browserIds;
  const [threadId] = threadIds;
  return {
    browserId: browserIds.size === 1 && temporaryId.test(browserId) ? browserId : null,
    threadId: threadIds.size === 1 ? persistedId(threadId, false) : null,
  };
}

export function observeSession({ page, document, onChange }: {
  page: PageIdentity;
  document: Document;
  onChange(state: SessionState): void;
}): SessionObserver {
  const renderer = document.defaultView;
  if (!renderer) throw new Error('Session observation requires a renderer document');
  const view: Window & typeof globalThis = renderer;

  let state = emptyState;
  let disposed = false;
  let notificationQueued = false;
  let animationFrame: number | null = null;
  let staged: (Candidate & { homeId: string | null }) | null = null;
  let navigation: Navigation | null = null;
  let lastObservation: Observation | null = null;
  let lastConfirmed: SessionBinding | null = null;
  let home: HomeDraft | null = null;
  const knownThreads = new WeakMap<HTMLElement, string>();

  function publish(composer: Composer | null, binding: SessionBinding | null) {
    if (state.composer === composer && state.binding === binding) return;
    state = { composer, binding };
    if (notificationQueued) return;
    notificationQueued = true;
    queueMicrotask(() => {
      notificationQueued = false;
      if (!disposed) onChange(state);
    });
  }

  function schedule() {
    if (disposed || animationFrame !== null) return;
    animationFrame = view.requestAnimationFrame(() => {
      animationFrame = null;
      refresh(true);
    });
  }

  function noteMutations(records: MutationRecord[]) {
    const composer = state.composer ?? navigation?.before.composer;
    const previousSidebar = lastObservation?.sidebar ?? [];
    const routeChanged = records.some(record => {
      if (record.type === 'attributes') {
        const element = record.target as Element;
        if (record.attributeName && element.getAttribute(record.attributeName) === record.oldValue) return false;
        if (record.attributeName === SIDEBAR_ACTIVE) {
          return record.oldValue === 'true' || element.getAttribute(SIDEBAR_ACTIVE) === 'true';
        }
        if (record.attributeName === SIDEBAR_ID) {
          return element.getAttribute(SIDEBAR_ACTIVE) === 'true';
        }
        return composer && record.target.contains(composer.editor) &&
          [PLACEMENT, 'data-codex-composer-root', 'contenteditable', 'hidden', 'inert', 'aria-hidden']
            .includes(record.attributeName ?? '');
      }
      return Array.from(record.removedNodes).some(node =>
        (composer && node.contains(composer.editor)) || previousSidebar.some(({ row }) => node.contains(row)),
      );
    });
    if (routeChanged) {
      if (navigation) navigation.departed = true;
      staged = null;
      publish(state.composer, null);
    }
  }

  function refresh(canCommit: boolean) {
    if (disposed) return;
    noteMutations(observer.takeRecords());
    const observation = observeDOM(document, state.composer);
    lastObservation = observation;
    const composer = observation.composer;
    const clickedSlot = navigation?.target && temporaryId.test(navigation.target) ? navigation.target : undefined;
    let candidate = candidateFrom(observation, composer ? knownThreads.get(composer.editor) : undefined, clickedSlot);
    const homeId = candidate?.threadId === null ? composerIds(candidate.composer).browserId : null;
    if (home) {
      const submitted = observation.sidebar.some(({ id }) => id?.startsWith('local:client-new-thread:'));
      const differentSlot = candidate?.threadId === null && homeId !== home.nativeId;
      const lostOriginalEditor = !home.retainAcrossNavigation &&
        (composer?.editor !== home.editor || candidate?.threadId !== null);
      if (submitted || differentSlot || lostOriginalEditor) home = null;
    }
    if (candidate && lastConfirmed?.session.kind === 'thread' && candidate.threadId === lastConfirmed.session.id &&
        candidate.composer.editor !== lastConfirmed.composer.editor && !observation.responses.length &&
        navigation?.target !== candidate.threadId) {
      // A new editor can appear before the sidebar switches away from the old thread.
      candidate = null;
    }
    if (navigation) {
      const { before, target } = navigation;
      navigation.departed ||= composer?.editor !== before.composer?.editor || composer?.root !== before.composer?.root ||
        observation.placement !== before.placement || sidebarId(observation) !== sidebarId(before);
      if (!navigation.departed || (target !== undefined && !clickedSlot && candidate?.threadId !== target)) candidate = null;
    }

    // Once a known sidebar navigation preserves a draft, ownership follows its
    // native slot across editor mounts, including late intermediate pages.
    const sameHome = candidate?.threadId === null && home && (candidate.composer.editor === home.editor ||
      (home.retainAcrossNavigation && home.nativeId !== null && home.nativeId === homeId));

    const existing = state.binding;
    const existingId = existing?.session.kind === 'thread' ? existing.session.id : null;
    if (candidate && existing && candidate.composer === existing.composer && candidate.threadId === existingId &&
        (existing.session.kind === 'thread' || sameHome)) return;

    // Recheck in a second animation frame before exposing a different composer/session.
    if (canCommit && candidate && staged?.composer === candidate.composer && staged.threadId === candidate.threadId &&
        staged.homeId === homeId) {
      const editor = candidate.composer.editor;
      let session: SessionIdentity;
      if (candidate.threadId === null) {
        session = sameHome && home ? home.session : { kind: 'new', id: newDraftId(view) };
        home = { session, nativeId: homeId, editor, retainAcrossNavigation: !!sameHome && home?.retainAcrossNavigation === true };
      } else {
        session = { kind: 'thread', id: candidate.threadId };
        knownThreads.set(editor, session.id);
      }
      navigation = null;
      staged = null;
      lastConfirmed = { page, composer: candidate.composer, session };
      publish(composer, lastConfirmed);
      return;
    }

    publish(composer, null);
    if (canCommit) staged = candidate ? { ...candidate, homeId } : null;
    else if (staged?.composer !== candidate?.composer || staged?.threadId !== candidate?.threadId || staged?.homeId !== homeId) staged = null;
    if (candidate) schedule();
  }

  function onNavigationClick(event: MouseEvent) {
    if (!(event.target instanceof view.Element) || event.button !== 0 || event.defaultPrevented) return;
    const row = event.target.closest(`[${SIDEBAR_ID}]`);
    const button = event.target.closest<HTMLElement>('button,[role="button"]');
    const newChat = event.target.closest(NEW_CHAT) ??
      (button && /^(新聊天|新建聊天|new chat|new thread)$/i.test(button.innerText.trim()) ? button : null);
    const menu = event.target.closest('[aria-haspopup="menu"],[role="menu"],[role="menuitem"]');
    if (!newChat && (!row || (menu && menu !== row))) return;

    const raw = row?.getAttribute(SIDEBAR_ID);
    const id = sidebarTarget(raw);
    const active = current().binding;
    const before = observeDOM(document, state.composer);
    if (!navigation && !newChat && id && active?.session.kind === 'thread' && sidebarId(before) === raw) return;

    if (newChat) {
      const returning = home?.retainAcrossNavigation && (before.placement === 'thread' || typeof navigation?.target === 'string');
      if (!returning) home = null;
    } else if (active?.session.kind === 'new' && id && home?.nativeId) {
      home.retainAcrossNavigation = true;
    } else if (!id) {
      home = null;
    }

    // A return can supersede a sidebar click before Codex ever leaves home.
    // The normal frame checks must still confirm the visible slot and its identity.
    const alreadyHome = newChat !== null && candidateFrom(before)?.threadId === null;
    navigation = { target: newChat ? null : id ?? undefined, before, departed: alreadyHome };
    staged = null;
    publish(state.composer, null);
    schedule();
  }

  const observer = new view.MutationObserver(records => {
    noteMutations(records);
    schedule();
  });
  observer.observe(document, {
    subtree: true,
    childList: true,
    attributes: true,
    attributeOldValue: true,
    attributeFilter: [PLACEMENT, SIDEBAR_ID, SIDEBAR_ACTIVE, RESPONSE_ID, 'data-codex-composer-root',
      'contenteditable', 'class', 'style', 'hidden', 'inert', 'aria-hidden'],
  });
  document.addEventListener('click', onNavigationClick, true);
  view.addEventListener('resize', schedule);
  view.addEventListener('pagehide', dispose);
  schedule();

  function current() {
    refresh(false);
    return state;
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    if (animationFrame !== null) view.cancelAnimationFrame(animationFrame);
    observer.disconnect();
    document.removeEventListener('click', onNavigationClick, true);
    view.removeEventListener('resize', schedule);
    view.removeEventListener('pagehide', dispose);
    animationFrame = null;
    navigation = null;
    lastObservation = null;
    lastConfirmed = null;
    home = null;
    staged = null;
    state = emptyState;
  }

  return {
    current,
    // Hidden or retired nodes have no independently verifiable owner in this renderer.
    owns: binding => current().binding === binding,
    dispose,
  };
}
