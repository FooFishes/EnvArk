import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { Check, X } from 'lucide-react';
import { useState } from 'react';
import {
  getMcpSettingsOptions,
  getMcpSettingsQueryKey,
  getMetaQueryKey,
  updateMcpSettingsMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { InstanceFrame } from '@/features/instance/InstanceFrame';
import { useReauth } from '@/features/project/Reauth';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { CopyButton, copyText, layout, ProductName, Switch, useToast } from '@/ui';
import styles from './McpSettings.module.css';

/** 实例设置 / Agent 接入: whether agents may connect over MCP, and the address to give them. */
export function McpSettings({ org }: { org: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { data } = useSuspenseQuery(getMcpSettingsOptions());
  const { guard, dialog } = useReauth();
  const save = useMutation(updateMcpSettingsMutation());
  const [error, setError] = useState<unknown>();

  const change = async (enabled: boolean) => {
    setError(undefined);
    try {
      await guard(tr('开放 Agent 接入'), async () => {
        const saved = await save.mutateAsync({ body: { enabled, version: data.version } });
        qc.setQueryData(getMcpSettingsQueryKey(), saved);
        // 个人设置 lists authorized agents by what the instance metadata says.
        void qc.invalidateQueries({ queryKey: getMetaQueryKey() });
        toast(enabled ? tr('已开放 Agent 接入') : tr('已关闭 Agent 接入'));
      });
    } catch (err) {
      setError(err);
      void qc.invalidateQueries({ queryKey: getMcpSettingsQueryKey() });
    }
  };

  const command = data.endpoint && `claude mcp add --transport http envark ${data.endpoint}`;
  return (
    <InstanceFrame org={org} current="mcp">
      <div className={styles.page}>
        {error !== undefined && (
          <p role="alert" className={layout.errorText}>
            {errorMessage(error)}
          </p>
        )}
        <div className={styles.row}>
          <div className={styles.text}>
            <span className={styles.label} aria-hidden>
              {tr('开放 Agent 接入')}
            </span>
            <span className={styles.note}>
              {data.missing
                ? tr('需要先在服务端设置公开地址 ENVARK_PUBLIC_URL')
                : tr('每个用户自己授权 Agent，并选择它能操作的项目；关闭后所有 Agent 立即无法访问')}
            </span>
          </div>
          <Switch
            checked={data.enabled}
            disabled={save.isPending || (!data.enabled && Boolean(data.missing))}
            label={tr('开放 Agent 接入')}
            hideLabel
            onCheckedChange={(on) => void change(on)}
          />
        </div>

        <section className={styles.section} aria-label={tr('权限范围')}>
          <h2 className={styles.title}>{tr('权限范围')}</h2>
          <div className={styles.scopes}>
            <ul className={styles.scope}>
              {[
                tr('查看项目、环境、键名和改动记录'),
                tr('新建和修改内容，需用户允许写入'),
                tr('管理成员、权限和设置，需用户允许管理组织'),
                tr('请用户在网页里填写密钥的值'),
                tr('准备删除、回滚、审批和权限改动，由用户在网页里确认后执行'),
              ].map((t) => (
                <li key={t}>
                  <Check size={14} strokeWidth={2.4} aria-hidden />
                  <span>
                    <span className="sr-only">{tr('可以：')}</span>
                    {t}
                  </span>
                </li>
              ))}
            </ul>
            <ul className={`${styles.scope} ${styles.never}`}>
              {[tr('读取密钥的值'), tr('轮换或导出根密钥'), tr('修改用户自己的登录方式')].map((t) => (
                <li key={t}>
                  <X size={14} strokeWidth={2.4} aria-hidden />
                  <span>
                    <span className="sr-only">{tr('不可以：')}</span>
                    {t}
                  </span>
                </li>
              ))}
            </ul>
          </div>
        </section>

        {data.enabled && data.endpoint && command && (
          <section className={styles.section} aria-label={tr('连接方式')}>
            <h2 className={styles.title}>{tr('连接方式')}</h2>
            <p className={styles.products}>
              <ProductName product="claude">Claude</ProductName>
              <ProductName product="openai">ChatGPT</ProductName>
              <ProductName product="cursor">Cursor</ProductName>
              <span className={styles.note}>{tr('以及其他支持远程 MCP 的 Agent')}</span>
            </p>
            <Copyable label={tr('在 Agent 的连接器或 MCP 设置里添加此地址')} text={data.endpoint} />
            <Copyable label={tr('在 Claude Code 里添加')} text={command} />
            <p className={styles.note}>
              {tr('Claude 网页版和 ChatGPT 从厂商的服务器连接，此地址需要能从公网访问')}
            </p>
          </section>
        )}
      </div>
      {dialog}
    </InstanceFrame>
  );
}

function Copyable({ label, text }: { label: string; text: string }) {
  return (
    <div className={styles.copyable}>
      <span className={styles.note}>{label}</span>
      <div className={styles.address}>
        <code>{text}</code>
        <CopyButton size="sm" variant="secondary" onCopy={() => copyText(text)} />
      </div>
    </div>
  );
}
