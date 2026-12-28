/** For this long after the highlight is gone, it still moves on from where it was. */
const REMEMBERED = 200;

/**
 * Moves the one highlight of a menu to the item that is chosen with the
 * pointer or the arrow keys. The highlight is the popup's ::before (see
 * Menu.module.css) and stays there between two items, over a separator or the
 * edge of a scrolling list, so that it always glides instead of appearing anew.
 *
 * Use it as the popup's ref.
 */
export function trackHighlight(popup: HTMLElement | null) {
  if (!popup) return;
  let left = Number.NEGATIVE_INFINITY;

  const place = (jump: boolean) => {
    const item = popup.querySelector<HTMLElement>('[data-highlighted]');
    if (!item) {
      if (popup.dataset.at !== undefined) left = performance.now();
      delete popup.dataset.at;
      return;
    }
    const { top, bottom, start } = boxIn(popup, item);
    const far = popup.dataset.at === undefined && performance.now() - left > REMEMBERED;
    if (jump || far) popup.dataset.at = 'jump';
    popup.style.setProperty('--at-top', `${top}px`);
    popup.style.setProperty('--at-left', `${start}px`);
    popup.style.setProperty('--at-width', `${item.offsetWidth}px`);
    popup.style.setProperty('--at-height', `${Math.max(0, bottom - top)}px`);
    // Takes the new place before the transition is on again.
    if (popup.dataset.at === 'jump') void getComputedStyle(popup, '::before').top;
    popup.dataset.at = '';
  };

  const onScroll = (e: Event) => {
    // The popup's own scrolling takes the highlight along.
    if (e.target !== popup) place(true);
  };
  const observer = new MutationObserver(() => place(false));
  observer.observe(popup, {
    subtree: true,
    childList: true,
    attributes: true,
    attributeFilter: ['data-highlighted'],
  });
  popup.addEventListener('scroll', onScroll, true);
  place(true);
  return () => {
    observer.disconnect();
    popup.removeEventListener('scroll', onScroll, true);
  };
}

/** Where the item lies in the popup, whatever their scale; cut off with the list it scrolls in. */
function boxIn(popup: HTMLElement, item: HTMLElement) {
  let top = item.offsetTop;
  let start = item.offsetLeft;
  let bottom = top + item.offsetHeight;
  let parent = item.offsetParent as HTMLElement | null;
  while (parent && parent !== popup) {
    const min = parent.offsetTop;
    const max = min + parent.clientHeight;
    const shift = min - parent.scrollTop;
    top = Math.min(Math.max(top + shift, min), max);
    bottom = Math.min(Math.max(bottom + shift, min), max);
    start += parent.offsetLeft;
    parent = parent.offsetParent as HTMLElement | null;
  }
  return { top, bottom, start };
}
