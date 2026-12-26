# EnvArk Web 控制台

独立的前端工程：不嵌入服务端，开发时不需要 Go，也不需要运行服务端。

## 命令

| 命令                        | 作用                                                                               |
| --------------------------- | ---------------------------------------------------------------------------------- |
| `pnpm install`              | 安装依赖                                                                           |
| `pnpm dev`                  | 启动开发服务器，全部接口由模拟数据响应（MSW）                                      |
| `pnpm dev:server`           | 启动开发服务器，`/api/` 转发到 `ENVARK_SERVER_URL`（默认 `http://localhost:8080`） |
| `pnpm build`                | 类型检查并构建到 `dist/`                                                           |
| `pnpm typecheck`            | 只做类型检查                                                                       |
| `pnpm lint` / `pnpm format` | Biome 检查 / 自动修复                                                              |
| `pnpm test`                 | Vitest 单元与组件测试                                                              |
| `pnpm test:e2e`             | Playwright 端到端测试                                                              |

`dev`、`build`、`typecheck`、`test` 都会先执行 `pnpm gen:api`，从仓库根目录的 `api/openapi.json` 生成接口类型、请求函数与 TanStack Query 选项到 `src/api/gen/`（不提交）。服务端改了接口后，在仓库根目录执行 `go generate ./api` 重新导出契约。

模拟数据的账号：`alice`（组织管理员）、`bob`（成员）、`carol`（审计员，开启了二次验证，验证码 `123456`）、`dave`，密码都是 `envark-demo`。在浏览器控制台执行 `localStorage.setItem('envark.mock.mode', 'fresh')` 后刷新，可以体验未初始化实例的引导流程。

## 技术栈

React 19、TypeScript 7、Vite 8、TanStack Router（文件路由）与 TanStack Query、Base UI、CSS Modules、React Hook Form 与 Zod、Hey API（从 OpenAPI 生成）、MSW、Vitest、Playwright、Biome、lucide-react 图标、Fontsource 自托管字体。

TypeScript 7 不再提供编译器的 JavaScript API，而 Hey API 仍依赖它，所以 `.pnpmfile.cjs` 让生成器单独使用 TypeScript 6；类型检查使用 TypeScript 7。

## 目录

| 目录            | 内容                                                                                                                                                     |
| --------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `src/routes/`   | 页面路由，一个文件一个路由；`routeTree.gen.ts` 由 Vite 插件在 `dev`、`build`、`test` 时生成（不提交），刚检出的代码先执行其中一个再单独 `pnpm typecheck` |
| `src/features/` | 按页面或领域划分的组件与逻辑                                                                                                                             |
| `src/ui/`       | 设计系统组件，只读设计令牌                                                                                                                               |
| `src/styles/`   | 设计令牌 `tokens.css` 与全局样式                                                                                                                         |
| `src/api/`      | 请求客户端、错误类型、QueryClient；`gen/` 为生成代码                                                                                                     |
| `src/i18n/`     | 界面语言：`tr()`、`trNode()` 与英文文案 `en/`                                                                                                            |
| `src/lib/`      | 文案、格式化等工具                                                                                                                                       |
| `src/mocks/`    | 模拟数据与接口处理                                                                                                                                       |

## 约定

- 组件只用 `tokens.css` 中的变量取颜色、圆角、尺寸与字体，不写原始色值。
- 原型画板只作参考，不复制其中的代码与样式。
- 文案规则：
  - 量词写全：「已选 5 项」「被 3 个项目引用」。
  - 不用「·」分隔，并列信息用间距分开。
  - 筛选写成「全部（5）」。
  - 空值写「—」，空状态标题写「暂无…」。
  - 错误直接写原因，不写「抱歉」「您」「请」。
  - 确认框标题用疑问句：「删除密钥 PG_URL？」。
  - 提示只写约束：「仅限小写字母、数字与连字符（-）」。
  - 中文与英文、数字之间加半角空格。
  - 说明不单独成句，融入属性行、标签或提示中。
- 界面语言（`src/i18n/`）：
  - 代码中直接写中文，并用 `tr('已删除项目 {name}', { name })` 包裹；参数中有元素时用 `trNode()`。
  - 新增或修改文案时，在 `src/i18n/en/` 中同名功能的文件里补上英文；多处共用的放在 `common.ts`。缺少英文时类型检查不通过，漏用 `tr()` 或留下不再使用的英文时测试不通过。
  - 英文的单复数写成 `{n, plural, one {# secret} other {# secrets}}`。
  - 同一个中文在英文中有不同说法时，加上不显示的注记区分：`tr('密钥||kms')`。
  - 英文按英文的习惯写，不逐字翻译：校验提示告诉用户怎么填（“Use at least 10 characters”），用 can’t、doesn’t 等缩写，按钮与标题只大写首词。
  - 切换语言会重新加载页面，所以组件之外的常量中也可以用 `tr()`。
- 强调覆盖整个组件（整圈描边、底色），不使用贴着圆角的单侧色条。
- 服务端没有交付的能力（`/api/v1/meta` 的 `capabilities` 中没有）对应的菜单与页面都隐藏。
