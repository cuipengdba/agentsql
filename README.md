# AgentSQL（智盾）

**语言 / Language:** [简体中文](README.md) | [English](README.en.md)

![Version v4.26.0](https://img.shields.io/badge/Version-v4.26.0-blue)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go)](go.mod)
[![License: Apache-2.0](https://img.shields.io/badge/License-Apache--2.0-blue)](LICENSE)

**AgentSQL（智盾）是可自托管的独立 AI 问数 Agent 与 MCP Server 数据库安全网关。** 团队可在 AgentSQL 自有页面直接提问，外部 AI 客户端可通过 MCP 访问数据库。两条入口共用当前授权、受控 SQL 执行、结果脱敏和持久审计。SQLBot 可经已验路径接入。

[官网](https://agentsql.cn/) · [体验 Demo](https://agentsql.cn/demo/) · [下载 v4.26.0](https://github.com/cuipengdba/agentsql/releases/tag/v4.26.0) · [文档索引](docs/README.md)

![AgentSQL 产品示意图，展示独立 AI 问数与 MCP 安全网关](website/public/assets/promo/agentsql-overview-zh.jpg)

## 选一种使用方式

| 方式 | 你来做什么 | 从哪里开始 |
| --- | --- | --- |
| **独立问数** | 登录 AgentSQL 自有页面，选择已绑定数据源，提问并核对生成的 SQL、结果和审计 | [问数操作与配置](docs/PRODUCT_MODES.md#方式一只用-agentsql-独立问数) |
| **独立 MCP 安全网关** | 给外部 AI Agent 配置 Agent API Key，让 MCP 工具在授权范围内查询 | [MCP Server 操作](docs/PRODUCT_MODES.md#方式二只用-agentsql-mcp-server-安全网关) |
| **两者一起** | 员工用 AgentSQL 页面问数，外部 Agent 通过 MCP 查询；分别授权，共用安全审计 | [联合使用](docs/PRODUCT_MODES.md#方式三独立问数与-mcp-server-一起使用) |

| 独立 AI 问数示意 | MCP 安全网关示意 |
| --- | --- |
| ![问数从自然语言问题到图表和结果](website/public/assets/promo/agentsql-native-qa-zh.jpg) | ![查询请求经网关授权或拦截](website/public/assets/promo/agentsql-mcp-gateway-zh.jpg) |

[查看真实中文产品界面](https://agentsql.cn/#qa-gallery)

## v4.26.0 已验证的能力

| 能力 | 验证范围 |
| --- | --- |
| **独立 AI 问数** | 自有 Web 页面与模型编排。实测 PostgreSQL 筛选、分组、已登记双表关联，以及 128 张授权表的冷态、热态和重启后选表。 |
| **文件、图表与导出** | 托管 CSV/XLSX、标识符和高精度数值保真、图表按指标显示单位，历史和导出复核当前权限。[文件与结果指南](docs/v4.26.0-query-guide.md) |
| **独立 MCP 安全网关** | 当前身份和授权、SQL 受控执行、脱敏与持久审计。原版 SDK 实测 Streamable HTTP 查询、越权拒绝、密钥轮换和恢复。[MCP 指南](docs/INTEGRATIONS.md) |
| **模型与数据源** | 实测 Qwen3-4B 与 DeepSeek Flash 推理与恢复、PostgreSQL 路径及 MySQL 8.4.13 InnoDB 单表问数、列授权登记与凭据轮换。 |
| **可选 SQLBot 接入** | 实测 SQLBot Community v1.10.4 原版页面和 SDK 路径、基本助手、Type 4 页面嵌入和按工作空间授权的 Type 1 私有 HTTPS 目录。[接入指南](docs/SQLBOT.md) |
| **部署与升级** | 签名 Linux amd64/arm64 安装包与多架构镜像。AMD64 和 QEMU ARM64 通过断网 systemd 新装、升级与回滚。 |

固定 SQLBot Community v1.10.4 问数矩阵通过 **25/25 个核心场景**，计入模型管理、检索和数据结果专项后得分 **100/100**。实测使用授权身份和合成数据，尚未在用户真实业务系统验证。公网 Demo 使用模拟模型与合成数据。[矩阵](docs/v4.26.0-matrix.md) · [验收和适用边界](docs/v4.26.0-acceptance.md)

## 快速开始

Linux `amd64` / `arm64` 原生包要求 glibc ≥ 2.28 和 PID 1 的 systemd。下载正式包后先按[发布说明](https://github.com/cuipengdba/agentsql/releases/tag/v4.26.0)核对签名和哈希。以下命令安装网关；自有问数需要按[三种使用方式](docs/PRODUCT_MODES.md)安装问数组件并配置本地文本模型与个人数据源绑定。

```bash
curl -fsSLo install.sh https://github.com/cuipengdba/agentsql/releases/download/v4.26.0/install.sh
# 先按已验签的清单核验 install.sh 的 SHA-256，再执行安装。
sudo sh ./install.sh install --version v4.26.0
```

Docker 使用多架构正式镜像；一键脚本仅绑定本机回环地址并创建持久卷：

```bash
curl -fsSL https://raw.githubusercontent.com/cuipengdba/agentsql/v4.26.0/scripts/quickstart.sh -o quickstart.sh && sh quickstart.sh --version v4.26.0
```

网关控制台默认 `http://127.0.0.1:7780`，安装了问数组件后自有页面默认 `http://127.0.0.1:8000`。安装器生成持久管理员密码；非交互日志不输出，可由 root 在 `/etc/agentsql/agentsql.env` 查看。远程访问应使用 SSH 本地转发或受控 HTTPS 反向代理，不直接暴露管理端口。离线安装、密钥、备份和升级步骤见[部署指南](docs/DEPLOY.md)。

## 按任务查文档

| 任务 | 文档 |
| --- | --- |
| 三种产品形态与验收步骤 | [三种使用方式](docs/PRODUCT_MODES.md) |
| 自有问数模型与个人绑定 | [原生问数配置](docs/CHATBI.md) |
| MCP 客户端、协议与工具 | [MCP 接入指南](docs/INTEGRATIONS.md) |
| 控制台权限、规则、脱敏与审计 | [使用手册](docs/USER_GUIDE.md) · [安全边界](SECURITY.md) |
| SQLBot 固定版本适配 | [SQLBot 接入](docs/SQLBOT.md) · [Type 1 高级助手部署](docs/v4.6.0-design.md#生产部署边界) |
| 数据库适配分级与证据 | [官网兼容矩阵](https://agentsql.cn/#compatibility) · [数据库研究与验收](docs/ecosystem-db-compat-research.md) |
| 离线安装、升级、备份与恢复 | [部署指南](docs/DEPLOY.md) · [运维手册](docs/OPERATIONS.md) |

数据库“已注册”“连接级”“指定版本受控只读”“指定场景完整防护”是不同等级。官网矩阵保留逐库版本、拓扑与验收边界；连接成功不等于可安全问数，也不等于厂商认证。

## 社区与项目

[历史 Release](https://github.com/cuipengdba/agentsql/releases) · [CHANGELOG](CHANGELOG.md) · [路线图](ROADMAP.md) · [Issues](https://github.com/cuipengdba/agentsql/issues) · [Discussions](https://github.com/cuipengdba/agentsql/discussions) · [贡献指南](CONTRIBUTING.md)

当前源码按 [Apache-2.0](LICENSE) 发布，并附 [NOTICE](NOTICE)；AgentSQL 名称和标识的商标权不由该许可证授予。未修复漏洞请按 [SECURITY.md](SECURITY.md) 私下报告，不在公开 Issue 中提交真实凭据或连接串。
