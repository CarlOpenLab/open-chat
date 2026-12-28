export interface ImeKeyEventLike {
  key: string;
  isComposing?: boolean;
  keyCode?: number;
  shiftKey?: boolean;
  metaKey?: boolean;
  ctrlKey?: boolean;
  altKey?: boolean;
  preventDefault?: () => void;
}

export interface ImeKeydownState {
  /** True when the keydown belongs to an active or just-finished IME composition. */
  active: boolean;
  /**
   * True when composition has already ended (`compositionend` fired) and this
   * event is the trailing WebKit/macOS keydown for that same IME-ending key.
   */
  postComposition: boolean;
}

/**
 * macOS WKWebView / Safari dispatches `compositionend` synchronously inside
 * Cocoa `interpretKeyEvents:` right before the trailing `keydown` for Enter /
 * Backspace / Escape (typically 0–5ms apart). A tight 35ms single-use window
 * catches that trailing event without swallowing a fast Space -> Enter send.
 */
const POST_COMPOSITION_WINDOW_MS = 35;

export interface ImeGuard {
  onCompositionStart: () => void;
  onCompositionEnd: () => void;
  onKeyup: () => void;
  isComposing: (e: ImeKeyEventLike) => boolean;
  consumeKeydown: (e: ImeKeyEventLike) => ImeKeydownState;
  reset: () => void;
}

export function createImeGuard(now: () => number = () => performance.now()): ImeGuard {
  let composing = false;
  let postCompositionPending = false;
  let lastCompositionEndAt = 0;
  // Cache per-event classification so capture-phase and Sender onKeyDown handlers
  // see the exact same result for a single KeyboardEvent without double-consuming.
  const consumed = new WeakMap<ImeKeyEventLike, ImeKeydownState>();

  function withinPostWindow(): boolean {
    return postCompositionPending && now() - lastCompositionEndAt < POST_COMPOSITION_WINDOW_MS;
  }

  function hasShortcutModifier(e: ImeKeyEventLike): boolean {
    return Boolean(e.shiftKey || e.metaKey || e.ctrlKey || e.altKey);
  }

  return {
    onCompositionStart() {
      composing = true;
      postCompositionPending = false;
    },
    onCompositionEnd() {
      composing = false;
      postCompositionPending = true;
      lastCompositionEndAt = now();
    },
    onKeyup() {
      // Any key release after compositionend confirms the IME-ending keystroke is over.
      if (!composing) {
        postCompositionPending = false;
      }
    },
    isComposing(e: ImeKeyEventLike): boolean {
      if (composing || Boolean(e.isComposing) || e.keyCode === 229) return true;
      return !hasShortcutModifier(e) && withinPostWindow();
    },
    consumeKeydown(e: ImeKeyEventLike): ImeKeydownState {
      const cached = consumed.get(e);
      if (cached) return cached;
      let state: ImeKeydownState;
      if (composing || e.isComposing) {
        state = { active: true, postComposition: false };
      } else if (e.keyCode === 229) {
        postCompositionPending = false;
        state = { active: true, postComposition: true };
      } else if (!hasShortcutModifier(e) && withinPostWindow()) {
        postCompositionPending = false;
        state = { active: true, postComposition: true };
      } else {
        postCompositionPending = false;
        state = { active: false, postComposition: false };
      }
      consumed.set(e, state);
      return state;
    },
    reset() {
      composing = false;
      postCompositionPending = false;
      lastCompositionEndAt = 0;
    },
  };
}

/**
 * Returns true when a DOM event target lives inside `@antdv-next/x` Sender's
 * ProseMirror slot editor rather than footer/toolbar controls.
 */
export function isSenderEditorTarget(target: EventTarget | null): boolean {
  const el = target instanceof Element ? target : null;
  return Boolean(el?.closest(".antd-sender-input-slot, .ProseMirror"));
}

/**
 * Handles a keydown event that belongs to an IME composition inside
 * `@antdv-next/x` Sender's ProseMirror slot editor.
 *
 * Returns `false` when Sender's internal keydown handler (including
 * `handleSyntheticDeletion` and `shouldSubmit`) must be bypassed.
 */
export function handleImeKeydownForSender(e: ImeKeyEventLike, state: ImeKeydownState): false | undefined {
  if (!state.active) return undefined;
  if (e.key === "Enter" || e.key === "Backspace" || e.key === "Delete") {
    // Only preventDefault on the trailing post-composition keydown: while
    // actively composing, the native IME itself needs the keystroke.
    if (state.postComposition) {
      e.preventDefault?.();
    }
    return false;
  }
  return undefined;
}
