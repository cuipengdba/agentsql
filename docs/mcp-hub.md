# MCP-Hub 接入指南 · 员工沿用 CAS 登录，按服务选择身份凭证

[English](en/mcp-hub.md) · [人员行权限](mcp-row-access.md) · [CAS 直连](mcp-cas-bridge.md) · [网关 JWT](mcp-delegation-jwt.md)

**v8.10.8 新增可选的 CAS 换证接口和 Node.js 后台示例。** 销售和经理登录同一业务系统后，可以调用同一订单服务。销售看到自己名下的订单，经理看到负责区域的订单。应用后台确认员工身份，智盾用当前角色、租户和表策略决定可见行。业务库可用 MySQL 或 PostgreSQL，无需给每名 CAS 员工再建一个智盾用户。

## 1. 选择接入方式

| 应用已有的条件 | 后台模式 | 每次查询的人员凭证 |
| --- | --- | --- |
| 后台能验证 CAS 会话、查岗位，服务还需要网关签发的 JWT | `exchange` | 应用签名的一次性证明换取网关 JWT，最长 60 秒 |
| 已按 v8.10.5 配好 CAS 直连 | `direct` | 应用直接签发证明，网关上限 90 秒，示例最长 60 秒 |
| 员工已有智盾会话，使用普通 Agent | `delegation` | 用本人会话申请 JWT 委托，最长 5 分钟 |

三种模式都需要该服务专用的 Agent Key，后台单独保管。CAS 服务票据、用户名、客户端自报的角色都不能单独换证。仅支持只读 `query` 的后台参考接入。请先在测试环境验证自己的 MCP-Hub、MOVO 和 CAS 版本，示例需要接入现场会话、目录和密钥管理服务。

### 在智盾核对当前接入方式（v8.11.0）

用有数据源管理和策略管理权限的账号打开 **Agent 权限中心 → 有效权限**，选择数据源，点击 **读取快照**。在「MCP 身份接入检查」里找到应用后台应配置的 `mode`。即使预览了新的工作空间上限，卡片也只反映当前生效的配置。切换数据源后需要重读。旧版网关和静态演示不提供此项。

| 看到的提示 | 下一步 |
| --- | --- |
| 当前无法按人接入 | 核对控制台、人员凭据要求和网关 JWT 设置。启用强制人员凭据会影响同一网关的其他 MCP 客户端。 |
| CAS 绑定或换证路径受阻 | 核对专用 Agent、租户及数据源。示例将网关的 HTTPS 地址与 `/api/v1/auth/cas-exchange` 组合，域名和端口需要在业务后台核对。 |
| 列授权或按人行权限受阻 | 在「权限」里确认同一张表的行规则、输出列和参与过滤的引用列。MySQL 还要检查单表开关和元数据账号。再用批量迁移预览核对岗位范围。 |
| 未发现配置阻断项 | 在测试环境用两名员工和一名经理执行同一条查询，核对结果范围。再停用一个测试账号或撤回其岗位授权，核对拒绝记录和其他人的结果。 |

快照只读网关元数据，检查 Agent、数据源、人员凭据、CAS 绑定、网关 JWT、列授权、行范围和换证路径。仅列出状态，不返回私钥、令牌或人员信息。检查不签发凭据，不访问 CAS 或业务库。账号状态、实际授权、行过滤和脱敏仍由每次请求在线核验。更新程序无需改表，回退到 v8.10.8 后卡片随新字段一起移除，原有查询配置保持不变。

## 2. 配置一个订单服务

先备份配置，按[行权限指南](mcp-row-access.md)绑定实际数据库、表和授权列，用专用只读 Agent 建立人员策略。在下例中，给销售角色配置本人范围，给经理配置固定区域。按[密钥指南](mcp-delegation-jwt.md)配置独立的网关 RSA 私钥和业务应用 RSA 公钥。将示例合并进已有配置，替换所有示例值，再重启网关。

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
  cas_bridge:
    enabled: true
    issuer: https://portal.example.org
    client_id: orders
    audience: https://gateway.example.org/mcp
    exchange_audience: https://gateway.example.org/api/v1/auth/cas-exchange
    kid: portal-01
    public_key_pem: |
      -----BEGIN PUBLIC KEY-----
      <application RSA public key>
      -----END PUBLIC KEY-----
    tenant_id: company
    agent_id: orders-reader
    datasource_id: orders-db
    group_role_map:
      sales: [field-sales]
      east: [east-manager]
