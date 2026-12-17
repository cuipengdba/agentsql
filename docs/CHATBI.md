# Go 原生问数服务

[中文](CHATBI.md) | [English](en/CHATBI.md)

AgentSQL 独立提供问数工作台、Go 问数服务和模型编排。问数服务按当前授权选择表结构、生成候选 SQL，网关核验权限、执行查询、脱敏结果并写入审计。按本指南安装 AgentSQL 并配置模型与数据源，即可使用独立问数。[三种使用方式](PRODUCT_MODES.md) · [v4.26.0 验收范围](v4.26.0-acceptance.md)

## 安装与启动

在可信渠道校验发行包签名后，解压对应架构的 Linux 包，在包目录执行：

```sh
sudo sh install.sh install --with-chatbi
```

原生离线安装使用经过校验的本地包，要求 Linux、glibc、systemd 和安装器所需的基础命令。`--no-start` 仅预安装文件。安装后请单独配置用于生成 SQL 的文本模型，并按下文授予数据访问权限。

| 组件 | 默认位置 |
| --- | --- |
| 网关控制台 | `http://127.0.0.1:7780` |
| 问数页面与兼容 API | `http://127.0.0.1:8000` |
| 服务 | `agentsql-chatbi.service` |
| 问数配置 | `/etc/agentsql/chatbi.yaml` |
| 加密密钥和初始管理员密码 | `/etc/agentsql/chatbi.env`，仅 root 可读 |
| 加密存储 | `/var/lib/agentsql/chatbi.db` |
| 独立问数二进制 | `/usr/local/lib/agentsql/chatbi/agentsql` |
| 升级备份 | `/var/backups/agentsql/chatbi-upgrade.*` |

初始账号为 `admin`，工作空间和用户 ID 均为字符串 `"1"`。密码随机生成，不输出到非交互安装日志。远程使用应通过 HTTPS 反向代理或 SSH 隧道；不要把管理凭据或数据库连接凭据放到浏览器端。网关账号与问数账号是不同身份空间。

独立演示实例可用 `agentsql chatbi init --config chatbi.yaml --admin-user demo --standard-user` 初始化普通账号；该选项取消管理员标识和工作空间管理权重，仅适用于全新存储。数据库权限仍须通过个人绑定单独授予。

## 首次接入与故障排查

| 页面现象 | 处理办法 |
| --- | --- |
| 模型配置保存失败 | 请工作空间管理员操作。网页的最大输出 Token 填 `0` 使用默认值，或填 `128–16384` 的整数。填 `100` 会在提交前提示。温度按所选供应商旁的范围填写。 |
| 保存后测试不通过 | 保存只记录配置。测试连接会请求模型服务，可能产生费用。按提示核对 API 地址、模型名、密钥权限、额度或企业网络。请勿把密钥放进截图或工单。 |
| 数据源里只看到导入文件 | CSV/XLSX 入口用于上传文件。请网关管理员先登记业务数据库，完成下方的问数映射和个人绑定。普通成员向管理员提供工作空间、问数账号和所需数据源名称即可。 |
| 手机上找不到服务器 | 管理员提供企业 HTTPS 问数入口。服务器本机的 `127.0.0.1` 在手机上指向手机自身。请核对企业域名、证书和 VPN。 |

Android 内测客户端可手填或扫描管理员提供的 HTTPS 问数地址。二维码只包含地址。核对完整地址后使用问数账号登录，选择已授权数据源并提问。核对结果和审计编号，离开时退出。网关管理地址、数据库口令和 Agent Key 均不用于手机登录。

### 手机断线，怎样确认有没有执行？

v7.2 内测端配合同版服务使用。提交后断线或等待超时，在当前登录内点「检查处理状态」。查看回执只读状态，不运行 SQL，也不返回历史数据。

