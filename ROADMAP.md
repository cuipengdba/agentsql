# AgentSQL 路线图

**语言 / Language:** [简体中文](ROADMAP.md) | [English](ROADMAP.en.md)

> 本文区分已发布、正在开发和后续方向。开发分支上的功能、测试结果及计划日期均不是公开版本承诺；正式支持范围以对应版本的发布说明和可复核证据为准。

## 产品定位

AgentSQL 是独立 AI 问数 Agent 与独立 MCP Server 数据库安全网关的二合一产品。问数负责理解问题和提出 SQL，网关最终决定受控执行、脱敏和审计；也可独立作为其它 AI 客户端的 MCP 安全网关。 开源社区版继续遵循仓库许可证；商业交付与 SLA 以书面约定为准。

默认拒绝是各数据库适配的前提。连接或 PG 协议兼容不等于完整生产支持，也不自动获得 PostgreSQL B2 列级授权或 B5 跨请求事务能力。厂商版本、兼容模式、驱动、许可和部署拓扑变化后需要重新验证。

## v8.10.8 · MCP-Hub 多服务身份接入

员工沿用 CAS 登录。应用后台按服务选择认证方式，可用一次性签名证明换取最长 60 秒的网关 JWT。MySQL 与 PostgreSQL 继续按当前人员和角色过滤。 提供后台参考适配器和隔离测试。请先在测试环境核对各服务的受众与凭证，客户 MOVO 环境需要另行联调。 [配置服务、用户与请求头](docs/mcp-hub.md)

## v8.10.7 · 网关签发的短期 JWT 与公钥轮换

应用可以在本地核对短期令牌的签发方、接收服务和有效期，只需获取公钥。智盾在每次请求中复核登录和权限，MySQL 与 PostgreSQL 继续按人过滤。 默认保留原委托方式。JWT 需显式配置与选择，最长 5 分钟。私钥留在网关，验签不能代替在线授权。 [配置签发、验签与公钥轮换](docs/mcp-delegation-jwt.md)

## v8.10.6 · 关联人员与停用同步

复用智盾与问数已有的个人绑定，管理员核对并确认关联后，按网关人员状态复核问数访问。同步前显示变更清单，不按同名自动合并，不赋予新权限。身份不确定、连接故障和单个数据源撤权不能触发批量停用。

## v8.10.5 · CAS 应用接入

应用后台复用已验证的 CAS 会话，发送短时签名身份证明。智盾按受信工号和角色映射过滤单表查询，免逐人创建 MCP 账号。验收覆盖无用户复制、分组冲突、工号变化、跨租户拒绝和撤权。[接入说明](docs/mcp-cas-bridge.md)

## v8.10.4 · MySQL 按人过滤与行权限批量迁移