```

- 两个 `audience` 填相同的 HTTPS 资源标识。`exchange_audience` 单独填写对外换证地址。配置后该专用 Agent 只接受换证后的网关 JWT。升级已有直连时，先在独立环境联调，再同时切换两端。回退时先停流量，恢复两端原配置，重启并验证直连。
- v8.14.0 起，一个网关可用 `mcp.cas_bridges` 接入 1 至 128 个应用。每个应用都要配置独立的只读 Agent 和验签公钥。已有单应用部署可继续使用 `mcp.cas_bridge`，两种格式不能混用。[查看双应用配置与回退步骤](mcp-cas-bridge.md)。副本需要共享事务型元数据库、签名配置和网关秘密，保持时钟同步。独立 SQLite 副本无法提供跨副本的一次性保证。
- 启用 `require_human_token` 会影响本部署其他普通 HTTP MCP 调用方。代理须支持 HTTPS、原样转发必要请求头，关闭敏感头和响应体日志。私钥不出签发服务，公钥只用于验签。令牌按敏感凭证保管。

## 3. 在应用后台绑定服务

使用 Node.js 24。把[示例适配器](../examples/mcp/hub.mjs)和[签名组件](../examples/mcp/cas-bridge.mjs)放在服务端。下方四个函数由自己的后台实现。只允许已获授权的会话选择服务名，地址、租户、Agent 和秘密引用都来自管理员配置。

```js
import { createHub } from './examples/mcp/hub.mjs';

const orders = {
  name: 'orders', mode: 'exchange', enabled: true, scope: 'query',
  origin: 'https://gateway.example.org', gatewayIssuer: 'https://gateway.example.org',
  audience: 'https://gateway.example.org/mcp',
  issuer: 'https://portal.example.org', client_id: 'orders', kid: 'portal-01',
  tenant_id: 'company', agent_id: 'orders-reader', datasource_id: 'orders-db',
  secretRef: 'orders-credentials',
};
const query = createHub({
  services: [orders],
  resolveSession: loadCurrentEmployee,
  resolveSecrets: readServiceCredentials,
  isEnabled: checkServiceEnabled,
  audit: writeSafeEvent,
});
const rows = await query('orders', serverSession, 'SELECT order_id FROM orders LIMIT 10');
```

`loadCurrentEmployee(serverSession, profile)` 要在每次调用时验证会话、服务授权和当前岗位。按登录名和租户查唯一有效员工，权限不明确时抛错。以下为合成返回值，过期时间使用真实会话到期的 Unix 秒值，会话变化时更新 `sessionVersion`。

```json
{
  "active": true, "sub": "employee-001", "employee_id": "E101",
  "groups": ["sales"], "tenant_id": "company",
  "sessionExpiresAt": 1800000000, "sessionVersion": 7
}
```

- `readServiceCredentials(secretRef)` 从密钥库返回 `{ agentKey, privateKey }`，其中应用私钥为 Node.js RSA KeyObject。普通委托只需要 Agent Key，人员记录另带本人智盾 `accessToken`，`sub` 取智盾用户 ID。
- `checkServiceEnabled(name)` 读取当前启用状态。`writeSafeEvent(event)` 保存服务名、结果和耗时，不写令牌、SQL 或业务数据。切换服务时使用独立的 `name` 和 `secretRef`。调用方不能指定目标 URL、认证头或私钥。
- 适配器按次取证，发送查询前和返回数据前再核对身份。关闭服务、退出、在职信息改变或目录不可用时停止。网关逐次检查本地角色和策略。网关不主动订阅 CAS 退出事件，已签发令牌在有效期内仍可能使用，紧急停用应同时在网关撤销相关授权。

### 上线前离线检查服务清单（v8.12.0）

应用团队可以先用 Node.js 24 在项目根目录跑一次[三种模式的示例清单](../examples/mcp/hub.example.json)。测试自己的服务时，把示例文件换成传给 `createHub` 的 `services` 数组。只写凭据引用 `secretRef`，不要填入 Agent Key、私钥、令牌或请求头。

```sh
node examples/mcp/check-hub.mjs < examples/mcp/hub.example.json
```

PowerShell 可用 `Get-Content -Raw -Encoding UTF8 examples/mcp/hub.example.json | node examples/mcp/check-hub.mjs`。程序只读取标准输入，输出一行 JSON，不会把配置值打印出来。

| 退出码 | 结果 | 下一步 |
| --- | --- | --- |
| `0` | `[{"index":0,"code":"ok"}]` | 与控制台的身份接入检查对照，再用两个岗位的测试账号联调。 |
| `1` | 例如 `[{"index":2,"code":"duplicate_secret_ref"}]` | 第二个服务与前项共用凭据引用。为它配置独立引用和相应的服务凭据，重新检查。 |
| `2` | 整份清单不符合输入要求，`index` 为 0 | 使用 UTF-8 JSON 数组，1 到 128 项，最多 256 KiB。去掉重复字段，检查文件编码与括号。 |

- `duplicate_name` 或 `duplicate_secret_ref` 表示服务名或凭据引用重复，按大小写精确匹配。停用的服务也要检查。条目从 1 开始编号，每次修复后再跑一遍。
- `origin` 应为规范的 HTTPS 来源，如 `https://gateway.example.org`，不带末尾斜杠、路径或参数。`exchange` 按此来源拼出固定换证路径 `/api/v1/auth/cas-exchange`。MCP 受众要与换证地址分开。`direct` 也可以使用双方约定的 URN。
- `field` 表示存在清单外字段。升级已有示例时，先将业务自定义信息单独保存，只向适配器提供示例支持的字段。`binding` 需要核对租户、Agent 和数据源标识。其他字段错误请对照对应模式的示例。

