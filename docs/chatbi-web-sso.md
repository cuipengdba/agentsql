# v8.19.0 从企业门户进入问数工作台

在企业门户添加一个「智能问数」链接，指向企业自己的 `https://qa.example.org/sso/start`。员工点开后，浏览器会转到企业身份提供方（IdP）。已有有效的企业登录时，能否跳过再次验证由 IdP 决定。登录成功后，员工进入问数默认工作空间，选择已授权的数据源提问。

管理员需要先完成下列配置。入口默认关闭。示例域名、租户、角色和编号均须按实际部署替换。官网静态演示不提供企业登录。

## 1. 明确三个地址的用途

| 地址 | 配置位置 |
| --- | --- |
| `https://qa.example.org/sso/start` | 企业门户的普通网页链接，直接在浏览器打开，不附加用户名、角色或跳转参数。 |
| `https://gw.example.org/api/v1/auth/oidc/callback` | 在 IdP 为网关客户端登记的回调地址，须与网关的 `redirect_url` 完全一致。 |
| `https://qa.example.org/sso/callback` | 网关完成认证后返回问数的固定地址，须同时写入网关与问数配置。 |

以下步骤按网关和问数服务均为 v8.19.0 编写。仅有 CAS 登录的系统需要先接入 OIDC 身份提供方。先备份配置和存储，确认本地管理账号仍能从问数首页登录。两个站点均使用 HTTPS，反向代理应保留原始 Host 和端口，允许设置安全 Cookie，避免记录认证请求参数、请求正文和凭据。问数服务也要能通过受信任的证书访问同一网关。

## 2. 配置网关和已有员工身份

将以下示例合并到网关的 `/etc/agentsql/config.yaml`。已有控制台 OIDC 的环境保留原有配置，核对后只需在同一个 `auth.oidc` 下新增三个 `web_qa` 开头的字段。容器部署请修改实际挂载的配置文件。

```yaml
auth:
  oidc:
    enabled: true
    issuer_url: https://id.example.org/realms/staff
    client_id: agentsql-gateway
    client_secret_env: AGENTSQL_OIDC_CLIENT_SECRET
    redirect_url: https://gw.example.org/api/v1/auth/oidc/callback
    tenant_id: tenant_default
    username_claim: preferred_username
    groups_claim: groups
    scopes: [openid, profile, groups]
    auto_provision: false
    group_role_map:
      reporting-staff: [REPLACE_WITH_EXISTING_ROLE_ID]
    web_qa: true
    web_qa_client_id: staff-qa
    web_qa_callback: https://qa.example.org/sso/callback
```

- `client_id` 由 IdP 分配给网关。通过服务环境注入客户端密钥，配置里只写环境变量名。`web_qa_client_id` 由部署方为问数应用指定，允许 1 至 64 个英文字母、数字、点、下划线或连字符。
- IdP 需支持授权码流程、PKCE S256、HTTPS 发现端点和 RS256 签名，ID 令牌须有稳定的 `sub`、用户名及非空组声明。授权、令牌和公钥端点均需使用 HTTPS。签发方地址和回调不带查询参数或片段。更换身份提供方或签发方前先逐人复核映射。按实际声明和作用域调整示例。通用 OIDC 配置要求 `group_role_map` 非空，填入本租户已有的角色 ID。先确认控制台原有组映射，避免改变管理权限。详见[认证配置参考](AUTHENTICATION-REFERENCE.md)。
- 确认员工在指定租户有已启用的 OIDC 网关账号，具备 `query.execute`。如未建立，由有权限的管理员通过 `POST /api/v1/users` 创建，指定 `auth_provider` 为 `oidc`、`external_subject` 为该客户端实际收到的 `sub`，填写 `username`、`display_name` 和最小权限的 `role_ids`，不传密码。问数统一登录不会自动建号、按姓名或邮箱合并账号，也不会把本次登录带来的组直接变成数据库授权。

## 3. 配置问数服务

把以下顶层字段合并进 `/etc/agentsql/chatbi.yaml`，保留原有存储路径、密钥环境变量、模型与其他配置。两端的问数应用 ID 和回调地址必须逐字一致。

```yaml
gateway: https://gw.example.org/mcp
web_oidc_client_id: staff-qa
web_oidc_callback: https://qa.example.org/sso/callback
```