- 显示「正在处理」时稍后再查。只有服务端确认尚未收到请求，才显示「用原请求重试」，沿用原会话、原问题和原请求编号。服务端在调用模型前登记编号，同一对话内禁止重复执行该编号。
- 已完成的请求可到网页历史核对。读取历史数据需要重新鉴权和查询。失败或中断时先核对记录，客户端不会自动重发。
- 关闭回执不会取消服务端任务。本机回执不写入磁盘，锁定、退出或应用进程结束后请到网页核对历史。手工新发问题使用新的编号。

### 在网关为问数接入业务库

用网关管理员账号打开「数据源 → 为智能问数接入数据库」。从当前页选择已有 PostgreSQL 或 MySQL，也可新建连接。地址、端口、数据库、只读账号、密码及适用的 TLS 设置只在网关填写。保存后翻到对应页，选择该连接并点击「测试所选连接」。失败时检查网络、端口、证书与凭据。测试成功仅代表连通，仍需配置 Agent 的最小授权和成员个人绑定。完成后在问数网页「数据源 → 接入数据库」检查当前账号。

### 从网页切换到手机

在 Android 内测客户端选择已有授权的数据源，点「继续已有对话」，从最近 20 条个人普通对话选择一个标题，再输入后续问题。读取列表不会执行问题，也不会向手机发送旧结果。提交问题时服务端再次核对身份、数据源和可用上下文。更换数据源或锁定应用后重新选择。暂未在实体手机上验证。

### 在网关确认新增个人映射

用具备策略、用户和数据源管理权限的网关账号，打开「设置与集成 → 问数与安全网关 → 新增映射」。选择人员、专用只读 Agent、数据源和模式，核对问数工作空间与成员编号。打开「启用映射」并提交，预览表列策略、行过滤标志和脱敏规则数量，确认范围符合预期再点「确认绑定」。预览只显示当前配置，实际可读范围由网关逐次判定。没有匹配授权时先配置权限。

确认凭证仅对当前租户的该操作人有效，三分钟内可使用一次。服务节点切换、重启或策略变更后需重新预览。不确定提交是否成功时请先刷新映射列表。仅首次创建并启用的网页流程使用该确认，已有映射仍按修订号编辑。管理员须妥善保存一次性连接凭据，按下文完成问数侧个人绑定。

### 首次绑定，无需编写连接文件

由具备问数服务运维权限的人员使用部署环境的密钥管理工具，仅向本次本地进程注入 `AGENTSQL_CHATBI_CONNECTOR_TOKEN` 和 `AGENTSQL_CHATBI_AGENT_KEY`。不要把密钥写入命令参数、终端历史、网页表单或工单。替换所有示例编号和映射名称，名称须与网关登记一致。数据源编号使用问数侧未用过的编号，方言选 `pg` 或 `mysql`。

```sh
agentsql chatbi connect --config /etc/agentsql/chatbi.yaml --workspace 1 --user 2 --datasource 27 --name 'Sales PostgreSQL' --dialect pg --binding-id REPLACE_WITH_GATEWAY_BINDING_ID
```

命令先校验成员身份和可见字段，再将个人绑定加密保存，并同时记录管理审计。校验失败或已有同编号绑定时停止。这里没有执行实际业务查询。用完清除临时环境，原有问数服务和模型配置仍需保留。

1. 以已绑定成员登录网页，打开「数据源 → 接入数据库 → 检查访问」。点击「使用此数据源提问」，发送一条小范围查询，在结果中核对审计编号。
2. 用另一个没有该映射的普通成员登录，确认看不到该库。如有其他独立授权，需分别核对。
3. 在网关控制台停用对应映射，确认后续访问检查和提问被拒绝。需要移除本地绑定时再执行下文的 `revoke-binding`。

Android 内测端选择已发布指标，核对名称、版本和全部授权时间后再查询。此入口不附加日期筛选。取消不会执行查询。若口径变更，请检查回执后重新选择最新版本。

### 检查访问与挂失手机会话

进入「数据源 → 接入数据库」，选择已绑定的数据源，点击「检查访问」。检查只读取当前用户可见的结构信息，不执行问数查询，也不会增加权限。列表为空时，请管理员检查个人绑定。无权读取时，请管理员核对数据源映射及表、列授权。暂时无法确认时，可稍后重试或请运维检查网关服务。