同一条订单查询，销售只看本人订单，经理只看授权区域。智盾核验 HTTP MCP 用户身份，在 MySQL 或 PostgreSQL 单表查询中加入行限制。在「权限」里导入 CSV，逐人预览变更，提交后可用回执回退。 [导入模板与回退步骤](docs/mcp-row-access.md) · [切换身份看示例](https://agentsql.cn/guide/mcp-rows/)

## v8.10.3 · MCP 身份接入与行权限批量迁移

在网关「权限」中给一张 PostgreSQL 表配置行范围。用 CSV 把已有角色、人员与工号对应起来，提交前逐人核对变化。销售查自己的订单，经理查本区域，两人可以共用同一条查询。 [导入模板与回退步骤](docs/mcp-row-access.md) · [切换身份看示例](https://agentsql.cn/guide/mcp-rows/)

## 稳定性修复与企业数据权限计划

补丁按问题分组回归，新增功能从企业数据权限中心开始。表中各项是计划，交付范围与测试限制请查看对应版本的[发行说明](https://github.com/cuipengdba/agentsql/releases)。

| 版本 | 工作项 | 验收重点 |
| --- | --- | --- |
| v7.20.1 | 登录后会话确认 | 校验控制台登录、二次认证、过期和资料读取失败，提示安全重试 |
| v7.20.2 | 问数登录恢复 | 问数入口初始化、会话失效与重新登录 |
| v7.20.3 | 工作簿导入检查 | 区分格式、大小、工作表及保存失败，复查 CSV 和 XLSX |
| v7.20.4 | 数据源切换与预览 | 快速切换数据源时避免串表、旧预览和搜索挤压 |
| v7.20.5 | 文件数据源删除反馈 | 区分删除失败、已删除及清单刷新失败，避免重复操作 |
| v7.20.6 | 文件单表行数 | 受控计数和截断提示，复查空表与授权边界 |
| v7.20.7 | 问数失败诊断 | 区分请求中断、访问受限和服务故障，阻止过期回答 |
| v7.20.8 | 模型连接诊断 | 分开提示配置权限、参数、保存及供应商连接问题 |
| v7.20.9 | 授权变更与撤回 | 验证串行提交、版本冲突、删除授权和在途撤权 |
| v7.20.10 | 报表权限与核心回归 | 复查仪表板、导出、分享与撤权，汇总问数、网关和安装回归 |
| v8.1.0 | 企业数据权限中心 | 按用户、角色、部门和下属部门批量授权，支持行隔离、预览、撤权与审计 |
| v8.2.0 | 授权模板与影响分析 | 复用范围模板，变更前核对受影响人员及数据范围 |
| v8.3.0 | 问数知识库选择 | 选择有权使用的知识库，历史与切换遵循当前授权 |
| v8.4.0 | 执行过程 | 显示有依据的处理阶段和失败位置 |
| v8.5.0 | 执行 SQL 详情 | 区分候选和实际执行，按当前权限查看审计关联信息 |
| v8.6.0 | 查询结果缓存 | 按身份和权限隔离结果，撤权或条件变化后失效 |
| v8.7.0 | 受控缓存数据源 | 按批准的键读取指标，限制范围与新鲜度 |
| v8.8.0 | 从问数生成个人 BI | 从受权结果生成可编辑的个人大屏 |
| v8.9.0 | 链接与二维码分享 | 收件人认证、有效期、权限复核与撤销 |
| v8.10.0 | 企业 BI 目录发布 | 个人大屏申请、审批、菜单上线、下架和终验 |
| v8.10.1 | MCP 人员与角色行权限 | 按当前人员与角色限制受托 Agent 查询的可见行，复核撤权与审计 |
| v8.10.2 | Excel 导入与首次问数 | 可视化检测网关和权限，一键初始化个人文件问数，检查托管 PostgreSQL 配置 |

## v7.0.0–v7.20.0 移动端与网页接入计划

从 v6.20.0 开始逐版验证。下表为计划，官网问数继续使用静态演示。手机通过客户的 HTTPS 入口访问服务，数据库密码、Agent Key 和模型密钥留在服务器。网关执行授权、脱敏和审计。

| 版本 | 主题 | 计划交付 | 验收条件 |
| --- | --- | --- | --- |
| v7.0.0 | 首次接入与首问 | Android 扫码或手填地址登录、选库提问。安装指引列入口和自检。网页校验模型参数，引导接入数据库。 | Token 填 100 当场提示，区分账号、密钥和网络错误。手机可见脱敏结果和审计号，失败有下一步。 |
| v7.1.0 | 设备与接入检查 | 锁定、退出和挂失设备。接入向导区分未映射、缺授权和服务故障，按身份提示下一步。 | 旧令牌、迟到响应和跨工作空间内容不展示。普通成员无法查看连接和凭据。 |
| v7.2.0 | 弱网与连接测试 | 显示查询状态和重试结果。网页由管理员选择已有连接或到网关新建、测试 PostgreSQL 或 MySQL 连接。 | 断网先查请求状态，重试避免重复执行。连接失败不授权，凭据只交给网关。 |
| v7.3.0 | 历史与授权绑定 | 跨端继续对话。网页确认成员、只读 Agent、库表和列范围，预览有效权限并安全绑定。 | 跨租户、重复提交、过期邀请和超范围绑定均拒绝。撤权后不返回旧数据。 |
| v7.4.0 | 指标与接入验收 | 确认已发布指标与时间范围。网页走完绑定、验证首问和撤销，支持路径无需手填服务器配置文件。 | 取消不查询，口径变更须确认。两名成员分别验证授权与拒绝，审计可追溯。 |
| v7.5.0 | 图表与明细 | 自动选择指标、趋势图、柱状图或表格。点图查看精确值、单位和口径。宽表支持固定首列和横向滚动。 | 空值不补零，百分比不混用，超精度数值保留原文。数据被截断时显式标注，不能冒充完整总额。 |
| v7.6.0 | 查看个人 BI 大屏 | 把电脑已保存的 1 至 6 张卡片排成手机纵向看板，横屏可展示。每次打开、刷新都按当前权限重查。 | 最后一张卡的权限在刷新中撤销时整屏清空。切后台隐藏数据，返回后重新核权，旧响应不能覆盖新结果。 |
| v7.7.0 | 手机生成大屏 | 从同一对话选择结果，修改卡片标题、调整顺序并保存。回到电脑后可继续查看同一份个人仪表板。 | 保存结构只含配置和记录引用。重复提交不生成多份，越权或未审计结果不可选，读写冲突须先刷新。 |
| v7.8.0 | Android 正式交付 | 交付签名 APK、摘要、企业安装和升级指南。iOS 同步提供受邀试用，验证接入、问数和个人 BI。 | Android 真机完成安装、升级、断网重连和服务回退测试。iOS 只按实际真机测试结果标记试用范围。 |
| v7.9.0 | 受控分享 | 在工作空间内邀请成员查看已保存的看板。分享链接仅定位资源，接收人登录后按自己的权限重新查询。 | 华东和华南成员打开同一共享看板，只显示各自区域。未受邀、已停用和跨租户账户均拒绝，链接本身不授权。 |
| v7.10.0 | 企业单点登录 | 先接一家试点企业的 OIDC。用稳定主体标识分别关联问数用户和网关人员，允许企业禁用未批准的登录方式。 | 同名账户和相同邮箱不得自动合并。身份映射缺失时只提示联系管理员，离职撤权后两端旧会话均失效。 |
| v7.11.0 | 审批待办只读 | 引入独立网关会话，展示待我审批、风险级别、剩余时间和工单编号。未开通审批权限的人员不显示该入口。 | 问数令牌不能读取网关待办。本人申请不可自批，已过期或审批资格已变更的任务再次打开时同步更新。 |
| v7.12.0 | iOS 正式交付 | 目标为完成 iOS 企业可用分发，同时交付双端兼容表、版本提示和安装手册。应用商店公开上架单独决策。 | 用真实设备验证签名安装、升级、登录跳转、锁屏恢复及企业网络切换。新旧服务不支持的能力要明确关闭。 |
| v7.13.0 | 临时任务申请 | 选择已批准的 Agent、数据源和任务模板，填写用途、工单和有效期，提交前预览实际申请范围。 | 服务端以当前策略重新计算权限上限，超范围或过期请求被拒绝。收到申请回执不表示已经授权。 |
| v7.14.0 | 普通风险审批 | 审批前展示申请人、对象范围、有效期和风险。二次确认身份后同意或驳回，显示已处理、被拒或结果待核实。 | 两部设备同时操作仅一次生效。响应丢失先查回执。本人申请、旧修订和失去审批资格的提交均不能通过。 |
| v7.15.0 | 高风险双人复核 | 沿用网关的审核角色、双人复核、时限和结果预算。明确展示待第二人、待签发、已签发及过期状态。 | 同一人换设备不得充当第二人。策略或角色变化阻止旧申请继续，审批结束仍需在受控环境按既有流程签发。 |
| v7.16.0 | 紧急撤权与复查 | 只允许有权人员撤销指定的临时授权。确认受影响的任务后操作，显示剩余授权来源和相关审计。 | 验证被撤销的任务不能继续发起查询。还有其他有效授权时明确说明，不能声称已撤销该人员的全部访问。 |
| v7.17.0 | 指标订阅与阈值 | 选择获准的固定指标、时间窗和阈值。客户侧按个人身份、频率和预算执行。内置去重、静默时段及一键停订。 | 撤权、指标换版或授权无法确认时停止任务。无数据不得误报为零，连续触发同一异常只保留一次提醒。 |
| v7.18.0 | 经营晨报与追问 | 选取已发布指标，按需打开晨报。数字由受控查询生成，可选模型只负责解释。点每项可看定义、审计并继续问。 | 汇总和同比必须能复算，基期为零不显示增长率。模型不可用时保留已授权数字，权限不足时不显示原始结果。 |
| v7.19.0 | Agent 安全事件 | 为授权管理员提供异常拒绝、临时授权到期和异常调用量的提醒，点开后查看受控事件详情及可用处置入口。 | 外部通知默认关闭。开启时锁屏只提示有新事件，不含 SQL、数据值或凭据。旧通知打开时重新检查网关身份。 |
| v7.20.0 | 企业批量交付 | 提供受管配置、客户端最低版本、设备盘点、分批升级和兼容回退。交付 Android、iOS、服务端及运维验收清单。 | 在试点设备先升级，遇故障能停止扩大部署并恢复受支持组合。验证问数、看板、审批和 MCP 旧客户端均未受损。 |

v7.0.0 的 Android 客户端先开放内测，发布后收集用户反馈。自动化结果单列，真机登录和首问未验证。v7.4.0 在已配置的试点环境中，5 位首次使用者至少 4 人能在 3 分钟内独立完成接入和首问。企业分发须具备签名、真机和升级验收记录。模拟器结果单独记录。

## v6.11.0–v6.20.0 开发计划

管理员提交多项权限变更时，需要知道哪些已生效、哪些要重新核对。接下来十版从这一问题出发，逐步补齐权限管理、受控问数和升级恢复。下表是开发目标，交付范围以各版正式发行说明为准。

| 版本 | 使用场景 | 交付内容 | 关键验收 |
| --- | --- | --- | --- |
| v6.11.0 | 策略提交回执 | 为串行提交逐项标记成功、被拒、结果待核实和未执行。只保留未执行项供重新审阅。 | 第二项冲突或响应中断时，首项不重放，第三项不发送。切换范围清空原回执。 |
| v6.12.0 | 大规模授权检索 | 为 Agent、数据源和策略增加跨页查找，保留同一范围的待办。 | 第 101 项可定位，翻页不丢待办，切换范围不接受旧响应。 |
| v6.13.0 | 撤权后的剩余授权复核 | 用同一元数据快照核对明确的 PostgreSQL 表仍匹配哪些允许和拒绝规则。 | 覆盖通配允许、拒绝优先、无匹配、无权和超限。元数据复核不执行 SQL。 |
| v6.14.0 | PostgreSQL 列授权登记 | 让管理员从权限页使用已有登记接口核对列绑定和修订。 | 用真实 PostgreSQL 验证登记和过期版本拒绝，保护结构化授权。 |
| v6.15.0 | 数据标签影响清单 | 按策略查看标签涉及的列，区分当前登记和需要重新核对的登记。 | 跨工作空间不可见，过期条目和超限明确提示，查看不写策略。 |
| v6.16.0 | 临时授权审批待办 | 按当前审批人和任务状态查找待办，展示截止时间和工单。 | 重复审批、角色变化和过期请求不得被误判为可审批，列表不暴露原始 SQL。 |
| v6.17.0 | 问数指标口径确认 | 固定指标与自定义提问不一致时，先确认按指标计算还是重新自由提问。 | 带额外时间条件的问句不得静默按固定指标执行。取消不发问数请求。 |
| v6.18.0 | 指标发布与恢复对比 | 发布或恢复前对照聚合、维度、关联和已验证问题的变化。 | 未保存草稿和过期版本不得误发布，恢复前能核对差异。 |
| v6.19.0 | 分组问数回归 | 扩展现有回归工具，逐组比较维度和值，同时保留单值用例。 | 覆盖重复组、缺失组、小数精度、截断和拒绝，不在摘要中泄露原始结果。 |
| v6.20.0 | [个人 BI 大屏](docs/v6.20.0-bi-screen.md)与[升级恢复验签](docs/v6.20.0-signed-rollout.md) | 从同一对话选择 1 至 6 项问数结果生成大屏。对部署快照签名并核对升级前、升级后和恢复三个阶段的关联。 | 大屏按当前权限重新查询，读取失败时清空整屏。错钥、篡改、跨部署替换和阶段错序均拒绝，旧记录明确标为未验签。 |

每版使用上一正式包作为升级基线，独立完成同一提交的 CI、发行签名、双架构离线安装与升级回滚、公开下载核验和静态演示检查。数据库及身份支持范围仅按实测路径声明。

## v6.0.0–v6.10.0 里程碑

| 版本 | 目标 |
| --- | --- |
| v6.0.0 | Agent 有效权限中心、当前配置与权限上限预览 |
| v6.1.0 | 企业身份生命周期、目录同步与 Agent 凭据 |
| v6.2.0 | 数据标签、行列权限与策略变更校验 |
| v6.3.0 | 按风险分派审批、限时授权与外部工单 |
| v6.4.0 | 多表指标、维度及已验证问题库 |
| v6.5.0 | 问数评测与模型切换回归 |
| v6.6.0 | MCP 数据工具目录、参数、额度与撤权 |
| v6.7.0 | 连续审计对账、外部接收与导出治理 |
| v6.8.0 | 指定 PostgreSQL 数据修复模板试点 |
| v6.9.0 | MySQL 受控问数与高频工作台任务 |
| v6.10.0 | 三种形态的多节点部署、升级与恢复验收 |

## 版本状态

| 版本 | 状态 | 已确认或目标范围 |
| --- | --- | --- |
| v6.10.1 | [正式发布](https://github.com/cuipengdba/agentsql/releases/tag/v6.10.1) | [权限变更提交修复](docs/v6.10.1-policy-commit.md) |
| v6.0.0 | [正式发布](https://github.com/cuipengdba/agentsql/releases/tag/v6.0.0) | [Agent 有效权限中心](docs/v6.0.0-effective-access.md) |
| v5.20.0 | [正式发布](https://github.com/cuipengdba/agentsql/releases/tag/v5.20.0) | [三种部署交付验证](docs/v5.20.0-delivery-baseline.md) |
| v5.1.0 | [正式发布](https://github.com/cuipengdba/agentsql/releases/tag/v5.1.0) | [临时授权盘点与排障](docs/v5.1.0-design.md) |
| v5.0.0 | [发布页](https://github.com/cuipengdba/agentsql/releases/tag/v5.0.0) | [Agent 权限中心](docs/v5.0.0-agent-access.md)，包含工作空间权限上限、临时授权、撤权和审计。 |
| v4.26.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.26.0)） | 文件导入、精确问数结果和多指标图表单位。[使用指南](docs/v4.26.0-query-guide.md) · [验收与边界](docs/v4.26.0-acceptance.md)。 |
| v4.25.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.25.0)） | 授权候选排序、追问补全和向量索引恢复。[使用指南](docs/v4.25.0-query-guide.md) · [验收与边界](docs/v4.25.0-acceptance.md)。 |
| v4.24.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.24.0)） | 供应商模型发现与工作空间管理。[使用指南](docs/v4.24.0-query-guide.md) · [验收与边界](docs/v4.24.0-acceptance.md)。 |
| v4.23.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.23.0)） | 本地模型可靠性与问数验收矩阵。[使用指南](docs/v4.23.0-query-guide.md) · [验收与边界](docs/v4.23.0-acceptance.md)。 |
| v4.22.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.22.0)） | Type 1 高级助手与第三方 HTTPS 目录。[使用指南](docs/v4.22.0-query-guide.md) · [验收与边界](docs/v4.22.0-acceptance.md)。 |
| v4.21.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.21.0)） | MySQL 接入、列授权登记和受控问数。[使用指南](docs/v4.21.0-query-guide.md) · [验收与边界](docs/v4.21.0-acceptance.md)。 |
| v4.20.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.20.0)） | 从问数回答保存和共享受控看板。[使用指南](docs/v4.20.0-query-guide.md) · [验收与边界](docs/v4.20.0-acceptance.md)。 |
| v4.19.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.19.0)） | 基于受控结果的分析说明。[使用指南](docs/v4.19.0-query-guide.md) · [验收与边界](docs/v4.19.0-acceptance.md)。 |
| v4.18.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.18.0)） | 独立 MCP Server 与基本助手、Type 4 页面嵌入。[使用指南](docs/v4.18.0-query-guide.md) · [验收与边界](docs/v4.18.0-acceptance.md)。 |
| v4.17.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.17.0)） | 问数联合PostgreSQL 与托管文件接入。[使用指南](docs/v4.17.0-query-guide.md) · [验收与边界](docs/v4.17.0-acceptance.md)。 |
| v4.16.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.16.0)） | 问数联合行列权限、脱敏和并发隔离。[使用指南](docs/v4.16.0-query-guide.md) · [验收与边界](docs/v4.16.0-acceptance.md)。 |
| v4.15.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.15.0)） | 双表关联和业务语义。[使用指南](docs/v4.15.0-query-guide.md) · [验收与边界](docs/v4.15.0-acceptance.md)。 |
| v4.14.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.14.0)） | 原生单表过滤、分组、排序和限量。128 张授权表选表及冷/热验证。[使用指南](docs/v4.14.0-query-guide.md) · [验收与边界](docs/v4.14.0-acceptance.md)。 |
| v4.13.0 | 已发布（[Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.13.0)） | 独立问数的维度/多指标图表与默认视图；固定同包场景8/25，当前网关空串数值保守回表格。[验收与边界](docs/v4.13.0-acceptance.md)。 |