网关地址固定以 `/mcp` 结尾，问数回调固定为 `/sso/callback`，均不加路径前缀、查询参数或片段。使用私有证书时，按部署要求配置 `gateway_ca_file`。用 `agentsqlctl check-config --config /etc/agentsql/config.yaml` 检查网关配置，按部署方式依次重启网关和问数服务。系统服务默认名称为 `agentsql.service` 和 `agentsql-chatbi.service`。

## 4. 核对个人连接并确认关联

1. 准备一个已启用的本地普通问数账号，确认该员工仍是默认工作空间成员。问数管理员、外部来源账号和已列入 `mobile_oidc_anchors` 的移动专用账号不使用此入口。
2. 在智盾「设置与集成 → 问数与安全网关 → 新增映射」选择同一员工、专用只读 Agent、数据源和模式。填写问数用户 ID、工作空间 ID 和映射名称，预览表列策略、行过滤与脱敏，确认并启用映射。表授权请填写完整名称，如 MySQL 的 `app.orders` 或 PostgreSQL 的 `sales.orders`。如果已登录但首问失败，先核对映射中的库或模式名，再确认授权表和列在预览中可见。
3. 按[个人连接说明](CHATBI.md)把连接凭据和 Agent 密钥通过 `AGENTSQL_CHATBI_CONNECTOR_TOKEN` 与 `AGENTSQL_CHATBI_AGENT_KEY` 仅注入本次命令进程。下面把工作空间 1 的问数用户 42 接到 MySQL，27 是问数侧未占用的数据源编号。名称与网关登记保持一致，PostgreSQL 使用 `--dialect pg`。已有连接先核对，不要重复创建。

```sh
agentsql chatbi connect --config /etc/agentsql/chatbi.yaml --workspace 1 --user 42 --datasource 27 --name 'Sales' --dialect mysql --binding-id REPLACE_WITH_GATEWAY_BINDING_ID
```

4. 在问数「用户管理 → 核对人员关联 → 预览关联」核对账号、人员指纹、工作空间和数据源，点击「确认关联此人」。同一人员只能对应一个已关联的问数账号。新增个人连接后重新核对。详见[人员关联与停用](chatbi-directory-review.md)。

每人最多登记 32 个个人连接。登录时默认工作空间至少要有一个已确认、当前有效的个人数据库连接。本次会话以选中的连接为身份依据。员工可以使用同一空间下其他已确认且当前有权访问的个人数据库连接。导入文件不在此入口的个人数据库列表中。登录不扩大原有表、列和行权限。

## 5. 试用、退出与排查

- 用测试员工打开门户链接，在 5 分钟内完成登录。选择授权库，对已授权的测试表提问，例如「订单表共有多少条记录？」。对照预期的可见行数与网关审计。换未关联账号、停用测试人员或移除默认工作空间成员关系后，分别确认登录或后续访问被拒绝。
- 找不到入口时，先核对是否在企业问数域名打开 `/sso/start`，以及两个服务的版本和开关。回调失败时核对证书、Host、Cookie、两个回调地址和客户端 ID，在同一浏览器从门户重新开始。短期授权码和后端票据分别只能使用一次，各自最长有效 90 秒。不要转发回调地址或复制令牌。
- 认证成功却无法进入问数时，核对租户、`sub`、网关权限、问数成员状态和个人连接。目录无法唯一核对时拒绝登录。当前人员列表读取上限为 10,000 个账号、加密记录总量 64 MiB。网关或目录不可用时请先恢复服务。
- 问数网页会话最长 30 分钟，浏览器只保存问数会话引用。服务端加密保存身份证明，后续访问继续核对人员、成员关系和个人连接。原连接撤销或替换后请重新登录。此会话不能切换工作空间、管理 API 密钥、修改密码、管理移动设备或办理人员关联，也不能充当 MCP 凭据。
- 退出问数只结束本次问数会话。企业门户、IdP、其他设备和网关控制台需分别退出。停用员工时也要核对网关和问数的实际状态。需要关闭此入口时，先撤下门户链接，把网关的 `web_qa` 设为 `false`，移除问数侧两个 `web_oidc_` 字段，重启两端并验证旧会话无法继续使用。保留原有本地管理入口。

[English](en/chatbi-web-sso.md) · [批量处理与恢复说明](CHATBI-DIRECTORY.md)