Android v7.1 内测客户端需要服务端支持会话登记。登录后，手机上显示八位会话编号。在网页默认工作空间打开「设置 → Android 登录会话 → 读取设备」，对照编号与登录时间，确认挂失后重新读取列表核实。每次登录独立登记，每个账号在默认工作空间最多保留 16 个有效会话。锁定会清除本机登录状态并请求退出。离线时，请在网页另行核实是否撤销成功。

挂失后该会话不能继续访问。挂失无法擦除手机或收回已经显示的数据。旧版客户端未登记会话。如果无法确定设备，请修改账号密码使旧会话失效。Android 安装和扫码尚未在真机验证。

## 配置模型和个人数据源

在网关控制台配置业务数据源、同租户只读 Agent、具备 `query.execute` 的人员和实际需要的表列权限。进入「问数与安全网关 → 新增映射」，设置 AgentSQL 问数工作空间、问数用户、数据源名称及对应网关人员、Agent 和数据源。用创建时返回的映射 ID、连接凭据和独立 Agent Key 配置下文的个人绑定。工作空间 ID、用户 ID 与数据源名称须与问数配置一致。示例中的 `10` 是问数侧数据源 ID。[网关授权操作](USER_GUIDE.md)

将下列私有 JSON 保存为权限 `0600` 的文件，把占位凭据替换成实际值。模型必须提供 OpenAI 兼容的 `/chat/completions` 接口；`api_domain` 填到 `/v1`，不包含 `/chat/completions`。HTTP 远端模型须显式启用 `allow_http`，生产远程连接使用 HTTPS。

```json
{
  "models": [{
    "workspace": "1",
    "model": {
      "id": "1",
      "name": "Local model",
      "base_model": "local-model",
      "api_domain": "http://127.0.0.1:8080/v1",
      "api_key": "",
      "allow_http": true,
      "max_tokens": 2048
    }
  }],
  "bindings": [{
    "datasource": "10",
    "workspace": "1",
    "user": "1",
    "name": "Sales PostgreSQL",
    "dialect": "pg",
    "binding_id": "REPLACE_WITH_GATEWAY_BINDING_ID",
    "connector_token": "REPLACE_WITH_CONNECTOR_SECRET",
    "agent_key": "REPLACE_WITH_AGENT_KEY"
  }]
}
```

通过受控运维终端把 `AGENTSQL_CHATBI_SECRET` 注入命令环境，再运行：

```sh
agentsql chatbi configure --config /etc/agentsql/chatbi.yaml --from connections.private.json
```

配置与本地管理审计一起提交，凭据加密保存，下一次问数读取新配置。配置后请实测允许、拒绝、脱敏、审计和故障场景。个人绑定通过命令行维护。模型发现、工作空间分配和影响检查见[模型配置指南](v4.25.0-query-guide.md)。

`configure` 可以新增个人绑定及更新模型等配置；对已有绑定只接受完全相同的重复提交，保持其修订号。任何字段变化都会拒绝，数据库目标或私有凭据变更须使用下文带实时网关预检的 `rotate-binding`；展示元信息和选表请用对应受权接口。这样重新运行旧配置文件不会覆盖已保存的选表和权限状态。从 JSON 文件中删去一条绑定不会撤销已保存的绑定。撤销时先确认当前问数侧工作空间、用户、数据源 ID 和网关绑定 ID，然后运行：

```sh
agentsql chatbi revoke-binding --config /etc/agentsql/chatbi.yaml --workspace 1 --user 1 --datasource 10 --expected-binding-id REPLACE_WITH_GATEWAY_BINDING_ID
```

命令只撤销这条本地问数映射，并将撤销与管理审计原子提交；旧会话再次访问该数据源时会被拒绝。绑定 ID 已轮换时，旧命令会拒绝执行。还需在网关单独撤销对应的人员绑定、令牌或数据源权限；命令输出的 `gateway_mapping_revoked: false` 明确表示它不会代替网关撤销。

