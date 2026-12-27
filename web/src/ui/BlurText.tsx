import { useState } from 'react';
import type { TorphPlugin } from 'torph';
import { TextMorph } from 'torph/react';

/** Where the letters that change come from: below when 1, above when -1. */
type Direction = 1 | -1;

const RISE = 0.5;
const SCALE = 0.55;
const BLUR = 'blur(0.18em)';
const DURATION = 380;
/** Between two neighbouring letters, and at most for a whole text, in milliseconds. */
const STAGGER = 40;
const STAGGER_TOTAL = 120;

const delay = (index: number, count: number) =>
  index * Math.min(STAGGER, STAGGER_TOTAL / Math.max(1, count - 1));

const place = (x: number, y: number, rise: number, scale: number) =>
  `translate(${x}px, calc(${y}px + ${rise}em)) scale(${scale})`;

/** Letters that change shrink and blur away while the new ones sharpen into place. */
function blurSwap(direction: () => Direction): TorphPlugin {
  return {
    name: 'blur-swap',
    letters: true,
    maxShift: 3,
    animate: {
      text: {
        enter: (box, { delta, from, index, arriving, duration, ease, animate }) => [
          animate(
            box,
            [
              {
                transform: place(
                  delta.x + (from?.tx ?? 0),
                  delta.y + (from?.ty ?? 0),
                  RISE * direction(),
                  SCALE,
                ),
                filter: BLUR,
                opacity: 0,
              },
              { transform: 'none', filter: 'blur(0)', opacity: 1 },
            ],
            { duration, delay: delay(index, arriving), easing: ease, fill: 'backwards' },
          ),
        ],
        exit: (box, { delta, index, leaving, duration, animate }) => [
          animate(
            box,
            {
              transform: place(delta.x, delta.y, -RISE * direction(), SCALE),
              filter: BLUR,
              opacity: 0,
              offset: 1,
            },
            // Leaves faster than it came, but overlaps the letters taking its place.
            {
              duration: duration * 0.6,
              delay: delay(index, leaving),
              easing: 'cubic-bezier(0.3, 0, 0.6, 1)',
              fill: 'both',
            },
          ),
        ],
      },
    },
  };
}

interface BlurTextProps {
  children: string;
  /** Default 1: new letters rise from below. */
  direction?: Direction;
  className?: string;
}

/**
 * A short text that changes in place, such as 复制 to 已复制: letters both texts
 * share slide to their new place, the others blur over into the new ones. The
 * text as first drawn does not move. Never for keys and values, which must stay
 * readable at every moment.
 */
export function BlurText({ children, direction = 1, className }: BlurTextProps) {
  const [{ latest, plugins }] = useState(() => {
    const latest = { direction };
    return { latest, plugins: [blurSwap(() => latest.direction)] };
  });
  latest.direction = direction;
  return (
    <TextMorph as="span" className={className} plugins={plugins} duration={DURATION}>
      {children}
    </TextMorph>
  );
}