<details>
<summary>历史已发布版本与原始验收（归档）</summary>

| 版本 | 状态 | 已确认或目标范围 |
| --- | --- | --- |
| v0.4.0 | 已发布 | PostgreSQL B2 列级授权、B5 会话事务、审计链、双架构交付与 MCP 基础能力。 |
| v0.5.0、v0.5.1 | 已发布 | 身份与租户治理、数据库适配及国产数据库指定版本真库验证；各项边界见对应发布说明。 |
| v0.6.0 | 已发布 | 审批封存与单次执行、管理控制台与接入向导、Vastbase G100 Build 9 PG 模式的受限只读适配；见 [v0.6.0 发布说明](docs/release-notes-v0.6.0.md)。 |
| v0.6.1 | 已发布（2026-10-16；[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v0.6.1)） | 修复 v0.6.0 PostgreSQL metadata/audit 分库管理审计路由，作为该拓扑升级到 v0.7.0 后的可验证回退基线；不改变 schema 或数据库支持范围。以两版正式包进行的隔离回退复测须在 v0.7.0 发行前完成；具体生产部署另需目标环境验收。 |
| v0.7.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v0.7.0)） | 无状态 MCP 新协议入口、任务级临时只读授权、迁移预检与升级恢复、接入与运维诊断、三种国产数据库指定版本回归；范围见[发布说明](docs/release-notes-v0.7.0.md)。 |
| v0.8.0 | 已发布 | 任务授权申请/异人审批/一次性领取、授权 ID 审计关联、MCP Inspector 新旧入口真调用、接入排障，以及 DM8、金仓、Vastbase 有界回归和 v0.7 升级恢复；见[验收记录](docs/v0.8-acceptance.md)。 |
| v0.9.0 | 已发布 | 任务 Key 结果预算、管理审计投递状态和策略离线预检；见[发布说明](docs/release-notes-v0.9.0.md)。 |
| v1.0.0 | 已发布 | 列策略失败关闭、可选的 MCP 人员委托、运维解释和完整交付链；范围与门槛见[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.0.0)及[验收记录](docs/v1.0-acceptance.md)。 |
| v1.1.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.1.0)） | 双身份扩展至 B5 会话与审批闭环、令牌单独撤销及登录限流；见[验收记录](docs/v1.1.0-acceptance.md)。 |
| v1.2.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.2.0)） | MCP OAuth/OIDC 标准互通与新旧协议实测；见[验收记录](docs/v1.2.0-acceptance.md)。 |
| v1.3.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.3.0)） | MySQL 8.0/8.4 可证明的单表 InnoDB SELECT 列策略子集及故障关闭；见[验收记录](docs/v1.3.0-acceptance.md)。 |
| v1.4.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.4.0)） | PostgreSQL 多网关共享登录尝试预算、双节点审计故障与恢复；见[验收记录](docs/v1.4.0-acceptance.md)。 |
| v1.5.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.5.0)） | 达梦 DM8 Pack3、金仓 V9R1C10 PG 模式和 Vastbase G100 Build 9 PG 模式的指定实例深度验收；官网与公网 Demo 从 v1.0.0 直接更新至 v1.5.0。范围和未验证项见[验收记录](docs/v1.5.0-acceptance.md)。 |
| v1.6.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.6.0)） | 对达梦、金仓与 Vastbase 指定实例补齐独立审计库故障、锁等待超时、客户端取消和恢复后的脱敏复验；见[验收记录](docs/v1.6.0-acceptance.md)。 |
| v1.7.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.7.0)） | 金仓 V9R1C10 PG 模式指定实例的证书校验、证书及凭据轮换；瀚高 HighGo 9.0.10 PG 模式有界只读路径。达梦可验证 TLS 与正式主备切换仍未验证；见[正式发布验收](docs/v1.7.0-release-evidence.md)、[达梦与金仓验收](docs/v1.7.0-dm-kingbase-depth-acceptance.md)及[瀚高验收](docs/v1.7.0-acceptance.md)。 |
| v1.8.0 | 已发布 | Vastbase G100 V3.0 Build 9 PG 模式指定实例的 `verify-full`、证书及凭据轮换与 MCP Inspector / Dify 真调用复验；正式双架构资产、升级恢复、GHCR、官网和 Demo 验收见[发布证据](docs/v1.8.0-release-evidence.md)。临时许可不代表正式许可和主备切换验收。 |
| v1.9.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v1.9.0)） | Dify / MCP Inspector 接入说明、目标 SQL 离线解释、真实调用审计定位；正式资产、升级、GHCR、官网与 Demo 见[发布证据](docs/v1.9.0-release-evidence.md)。未取得真实客户首次接入任务完成率。 |
| v2.0.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.0.0)） | 固定双网关 Kubernetes 部署及 PostgreSQL 单表列策略管理端登记；正式资产、双节点、升级恢复、GHCR、官网与 Demo 见[发布证据](docs/v2.0.0-release-evidence.md)。不承诺无停机滚动升级或任意水平扩容。 |
| v2.1.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.1.0)） | 崖山 23.4.1.109 指定实例的最小权限账号、真实 HTTP MCP、脱敏、R010、独立持久审计与故障关闭；范围和未验证项见[验收记录](docs/v2.1.0-acceptance.md)，正式交付见[发布证据](docs/v2.1.0-release-evidence.md)。 |
| v2.2.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.2.0)） | Oracle AI Database 26ai Free、`FREEPDB1`、服务端 `23.26.3.0.0` 指定实例的受控只读 MCP、最小权限、脱敏、R010、持久审计和故障关闭；见[验收记录](docs/v2.2.0-acceptance.md)与[正式发布证据](docs/v2.2.0-release-evidence.md)。商业版、预执行计划和完整生产支持未验证。 |
| v2.3.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.3.0)） | SQL Server 2025 Developer 指定 Linux x86_64 实例的严格 TLS、最小权限 HTTP MCP、窄 SELECT、R010、脱敏、持久审计、双客户端及故障关闭；见[候选验收](docs/v2.3.0-acceptance.md)与[正式发布证据](docs/v2.3.0-release-evidence.md)。其他版本、Windows/Always On、生产证书轮换和完整生产支持未验证。 |
| v2.4.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.4.0)） | openGauss 社区版 7.0.0 LTS 指定构建的独立类型、严格 TLS、窄单表 SELECT、真实 MCP 与故障关闭；正式资产、升级恢复、GHCR、官网和 Demo 验收见[发布证据](docs/v2.4.0-release-evidence.md)。其他版本、主备与完整生产支持未验证。 |
| v2.5.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.5.0)） | MongoDB 7.0.43 指定单实例的 Agent 级集合/字段受控只读、严格 TLS、脱敏、持久审计与故障关闭；正式资产、升级恢复、GHCR、官网和 Demo 验收见[发布证据](docs/v2.5.0-release-evidence.md)。副本集、分片、写入与完整生产支持未验证。 |
| v2.6.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.6.0)） | Redis 8.2.9 / Valkey 8.1.10 指定 TLS/ACL 单实例的 Agent 级精确键受控读取；真库、双客户端、脱敏、持久审计、故障关闭、正式资产、上一版升级恢复、GHCR、官网和 Demo 验收见[发布证据](docs/v2.6.0-release-evidence.md)。其他版本、Cluster/Sentinel 与完整生产支持未验证。 |
| v2.7.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.7.0)） | ClickHouse 26.8.31.2 指定单节点原生 TLS 的受控查询，正式资产、真库、双客户端、升级恢复、GHCR、官网和 Demo 验收见[发布证据](docs/v2.7.0-release-evidence.md)；完整生产支持未验证。 |
| v2.8.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.8.0)） | Milvus 2.6.25 指定单节点 TLS 的受控向量检索，正式资产、真库、双客户端、升级恢复、GHCR、官网和 Demo 验收见[发布证据](docs/v2.8.0-release-evidence.md)；集群和完整生产支持未验证。 |
| v2.9.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v2.9.0)） | 租户策略包、异人评审、表级原子应用、保守离线回放、批准基线漂移提示与外部签名审计见证；正式资产、升级恢复、GHCR、官网和 Demo 验收见[发布证据](docs/v2.9.0-release-evidence.md)。数据库适配级别未扩大。 |
| v3.0.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.0.0)） | 30 款已注册数据库的统一能力目录、只读交付诊断、可复核 MCP 合成场景验收；正式资产、升级恢复、GHCR、官网和 Demo 验收见[发布证据](docs/v3.0.0-release-evidence.md)。不新增数据库驱动或完整生产支持声明。 |
| v3.0.1 | 已发布 | 官网、GitHub 项目文档和 Web 控制台的中英文入口，控制台菜单滚动修复；不改变数据库支持范围。见[设计](docs/v3.0.1-design.md)、[发布说明](docs/release-notes-v3.0.1.md)与[发布记录](docs/v3.0.1-release-evidence.md)。 |
| v3.0.2 | 已发布 | 全量中英文文档、当前运维入口、SQLBot v1.10.2 PostgreSQL 执行层适配、浅色导航与统一 Logo；见[发布说明](docs/release-notes-v3.0.2.md)和[验收记录](docs/v3.0.2-acceptance.md)。 |
| v3.1.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.1.0)） | SQLBot v2 普通登录用户绑定、PostgreSQL 业务接入、只读审批接续、中英文映射管理；见[设计](docs/v3.1.0-design.md)、[验收](docs/v3.1.0-acceptance.md)与[发布证据](docs/v3.1.0-release-evidence.md)。B2 开启时只读审批仍失败关闭。 |
| v3.2.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.2.0)） | PostgreSQL B2 列授权与只读审批安全组合、SQLBot MySQL 真模型问数、策略影响预览和派生结果保护；见[验收](docs/v3.2.0-acceptance.md)与[发布证据](docs/v3.2.0-release-evidence.md)。 |
| v3.3.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.3.0)） | 达梦指定版本的验证 TLS、查询子集、扫描成本、有界负载与恢复；见[设计](docs/v3.3.0-design.md)、[验收](docs/v3.3.0-acceptance.md)及[发布证据](docs/v3.3.0-release-evidence.md)。 |
| v3.4.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.4.0)） | 金仓受限单表 SELECT 列授权、写入关闭；Vastbase 固定构建的类型、物理扫描、验证 TLS、撤权和恢复，B2 列授权仍关闭。见[验收](docs/v3.4.0-acceptance.md)与[发布证据](docs/v3.4.0-release-evidence.md)。 |
| v3.4.1 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.4.1)） | 管理审计 SSE 的历史与实时事件按已认证租户过滤；不变更数据库 schema 或支持范围。见[修复说明](docs/release-notes-v3.4.1.md)与[发布证据](docs/v3.4.1-release-evidence.md)。 |
| v3.5.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.5.0)） | 三副本无状态网关样例、跨网关审计事件续接、单节点故障与双库故障关闭、成套备份回退及有界容量验证；正式样例关闭 B5 会话，不支持 B2 混合版本滚动升级。见[设计](docs/v3.5.0-design.md)、[验收](docs/v3.5.0-acceptance.md)与[发布证据](docs/v3.5.0-release-evidence.md)。 |
| v3.6.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.6.0)） | 签名的简单表级策略跨环境交付、已提交审计流的可靠 Webhook、长期审计归档 checkpoint 链核验；见[设计](docs/v3.6.0-design.md)、[验收](docs/v3.6.0-acceptance.md)及[发布证据](docs/v3.6.0-release-evidence.md)。 |
| v3.7.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.7.0)） | MongoDB 有界读取及副本集、Redis/Valkey Hash 字段授权与 Sentinel 验证；见[验收](docs/v3.7.0-acceptance.md)与[发布证据](docs/v3.7.0-release-evidence.md)。 |
| v3.8.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.8.0)） | 指定 ClickHouse 分析查询资源约束及 Milvus 标量过滤和行级租户范围；见[设计](docs/v3.8.0-design.md)、[验收](docs/v3.8.0-acceptance.md)与[发布证据](docs/v3.8.0-release-evidence.md)。 |
| v3.9.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v3.9.0)） | Oracle 和 SQL Server 指定单实例的证书、计划预算、查询与故障恢复；见[验收](docs/v3.9.0-acceptance.md)与[发布证据](docs/v3.9.0-release-evidence.md)。 |
| v4.0.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.0.0)） | 原十版计划完成：15 项资产本地验签、离线运输包、最小诊断、六条跨版本升级/恢复与双语维护指引；见[验收](docs/v4.0.0-acceptance.md)及[发布证据](docs/v4.0.0-release-evidence.md)。不扩大数据库支持等级或承诺固定 LTS/SLA。 |
| v4.4.0 | 已发布 | 独立 ChatBI 的工作空间、账号、数据源选表与备注等已验能力；范围见[发布说明](docs/release-notes-v4.4.0.md)。 |
| v4.5.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.5.0)） | 独立受控问数与 MCP Server 安全网关、固定本地向量模型、已验原版 MCP/基本助手/页面嵌入路径和正式离线交付；支持边界见[发布说明](docs/release-notes-v4.5.0.md)，不宣称完整 SQLBot 社区版兼容。 |
| v4.6.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.6.0)） | 限定路径的 Type 1 高级助手与第三方目录接入；运营方登记、证书与来源绑定、当前受权别名映射及独立助手服务。验收边界见[正式发布说明](https://github.com/cuipengdba/agentsql/releases/tag/v4.6.0)与[设计合同](docs/v4.6.0-design.md)。 |
| v4.7.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.7.0)） | 已验限定形态的内建角色限定明确用户集合、多用户及非空白名单元数据；白名单不豁免行列限制。精确范围和未测边界见[发布说明](https://github.com/cuipengdba/agentsql/releases/tag/v4.7.0)与[设计合同](docs/v4.7.0-design.md)。 |
| v4.8.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.8.0)） | 运维私有数据源绑定轮换及限定原版客户端路径复验；原版管理页的只读加载不代表全部操作兼容，云模型真实推理和生产规模 p95 未验证。范围见正式发布说明与[设计合同](docs/v4.8.0-design.md)。 |
| v4.8.1 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.8.1)） | 修复 128 张受权表的并发问数索引预算回退；授权变化仍拒绝。保持 v4.8.0 的限定能力边界，不代表原定广覆盖范围已完成。 |
| v4.9.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.9.0)） | 修复可复现的短 SQLite 写锁身份审计超时，补预热安全失败类别；签名包在指定 128 表、真实模型和数据库负载下完成冷热问数、历史撤权、故障关闭与双架构断网验收。固定 25 场景严格验收基线 2/25；6 路身份探测的 15 秒客户端超时不作高并发通过声明。 |
| v4.10.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.10.0)） | 受权单表过滤、分组、排序、限量和同表追问，以及未修改原版问数页、MCP SDK、基本助手和 Type 4 嵌入的有界真实链路；固定 25 场景严格通过 Q1、I1、H1，共 3/25。其余正向切片不替代完整正负验收。 |
| v4.11.0 | 已发布（[正式 Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.11.0)） | 会话删除与历史导出竞态修复，签名包的真实模型问数、重启历史和基本/页面嵌入切片复验；固定矩阵严格通过仍为 3/25。完整证据及边界见发布说明。 |
| v4.12.0 | 已发布 ([Release](https://github.com/cuipengdba/agentsql/releases/tag/v4.12.0)) | 导出收据后的授权复核、原生历史与下载隔离、同包历史/导出/会话生命周期验收；固定矩阵6/25。[验收记录](docs/v4.12.0-acceptance.md)。 |

</details>

## v3.1.0 设计与验收范围

按用户 2026-10-23 的指令依次实施 v3.1.0～v4.0.0 共十版；v3.1.0 已完成正式交付。原规划第十版编号为 v3.10.0，企业交付与长期维护内容现由 v4.0.0 承接。下表保留本版设计与验收目标，实际完成情况以[发布证据](docs/v3.1.0-release-evidence.md)为准；范围依据见[设计](docs/v3.1.0-design.md)、[验收](docs/v3.1.0-acceptance.md)与[升级指南](docs/v3.1.0-upgrade.md)。

| 功能 | v3.1.0 范围 | 发布前关键证据 |
| --- | --- | --- |
| SQLBot 业务接入 | 固定官方 v1.10.2，普通登录用户、PostgreSQL 和实际模型问数；安装器核对版本及源码哈希 | 真 SQLBot、模型、数据库完成自然语言查询、表格及指定图表；嵌入式 assistant / ask-token 和未验证图表不纳入声明 |
| 工作空间与人员映射 | 中英文控制台按租户管理工作空间、数据源和 SQLBot 用户到既有人员及专用只读 Agent 的绑定 | 跨租户、跨用户、跨工作空间负向验证；大整数 ID 精确保存；权限要求与审计覆盖 |
| 凭据与撤权 | 独立连接凭据一次展示、仅存摘要；独立 Agent Key；2 分钟限定用途人员令牌 | 轮换、禁用、删除、revision 变更与人员撤权使后续请求拒绝；无秘密泄漏 |
| 结构与查询治理 | 授权后的元数据进入模型；指定数据源只读请求经过既有权限、脱敏和审计 | 未授权字段不进入模型；安全拒绝无自动改写重试；故障不退回数据库直连 |
| 只读审批接续 | 用户主动提交，原用户与 Agent 接续封存 SQL，批准后单次执行 | 身份替换、修改 SQL、过期、撤权、重复执行均拒绝；持久审计可关联 |
| 配置与诊断 | v2 配置导出只包含端点、映射与环境变量名；静态配置检查与真实查询验证区分 | 导出无 Key / 连接凭据；环境变量冲突拒绝；多用户映射真实浏览器操作 |
| 升级与交付 | 合库 schema 23→24、分库 metadata 22→23、audit 保持 6；正式构建 Go 1.26.10 | 空库、两种拓扑升级和成套备份恢复；Go/Web/Python/文档与 CI、双架构签名资产、GHCR、官网及公网 Demo 全部通过 |

## v3.1.0 发布门槛

1. 管理权限、租户和人员隔离、凭据生命周期、过期及陈旧令牌、审计故障关闭有自动化与真实链路证据。
2. SQLBot 普通请求、模型线程、结构发现和审批路径使用同一已认证人员；缺失上下文拒绝，不能接受模型或浏览器自报身份。
3. 固定版本真模型业务场景通过；配置诊断通过或模拟 SQL 响应不替代业务验收。旧 v1 配置只按原工作空间级边界保留兼容说明。
4. 迁移与恢复验证分别覆盖合库和分库；旧程序不能直接打开新 schema，回退使用完整配套备份。
5. 封版提交的 CI、正式资产签名、公开镜像、官网、Live Demo 及公开烟测通过后才标记发布；现有数据库支持级别不扩大。
## v5.1.0 到 v5.10.0 开发计划

v5.0.0 已交付工作空间权限上限、临时授权、撤权和审计。后续先让管理员更容易核对授权状态和变更影响，再扩展身份、问数、合规证据和交付能力。状态为计划的版本以本表为开发目标，正式支持范围以各版验收为准。

| 版本 | 核心任务 | 依赖与发布验收 |
| --- | --- | --- |
| v5.1.0 | **临时授权盘点与排障**。服务端在任务授权列表区分已撤销、过期、次数耗尽、工作空间暂停以及关联身份或数据源不可用。控制台支持状态筛选。 | 基于 v5.0.0 授权和审计入口。验证普通成员、跨租户读取拒绝、暂停与恢复后的状态变化，以及旧授权迁移兼容。 |
| v5.2.0 | **权限变更预览**。对比拟议策略和当前生效策略，列出受影响的 Agent、数据源和对象；记录批准时的修订号。 | 依赖 v5.1.0 的盘点边界。验证扩大权限必须显式确认，基线漂移后预览作废，失败时未写入策略。 |
| v5.3.0 | **企业身份与离职撤权**。沿用现有 OAuth/OIDC 接入，补组织映射、成员停用与凭证回收的运维流程。 | 依赖权限范围和版本契约。验证身份重新归属、跨工作空间隔离、停用后旧会话拒绝，以及目录中断时的行为。 |
| v5.4.0 | **治理后的问数指标**。增加可复用的指标口径、版本发布与回退，问数和看板可追溯口径。 | 依赖当前受权 SQL 与模型路径。以本地真实模型和 PostgreSQL 核对同一口径、查看权限、撤权及历史变化。 |
| v5.5.0 | **分级审批和限时例外**。为高风险访问增加可配置的异人审批步骤、限时生效与事件时间线。 | 依赖权限变更版本和身份治理。验证重复提交、自批、超时、撤销与变更后的重放拒绝。 |
| v5.6.0 | **可验证的审计交付**。建立按工作空间和时间窗口导出的证据包、独立验签与外部归档对账。 | 依赖稳定的授权与审批标识。验证导出隔离、秘密过滤、乱序与缺失检测、归档失败后的恢复。 |
| v5.7.0 | **数据库能力验证**。优先扩充 MySQL 8.4 已支持域内的列权限与双表查询证据，按能力矩阵披露边界。 | 使用实际指定版本和驱动验证对象身份变化、权限撤销、遮蔽与审计。只有通过的场景进入支持矩阵。 |
| v5.8.0 | **多实例运行与故障隔离**。完善共享限额、拓扑健康和控制面故障恢复，建立可复跑的负载基线。 | 依赖审计对账与已验证数据库路径。复测跨节点撤权、工作空间隔离、压力下的故障关闭。 |
| v5.9.0 | **离线交付与恢复演练**。完善独立验签、环境预检、双架构升级与回滚导航，补多实例恢复手册。 | 依赖 v5.8.0 拓扑。用上一正式版验收断网安装、升级、故障回退和备份恢复。 |
| v5.10.0 | **生产交付基线**。串通身份、授权、审批、问数、MCP、审计和恢复场景，汇总可复跑的运维检查。 | 依赖前九版实测证据。按实际覆盖发布支持矩阵；真实客户试点需要单独授权。 |

每版先完成 [发布验收](docs/RELEASE_ROUTINE.md)，再更新官网的对应入口、GitHub 正式发行与 Gitee 国内访问镜像。核对两个源码平台的提交、标签和发行说明，抽查官网与 Demo。Gitee 配额外资产保留 GitHub 原始下载链接，已镜像资产回下载校验。

## v5.11.0 到 v5.20.0 开发计划

v5.10.0 已交付生产部署检查，支持核对配置、数据库迁移、选定 Gateway 和问数服务的版本及状态。下一阶段从可复跑的单次检查推进到多实例运行、授权变更和恢复验收。表内范围为开发目标，具体数据库、客户端和拓扑以各版验收为准。

| 版本 | 交付任务 | 通过标准 |
| --- | --- | --- |
| v5.11.0 | **多实例部署核验**。一次运行部署检查覆盖显式列出的多个 Gateway 和问数实例，按节点输出状态，统一判断是否阻断。 | 两台 Gateway 与问数服务一起通过。任一节点旧版本、不就绪或缺少要求的共享限额时退出非零，其余节点仍有独立结果。单实例报告兼容。 |
| v5.12.0 | **灰度前后核验**。保存已清理敏感值的部署检查结果，比较灰度前后的版本、就绪和限额状态，提供 JSON 差异供流水线使用。 | 同版本复测无漂移。期望范围外的节点变更、缺项和文件格式异常均有明确判定。结果可归档和复读。 |
| v5.13.0 | **跨节点撤权核验**。让运维人员按工作空间复跑 Agent 授权变化、旧会话和临时授权在不同节点上的执行验证。 | 用真实 PostgreSQL 和双 Gateway 核对撤权前允许、撤权后两个节点拒绝、持久审计归属和恢复结论。 |
| v5.14.0 | **Agent 凭据轮换**。补专用凭据替换、停用、有效期和审计时间线，给运维提供可复核的切换状态。 | 新旧凭据按配置窗口正确生效。停用后旧请求拒绝，列表与日志不回显凭据，跨工作空间轮换被拒绝。 |
| v5.15.0 | **受控问数回归用例**。用合成数据保存一组问法、指标版本、当前授权和预期结果，支持管理员在隔离环境批量复跑。 | PostgreSQL 与实际本地模型复核允许、拒绝、脱敏、指标版本变化和撤权。报告可区分模型失败与权限结果。 |
| v5.16.0 | **审计归档核对**。在 v5.6.0 签名证据包基础上，按工作空间对账多个归档窗口并给出缺口、重复和签名状态。 | 独立验签，能识别缺包、重叠及历史错序。坏签名和跨工作空间混入均报错，归档不包含原始结果与凭据。 |
| v5.17.0 | **共享查询限额的运维观测**。提供工作空间、Agent 和实例维度的限额占用、等待和拒绝摘要，关联受权审计。 | 双节点并发下核对计数、隔离、过期释放和依赖中断；摘要不暴露查询结果或其它工作空间的内容。 |
| v5.18.0 | **扩充受控 SQL 的真库验收**。优先覆盖 PostgreSQL 中一组常用的多表聚合和指标查询，对无法确定列来源的语句给出明确判定。 | 固定 PostgreSQL 版本、驱动、查询形状逐项验证列授权、脱敏、撤权、审计和故障关闭，再更新支持矩阵。 |
| v5.19.0 | **离线恢复演练工具**。为元数据与审计分库的成套备份提供可复跑的隔离恢复预检、对账和验收报告。 | 只在选定隔离目标执行。验证匹配备份、错配备份、缺失签名和恢复后的权限、审计及回退流程。 |
| v5.20.0 | **三种部署方式的交付基线**。覆盖独立 MCP 网关、独立问数和组合部署，提供逐项可复核的运行与恢复证据。 | 覆盖定版客户端与数据库、双架构离线安装升级回滚、公开签名资产与匿名镜像。官网只展示静态合成问数样例。 |

各版沿用 [发布验收流程](docs/RELEASE_ROUTINE.md)，发布后同步 GitHub、Gitee 与官网。公网问数仅使用静态示例。自托管场景的真实数据库、模型和权限验收在隔离环境执行。

## 后续方向

| 方向 | 启动条件 |
| --- | --- |
| 真实客户试点 | 用户取得愿意参与的目标客户、明确数据边界和书面测试授权后再排期。 |
| 数据库更深层生产支持 | 对具体产品版本逐类补齐权限、执行、审计、故障关闭、升级、许可证、TLS、负载与恢复证据；逐项提升支持级别。 |
| 兼容与竞品对照 | 按实际用户任务对照 Bytebase 等产品的能力、部署成本与安全边界，形成可追踪的功能取舍；避免以数据库数量作为唯一目标。 |
| 企业交付 | 根据试点反馈确定高可用、集中运维、合规归档、私有化支持和 SLA 的可验证范围。 |
| 国际化和生态 | 根据真实客户端版本及社区反馈扩展语言、文档与集成，不预先承诺认证或厂商合作。 |

## 参与与披露

功能和兼容性反馈请通过 [Issues](https://github.com/cuipengdba/agentsql/issues) 提交，开发与测试门见 [贡献指南](CONTRIBUTING.md)。未修复漏洞和真实秘密请按 [安全披露说明](SECURITY.md) 使用私密渠道，不放入公开 Issue 或讨论。
