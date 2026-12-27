# AgentSQL（智盾）

**语言 / Language:** [简体中文](README.md) | [English](README.en.md)

![Version v8.16.0](https://img.shields.io/badge/Version-v8.16.0-blue)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go)](go.mod)
[![License: Apache-2.0](https://img.shields.io/badge/License-Apache--2.0-blue)](LICENSE)

**AgentSQL（智盾）是自带精细权限控制的独立 AI 问数产品。** 在 AgentSQL 自有工作台，团队可以直接提问、多轮追问、生成图表和看板。AgentSQL 自有问数服务负责理解问题、选择受权表、编排模型和生成候选 SQL，安全网关按当前权限执行查询。

AgentSQL 也可作为**独立 MCP Server 数据库安全网关**部署。员工问数和外部 AI 客户端各用自己的身份与授权，共用受控执行、结果脱敏和持久审计。

[官网](https://agentsql.cn/) · [模拟问数演示](https://agentsql.cn/demo/qa/) · [下载 v8.16.0（Gitee）](https://gitee.com/dbaer/agentsql/releases/tag/v8.16.0) · [GitHub 原始下载](https://github.com/cuipengdba/agentsql/releases/tag/v8.16.0) · [文档索引](docs/README.md)

[GitHub 源站](https://github.com/cuipengdba/agentsql) · [Gitee 国内访问镜像](https://gitee.com/dbaer/agentsql)

**将员工退出和账号停用同步到 MCP 网关**

员工在手机和电脑上同时登录订单系统，退出手机后仍可在电脑上查询。管理员停用该账号后，两端的旧凭证都会失效。启用会话事件后，应用后台发送签名通知，网关将事件写入共享元数据主库，各副本在下次校验时按新状态放行或拒绝。恢复账号后必须重新登录。 [按第 6 节接入会话事件](docs/mcp-hub.md) · [按人过滤示例](https://agentsql.cn/guide/mcp-rows/)

在**数据源**里一键初始化个人文件问数，上传 Excel 或 CSV，选择工作表，试问“总计多少条数据”或“按地区汇总金额”。系统会检查网关和工作空间权限，管理员可直接统计自己的文件，无需配置模型。[文件问数与限制](docs/CHATBI.md#excel-文件问数) · [MCP 人员与角色行权限](docs/INTEGRATIONS.md#mcp-人员与角色行权限v8101) · [查看中文实测截图](website/public/assets/promo/excel-first-query-zh.png)

[首次接入](docs/CHATBI.md#首次接入与故障排查) · [管理模型与绑定业务库](docs/CHATBI.md#配置模型和个人数据源) · [产品路线图](ROADMAP.md)

![AgentSQL 产品示意图，展示独立 AI 问数与 MCP 安全网关](website/public/assets/promo/agentsql-overview-zh.jpg)

## 每次查询都按当前权限执行

| 控制点 | 实际作用 |
| --- | --- |
| **[Agent 权限中心](docs/v5.0.0-agent-access.md)** | 在工作空间设定按策略执行、只读或暂停。按 Agent 申请、审批及撤销临时查询密钥，按状态盘点已签发密钥，并查看变更和执行审计。[授权盘点指南](docs/v5.1.0-design.md) · [权限变更预览](docs/v5.2.0-design.md) · [企业身份与离职撤权](docs/v5.3.0-design.md) · [双人审批与限时授权](docs/v5.5.0-design.md) |
| **[有效权限](docs/v6.0.0-effective-access.md)** | 按 Agent 和数据源查看当前权限快照，核对策略来源、主密钥和临时授权，并预览工作空间权限上限。 |
| **[身份生命周期](docs/v6.1.0-identity-lifecycle.md)** | 将外部人员同步到工作空间。组授权、离职撤权与短期 Agent 工作负载密钥共用当前权限和审计。 |
| **[数据标签](docs/v6.2.0-data-tags.md)** | 标记已登记的 PostgreSQL 列，预览并收紧指定策略的输出和引用权限。 |
| **核对策略变更** | 按对象定位规则，核对每一项写入结果，再检查通配规则是否仍允许访问。 [跨页检索](docs/v6.12.0-policy-navigation.md) · [提交回执](docs/v6.11.0-policy-receipts.md) · [撤权复核](docs/v6.13.0-revocation-review.md) |
| **管理列与临时授权** | 核对 PostgreSQL 列的输出和引用权限，按数据标签查关联，按到期时间处理待办。 [列登记](docs/v6.14.0-pg-column-enrollment.md) · [标签影响](docs/v6.15.0-tag-impact.md) · [审批待办](docs/v6.16.0-approval-inbox.md) |
| **验证问数口径** | 提问时确认固定指标，发布前对比口径，按地区等维度核对每组结果。 [提问确认](docs/v6.17.0-metric-intent.md) · [版本对比](docs/v6.18.0-metric-review.md) · [分组回归](docs/v6.19.0-grouped-regression.md) |
| **[个人 BI 大屏](docs/v6.20.0-bi-screen.md)** | 从同一次对话选取 1 至 6 项问数结果，保存为个人仪表板。打开大屏或刷新时，系统按当前权限重新查询，并在每张卡片上显示审计编号。 |
| **核对升级记录** | 运维方签署升级与恢复记录。验签后仍需核对服务状态、版本和配置。 [快照验签](docs/v6.20.0-signed-rollout.md) |
| **[多实例升级与恢复核验](docs/v6.10.0-rollout.md)** | 对比网关、问数或组合部署在升级前、升级后及恢复后的实例、版本和就绪状态。 |
| **[MySQL 单表指标问数](docs/v6.9.0-mysql-metrics.md)** | 在问数工作台选择 MySQL 指标和常用问题，按当前权限汇总单表，核对版本与审计编号。 |
| **[PostgreSQL 单行修复计划](docs/v6.8.0-customer-tier.md)** | 按客户主键、原等级和修订号生成预览与修复语句。修复和补偿分别提交审批。 |
| **[审计归档连续接收](docs/v6.7.0-audit-receiver.md)** | 在独立接收机核对签名、前驱摘要和每批事件数，验证后更新本地进度。 |
| **[MCP 任务工具目录](docs/v6.6.0-task-tool-catalog.md)** | 持临时密钥查看本任务的查询参数、截止时间和剩余结果次数。 |
| **[问数模型切换回归](docs/v6.5.0-model-regression.md)** | 在隔离工作空间按相同合成用例对比两款模型，记录匹配状态、请求耗时和网关审计。 |
| **[多表指标与已验证问题](docs/v6.4.0-managed-metric-questions.md)** | 在 PostgreSQL 绑定中按已登记关联和单个维度执行受控指标，保留版本与审计。 |
| **[风险审批](docs/v6.3.0-risk-approvals.md)** | 将高风险任务授权分派给指定角色，关联工单并在签发时复核审批人。 |
| **身份与数据源** | 按当前人员、工作空间、数据源绑定或专用 Agent Key 确定查询范围。 |
| **表、行、列权限** | 在已验 PostgreSQL 路径按授权选表，按规则限制可读列与数据行。例如让地区员工只看到本地区订单。 |
| **越权阻断与脱敏** | 执行前检查 SQL 和对象权限，拒绝越权查询，按策略脱敏获准返回的字段。 |
| **撤权、历史与审计** | 历史重开、导出重新核验当前授权。通过持久审计追踪放行、拒绝和规则命中。按工作空间导出[可验签的审计证据](docs/v5.6.0-design.md)，供外部归档独立对账。 |

## 选一种使用方式

| 方式 | 你来做什么 | 从哪里开始 |
| --- | --- | --- |
| **独立问数** | 登录 AgentSQL 自有页面，选择已绑定数据源，提问并核对生成的 SQL、结果和审计。使用已发布的[指标口径](docs/v5.4.0-design.md)，按当前授权执行 PostgreSQL 单表聚合并查看口径版本和审计记录。 | [问数操作与配置](docs/PRODUCT_MODES.md#方式一只用-agentsql-独立问数) |
| **独立 MCP 安全网关** | 给外部 AI Agent 配置 Agent API Key，让 MCP 工具在授权范围内查询 | [MCP Server 操作](docs/PRODUCT_MODES.md#方式二只用-agentsql-mcp-server-安全网关) |
| **两者一起** | 员工用 AgentSQL 页面问数，外部 Agent 通过 MCP 查询；分别授权，共用安全审计 | [联合使用](docs/PRODUCT_MODES.md#方式三独立问数与-mcp-server-一起使用) |

| AgentSQL 原生图表 | AgentSQL 原生问数的行权限与脱敏 |
| --- | --- |
| ![v4.26.0 原生问数的多指标图表](website/public/assets/screenshots/chart-per-measure-units-v426-zh.png) | ![v4.16.0 原生界面实测，成员仅见华东合成订单，邮箱脱敏](website/public/assets/screenshots/native-q5-masked-result-v416-zh.png) |

[查看真实中文产品界面](https://agentsql.cn/#qa-gallery)

## 从问数生成个人 BI 大屏

在问数结果下点击**生成 BI 大屏**，勾选同一对话中的结果，填写大屏名称和卡片标题，再点击**保存并生成**。日后可从**仪表板**打开已保存的配置，点击**大屏展示**。[查看操作步骤和展示限制](docs/v6.20.0-bi-screen.md)

下图使用合成数据，展示默认中文界面。

![个人 BI 大屏](website/public/assets/screenshots/bi-screen-620-zh.png)

## 产品能力与验收范围

| 能力 | 验证范围 |
| --- | --- |
| **独立 AI 问数** | 自有 Web 页面与模型编排。实测 PostgreSQL 筛选、分组、已登记双表关联，以及 128 张授权表的冷态、热态和重启后选表。 |
| **文件、图表与导出** | 托管 CSV/XLSX、标识符和高精度数值保真、图表按指标显示单位，历史和导出复核当前权限。[文件与结果指南](docs/v4.26.0-query-guide.md) |
| **独立 MCP 安全网关** | 当前身份和授权、SQL 受控执行、脱敏与持久审计。原版 SDK 实测 Streamable HTTP 查询、越权拒绝、密钥轮换和恢复。[MCP 指南](docs/INTEGRATIONS.md) |
| **模型与数据源** | 实测 Qwen3-4B 与 DeepSeek Flash 推理与恢复、PostgreSQL 路径及 MySQL 8.4.13 InnoDB 单表问数、列授权登记与凭据轮换，另支持可选的[同库双基表等值内连接](docs/v5.7.0-design.md)。 |
| **工作空间与业务语义** | 实测不同权限成员的问数及历史隔离，业务术语、SQL 示例、表列备注和已登记关系影响选表与生成。 |
| **多实例查询限额** | 选配共享 PostgreSQL 元数据，同一工作空间和 Agent 在各网关共享速率与并发限额。[配置说明](docs/v5.8.0-design.md) |
| **部署与升级** | 签名 Linux amd64/arm64 安装包与多架构镜像。AMD64 和 QEMU ARM64 通过断网 systemd 新装、升级与回滚。 |
| **生产交付核验指南** | 按 PostgreSQL 真实查询形态核对多表聚合、受管指标、列授权、脱敏与撤权。 [说明](docs/v5.20.0-delivery-baseline.md) |
| **离线预检与恢复指南** | 离线预检核对签名附件、宿主机与暂存空间。恢复演练覆盖配置、元数据和审计备份。 [说明](docs/v5.9.0-offline-recovery.md) |

问数场景采用合成数据。公网 Demo 使用模拟模型与合成数据。[v5.0.0 权限中心指南](docs/v5.0.0-agent-access.md) · [v4.26.0 问数验收与边界](docs/v4.26.0-acceptance.md)

## 快速开始

Linux `amd64` / `arm64` 原生包要求 glibc ≥ 2.28 和 PID 1 的 systemd。下载正式包后先按[发布说明](https://gitee.com/dbaer/agentsql/releases/tag/v8.16.0)核对签名和哈希。以下命令安装网关；自有问数需要按[三种使用方式](docs/PRODUCT_MODES.md)安装问数组件并配置本地文本模型与个人数据源绑定。

```bash
curl -fsSLo install.sh https://gitee.com/dbaer/agentsql/raw/v8.16.0/scripts/install.sh
# 先按已验签的清单核验 install.sh 的 SHA-256，再执行安装。
sudo sh ./install.sh install --version v8.16.0
```

Docker 使用多架构正式镜像；一键脚本仅绑定本机回环地址并创建持久卷：

```bash
curl -fsSL https://gitee.com/dbaer/agentsql/raw/v8.16.0/scripts/quickstart.sh -o quickstart.sh && sh quickstart.sh --version v8.16.0
```

网关控制台默认 `http://127.0.0.1:7780`，安装了问数组件后自有页面默认 `http://127.0.0.1:8000`。安装器生成持久管理员密码；非交互日志不输出，可由 root 在 `/etc/agentsql/agentsql.env` 查看。远程访问应使用 SSH 本地转发或受控 HTTPS 反向代理，不直接暴露管理端口。离线安装、密钥、备份和升级步骤见[部署指南](docs/DEPLOY.md)。

## 按任务查文档

| 任务 | 文档 |
| --- | --- |
| 三种产品形态与验收步骤 | [三种使用方式](docs/PRODUCT_MODES.md) |
| 自有问数模型与个人绑定 | [原生问数配置](docs/CHATBI.md) |
| MCP 客户端、协议与工具 | [MCP 接入指南](docs/INTEGRATIONS.md) |
| 控制台权限、规则、脱敏与审计 | [使用手册](docs/USER_GUIDE.md) · [安全边界](SECURITY.md) |
| 已有 SQLBot 部署可选接入 | [SQLBot 接入](docs/SQLBOT.md) · [Type 1 高级助手部署](docs/v4.6.0-design.md#生产部署边界) |
| 数据库适配分级与证据 | [官网兼容矩阵](https://agentsql.cn/#compatibility) · [数据库研究与验收](docs/ecosystem-db-compat-research.md) |
| 离线安装、升级、备份与恢复 | [部署指南](docs/DEPLOY.md) · [运维手册](docs/OPERATIONS.md) |

数据库“已注册”“连接级”“指定版本受控只读”“指定场景完整防护”是不同等级。官网矩阵保留逐库版本、拓扑与验收边界；连接成功不等于可安全问数，也不等于厂商认证。

## 社区与项目

[历史 Release](https://gitee.com/dbaer/agentsql/releases) · [CHANGELOG](CHANGELOG.md) · [路线图](ROADMAP.md) · [Issues](https://github.com/cuipengdba/agentsql/issues) · [Discussions](https://github.com/cuipengdba/agentsql/discussions) · [贡献指南](CONTRIBUTING.md)

当前源码按 [Apache-2.0](LICENSE) 发布，并附 [NOTICE](NOTICE)；AgentSQL 名称和标识的商标权不由该许可证授予。未修复漏洞请按 [SECURITY.md](SECURITY.md) 私下报告，不在公开 Issue 中提交真实凭据或连接串。
