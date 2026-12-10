---
id: web-console
scope:
  - web/**
sections:
  configurable:
    confirmed_hash: "6ac227ada926"
  visibility:
    confirmed_hash: "6c8b8cc94eb8"
---
# Web 控制台

Web 控制台是用户在浏览器中使用 EnvArk 的管理界面，以独立前端容器部署，见 @deployment#components。各页面的详细交互规则在首次实现对应页面时补充。

## 可配置范围 {#configurable}

EnvArk 的全部业务与系统能力都可以在 Web 控制台中配置，并立即生效。

- 各文档中允许调整或设置的配置项，都可以在 Web 控制台中修改。
- 命令行与 API 支持的全部配置操作，Web 控制台也都支持。
- 用户在 Web 控制台修改设置后，新设置立即生效，不需要重启服务端。

例外：

- 根密钥采用自动保管方式时，根密钥通过环境变量或容器 Secret 提供，不在 Web 控制台中配置，见 @encryption#unseal。

## 按身份显示 {#visibility}

不同身份的用户登录 Web 控制台后，看到的菜单与设置项按对应身份的权限收敛。身份的定义见 @access-control#roles。

```sketch 不同身份看到的菜单
```

- 用户登录后，Web 控制台只显示当前身份有权访问的菜单与设置项。
- 用户没有权限的菜单与设置项直接隐藏，不显示为灰色。
- 用户只有「查看」权限的设置项显示为只读，并带有「只读」标签。
- 用户在菜单中只看到被授权的项目、环境、文件夹与证书，见 @access-control#path-policy。
- 用户通过链接直接打开没有权限的页面时，Web 控制台显示「无权访问」。
- 用户的身份被修改后，用户下次打开或刷新页面时看到新的权限范围。
