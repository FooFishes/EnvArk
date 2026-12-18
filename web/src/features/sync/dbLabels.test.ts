import { describe, expect, it } from 'vitest';
import { dbMessage } from './dbLabels';

describe('database failure reasons', () => {
  it('names a missing account, or a missing database when the server says so', () => {
    expect(dbMessage('platform_not_found', 'role "app" does not exist')).toBe('账号不存在');
    expect(dbMessage('platform_not_found')).toBe('账号不存在');
    expect(dbMessage('platform_not_found', 'database "orders" does not exist')).toBe('数据库不存在');
  });
});
