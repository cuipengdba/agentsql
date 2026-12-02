# AgentSQL 的三种使用方式

[中文](PRODUCT_MODES.md) | [English](en/PRODUCT_MODES.md)

AgentSQL 是**独立 AI 问数 Agent + 独立 MCP Server 数据库安全网关**。员工可以在 AgentSQL 的问数页面直接提问，外部 AI 客户端可以调用 MCP Server 的数据库工具，两种入口也可以共用一个网关。以下以自托管 PostgreSQL 数据源和本地模型为例。

## 开始前：安装与授权

1. 获取对应架构的正式包，按发布说明校验签名和哈希。在包根目录安装网关。需要原生问数时加 `--with-chatbi`。[正式发布](https://github.com/cuipengdba/agentsql/releases) · [部署指南](DEPLOY.md)
2. 在网关控制台 `http://127.0.0.1:7780` 创建仅有需要权限的数据库账号、数据源、Agent 和对象/列授权。为用户问数建立个人绑定；为外部 MCP 客户端单独创建 Agent API Key。不要把管理员登录令牌当成 MCP Key。
3. 在私有环境部署 OpenAI 兼容的本地文本模型。离线包提供固定的表结构向量模型。两个本地端口默认监听回环地址，远程访问使用 SSH 隧道或受控 HTTPS 反向代理。[原生问数配置](CHATBI.md)

```sh
sudo sh install.sh install --with-chatbi
systemctl is-active agentsql.service agentsql-chatbi.service
```

## 方式一：只用 AgentSQL 独立问数

1. 在网关批准用户、数据源、表列和适用的行规则，再按[原生问数配置](CHATBI.md)把当前个人绑定与本地模型写入问数服务。配置成功不代表查询成功。
2. 打开 `http://127.0.0.1:8000`，以 AgentSQL 问数账号登录，选择已绑定的数据源，输入自然语言问题，例如“按地区统计订单数”。
3. AgentSQL 从当前受权结构选择表列，调用配置的模型生成候选 SQL；网关检查并执行，页面展示回答、SQL、结果行数与审计编号。核对 SQL 和业务含义后再使用答案。
4. 重新打开历史或导出时复核当前权限。撤销绑定或表列授权后，旧结果不可继续作为授权依据；用同一问题做一次允许、一次拒绝，并在网关查询审计中确认决策。

**适合员工直接问数。** 原生页面和问数服务由 AgentSQL 提供。各正式版的验收记录列出模型、网关数据源、权限形态和客户端的实测范围。[正式发布](https://github.com/cuipengdba/agentsql/releases)

### 查看和切换图表

在问题中明确提出“柱状图”“条形图”“折线图”或“饼图”，例如“按地区汇总金额并统计条数，画柱状图”。可证明为一个类别和最多四个数值指标时，服务端保存字段名组成的默认图表配置；歧义或不支持形态回到表格。

在原生回答中切换表格、柱图、条形图或折线，并选择当前结果的维度和1–4个数值指标。饼图只支持一个非负且总量为正的指标。编号在有其他业务指标时不会默认选中；空值折线断开，零值可绘，无法安全表示的数值保留原表。图表最多显示前20行，并提示网关截断。

手动选择只作用于当前视图。重开历史时使用问题生成的默认图表配置，重新加载、历史读取和导出均按当前权限授权。[正式发布](https://github.com/cuipengdba/agentsql/releases)

## 方式二：只用 AgentSQL MCP Server 安全网关

1. 在网关创建专用 Agent、关联数据源和最小授权，并保存只显示一次的 `asql_...` API Key。问数服务无需启动。
2. 将支持 Streamable HTTP 的 MCP Client 指向本机 `http://127.0.0.1:7780/mcp`，通过安全的客户端密钥配置注入 Bearer Key。服务端的其他传输方式和协议差异见[MCP 接入指南](INTEGRATIONS.md)。
3. 先调用 `list_datasources` 和 `list_schema` 核对可见范围，再调用已授权的 `query`；用未授权表或列做拒绝验证，并核对允许和拒绝的网关审计。客户端不得自行声称用户身份或绕过 Agent 绑定。

```json
{
  "mcpServers": {
    "agentsql": {
      "url": "http://127.0.0.1:7780/mcp",
      "headers": {"Authorization": "Bearer <AGENT_API_KEY>"}
    }
  }
}
```

**适合：** 为自有 AI Agent 或已验证的 MCP 客户端集中控制数据库访问。SQLBot 可以通过[固定版本适配器](SQLBOT.md)成为其中一个可选调用方；这不表示任意 SQLBot 部署都能零改动接入。MCP 网关自身没有自然语言问数页面，文本模型由外部客户端管理。

## 方式三：独立问数与 MCP Server 一起使用

1. 在同一部署中运行 `agentsql.service` 和 `agentsql-chatbi.service`。为问数用户建立个人绑定，为外部 MCP Client 建立独立 Agent Key；按各自身份分别授权，不共享管理员令牌。
2. 用户通过 AgentSQL 页面问同一份受权数据；外部 Agent 通过 MCP 工具查询其获准的数据。两条入口都进入网关的 SQL 检查、限额、脱敏和持久查询审计。
3. 分别执行允许和拒绝案例，检查审计中的 Agent、用户或绑定、数据源、SQL、决策与时间。撤销一条入口的凭据或绑定后复测该入口及另一入口，确认授权边界符合预期。

```text
AgentSQL 自有页面 → Go 问数 Agent ─────┐
                                    ├→ AgentSQL 安全网关 → 当前受权数据库
外部 AI Agent → AgentSQL MCP Server ─┘
```

**适合：** 同时服务员工问数与企业 AI Agent。两种入口共用安全内核，但各自的身份、凭据与权限需要单独配置和验收。公网 [Demo](https://agentsql.cn/demo/) 的问数模型仅为模拟展示，不能代替以上真模型和真库验收。

## 当前已验边界与更多资料

- 根据所安装版本的精确提交、用例和性能记录核对适用范围。[正式发布](https://github.com/cuipengdba/agentsql/releases) · [评分合同](sqlbot-community-chatbi-score-v1104.md)
- v4.26.0 已在两个工作空间验证已登记 Type 1 私有 HTTPS 目录，包括错误凭据和来源拒绝、故障恢复与撤权。按 [Type 1 部署设计](v4.6.0-design.md#生产部署边界)配置非管理员用户、受权网关别名、目录和证书。
- v4.26.0 已验证本地 Qwen3-4B 与 DeepSeek Flash 的真实推理及恢复。角色、多用户和白名单元数据适用已记录的限定规则。社区页面/API 全覆盖、生产规模 p95 与任意数据源连接仍待验证。[验收范围](v4.26.0-acceptance.md)
- 用户真实业务系统尚未验证；不宣称 100% 兼容或零改动切换。生产环境还需数据库最小权限、网络隔离、备份和本地验收。
- 详细操作：[原生问数配置](CHATBI.md) · [MCP 接入指南](INTEGRATIONS.md) · [网关使用手册](USER_GUIDE.md) · [安全边界](../SECURITY.md)。
