import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { MetaOutputBody, RestoreStatus } from '@/api/gen/types.gen';
import { renderApp } from '@/features/shell/testing';
import { problem } from '@/test/requests';
import { session } from '@/test/session';
import { server } from '@/test/setup';

const FINGERPRINT = 'SHA256:9c41 7ad2 03fe 6b18';

function snapshotFile(fingerprint = FINGERPRINT, format = 1) {
  const header = JSON.stringify({
    format,
    schema_version: 3,
    server_version: 'v1.3.2',
    created_at: '2026-12-10T03:00:00Z',
    fingerprint,
    tables: [{ name: 'orgs', rows: 40 }],
  });
  return new File(
    [`envark-snapshot ${format}\n${header}\n\u0000\u0001binary`],
    'envark-snapshot-20261210-030000.snap',
  );
}

const encryptedFile = () =>
  new File(
    ['age-encryption.org/v1\n-> X25519 abc\n--- def\n\u0000'],
    'envark-snapshot-20261210-030000.snap.age',
  );

const kitFile = (fingerprint = FINGERPRINT) =>
  new File(
    [`EnvArk 急救恢复卡\n\n实例指纹      ${fingerprint}\n根密钥恢复码  MOCK-ABCD-EFGH-IJKL-MNOP\n`],
    'envark-recovery-kit.txt',
    { type: 'text/plain' },
  );

/** A root key recovery code as a recovery kit prints it. */
const CODE = 'MFRG-GZDF-MZTW-Q2LK-NNWG-23TP-OBYX-E43U-OV3H-O6LZ-PIYT-EMZU-GU3D';

const RESTORE = '/api/v1/setup/restore';

/**
 * Serves a fresh instance that takes any snapshot: half the rows are written
 * at the first look, all at the next. Returns the uploaded forms.
 */
function serveRestore() {
  const uploads: FormData[] = [];
  let status: RestoreStatus = { state: 'idle', rows_written: 0, rows_total: 0, upgrade: false };
  server.use(
    http.get('/api/v1/meta', () =>
      HttpResponse.json<MetaOutputBody>({
        version: 'v1.3.2',
        api_version: 1,
        initialized: status.state === 'succeeded',
        sealed: false,
        registration: false,
        mcp: false,
        capabilities: ['secrets', 'audit', 'backup'],
      }),
    ),
    http.post(RESTORE, async ({ request }) => {
      uploads.push(await request.formData());
      status = { state: 'running', rows_written: 0, rows_total: 40, upgrade: false };
      return HttpResponse.json<RestoreStatus>(status, { status: 202 });
    }),
    http.get(RESTORE, () => {
      if (status.state === 'running') {
        const rows_written = status.rows_written + 20;
        status = { ...status, rows_written, state: rows_written === 40 ? 'succeeded' : 'running' };
      }
      return HttpResponse.json<RestoreStatus>(status);
    }),
  );
  return uploads;
}

/** The fresh instance's restore page; nobody is logged in. */
function open() {
  const uploads = serveRestore();
  const view = renderApp('/setup/restore');
  session.end();
  return { ...view, uploads };
}

