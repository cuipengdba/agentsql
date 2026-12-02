# AgentSQL 文档

当前发布版本：**v4.26.0**。以[正式发布说明](https://github.com/cuipengdba/agentsql/releases/tag/v4.26.0)和[三种使用方式](PRODUCT_MODES.md)为当前产品范围入口；部分详细手册保留原有版本化段落，不能据此扩大 v4.26.0 的已验范围。历史报告保留原始时间与结论。

**语言 / Language:** [简体中文](README.md) | [English](en/README.md)

| 场景 | 当前文档 |
| --- | --- |
| 独立问数、独立 MCP 网关、联合使用 | [三种使用方式](PRODUCT_MODES.md) |
| 安装并完成第一条受控查询 | [快速上手](GETTING_STARTED.md) |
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
| 当前版本说明 | [v4.26.0 正式发布说明](https://github.com/cuipengdba/agentsql/releases/tag/v4.26.0)、[设计与边界](v4.26.0-design.md)、[逐项验收与固定评分](v4.26.0-acceptance.md) |

英文版按同一份中文源文档逐节对照，保留可执行示例与历史证据，不用摘要替代全文。当前版本的运维入口为 `OPERATIONS.md`。

## 历史记录

文件名含 `v0.*`、`v1.*`、`v2.*`、`v3.*`、`v4.*` 的发布说明、验收、设计和性能记录适用于对应版本。它们用于追溯，不是当前安装或运维入口。较早报告中的本地路径、版本和未完成状态是当时记录；当前状态以正式 Release 与现行指南为准。
