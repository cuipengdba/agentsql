# CAS 统一登录后，怎样把当前人员带到 MCP

[English](en/mcp-cas-bridge.md) · [按人过滤与批量迁移](mcp-row-access.md)

**v8.10.5 接入方案，默认关闭。** 适合已通过 CAS 认证用户、能在服务端查到工号和岗位的应用。员工继续登录原系统，应用后台给每次 MCP 请求附上短期签名证明。智盾验签后用本地角色和行策略过滤数据。这个专用入口无需逐个创建智盾或问数账号，也不向应用索取 CAS 密码。

## 已经用 CAS 统一登录，还要维护多少账号？

例如，员工用 `wang01` 登录 AI 应用，两个系统都认这个登录名。后台从有效 CAS 会话得到 `wang01`，再从业务系统查到唯一在职员工 `E101`，岗位是 `sales`。后台给本次 MCP 请求签名，智盾将 `sales` 映射为销售角色，只允许查询当前租户下归属工号为 `E101` 的订单。另一位销售使用同一个应用，查询同一张表时只能看到自己的订单。

| 现场已有条件 | 需要做的事 |
| --- | --- |
| CAS 返回可信的工号和岗位 | 后台核实属性来源、有效期和当前在职状态，筛选本应用允许的岗位并签名。 |
| CAS 只返回登录名 | 用会话里的登录名和租户查业务目录，取得唯一有效的工号、稳定人员标识和岗位。查不到或匹配多人时停止请求。 |
| MCP 客户端只能设置固定请求头 | 由能读取当前登录会话的应用后台代理调用 MCP。不要把一位员工的签名配置给全员使用。 |

这条路径无需再向智盾申请个人委托令牌。后台要保管应用密钥、按次签名，管理员只需维护岗位与数据范围的对应关系。签名可以防篡改，内容仍可读，必须用 HTTPS。只用 MCP 查询时，无需启用独立问数或执行问数账号同步。

## 分工与限制

