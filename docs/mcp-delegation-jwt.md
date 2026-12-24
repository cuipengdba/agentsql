# 用公钥核对 MCP 人员委托令牌

[English](en/mcp-delegation-jwt.md) · [按人过滤](mcp-row-access.md) · [已有 CAS 登录](mcp-cas-bridge.md)

从 v8.10.7 起，业务后台可以用网关公开的 RSA 公钥核对一份人员委托。应用只接收公钥和本人的短期令牌。AgentSQL 保管签名私钥。一个应用可服务多名员工，但要分别使用每位员工的委托和 MCP 会话。

**先选接入方式。** 仅需向网关转交人员凭证时，继续使用[原委托](INTEGRATIONS.md)，最长 30 分钟。需要接入方独立验签时，选择 JWT，最长 5 分钟，两者都受父会话限制。仅有业务系统 CAS 登录时，可沿用应用后台签发、网关验签的 90 秒证明。这三种人员凭证不可混用。

可信登录 → 网关签发委托 → 同时校验 Agent Key 和用户令牌 → 复核当前权限 → 过滤 SQL → 审计。

## 1. 配置网关

备份配置，先在测试环境为 MySQL 或 PostgreSQL 配置一个最小权限 Agent 和人员行策略。启用人员委托会影响部署内普通 HTTP MCP 客户端，请先核对其双请求头支持。在现有配置中合并以下字段。

```yaml
server:
  console_enabled: true
mcp:
  delegation:
    require_human_token: true
    jwt:
      enabled: true
      issuer: https://gateway.example.org
      audience: https://gateway.example.org/mcp
      kid: gateway-01
      private_key_file: /run/secrets/agentsql-delegation.pem
```

- 用密钥管理工具单独生成 RSA 私钥，2048 至 4096 位，指数 65537，未加密 PKCS#8 PEM。将受保护的只读文件挂载给网关运行用户，使用 0400 或 0600 权限。勿复用 CAS 应用密钥、TLS 私钥、发行密钥或 Agent Key。不要把私钥写进 YAML、镜像、代码库或聊天。
- 固定签发者和唯一的目标资源 HTTPS 标识。两个普通 MCP 路径代表同一受众。每个独立网关使用自己的密钥和受众。多个副本需共享一致的密钥配置、网关秘密和会话存储。仅通过 HTTPS 接入，反向代理需保留两份鉴权头并关闭凭证日志。
- 重启并访问 `GET /api/v1/auth/delegation-jwks`，应只见公钥集合。未启用时不提供该入口。配置错误时启动失败。官网是静态演示，请在自己的网关操作。

## 2. 签发和使用

有查询权限的人员登录智盾，打开「任务授权 → MCP 用户身份委托」，选择 Agent，选择「JWT 委托」，核对目标服务后签发。也可用本人的智盾登录令牌向以下接口提交 JSON。不得用 Agent Key 代替登录。

```http
POST /api/v1/auth/delegation-token
Authorization: Bearer <person-console-token>
Content-Type: application/json

{"agent_id":"agent-1","format":"jwt","audience":"https://gateway.example.org/mcp"}
```

保存响应中的 `data.token` 至后端短期内存。签发时保留 `data.token_id` 用于审计关联。仅传 `agent_id` 仍签发原格式。每次访问 `/mcp` 或 `/mcp/2026-07-28` 均附带以下请求头。

```http
Authorization: Bearer <agent-key>
X-AgentSQL-User-Authorization: Bearer <delegation-jwt>
```

## 3. 验签、轮换与撤销

1. 将固定 JWKS 地址或管理员提供的公钥与预期签发者绑定。只接受唯一匹配的 `kid`、`RS256` 和 `typ=agentsql-delegation+jwt`。用标准库验证签名。不得从令牌指定的地址下载公钥。公钥缓存最多 60 秒，过期刷新失败或编号未知立即停止。
2. 严格检查 `iss`、单一 `aud`、`tid`、`sub`、`agent_id`、`jti` 及时间 `iat = nbf ≤ 当前时间 < exp ≤ iat + 300`。签名不隐藏载荷，将令牌作为敏感凭证。不要解析内部会话绑定字段 `binding`。不得把委托作为普通登录或 OAuth 访问令牌使用。
3. 轮换前，在 `jwt.verification_keys` 中用新编号映射到新公钥的完整 PEM 文本（PUBLIC KEY），先更新全部节点，等待公钥缓存更新。再将 `kid` 和私钥文件切换到新一代，额外公钥改为旧编号和旧公钥。最后一份旧令牌到期后移除旧公钥。额外编号最多四个，不能重复。泄露时立即切换并移除旧编号，重启全部节点，核对旧凭证被拒绝。
4. 在原登录会话的「任务授权」中撤销单条令牌，或向 `POST /api/v1/auth/delegation-token/revoke` 提交 `{"token":"<delegation-jwt>"}`。退出父会话或撤销查询权限也会阻断后续调用。换用户时重新初始化 MCP 会话。离线验签无法判断实时撤销状态，网关仍在线校验。
5. 用两名销售和一名经理查询同一订单表，核对本人、区域与租户隔离。再撤销一份委托，用原令牌复查拒绝。遇到 401 先核对有效期、会话和 Agent，403 检查目标服务与授权，503 检查审计存储。不要在日志中记录令牌。

[JWT 安全实践](https://www.rfc-editor.org/rfc/rfc8725.html) · [公钥集合格式](https://www.rfc-editor.org/rfc/rfc7517.html#section-5)
