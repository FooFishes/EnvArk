import { type RefObject, useEffect, useRef, useState } from 'react';

/** Near: a file is held over the window. Over: it is over this very place. */
export type FileDrag = 'near' | 'over' | null;

interface Place {
  el: () => HTMLElement | null;
  show: (drag: FileDrag) => void;
  take: (file: File) => void;
}

/*
 * Every place on the page that takes a file, behind one set of listeners: only
 * together do they know whether a file is over any of them. While there is
 * one, a file let go beside it does not make the browser leave the page.
 */
const places = new Set<Place>();

const holdsFile = (e: DragEvent) => Array.from(e.dataTransfer?.types ?? []).includes('Files');

/** Behind an open dialog, a place is out of reach. */
const reachable = (el: HTMLElement | null) => el !== null && !el.closest('[inert],[aria-hidden="true"]');

const placeAt = (target: EventTarget | null) =>
  [...places].find((p) => target instanceof Node && p.el()?.contains(target) && reachable(p.el()));

function over(e: DragEvent) {
  if (!holdsFile(e)) return;
  e.preventDefault();
  const at = placeAt(e.target);
  if (e.dataTransfer) e.dataTransfer.dropEffect = at ? 'copy' : 'none';
  for (const p of places) p.show(p === at ? 'over' : reachable(p.el()) ? 'near' : null);
}

function end() {
  for (const p of places) p.show(null);
}

function leave(e: DragEvent) {
  if (!e.relatedTarget) end();
}

function drop(e: DragEvent) {
  if (!holdsFile(e)) return;
  e.preventDefault();
  end();
  // A folder comes as a file that cannot be read.
  if (e.dataTransfer?.items?.[0]?.webkitGetAsEntry?.()?.isDirectory) return;
  const file = e.dataTransfer?.files[0];
  if (file) placeAt(e.target)?.take(file);
}

function add(place: Place) {
  if (places.size === 0) {
    window.addEventListener('dragover', over);
    window.addEventListener('dragleave', leave);
    window.addEventListener('drop', drop);
  }
  places.add(place);
  return () => {
    places.delete(place);
    if (places.size > 0) return;
    window.removeEventListener('dragover', over);
    window.removeEventListener('dragleave', leave);
    window.removeEventListener('drop', drop);
  };
}

/** Lets the element take a file dragged in; says where a dragged file is, for the element to answer. */
export function useFileDrop(ref: RefObject<HTMLElement | null>, onFile: (file: File) => void): FileDrag {
  const [drag, setDrag] = useState<FileDrag>(null);
  const take = useRef(onFile);
  take.current = onFile;
  useEffect(() => add({ el: () => ref.current, show: setDrag, take: (f) => take.current(f) }), [ref]);
  return drag;
}
