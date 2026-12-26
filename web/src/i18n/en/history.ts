/** English for texts used only in features/history. */
export const history = {
  暂无环境: 'No environments yet',
  暂无匹配的键名: 'No matching keys',
  '缺少 {lacking} 项': '{lacking} missing',
  有: 'Present',
  缺少: 'Missing',
  '有缺失（{count}）': 'With gaps ({count})',
  返回项目: 'Back to project',
  全部文件夹: 'All folders',
  暂无改动: 'No changes yet',
  暂无匹配的改动: 'No matching changes',
  修改人: 'Changed by',
  '另有 {hidden} 项无权查看': '{hidden} more not visible to you',
  回滚到此时间点: 'Roll back to this point',
  '回滚到 {rollbackTo}': 'Rolled back to {rollbackTo}',
  '已回滚 {changed} 项': 'Rolled back {changed} {changed, plural, one {key} other {keys}}',
  没有需要回滚的键: 'There is nothing to roll back',
  '把 {env} 回滚到 {at}？': 'Roll back {env} to {at}?',
  '当前内容与该时间点相同，没有需要回滚的键。':
    'The contents are the same as at that point, so there is nothing to roll back.',
  '{env} 已开启审批保护，以下 {count} 项经批准后恢复为该时间点的内容。':
    '{env} has approval protection. Once approved, {count, plural, one {this key is} other {these # keys are}} restored to that point.',
  '以下 {count} 项将恢复为该时间点的内容，回滚本身也生成新版本。':
    '{count} {count, plural, one {key is} other {keys are}} restored to that point. The rollback creates new versions too.',
  恢复: 'Restore',
  恢复文件夹: 'Restore folder',
} as const;