describe('从快照恢复', () => {
  it('restores a snapshot and sends the user to login', async () => {
    const { user, router, uploads } = open();
    const snapshot = snapshotFile();
    await user.upload(await screen.findByLabelText('快照包'), snapshot);
    expect(await screen.findByText(/快照包，来自 EnvArk v1\.3\.2/)).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '下一步' }));

    await user.upload(await screen.findByLabelText('急救恢复卡'), kitFile());
    expect(await screen.findByText(`急救恢复卡，实例指纹 ${FINGERPRINT}`)).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '开始恢复' }));

    expect(await screen.findByRole('progressbar', { name: '恢复进度' })).toBeTruthy();
    expect(await screen.findByRole('heading', { name: '恢复完成' }, { timeout: 5000 })).toBeTruthy();
    expect(screen.getByText('已写入 40 行，共 40 行')).toBeTruthy();
    expect(uploads).toHaveLength(1);
    const sent = uploads[0];
    expect(sent?.get('snapshot')).toHaveProperty('name', snapshot.name);
    expect(sent?.get('recovery_kit')).toHaveProperty('name', 'envark-recovery-kit.txt');
    expect(sent?.has('recovery_code')).toBe(false);
    expect(sent?.has('backup_key')).toBe(false);

    await user.click(screen.getByRole('button', { name: '前往登录' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(await screen.findByLabelText('用户名或邮箱')).toBeTruthy();
  });

  it('restores with the recovery code typed in place of the kit', async () => {
    const { user, uploads } = open();
    await user.upload(await screen.findByLabelText('快照包'), snapshotFile());
    await user.click(await screen.findByRole('button', { name: '下一步' }));

    await user.click(await screen.findByRole('button', { name: '改为输入根密钥恢复码' }));
    expect(screen.getByRole('heading', { name: '输入根密钥恢复码' })).toBeTruthy();
    const input = screen.getByLabelText('根密钥恢复码');
    await user.type(input, 'abcd-efgh');
    await user.click(screen.getByRole('button', { name: '开始恢复' }));
    expect(await screen.findByText('根密钥恢复码格式不正确')).toBeTruthy();
    expect(uploads).toEqual([]);

    // Lower case, without separators.
    await user.clear(input);
    await user.type(input, CODE.toLowerCase().replaceAll('-', ''));
    await user.click(screen.getByRole('button', { name: '开始恢复' }));
    expect(await screen.findByRole('heading', { name: '恢复完成' }, { timeout: 5000 })).toBeTruthy();
    expect(uploads).toHaveLength(1);
    expect(uploads[0]?.get('recovery_code')).toBe(CODE.replaceAll('-', ''));
    expect(uploads[0]?.has('recovery_kit')).toBe(false);
  });

  it('rejects a file that is not a snapshot, or one from a newer version', async () => {
    const { user } = open();
    const input = await screen.findByLabelText('快照包');
    await user.upload(input, new File(['hello'], 'notes.snap'));
    expect(await screen.findByText('不是 EnvArk 快照包')).toBeTruthy();
    expect(screen.getByRole('button', { name: '下一步' })).toHaveProperty('disabled', true);

    await user.upload(input, snapshotFile(FINGERPRINT, 2));
    expect(await screen.findByText('快照包来自更新版本的 EnvArk，需要先升级服务端')).toBeTruthy();
    expect(screen.getByRole('button', { name: '下一步' })).toHaveProperty('disabled', true);
  });

  it('reads a kit written in English', async () => {
    const { user } = open();
    await user.upload(await screen.findByLabelText('快照包'), snapshotFile());
    await user.click(screen.getByRole('button', { name: '下一步' }));
    const kit = `EnvArk recovery kit\n\nInstance fingerprint    ${FINGERPRINT}\nRoot key recovery code  ${CODE}\n`;
    await user.upload(await screen.findByLabelText('急救恢复卡'), new File([kit], 'envark-recovery-kit.txt'));
    expect(await screen.findByText(`急救恢复卡，实例指纹 ${FINGERPRINT}`)).toBeTruthy();
  });

  it('rejects a kit that is not one, or one of another instance', async () => {
    const { user } = open();
    await user.upload(await screen.findByLabelText('快照包'), snapshotFile());
    await user.click(await screen.findByRole('button', { name: '下一步' }));
    const input = await screen.findByLabelText('急救恢复卡');

    await user.upload(input, new File(['hello'], 'notes.txt', { type: 'text/plain' }));
    expect(await screen.findByText('不是 EnvArk 急救恢复卡')).toBeTruthy();
    expect(screen.getByRole('button', { name: '开始恢复' })).toHaveProperty('disabled', true);

    await user.upload(input, kitFile('SHA256:0000 1111 2222 3333'));
    expect(await screen.findByText('急救恢复卡与快照包不属于同一实例')).toBeTruthy();
    expect(screen.getByRole('button', { name: '开始恢复' })).toHaveProperty('disabled', true);
  });

  it('goes back to the kit step when the server refuses the recovery code', async () => {
    const { user } = open();
    server.use(http.post(RESTORE, () => problem(422, 'kit_code_invalid')));
    await user.upload(await screen.findByLabelText('快照包'), snapshotFile());
    await user.click(await screen.findByRole('button', { name: '下一步' }));
    await user.click(await screen.findByRole('button', { name: '改为输入根密钥恢复码' }));
    await user.type(screen.getByLabelText('根密钥恢复码'), CODE);
    await user.click(screen.getByRole('button', { name: '开始恢复' }));
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', '根密钥恢复码格式不正确');
    expect(screen.getByRole('heading', { name: '输入根密钥恢复码' })).toBeTruthy();
  });

  it('asks for the backup private key of an encrypted snapshot', async () => {
    const { user } = open();
    const keys: unknown[] = [];
    server.use(
      http.post(RESTORE, async ({ request }) => {
        keys.push((await request.formData()).get('backup_key'));
        return problem(422, 'backup_key_mismatch');
      }),
    );
    await user.upload(await screen.findByLabelText('快照包'), encryptedFile());
    expect(await screen.findByText('快照包，已用备份公钥加密')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '下一步' }));
    expect(await screen.findByText('快照包已用备份公钥加密，需要对应私钥')).toBeTruthy();

    await user.type(screen.getByLabelText('备份私钥'), 'AGE-SECRET-KEY-1WRONG');
    await user.click(screen.getByRole('button', { name: '下一步' }));
    await user.upload(await screen.findByLabelText('急救恢复卡'), kitFile());
    await user.click(await screen.findByRole('button', { name: '开始恢复' }));

    // The server finds the key does not open the snapshot: back to the first step.
    expect(await screen.findByText('私钥与快照包的备份公钥不匹配')).toBeTruthy();
    expect(screen.getByRole('heading', { name: '选择快照包' })).toBeTruthy();
    expect(keys).toEqual(['AGE-SECRET-KEY-1WRONG']);
  });
});
