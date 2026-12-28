import { describe, expect, it } from 'vitest';
import { ApiError } from '@/api/client';
import { errorMessage, fieldErrorMessage } from './errors';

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
});