[离线检查器](../examples/mcp/check-hub.mjs)和适配器共用配置规则。检查器不会联网、解析凭据引用或查员工目录。上线前仍需验证反向代理、凭据、实际数据范围和撤权。替换旧适配器前请保留原文件和配置，回退时成套恢复。

## 4. 核对请求和排错

```text
POST /api/v1/auth/cas-exchange
Authorization: Bearer <agent-key>
X-AgentSQL-Exchange-Assertion: Bearer <app-proof>

GET /api/v1/auth/delegation-jwks

POST /mcp/2026-07-28
Authorization: Bearer <agent-key>
X-AgentSQL-CAS-Assertion: Bearer <gateway-cas-jwt>
```

换证使用空请求体。应用证明为 `RS256`，`typ=agentsql-cas-exchange+jwt`，沿用[直连声明](mcp-cas-bridge.md)，另加随机 16 字节的小写十六进制 `jti`。`aud` 指向换证接口，证明最长 60 秒且不得超过原会话有效期。成功响应的 `token` 为 `agentsql-cas-delegation+jwt`，`expires_at` 是到期秒值。网关令牌受证明与 Agent 到期时间限制。只允许兑换一次，网关令牌在有效期内可用于绑定的 MCP 服务。

| 现象 | 建议检查 |
| --- | --- |
| `binding`、`disabled`、`credentials` | 固定 HTTPS 地址、服务启用状态和专用密钥引用 |
| `directory`、`identity`、`changed`、401 | 会话、在职状态、岗位映射、Agent Key、重复证明和服务绑定 |
| `audience`、`keys`、`signature`、`expiry` | 签发者、受众、网关公钥轮换、时间同步和原会话到期时间 |
| `denied`、403 | 只读 Agent、数据源、表列登记、行策略及角色冲突 |
| `issue`、`verify`、`query`、503 | 查看网关审计、元数据库和网络。查询结果不确定时先核对审计，避免重复执行 |

在仓库根目录运行以下隔离示例测试。上线前再用两名员工和一名经理核对本人、区域、跨租户拒绝与撤权。示例拒绝重定向，不自动重复业务查询，不回退到管理员身份。

```sh
node --test examples/mcp/cas-bridge.test.mjs examples/mcp/hub.test.mjs
```

### 从一次调用找到网关审计（v8.13.0）

先看应用后台 `audit(event)` 收到的 `stage` 和 `outcome`。例如，销售同事连续点了两次“查订单”，可以用以下步骤区分两次请求。

1. 复制一条事件的 `traceId`，在智盾「审计 → 更多条件 → MCP 关联号或调用号」中粘贴并查询。使用有审计查看权限的账号，选择正确的工作空间。先清空数据源和操作类型等其他条件，以免漏掉签发记录。
2. 在换证或人员委托模式下，关联号可以找到一次签发及这份凭证的后续查询。如果复用了同一份凭证，复制 `callId` 就能单独查看某次查询。CAS 直连没有网关签发步骤，每次请求的两个编号相同。
3. 对照应用记录的 `issueMs`、`queryMs`、`totalMs` 和网关的耗时。应用侧 `issueMs` 从调用开始计到凭证准备结束，包含人员目录、凭据读取和验签等步骤。`queryMs` 包含网络往返和网关处理，不能直接当作数据库执行时间。