- **应用后台**负责验 CAS 登录、判断会话是否有效、读取当前工号和岗位。CAS 票据与目标服务绑定，只校验一次。请勿传递已经使用的票据、登录 Cookie 或客户端提交的姓名和角色。[CAS 协议 3.1.1](https://apereo.github.io/cas/7.3.x/protocol/CAS-Protocol-Specification.html)
- **管理员**负责配置一个受信后台、一个专用只读 Agent、一个数据源、一张受保护的表、各一条精确表和列授权，以及受信组与本地角色的映射。角色的有效权限必须恰好是 `query.execute`。没有查询权限、额外管理权限、未知组或相互冲突的行范围均拒绝。
- **智盾**验证应用签名、Agent 密钥、租户和数据源，再按当前角色执行。网关不会按同名用户自动合并，也不会把请求变成控制台登录。审计使用带身份域的稳定人员摘要。若原系统只提供用户名，先在后台查得可信工号与岗位。用户名可回收时使用不可复用的员工 ID 作为 `sub`。

## 1. 配置智盾

先在隔离环境配置[受控 MySQL 或 PostgreSQL 单表](mcp-row-access.md)，完成列登记。启用控制台与人员委托。后者影响整个部署的普通 HTTP MCP，请先核对其他客户端。使用安全的密钥管理服务给业务后台配置独立 RSA 签名密钥，网关只需要公钥。把以下示例的名称和角色 ID 全部换成现场值，保留其他已有配置，重启后检查。

```yaml
mcp:
  delegation:
    require_human_token: true
  cas_bridge:
    enabled: true
    issuer: https://portal.example.org
    client_id: portal
    audience: urn:agentsql:orders
    kid: key-2026-01
    public_key_pem: |
      -----BEGIN PUBLIC KEY-----
      <base64-encoded public key>
      -----END PUBLIC KEY-----
    tenant_id: tenant_default
    agent_id: orders_reader
    datasource_id: sales_database
    group_role_map:
      sales: [sales_role_id]
      east: [east_manager_role_id]
```

`issuer` 是负责认证并签名的应用后台标识。公钥采用 PEM SubjectPublicKeyInfo，RSA 2048 至 4096 位，指数 65537。私钥仅供后台签名，不进前端、配置示例、日志或模型。此模式不要求 CAS 服务端支持 OIDC。不要将已有普通 Agent 直接切换为专用 Agent。

## 同一网关接入两个 CAS 应用（v8.14.0）

假设员工 `E101` 同时使用销售门户和运营系统，两个应用都把他归入 `staff`。销售门户应当显示本人的订单，运营系统应当显示华东区域的订单。网关先根据已认证的 Agent 选择应用，再校验人员证明和该应用的组映射。即使两个应用使用同一张表，两个 Agent 也能分别维护行权限。

**先配角色和表。** 按下文的角色配置步骤，给销售角色设置本人范围，给运营角色设置华东区域范围。分别创建专用只读 Agent，为每个 Agent 绑定数据源并配置受控表和列权限。让两个应用各自保管专用 Agent Key 和签名私钥，网关只配置对应公钥。保留原有配置备份。

**再选配置格式。** 只有一个应用时，原有的 `mcp.cas_bridge` 可以继续使用。改用 `mcp.cas_bridges` 时，把原配置完整移到列表第一项，移除旧字段，再添加第二项。列表接受 1 至 128 个完整条目。下面是两个直连应用的结构示例，需用实际的公钥、标识和角色 ID 替换示例值，并保留其他网关设置。

```yaml
mcp:
  delegation:
    require_human_token: true
  cas_bridges:
    - enabled: true
      issuer: https://portal.example.org
      client_id: sales
      audience: urn:agentsql:orders
      kid: sales-01
      public_key_pem: |
        -----BEGIN PUBLIC KEY-----
        <sales application public key in base64>
        -----END PUBLIC KEY-----
      tenant_id: tenant_default
      agent_id: sales_reader
      datasource_id: sales_database
      group_role_map:
        staff: [sales_self_role_id]
    - enabled: true
      issuer: https://portal.example.org
      client_id: operations
      audience: urn:agentsql:orders
      kid: operations-01
      public_key_pem: |
        -----BEGIN PUBLIC KEY-----
        <operations application public key in base64>
        -----END PUBLIC KEY-----
      tenant_id: tenant_default
      agent_id: operations_reader
      datasource_id: sales_database
      group_role_map:
        staff: [operations_east_role_id]
```

每个条目必须使用独立的 Agent 和应用公钥，`tenant_id`、`issuer`、`client_id` 三项组合也必须唯一。重复绑定会阻止网关启动。以上两个应用共享签发方、受众和数据源，分别使用不同的客户端标识、Agent 和公钥。

若其中一个应用需要换证，按 [MCP-Hub 的换证配置](mcp-hub.md) 启用网关 JWT，在该条目中填写单独的 HTTPS `exchange_audience`，将它的 `audience` 与 `mcp.delegation.jwt.audience` 设为同一值，并将该应用后台切到换证模式。其他直连应用不填 `exchange_audience`。

**验证和回退**

1. 重启网关，分别选择两个 Agent 和数据源读取有效权限快照。在测试库准备本人、同区域其他人和其他区域的订单，从两个应用发出同一查询，对照预期可见的订单。
2. 临时停用一个应用时，在列表内将该项的 `enabled` 改成 `false`，保留其余完整配置并重启。检查该应用的请求被拒绝，另一个应用的范围保持不变。停用项继续占用 Agent，无法改走普通人员委托。重新启用时改回 `true`，重启并重新验证。
3. 如果需要退回单应用版本，先停止要移除的应用流量，撤销它的专用 Agent 密钥及授权。确认拒绝后再恢复备份的单应用配置与旧版，重启并复查保留应用的范围。

## 2. 在权限页只配置角色

在智盾「权限」选中目标表，配置租户列 `tenant_code`，固定值 `ACME`，归属列 `owner_id`。只配置角色，人员列表须为空。下面的 CSV 第一行角色按验签工号查询本人订单，第二行角色固定查华东区域。把角色 ID 换成真实值。提交前预览各组，`EMPLOYEE_ID` 是模拟占位符。实际查询的范围要以真实人员联测为准。

```csv
type,id,scope,column,value,restrict
role,sales_role_id,self,,,
role,east_manager_role_id,fixed,region,EAST,
```

## 3. 后台发送请求

[Node.js 服务端示例](../examples/mcp/cas-bridge.mjs) 接收受信配置、私钥对象、Agent 密钥和查询当前员工的服务端函数。每次从已认证会话取数，只传业务组白名单中的岗位。接口只接受 HTTP MCP 的 `/mcp` 和 `/mcp/2026-07-28`。使用 HTTPS，常规协议头之外再发送以下两项。不要同时带用户委托头、OAuth 或 SQLBot 绑定。

```http
Authorization: Bearer <agent-key>
X-AgentSQL-CAS-Assertion: Bearer <signed-application-assertion>
```

签名格式是 RS256 JWT。头字段限定 `alg=RS256`、`typ=JWT`、`kid`。载荷限定 `iss`、`aud`（字符串）、`client_id`、`tenant_id`、`agent_id`、`datasource_id`、`sub`、`employee_id`、`groups`、`iat`、`nbf` 和 `exp`。时间使用 Unix 整秒，`iat ≤ nbf ≤ 当前时间 < exp`，有效期不超过 90 秒。工号为 1 至 64 个英文字母、数字、下划线或短横线，保留前导零。人员标识和组名还可含点、冒号和 @，最多 128 个字符，每次 1 至 32 个组。不要把令牌放入 URL、工具参数或聊天内容。

## 4. 验证和退出

1. 用两位销售和一位经理分别调用 `query`，只传 `datasource_id`、`sql`。先核对本人、区域和跨租户隔离，再试缺凭证、改工号、未知组、冲突组、无行策略和撤销角色。换人或权限变化时重建 MCP 会话。
2. 已签发的证明在有效期内可复用，要当作敏感凭证保护。应用退出或目录停用后，后台立即停止签发。网关不会主动收到 CAS 注销事件，已签发证明最长仍可能有效 90 秒。需要立即阻断时，暂停专用 Agent 或撤销网关授权。
3. 不支持普通用户名头、直接 CAS 票据、自动写入、stdio 和审批执行。关闭功能前先撤销专用密钥和授权，确认旧连接拒绝后再变更配置。客户自己的 CAS、代理和身份目录必须联调。
