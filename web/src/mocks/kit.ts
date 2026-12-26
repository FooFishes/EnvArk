/** A recovery kit in the language asked for, like RecoveryKitText in internal/instance. */
export function recoveryKit(request: Request, fingerprint: string, code: string): string {
  return request.headers.get('Accept-Language')?.startsWith('zh')
    ? `EnvArk 急救恢复卡\n\n实例指纹      ${fingerprint}\n根密钥恢复码  ${code}\n`
    : `EnvArk recovery kit\n\nInstance fingerprint    ${fingerprint}\nRoot key recovery code  ${code}\n`;
}