编号由网关生成，格式为 `mct_` 加 32 位小写十六进制字符。代理需保留响应头 `X-AgentSQL-Trace-ID` 和 `X-AgentSQL-Call-ID`。客户端填写同名请求头不会改变记录或授权。管理接口也可用 `GET /api/v1/audit?mcp_trace_id=<完整编号>` 查询本租户的记录，不支持模糊匹配。

旧网关、代理丢弃响应头、鉴权前失败或网络中断时可能缺少编号。`traceMismatch` 表示响应编号格式不对或前后不一致，此时请核对代理和网关记录。仅凭编号无法确定查询成功，不要自动重试。应用日志只保留固定服务名、阶段、结果、编号和耗时，避免记录凭证、个人信息、SQL 和结果值。网关仍保留原有成功查询审计。升级无需改表，回退后旧版网关不再生成新编号。

## 5. 交接 CAS 应用签名公钥（v8.15.0 开发中）

订单系统有多台应用服务器时，可以在一段时间内同时接受两把公钥，让各台服务器分批切换签名。计划只作用于选定的 CAS 应用，支持直连和换证。原有 Agent Key、网关 JWT 签名密钥和数据库行权限保持不变。没有配置计划的应用继续使用原公钥。

### 第一步　先让网关认识新公钥

1. 备份网关和应用配置，核对所有节点的 UTC 时钟。让业务后台生成新的 RSA 密钥对（2048–4096 位，指数 65537），把私钥留在后台密钥库。通过可信渠道核对公钥来源与指纹。
2. 在第 2 节的 `mcp.cas_bridge` 下，或 `mcp.cas_bridges` 的订单应用条目内，保留原 `kid` 和 `public_key_pem`，在同一层添加下方配置。把占位内容换成完整公钥，替换示例时间。新 `kid` 在本应用内必须与原值不同。两把公钥都不能和其他应用（含暂停应用）或网关委托签名、验签公钥重复。

```yaml
key_rotation:
  next_kid: portal-02
  next_public_key_pem: |
    -----BEGIN PUBLIC KEY-----
    <new application RSA public key>
    -----END PUBLIC KEY-----
  accept_from: "2027-01-15T02:00:00Z"
  retire_at: "2027-01-16T02:00:00Z"
```

四个字段必须齐全，时间用 UTC 整秒，`accept_from` 必须早于 `retire_at`。提前升级所有网关副本，逐台加载配置并重启，确认原签名仍能查询，再安排应用切换。

| 网关时间 | 接受的应用签名 | 智盾显示 |
| --- | --- | --- |
| 启用之前 | 仅原钥 | 等待新钥启用 |
| 从启用时刻起，到截止时刻之前 | 原钥和新钥 | 双钥过渡中 |
| 自截止时刻起 | 仅新钥 | 原钥已停用 |

### 第二步　分批切换业务后台

进入智盾「Agent 权限中心 → 有效权限」，选择订单应用的 Agent 和数据源，读取快照，在「MCP 身份接入检查 → CAS 应用公钥交接」核对阶段。进入双钥过渡期后，先在一台应用服务器上把第 3 节的 `orders.kid` 改为 `portal-02`，同时将 `secretRef` 切换到返回原 Agent Key 和新私钥的凭据引用，重新加载服务配置。每个服务每次只用一把私钥签名。

用已授权的销售账号做一次只读查询，核对仍只返回本人订单。再查应用事件的 `traceId` 和 `callId`，对照智盾审计与实际结果，确认无误后切换其余服务器。新钥签名的 `iat` 不能早于启用时刻。原钥签发的直连断言和据此换取的网关令牌最迟在截止时失效，即使它们原本还能使用更久。

**如何看最近验签时间**　快照只反映当前网关副本自启动以来的成功记录，重启会清空。换证模式记录成功发证的时间，后续使用同一令牌查询不会刷新。看到「尚未观察到」时，先核对请求实际到达的副本。看到新钥记录时，还要分别确认其余应用服务器已经切换，并核对查询结果。

### 第三步　完成交接或回退

- **截止前需要回退**　确认原钥仍可信且未过截止时间，应用后台同时切回原 `kid` 和私钥引用。验证查询后，恢复单钥配置并重启各网关副本。
- **截止后整理配置**　把新钥的标识和公钥分别填入原来的 `kid` 和 `public_key_pem`，删除整个 `key_rotation`，重启并确认只接受新钥。要回退到 v8.14，先完成此步骤，避免恢复过期原钥。
- **发现密钥泄露**　立即停用受影响的调用，移除不可信公钥，在所有副本加载并验证可信配置后再恢复。不要等到计划截止。
