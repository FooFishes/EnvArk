import { useEffect, useRef, useState } from 'react';

/**
 * A value as it was when a form last opened. A form loads its content and
 * the content's version from it: data loaded again while the form is open
 * moves neither, so a save made from older content is refused by the server
 * and the form keeps what the user typed.
 */
export function useAtOpen<T>(open: boolean, value: T): T {
  const latest = useRef(value);
  latest.current = value;
  const [atOpen, setAtOpen] = useState(value);
  useEffect(() => {
    if (open) setAtOpen(latest.current);
  }, [open]);
  return atOpen;
}
