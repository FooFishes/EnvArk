import { useNavigate, useSearch } from '@tanstack/react-router';
import { useId, useState } from 'react';
import { matchesFilter, Pager, paginate } from '@/features/members/ui';
import { SearchInput } from '@/ui';
import styles from './list.module.css';

export { matchesFilter };

type Search = Record<string, unknown>;

/**
 * The search text and page of a list, kept in the address so that a reload
 * or coming back from a detail page shows the same rows. key tells apart
 * lists that share a page, such as the tabs of 同步与轮换.
 */
export function useListState(key = '') {
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as Search;
  const qKey = key ? `${key}_q` : 'q';
  const pageKey = key ? `${key}_page` : 'page';
  const q = typeof search[qKey] === 'string' ? (search[qKey] as string) : '';
  const rawPage = search[pageKey];
  const page = typeof rawPage === 'number' && Number.isInteger(rawPage) && rawPage > 1 ? rawPage : 1;
  const set = (next: { q?: string; page?: number }) =>
    void navigate({
      to: '.',
      replace: true,
      search: ((prev: Search) => {
        const out: Search = { ...prev };
        if ('q' in next) {
          out[qKey] = next.q || undefined;
          out[pageKey] = undefined;
        }
        if ('page' in next) out[pageKey] = next.page && next.page > 1 ? next.page : undefined;
        return out;
      }) as never,
    });
  return { q, page, setQuery: (text: string) => set({ q: text }), setPage: (p: number) => set({ page: p }) };
}

/**
 * Filters rows by the search text and cuts them into pages of 50. text picks
 * the names a row matches on.
 */
export function useList<T>(rows: T[], text: (row: T) => (string | undefined)[], key = '') {
  const state = useListState(key);
  const matched = rows.filter((r) => matchesFilter(state.q, ...text(r)));
  const { rows: shown, pages, current } = paginate(matched, state.page);
  return { ...state, matched, rows: shown, pages, current };
}

/** The search box above a list. */
export function ListSearch({
  label,
  value,
  onChange,
  inline,
}: {
  /** What the box searches: 搜索 KMS 密钥. */
  label: string;
  value: string;
  onChange: (text: string) => void;
  /** In a toolbar that already spaces its items. */
  inline?: boolean;
}) {
  const id = useId();
  // The box keeps its own text so typing never waits for the address.
  const [text, setText] = useState(value);
  return (
    <div className={inline ? styles.inline : styles.search}>
      <label className="sr-only" htmlFor={id}>
        {label}
      </label>
      <SearchInput
        id={id}
        className={styles.input}
        placeholder={label}
        autoComplete="off"
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          onChange(e.target.value);
        }}
      />
    </div>
  );
}

/** 第 1 页，共 3 页 under a list longer than one page. */
export function ListPager({
  page,
  pages,
  onPage,
}: {
  page: number;
  pages: number;
  onPage: (p: number) => void;
}) {
  if (pages <= 1) return null;
  return (
    <div className={styles.pager}>
      <Pager page={page} pages={pages} onPage={onPage} />
    </div>
  );
}