需要更换数据库连接或私有凭据时，先在受控网关创建并核对新的人员绑定与数据源权限，再准备仅运维终端可读的 `rotation.private.json`：

```json
{
  "workspace": "1", "user": "1", "datasource": "10",
  "expected_binding_id": "CURRENT_GATEWAY_BINDING_ID",
  "binding_id": "NEW_GATEWAY_BINDING_ID",
  "connector_token": "NEW_CONNECTOR_SECRET",
  "agent_key": "NEW_AGENT_KEY",
  "resolve_name": "sales"
}
```

```sh
agentsql chatbi rotate-binding --config /etc/agentsql/chatbi.yaml --from rotation.private.json
```

该命令先用新映射读取受权结构并检查当前行列权限，再以预期旧绑定 ID 和存储修订号比较写入本地加密映射及管理审计。旧请求在返回数据前复核映射修订号；轮换成功后须用实际问数、拒绝及审计复验，并在网关撤销旧绑定和旧令牌。命令不会创建或轮换网关侧连接，输出中的 `gateway_mapping_rotated: false` 表示这一边界。原版浏览器数据源表单只可编辑显示元数据，不能提交数据库凭据。

## v4.7.0 活动数据权限规则

管理员先为每个目标成员建立当前工作空间及个人网关绑定，再从数据源字段 API 取得实时表、字段 ID。管理端的 `POST /api/v1/ds_permission/save` 接收原版形状的 `users`、`permissions` 和可选 `white_list_user`；启用时服务端用当前网关表结构预检每个行列规则。`user_list` 可明确列出多个成员，规则对每个列出成员执行。规则保存成功后，分别用成员身份测试字段枚举、受控问数和网关审计；不要只凭管理端的保存响应判断已授权。

内建角色目标 `auth_target_type=role` 只接受 `auth_target_id=1`（工作空间管理员）或 `2`（普通成员），并要求 `users` 明确列出该角色下的成员。角色不能自动扩展用户：同角色新成员未列入时数据请求拒绝，列出成员改角色也拒绝，管理员须更新规则并重新预检。规则组和项的非空 `white_list_user` 必须是 `users` 子集，**不会豁免**行列过滤。撤销、修改角色、白名单或规则后，旧问数历史及导出按当前权限复核；旧 SQL 和结果不得继续释放。

`enable=false` 在 AgentSQL 中是未执行的草稿；原版 SQLBot Community v1.10.3 的预览对禁用组/项有不同表现。不要直接导入原版权限库，或把原版禁用规则当作 AgentSQL 的等价策略。受支持的精确形态、验证入口和故障关闭边界见 [v4.7.0 设计合同](v4.7.0-design.md)及正式发布说明。

## 旧身份迁移预演

导出工具 `scripts/sqlbot-export-identities.py` 只支持 SQLBot 社区版 v1.10.2 的已核对身份源码与 `sqlbot-xpack 0.0.5.37`。它在原实例环境读取用户、工作空间、密码摘要、JWT 密钥与登录 RSA 密钥。导出文件含高敏感凭据，应限制权限、加密传输并按运维制度保管；不得进入 Git、工单或 Release。

```sh
python scripts/sqlbot-export-identities.py --output identities.private.json
agentsql chatbi preflight --from identities.private.json
agentsql chatbi import --config chatbi.yaml --from identities.private.json
agentsql chatbi serve --config chatbi.yaml
```

`preflight` 不修改源文件；`import` 只允许创建全新目标。需要先在环境提供独立的 32 字节 `AGENTSQL_CHATBI_SECRET`，并在配置中选择隔离存储与监听地址。导出文件最初不含模型和个人数据源映射，导入后通过 `configure` 补齐。导入保留原账号、十进制大整数 ID、登录加密密钥与已允许的旧 JWT；弱密码摘要在成功登录后升级为 bcrypt。停用、移除成员关系、撤销令牌或网关绑定仍会拒绝访问。

