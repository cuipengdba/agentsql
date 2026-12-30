# AgentSQL 文档

当前发布版本为 **v8.20.2**。使用[正式发布说明](https://gitee.com/dbaer/agentsql/releases/tag/v8.20.2)、[三种使用方式](PRODUCT_MODES.md)和[Agent 有效权限](v6.0.0-effective-access.md)查看当前范围。

**语言 / Language:** [简体中文](README.md) | [English](en/README.md)

| 场景 | 当前文档 |
| --- | --- |
| 独立问数、独立 MCP 网关、联合使用 | [三种使用方式](PRODUCT_MODES.md) |
| 首问引导、口径核对与权限复测 | [查看使用图解](qa-and-retests.md) |
| 企业接入自检与权限验收 | [查看自检和权限验收图解](access-review.md) |
| 比较三个入口的查询范围、受限操作和撤权结果 | [生成并解读验收报告](access-report.md) · [配置企业问数登录](chatbi-web-sso.md) |
| 安装并完成第一条受控查询 | [快速上手](GETTING_STARTED.md) |
| 查看当前 Agent 权限并预览权限上限 | [有效权限中心](v6.0.0-effective-access.md) |
| 接入企业目录、停用用户或签发 Agent 工作负载密钥 | [身份生命周期](v6.1.0-identity-lifecycle.md) |
| 按标签收紧 PostgreSQL 列权限 | [数据标签](v6.2.0-data-tags.md) |
| 从同一次对话选择 1 至 6 项问数结果，保存并全屏展示 | [个人 BI 大屏](v6.20.0-bi-screen.md) |
| 对部署快照签名并核对升级前、升级后和恢复三个阶段的关联。 | [升级与恢复证据验签](v6.20.0-signed-rollout.md) |
| 扩展现有回归工具，逐组比较维度和值，同时保留单值用例。 | [分组问数回归](v6.19.0-grouped-regression.md) |
| 发布或恢复前对照聚合、维度、关联和已验证问题的变化。 | [指标发布与恢复对比](v6.18.0-metric-review.md) |
| 提问与固定指标的已验证问题不一致时，先核对口径，再选择使用指标或返回自由提问。 | [问数指标口径确认](v6.17.0-metric-intent.md) |
| 按审批人、申请状态和工单查找临时授权，先看即将到期的申请。 | [临时授权审批待办](v6.16.0-approval-inbox.md) |
| 从数据标签反查受影响策略和列，区分当前登记与需要重新核对的关联。 | [数据标签影响清单](v6.15.0-tag-impact.md) |
| 在权限页核对 PostgreSQL 表、列和策略修订，再为每列同时登记输出与引用权限。 | [PostgreSQL 列授权登记](v6.14.0-pg-column-enrollment.md) |
| 按 PostgreSQL 表名复核仍匹配的允许和拒绝策略，查清通配授权是否还在生效。 | [撤权后的剩余授权复核](v6.13.0-revocation-review.md) |
| 按名称、对象名或 ID 跨页查找，同一授权范围内翻页和筛选都保留待办。 | [大规模授权检索](v6.12.0-policy-navigation.md) |
| 核对部分成功的策略提交 | [策略提交回执](v6.11.0-policy-receipts.md) · [HTTP 428](v6.10.1-policy-commit.md) |
| 核对升级与恢复后的实例 | [多实例升级与恢复核验](v6.10.0-rollout.md) |
| 查 MySQL 订单金额 | [MySQL 单表指标问数](v6.9.0-mysql-metrics.md) |
| 修正客户服务等级 | [PostgreSQL 单行修复计划](v6.8.0-customer-tier.md) |
| 连续接收签名审计归档 | [审计归档连续接收](v6.7.0-audit-receiver.md) |
| 查看任务参数和剩余次数 | [MCP 任务工具目录](v6.6.0-task-tool-catalog.md) |
| 对比问数基线与候选模型 | [问数模型切换回归](v6.5.0-model-regression.md) |
| 发布多表指标及已验证问题 | [多表指标与已验证问题](v6.4.0-managed-metric-questions.md) |
| 按风险分派限时任务授权 | [风险审批与外部工单](v6.3.0-risk-approvals.md) |
| 控制台、权限、审批、脱敏与审计 | [使用手册](USER_GUIDE.md) |
| MCP 协议与客户端 | [接入指南](INTEGRATIONS.md) |
| Logo 与品牌使用 | [品牌标识](BRAND.md) |
| SQLBot 接入 AgentSQL | [SQLBot 适配](SQLBOT.md)、[Type 1 高级助手部署](v4.6.0-design.md#生产部署边界) |
| 原生问数与身份迁移 | [Go 问数服务](CHATBI.md) |
| 部署、升级、备份与恢复 | [部署指南](DEPLOY.md)、[当前运维手册](OPERATIONS.md) |
| 身份认证与人员委托 | [身份认证](AUTHENTICATION.md) |
| 敏感列发现与草稿 | [敏感发现](DISCOVERY.md) |
| 通知外发与投递 | [通知指南](NOTIFICATIONS.md) |
| 本地合成 Demo | [Demo 指南](DEMO.md) |
| 任务级临时授权 | [临时只读授权](task-read-grants.md) |
| 架构与安全合同 | [工程规格](SPEC.md)、[安全政策](../SECURITY.md) |
| 发行与签名核验 | [交付流程](RELEASE_ROUTINE.md)、[发行流程](RELEASE_PROCESS.md)、[资产清单](RELEASE_ASSETS.md) |
| 当前版本说明 | [v8.20.2 正式发布说明](https://gitee.com/dbaer/agentsql/releases/tag/v8.20.2)、[三种部署交付验证](v5.20.0-delivery-baseline.md)、[路线图](../ROADMAP.md) |

英文版按同一份中文源文档逐节对照，保留可执行示例与历史证据，不用摘要替代全文。当前版本的运维入口为 `OPERATIONS.md`。

## 历史记录

文件名含版本号的发布说明、验收、设计和性能记录适用于对应版本。安装和运维请参照上方的当前指南。较早报告中的本地路径、版本和未完成状态是当时记录。
