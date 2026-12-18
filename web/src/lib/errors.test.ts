import { describe, expect, it } from 'vitest';
import { ApiError } from '@/api/client';
import { errorMessage, fieldErrorMessage, messageFor } from './errors';

describe('error messages', () => {
  it('tells apart why a reference cannot be saved', () => {
    const f = (message?: string) => fieldErrorMessage({ code: 'ref_invalid', message });
    expect(f('source project not found')).toBe('来源项目不存在');
    expect(f('source environment not found')).toBe('来源环境不存在');
    expect(f('source key not found')).toBe('来源密钥不存在');
    expect(f('a key cannot reference itself')).toBe('不能引用自身');
    expect(f()).toBe('来源密钥不存在');
    expect(errorMessage(new ApiError(409, 'ref_invalid', 'source key was deleted'))).toBe('来源已删除');
  });

  it('points to the 引用 dialog for a key found in several folders', () => {
    expect(messageFor('ref_ambiguous')).toContain('在「引用」对话框中选择具体的来源密钥');
  });

  it('asks to upgrade the server first for a snapshot from a newer version', () => {
    expect(messageFor('snapshot_too_new')).toBe('快照包来自更新版本的 EnvArk，需要先升级服务端');
  });

  it('names sync failures in the words of the sync rules', () => {
    expect(messageFor('platform_unreachable')).toBe('无法连接');
    expect(messageFor('platform_not_found')).toBe('目标不存在');
  });
});
