import { describe, expect, it } from 'vitest';
import type { ListProjectsResponse, MetaOutputBody, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { visibleMenus } from './menus';

const meta = { capabilities: ['secrets', 'approvals', 'audit', 'kms'] } as unknown as MetaOutputBody;
const access = (permissions: Record<string, string>) =>
  ({ name: 'Acme', slug: 'acme', permissions }) as OrgAccessOutputBody;
const projects = (n: number) =>
  ({
    projects: Array.from({ length: n }, (_, i) => ({ name: `p${i}`, kms: false })),
  }) as unknown as ListProjectsResponse;

describe('sidebar menus', () => {
  it('hides 密钥 and 审批 from a user given no project', () => {
    const shown = visibleMenus(meta, access({ 'audit.logs': 'view' }), projects(0));
    expect([...shown]).toEqual(['audit']);
  });

  it('shows 密钥 and 审批 once a project is given', () => {
    expect([...visibleMenus(meta, access({}), projects(1))]).toEqual(['projects', 'approvals']);
  });

  it('shows 密钥 to who may create projects', () => {
    expect(visibleMenus(meta, access({ 'secrets.projects': 'edit' }), projects(0)).has('projects')).toBe(
      true,
    );
  });

  it('shows 审批 to holders of the 审批 group without any project', () => {
    const shown = visibleMenus(meta, access({ 'approvals.requests': 'view' }), projects(0));
    expect([...shown]).toEqual(['approvals']);
    expect([...visibleMenus(meta, access({ 'approvals.protection': 'view' }), projects(0))]).toEqual([
      'approvals',
    ]);
  });
});
