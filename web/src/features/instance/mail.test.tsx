import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';

describe('邮件发信', () => {
  it('says email is off until saved, sends a test email and saves', async () => {
    const { user } = renderApp(`/o/${ORG}/instance/mail`);
    expect(await screen.findByText('未配置')).toBeTruthy();
    expect(screen.getByText('证书到期提醒只发往控制台与 Webhook，不发送邮件')).toBeTruthy();
    const test = screen.getByRole('button', { name: '发送测试邮件' });
    expect(test.hasAttribute('disabled')).toBe(true);

    await user.type(screen.getByLabelText('SMTP 服务器'), 'fail.example.com');
    await user.type(screen.getByLabelText('发件地址'), 'EnvArk <envark@example.com>');
    await user.click(test);
    expect(await screen.findByText('发送失败：dial tcp: connection refused')).toBeTruthy();

    await user.clear(screen.getByLabelText('SMTP 服务器'));
    await user.type(screen.getByLabelText('SMTP 服务器'), 'smtp.example.com');
    await user.selectOptions(screen.getByLabelText('加密方式'), 'tls');
    expect((screen.getByLabelText('端口') as HTMLInputElement).value).toBe('465');
    await user.type(screen.getByLabelText('用户名'), 'envark');
    await user.type(screen.getByLabelText('密码'), 'smtp-secret');
    await user.click(test);
    expect(await screen.findByText('测试邮件已发往 alice@acme.example')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已保存邮件发信设置')).toBeTruthy();
    expect(await screen.findByText('已配置')).toBeTruthy();
    expect((screen.getByLabelText('密码') as HTMLInputElement).placeholder).toBe('已设置，留空保持不变');
    const { certsState } = await import('@/mocks/certsDb');
    expect(certsState().mail).toMatchObject({
      host: 'smtp.example.com',
      port: 465,
      security: 'tls',
      password: 'smtp-secret',
    });
  });

  it('asks before leaving with unsaved settings', async () => {
    const { user, router } = renderApp(`/o/${ORG}/instance/mail`);
    await user.type(await screen.findByLabelText('SMTP 服务器'), 'smtp.example.com');
    await user.click(screen.getByRole('link', { name: '密钥' }));
    const ask = await screen.findByRole('alertdialog', { name: '放弃未保存的内容？' });
    expect(router.state.location.pathname).toBe(`/o/${ORG}/instance/mail`);
    await user.click(within(ask).getByRole('button', { name: '放弃' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/projects`));
  });

  it('stops sending email after confirming', async () => {
    const { certsState } = await import('@/mocks/certsDb');
    certsState().mail = {
      host: 'smtp.example.com',
      port: 587,
      security: 'starttls',
      username: '',
      password: null,
      from: 'envark@example.com',
      updatedAt: new Date().toISOString(),
    };
    const { user } = renderApp(`/o/${ORG}/instance/mail`);
    await user.click(await screen.findByRole('button', { name: '停用' }));
    const confirm = await screen.findByRole('alertdialog');
    expect(within(confirm).getByText('停用邮件发信？')).toBeTruthy();
    await user.click(within(confirm).getByRole('button', { name: '停用' }));
    expect(await screen.findByText('未配置')).toBeTruthy();
    expect(certsState().mail).toBeNull();
  });

  it('asks for the password again before testing another server', async () => {
    const { certsState } = await import('@/mocks/certsDb');
    certsState().mail = {
      host: 'smtp.example.com',
      port: 587,
      security: 'starttls',
      username: 'envark',
      password: 'smtp-secret',
      from: 'envark@example.com',
      updatedAt: new Date().toISOString(),
    };
    const { user } = renderApp(`/o/${ORG}/instance/mail`);
    const host = await screen.findByLabelText('SMTP 服务器');
    await user.clear(host);
    await user.type(host, 'smtp.elsewhere.example');
    await user.click(screen.getByRole('button', { name: '发送测试邮件' }));
    expect(await screen.findByText('服务器、端口或用户名已改动，重新填写密码后再发送测试邮件')).toBeTruthy();

    await user.type(screen.getByLabelText('密码'), 'other-secret');
    await user.click(screen.getByRole('button', { name: '发送测试邮件' }));
    expect(await screen.findByText('测试邮件已发往 alice@acme.example')).toBeTruthy();
  });

  it('is forbidden to users who are not instance administrators', async () => {
    renderApp(`/o/${ORG}/instance/mail`, 'bob');
    expect(await screen.findByText('无权访问')).toBeTruthy();
  });
});
