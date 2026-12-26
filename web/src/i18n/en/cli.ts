/** English for texts used only in features/cli. */
export const cli = {
  '短码为 8 位字母': 'The code is 8 letters long',
  输入终端显示的短码: 'Enter the code shown in the terminal',
  '8 位字母，例如 WDJB-MJHT': '8 letters, such as WDJB-MJHT',
  继续: 'Continue',
  正在读取登录请求: 'Loading the login request',
  已允许: 'Allowed',
  '设备 {device} 已登录，回到终端继续操作，此页面可以关闭':
    'Device {device} is logged in. Go back to the terminal to continue; this page can be closed',
  '设备 {device} 未登录，终端显示「登录已被拒绝」':
    'Device {device} was not logged in. The terminal shows that the login was denied',
  '在终端重新执行 envark login': 'Run envark login again in the terminal',
  '允许此设备登录？': 'Allow this device to log in?',
  '允许后，该设备上的 envark 以 {username} 的身份读取密钥':
    'envark on the device will read secrets as {username}',
  '允许后，该设备上的 envark 以当前账号的身份读取密钥':
    'envark on the device will read secrets as the current account',
  核对终端显示的短码与此处一致后再允许: 'Check that the terminal shows the same code before allowing',
  允许: 'Allow',
} as const;
