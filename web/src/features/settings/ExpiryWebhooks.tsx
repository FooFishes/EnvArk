import { useMutation } from '@tanstack/react-query';
import { X } from 'lucide-react';
import { useId } from 'react';
import { ApiError } from '@/api/client';
import { testExpiryWebhookMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { WebhookInput, WebhookListSetting } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button, IconButton, Input, Tag } from '@/ui';
import styles from './OrgSettings.module.css';

/** The most webhooks an organization keeps. */
export const MAX_WEBHOOKS = 10;

export interface WebhookDraft {
  /** Absent for a webhook not saved yet. */
  id?: string;
  /** Tells unsaved rows apart. */
  key: string;
  url: string;
  /** A new secret; empty keeps the stored one unless clearSecret. */
  secret: string;
  hasSecret: boolean;
  clearSecret: boolean;
}

let seq = 0;

export function draftHooks(s: WebhookListSetting | undefined): WebhookDraft[] {
  return (s?.value ?? []).map((h) => ({
    id: h.id,
    key: h.id,
    url: h.url,
    secret: '',
    hasSecret: h.has_secret,
    clearSecret: false,
  }));
}

export function hooksDirty(draft: WebhookDraft[], s: WebhookListSetting | undefined): boolean {
  const saved = s?.value ?? [];
  if (draft.length !== saved.length) return true;
  return draft.some(
    (d, i) => d.id !== saved[i]?.id || d.url.trim() !== saved[i]?.url || d.secret !== '' || d.clearSecret,
  );
}

export function hooksBody(draft: WebhookDraft[]): WebhookInput[] {
  return draft.map((d) => ({
    id: d.id,
    url: d.url.trim(),
    secret: d.secret ? d.secret : d.clearSecret ? '' : undefined,
  }));
}

const urlMessages: Record<string, string> = {
  invalid_url: tr('仅限 http 或 https 地址'),
  too_many: tr('最多 {max} 个地址', { max: MAX_WEBHOOKS }),
};

/** The error of one webhook row, or of the list, after saving. */
export function hookError(err: unknown, index?: number): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  const loc = index === undefined ? 'body.expiry_webhooks' : `body.expiry_webhooks[${index}].url`;
  const f = err.field(loc);
  return f ? (urlMessages[f.code] ?? errorMessage(err)) : undefined;
}

export function hasHookError(err: unknown): boolean {
  return err instanceof ApiError && err.fields.some((f) => f.location.startsWith('body.expiry_webhooks'));
}

/**
 * 接收提醒的 Webhook: addresses that receive each expiry reminder as JSON, each
 * with an optional signing secret and a 发送测试 button.
 */
export function ExpiryWebhooks({
  org,
  setting,
  draft,
  saveError,
  onChange,
}: {
  org: string;
  setting: WebhookListSetting;
  draft: WebhookDraft[];
  saveError: unknown;
  onChange: (draft: WebhookDraft[]) => void;
}) {
  const labelId = useId();
  const editable = setting.editable;
  const rows = editable ? draft : draftHooks(setting);
  const update = (key: string, next: Partial<WebhookDraft>) =>
    onChange(draft.map((d) => (d.key === key ? { ...d, ...next } : d)));

  return (
    <section className={styles.hooks} aria-labelledby={labelId}>
      <div className={styles.itemLabel}>
        <span className={styles.labelLine}>
          <span id={labelId} className={styles.label}>
            {tr('接收提醒的 Webhook')}
          </span>
          {!editable && <Tag variant="weak">{tr('只读')}</Tag>}
        </span>
        <span className={styles.hint}>
          {tr('地址可以是内网地址；设置签名密钥后，请求头 X-EnvArk-Signature 带有正文的 HMAC-SHA256 签名')}
        </span>
      </div>
      {rows.length === 0 && !editable && <span className={styles.none}>—</span>}
      {rows.map((h, i) =>
        editable ? (
          <WebhookRow
            key={h.key}
            org={org}
            hook={h}
            index={i}
            error={hookError(saveError, i)}
            onChange={(next) => update(h.key, next)}
            onRemove={() => onChange(draft.filter((d) => d.key !== h.key))}
          />
        ) : (
          <div key={h.key} className={styles.hookRow}>
            <span className={styles.hookUrl}>{h.url}</span>
            {h.hasSecret && <Tag>{tr('已设置签名密钥')}</Tag>}
          </div>
        ),
      )}
      {hookError(saveError) && <span className={styles.error}>{hookError(saveError)}</span>}
      {editable && draft.length < MAX_WEBHOOKS && (
        <span>
          <Button
            size="sm"
            variant="secondary"
            onClick={() =>
              onChange([
                ...draft,
                { key: `new-${++seq}`, url: '', secret: '', hasSecret: false, clearSecret: false },
              ])
            }
          >
            {tr('添加 Webhook')}
          </Button>
        </span>
      )}
    </section>
  );
}

function WebhookRow({
  org,
  hook: h,
  index,
  error,
  onChange,
  onRemove,
}: {
  org: string;
  hook: WebhookDraft;
  index: number;
  error?: string;
  onChange: (next: Partial<WebhookDraft>) => void;
  onRemove: () => void;
}) {
  const test = useMutation(testExpiryWebhookMutation());
  const n = index + 1;
  const testError =
    test.error instanceof ApiError
      ? (() => {
          const f = test.error.fields[0];
          if (f?.code === 'webhook_failed') return tr('发送失败：{message}', { message: f.message ?? '' });
          if (f?.code === 'invalid_url') return urlMessages.invalid_url;
          return errorMessage(test.error);
        })()
      : test.error
        ? errorMessage(test.error)
        : undefined;
  const keepsSecret = h.hasSecret && !h.clearSecret;

  return (
    <div className={styles.hookItem}>
      <div className={styles.hookRow}>
        <Input
          mono
          aria-label={tr('Webhook {n} 地址', { n })}
          placeholder="https://"
          className={styles.hookUrl}
          value={h.url}
          invalid={Boolean(error)}
          onChange={(e) => {
            test.reset();
            onChange({ url: e.target.value });
          }}
        />
        <Input
          type="password"
          autoComplete="new-password"
          aria-label={tr('Webhook {n} 签名密钥', { n })}
          placeholder={keepsSecret ? tr('已设置，留空保持不变') : tr('签名密钥（可选）')}
          className={styles.hookSecret}
          value={h.secret}
          onChange={(e) => onChange({ secret: e.target.value, clearSecret: false })}
        />
        <Button
          size="sm"
          disabled={!h.url.trim()}
          pending={test.isPending}
          onClick={() =>
            test.mutate({
              path: { org },
              body: {
                url: h.url.trim(),
                id: h.id,
                secret: h.secret ? h.secret : h.clearSecret ? '' : undefined,
              },
            })
          }
        >
          {tr('发送测试')}
        </Button>
        <IconButton label={tr('移除 Webhook {n}', { n })} size="sm" onClick={onRemove}>
          <X size={14} strokeWidth={2.2} aria-hidden />
        </IconButton>
      </div>
      {keepsSecret && !h.secret && (
        <span>
          <Button size="sm" variant="link" onClick={() => onChange({ clearSecret: true })}>
            {tr('清除签名密钥')}
          </Button>
        </span>
      )}
      {error && <span className={styles.error}>{error}</span>}
      {test.isSuccess && <span className={styles.hint}>{tr('已发送测试事件')}</span>}
      {testError && <span className={styles.error}>{testError}</span>}
    </div>
  );
}
