import { Autocomplete } from '@base-ui/react/autocomplete';
import { type KeyboardEvent, useState } from 'react';
import { trackHighlight } from '@/lib/highlight';
import { Input, menuStyles } from '@/ui';
import styles from './Members.module.css';

interface UserSuggestProps {
  id?: string;
  value: string;
  onChange: (value: string) => void;
  /** Usernames to suggest; the list narrows as the user types. */
  users: string[];
  /** Called when a suggestion is chosen; without it the choice fills the input. */
  onPick?: (username: string) => void;
  placeholder?: string;
  invalid?: boolean;
  'aria-describedby'?: string;
  'aria-label'?: string;
  className?: string;
  onKeyDown?: (e: KeyboardEvent<HTMLInputElement>) => void;
}

/** A username input that suggests the organization's users. */
export function UserSuggest({
  value,
  onChange,
  users,
  onPick,
  className,
  onKeyDown,
  ...input
}: UserSuggestProps) {
  const [open, setOpen] = useState(false);
  // Stays closed while nothing matches, so the page around it remains reachable.
  const q = value.trim().toLowerCase();
  const matches = users.some((u) => u.toLowerCase().includes(q));
  return (
    <Autocomplete.Root
      items={users}
      value={value}
      open={open && matches}
      onOpenChange={setOpen}
      onValueChange={(v, details) => {
        if (details.reason === 'item-press' && onPick) onPick(v);
        else onChange(v);
      }}
    >
      <Autocomplete.Input
        render={
          <Input
            mono
            autoComplete="off"
            className={className}
            id={input.id}
            placeholder={input.placeholder}
            invalid={input.invalid}
            aria-describedby={input['aria-describedby']}
            aria-label={input['aria-label']}
            onKeyDown={onKeyDown}
          />
        }
      />
      <Autocomplete.Portal>
        <Autocomplete.Positioner className={styles.suggest} sideOffset={6} align="start">
          <Autocomplete.Popup ref={trackHighlight} className={menuStyles.popup}>
            <Autocomplete.List>
              {(u: string) => (
                <Autocomplete.Item key={u} value={u} className={`${menuStyles.item} ${menuStyles.mono}`}>
                  {u}
                </Autocomplete.Item>
              )}
            </Autocomplete.List>
          </Autocomplete.Popup>
        </Autocomplete.Positioner>
      </Autocomplete.Portal>
    </Autocomplete.Root>
  );
}
