# AgentSQL

**Language:** [Simplified Chinese](README.md) | [English](README.en.md)

![Version v4.26.0](https://img.shields.io/badge/Version-v4.26.0-blue)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go)](go.mod)
[![License: Apache-2.0](https://img.shields.io/badge/License-Apache--2.0-blue)](LICENSE)

**AgentSQL is a self-hosted AI data Q&A agent and a standalone MCP Server database security gateway.** Teams ask questions in AgentSQL’s own interface. External AI clients can query through MCP. Both entry points apply the current grants, execute SQL under policy, mask protected fields, and record query decisions. SQLBot is an optional integration for verified paths.

[Website](https://agentsql.cn/en/) · [Try the Demo](https://agentsql.cn/en/demo/) · [Download v4.26.0](https://github.com/cuipengdba/agentsql/releases/tag/v4.26.0) · [Documentation](docs/en/README.md)

![AgentSQL product illustration showing independent AI Q&A and the MCP security gateway](website/public/assets/promo/agentsql-overview-zh.jpg)

## Choose a usage mode

| Mode | What you do | Start here |
| --- | --- | --- |
| **Native Q&A** | Sign in to AgentSQL's own UI, choose a bound datasource, and review generated SQL, results, and audit | [Q&A operation and setup](docs/en/PRODUCT_MODES.md#mode-one-agentsql-native-qa-only) |
| **Independent MCP gateway** | Give an external AI agent an Agent API Key and let MCP tools query within its grants | [MCP Server operation](docs/en/PRODUCT_MODES.md#mode-two-agentsql-mcp-server-security-gateway-only) |
| **Both together** | Employees use AgentSQL Q&A and external agents use MCP; grant each path separately and share the security audit | [Combined use](docs/en/PRODUCT_MODES.md#mode-three-native-qa-and-mcp-server-together) |

| Independent AI Q&A · illustration | Standalone MCP gateway · illustration |
| --- | --- |
| ![Illustration of a question becoming a result and chart](website/public/assets/promo/agentsql-native-qa-zh.jpg) | ![Illustration of a gateway authorizing or stopping a database query](website/public/assets/promo/agentsql-mcp-gateway-zh.jpg) |

[See the actual Chinese product screens](https://agentsql.cn/en/#qa-gallery)

## What v4.26.0 verifies

| Capability | Verified scope |
| --- | --- |
| **Independent AI Q&A** | AgentSQL’s own Web UI and model orchestration. PostgreSQL filtering, grouping, registered two-table joins, and cold, warm, and restarted selection from 128 authorized tables. |
| **Files, charts, and downloads** | Managed CSV/XLSX, preserved identifiers and high-precision values, per-measure chart units, and history and exports that recheck current grants. [File and result guide](docs/en/v4.26.0-query-guide.md) |
| **Standalone MCP gateway** | Current identity and grants, controlled SQL, masking, and durable audit. Streamable HTTP queries, rejection, Key rotation, and recovery verified using the original SDK. [MCP guide](docs/en/INTEGRATIONS.md) |
| **Models and datasources** | Qwen3-4B and DeepSeek Flash inference and recovery. Verified PostgreSQL paths and MySQL 8.4.13 InnoDB single-table queries, column enrollment, and credential rotation. |
| **Optional SQLBot integration** | SQLBot Community v1.10.4 original client and SDK paths, Basic and Type 4 embeds, and enrolled Type 1 HTTPS catalogs scoped to their workspaces. [Integration guide](docs/en/SQLBOT.md) |
| **Deployment** | Signed Linux amd64/arm64 packages and multi-architecture images. Offline systemd installation, upgrade, and rollback verified on amd64 and QEMU ARM64. |

The fixed SQLBot Community v1.10.4 Q&A matrix passed **25/25 core scenarios** and scored **100/100** including model management, retrieval, and data/result checks. Tests used authorized identities and synthetic datasets. The user's production system has yet to be validated. The public Demo uses a simulated model and synthetic data. [Matrix](docs/en/v4.26.0-matrix.md) · [Acceptance and limits](docs/en/v4.26.0-acceptance.md)

## Quick start

Linux `amd64` / `arm64` native packages require glibc ≥ 2.28 and systemd as PID 1. Verify the official package signature and hashes against the [release notes](https://github.com/cuipengdba/agentsql/releases/tag/v4.26.0) first. This command installs the gateway; native Q&A also requires the Q&A component, a local text model, and personal datasource bindings as described in [three usage modes](docs/en/PRODUCT_MODES.md).

```bash
curl -fsSLo install.sh https://github.com/cuipengdba/agentsql/releases/download/v4.26.0/install.sh
# Verify install.sh against the signed release manifest before running it.
sudo sh ./install.sh install --version v4.26.0
```

Docker uses the official multi-architecture image. The quickstart script binds only to loopback and creates a persistent volume:

```bash
curl -fsSL https://raw.githubusercontent.com/cuipengdba/agentsql/v4.26.0/scripts/quickstart.sh -o quickstart.sh && sh quickstart.sh --version v4.26.0
```

The gateway console defaults to `http://127.0.0.1:7780`; after the Q&A component is installed, its native UI defaults to `http://127.0.0.1:8000`. The installer generates a persistent administrator password. Non-interactive logs do not display it; root can inspect `/etc/agentsql/agentsql.env`. For remote access, use an SSH tunnel or controlled HTTPS reverse proxy rather than exposing the management port. See the [deployment guide](docs/en/DEPLOY.md) for offline installation, keys, backups, and upgrades.

## Find the right guide

| Task | Document |
| --- | --- |
| Three product modes and acceptance steps | [Three usage modes](docs/en/PRODUCT_MODES.md) |
| Native Q&A model and personal binding | [Native Q&A configuration](docs/en/CHATBI.md) |
| MCP clients, protocols, and tools | [MCP integration guide](docs/en/INTEGRATIONS.md) |
| Console grants, rules, masking, and audit | [User guide](docs/en/USER_GUIDE.md) · [Security boundaries](SECURITY.en.md) |
| Fixed-version SQLBot adapter | [SQLBot integration](docs/en/SQLBOT.md) · [Type 1 advanced assistant deployment](docs/en/v4.6.0-design.md#production-deployment-boundary) |
| Database capability tiers and evidence | [Website compatibility matrix](https://agentsql.cn/en/#compatibility) · [Database research and acceptance](docs/en/ecosystem-db-compat-research.md) |
| Offline install, upgrade, backup, and recovery | [Deployment guide](docs/en/DEPLOY.md) · [Operations guide](docs/en/OPERATIONS.md) |

“Registered,” “connection level,” “specified-version controlled read,” and “specified-scenario complete protection” are different database capability tiers. The website matrix retains per-database versions, topologies, and acceptance boundaries. A successful connection does not establish safe Q&A or vendor certification.

## Community and project

[Historical Releases](https://github.com/cuipengdba/agentsql/releases) · [CHANGELOG](CHANGELOG.en.md) · [Roadmap](ROADMAP.en.md) · [Issues](https://github.com/cuipengdba/agentsql/issues) · [Discussions](https://github.com/cuipengdba/agentsql/discussions) · [Contributing](CONTRIBUTING.en.md)

Current source is released under [Apache-2.0](LICENSE) with a [NOTICE](NOTICE). The license does not grant rights to the AgentSQL name or logo. Report unfixed vulnerabilities privately through [SECURITY.en.md](SECURITY.en.md); do not put real credentials or connection strings in public issues.