该工具不导出历史会话、API Key、助手密钥、文件、仪表板或全部权限。`complete_migration` 固定为 `false`，不能用于宣称生产零改动替换已经完成。保留原 SQLBot 服务，先在隔离环境验证。

## 历史问题元数据迁移预演

`scripts/sqlbot-export-history.py` 在固定的 SQLBot 社区版 v1.10.2 环境中以只读事务导出会话 ID、所属用户/工作空间/数据源、标题和问题 ID/时间。它不导出旧 SQL、查询结果、图表、模型提示词或凭据。问题文本可能含业务敏感信息，导出文件必须按私有数据管理。先完成身份迁移和个人数据源绑定，再在隔离的 AgentSQL 环境执行：

```sh
python scripts/sqlbot-export-history.py --output history.private.json --limit 1000
agentsql chatbi history-preflight --from history.private.json
agentsql chatbi import-history --config chatbi.yaml --from history.private.json
```

导出文件采用仅创建写入和 `0600` 权限。每批最多 1000 个会话，每会话最多 200 个有问题文本的记录；超过限制、缺少目标身份或绑定、ID 冲突、审计故障都会拒绝导入，单批事务回滚。原记录 ID 保留，旧记录仅用于展示历史问题，不会重放旧 SQL、返回旧结果或进入新一轮模型上下文。SQLBot 的无时区时间戳暂按 UTC 解释，迁移前须与原系统时区核对。导出报告会列出跳过的记录及下一批起点；`complete_migration` 仍为 `false`，不等于完整历史或零改动替换验收。

## v4.2.0 文件数据与问数边界

管理员可在 AgentSQL 自有问数页面上传 CSV/XLSX，预览工作表、选择字段类型后发布到预配置的隔离 PostgreSQL 托管数据源。原版 SQLBot v1.10.2 浏览器也已在本机合成 CSV/XLSX 上验证文件导入、选择工作表、受控预览及删除。文件原文按当前用户加密暂存；服务端重新解析原文件，使用独立子绑定、精确表列策略与持久审计发布。浏览器提交的连接信息、表名或 SQL 不能扩大授权。只选部分工作表时，未选表不能经该数据源查询。

问数页的三轮语境只引用成功轮次的问题和 SQL，不把旧结果行送入模型。术语、示例和推荐问题按当前有权数据源读取，SQL 示例仅作模型参考；最终查询仍须通过受控网关。历史结果与 CSV/XLSX 导出按当前身份、绑定和策略重新查询并审计。PostgreSQL 行规则仅接受已验证的单表窄谓词；无法证明的查询拒绝。详情与未验收项见 [v4.2.0 发布说明](release-notes-v4.2.0.md)。

## 升级、恢复与边界

已安装问数组件的受管安装，在后续 `install.sh upgrade --from PATH` 时自动包含该组件。安装器停止问数服务后备份数据库、WAL、配置、密钥、二进制与服务单元；启动或版本健康检查失败时恢复该组件原有数据和服务状态。网关与问数使用各自备份，不能把两次组件安装解释为跨数据库分布式事务。

保留备份中的数据库、加密密钥与对应版本二进制作为同一恢复集。恢复前停止服务，不要把运行中 SQLite 的单独主文件当作完整备份。自定义存储路径、密钥变量或监听地址的实例不走默认路径自动升级，应使用单独审查的备份与恢复流程。卸载默认保留配置和数据；`--purge` 才删除默认配置与数据目录。

历史数据请求会按当前授权重新执行只读 SQL，防止旧结果绕过撤权。重开历史时，数值会随数据库内容变化。单会话最多 200 条问答，耗时数据请求共享并发槽位和 4 分钟超时，`max_concurrent_data_requests` 默认为 16，可设为 1–16。小规格服务器建议设为 1。列表超过上限会拒绝。网关拒绝或审计失败时终止本次查询。

图表、分析、看板、数据权限和客户端接入的已验路径见 [v4.26.0 验收矩阵](v4.26.0-matrix.md)。使用回答前，请核对生成的 SQL 和结果是否符合业务口径。
