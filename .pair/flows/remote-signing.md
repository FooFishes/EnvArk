---
id: remote-signing
sections:
  sequence:
    confirmed_hash: "e0d934ca5f47"
---
# 远程签名链路

本流程串联一次发版签名从 CI 流水线发起、经过机器认证、权限校验与可选审批，直至取回签名值的完整过程，涉及 @identity、@access-control 与 @kms。

## 签名交互链路 {#sequence}

流水线以机器身份登录 EnvArk，只向服务端提交制品摘要。签名密钥开启审批保护时，链路中增加组织管理员审批环节。

```mermaid
sequenceDiagram
    participant CI as 流水线（Jenkins / GitHub Actions）
    participant EA as EnvArk
    participant Admin as 组织管理员
    CI->>EA: 以 AppRole 或 OIDC 联邦认证登录
    CI->>CI: 计算制品的 SHA-256 摘要
    CI->>EA: 提交摘要，请求签名
    alt 调用方没有「签名」权限
        EA-->>CI: 拒绝
    else 签名密钥开启审批保护
        EA->>Admin: 签名请求进入待审批列表
        alt 组织管理员批准
            EA-->>CI: 返回签名值
        else 组织管理员拒绝
            EA-->>CI: 签名请求失败
        end
    else 未开启审批保护
        EA-->>CI: 返回签名值
    end
    CI->>CI: 把签名值封装进制品
```

- 流水线通过 AppRole 或 OIDC 联邦认证登录 EnvArk，见 @identity#machine-auth。
- 流水线在本地计算制品的 SHA-256 摘要，只提交摘要，不上传制品本身。
- 调用方没有「签名」权限时，EnvArk 拒绝请求，见 @access-control#actions。
- 签名密钥开启审批保护时，签名请求进入待审批列表，等待组织管理员批准或拒绝，见 @access-control#change-request。
- 签名密钥未开启审批保护时，EnvArk 直接返回签名值，由流水线封装进制品。
- 组织管理员批准签名请求时，EnvArk 返回签名值，由流水线封装进制品。
- 组织管理员拒绝签名请求时，签名请求返回失败。
- 签名私钥始终不可导出，每次签名都写入审计日志，见 @kms#remote-signing。
