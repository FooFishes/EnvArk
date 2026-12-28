import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { MailSettings } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { recordRequests, validationFailed } from '@/test/requests';
import { server } from '@/test/setup';

const ENDPOINT = '/api/v1/instance/mail';
const TEST = `${ENDPOINT}/test`;

const off: MailSettings = {
  configured: false,
  host: '',
  port: 587,
  security: 'starttls',
  username: '',
  has_password: false,
  from: '',
  version: 'v0',
};
const configured: MailSettings = {
  ...off,
  configured: true,
  host: 'smtp.example.com',
  from: 'envark@example.com',
  updated_at: '2026-01-01T00:00:00Z',
  version: 'v1',
};

/** Answers the mail settings with what `current` returns at the time of each request. */
function serveMail(current: () => MailSettings) {
  server.use(http.get(ENDPOINT, () => HttpResponse.json(current())));
}

const noContent = () => new HttpResponse(null, { status: 204 });

describe('邮件发信', () => {
  it('says email is off until saved, sends a test email and saves', async () => {
    const smtp = {
      host: 'smtp.example.com',
      port: 465,
      security: 'tls' as const,
      username: 'envark',
      from: 'EnvArk <envark@example.com>',
    };
    let mail = off;
    serveMail(() => mail);
    server.use(
      http.post(
        TEST,
        () =>
          validationFailed({
            location: 'body',
            code: 'mail_send_failed',
            message: 'dial tcp: connection refused',
          }),
        { once: true },
      ),
      http.post(TEST, noContent),
      http.put(ENDPOINT, () => {
        mail = { ...configured, ...smtp, has_password: true };
        return HttpResponse.json(mail);
      }),
    );
    const tested = recordRequests('post', TEST);
    const saved = recordRequests('put', ENDPOINT);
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
    expect(tested).toEqual([
      {
        method: 'POST',
        path: TEST,
        body: { host: 'fail.example.com', port: 587, security: 'starttls', from: smtp.from },
      },
      { method: 'POST', path: TEST, body: { ...smtp, password: 'smtp-secret' } },
    ]);
    expect(saved).toEqual([
      { method: 'PUT', path: ENDPOINT, body: { ...smtp, password: 'smtp-secret', version: 'v0' } },
    ]);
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
    let mail = configured;
    serveMail(() => mail);
    server.use(
      http.delete(ENDPOINT, () => {
        mail = off;
        return noContent();
      }),
    );
    const sent = recordRequests('delete', ENDPOINT);
    const { user } = renderApp(`/o/${ORG}/instance/mail`);
    await user.click(await screen.findByRole('button', { name: '停用' }));
    const confirm = await screen.findByRole('alertdialog');
    expect(within(confirm).getByText('停用邮件发信？')).toBeTruthy();
    expect(sent).toEqual([]);
    await user.click(within(confirm).getByRole('button', { name: '停用' }));
    expect(await screen.findByText('未配置')).toBeTruthy();
    expect(sent).toEqual([{ method: 'DELETE', path: ENDPOINT, body: undefined }]);
    // The form is empty again.
    await waitFor(() => expect(screen.getByLabelText('SMTP 服务器')).toHaveProperty('value', ''));
  });

  it('asks for the password again before testing another server', async () => {
    serveMail(() => ({ ...configured, username: 'envark', has_password: true }));
    server.use(
      http.post(TEST, () => validationFailed({ location: 'body.password', code: 'password_required' }), {
        once: true,
      }),
      http.post(TEST, noContent),
    );
    const sent = recordRequests('post', TEST);
    const { user } = renderApp(`/o/${ORG}/instance/mail`);
    const host = await screen.findByLabelText('SMTP 服务器');
    await user.clear(host);
    await user.type(host, 'smtp.elsewhere.example');
    await user.click(screen.getByRole('button', { name: '发送测试邮件' }));
    expect(await screen.findByText('服务器、端口或用户名已改动，重新填写密码后再发送测试邮件')).toBeTruthy();

    await user.type(screen.getByLabelText('密码'), 'other-secret');
    await user.click(screen.getByRole('button', { name: '发送测试邮件' }));
    expect(await screen.findByText('测试邮件已发往 alice@acme.example')).toBeTruthy();
    const body = {
      host: 'smtp.elsewhere.example',
      port: 587,
      security: 'starttls',
      username: 'envark',
      from: 'envark@example.com',
    };
    expect(sent).toEqual([
      { method: 'POST', path: TEST, body },
      { method: 'POST', path: TEST, body: { ...body, password: 'other-secret' } },
    ]);
  });

  it('is forbidden to users who are not instance administrators', async () => {
    renderApp(`/o/${ORG}/instance/mail`, 'bob');
    expect(await screen.findByText('无权访问')).toBeTruthy();
  });
});
