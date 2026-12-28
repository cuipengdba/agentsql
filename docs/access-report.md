# v8.20.0 问数、MCP 与 BI 跨入口验收报告

同一个测试岗位可以用问数和 MCP 查订单，却没有某张 BI 看板的权限。管理员可以提前写清三种入口各自应看到的范围，再检查是否按计划放行、拒绝，以及撤权后能否重开旧结果。

`agentsqlctl doctor access-report` 离线比对两个本地 JSON 文件。命令不会登录、查询数据库、修改授权或核实审计号。要做一次完整验收，请先确定计划，再独立执行测试、采集结果，并通过相应入口的审计记录核验。仅使用合成账号与合成订单，不保存业务行、SQL、员工身份、连接信息或会话凭据。

## 准备计划和实测文件

MySQL 与 PostgreSQL 分开跑。两个输入文件的顶层各有 `database` 和 `records` 两个字段。`database` 必须一致，取 `mysql` 或 `postgres`。`records` 为非空记录数组，最多 1,300 条。单个普通文件最大 1 MiB。使用 UTF-8 JSON，不加额外字段、重复键或 `null`。

| 字段 | 填写要求 |
| --- | --- |
| `case` | 从 1 连续编号，最多 100 个用例。相同编号在三个入口代表同一合成身份。 |
| `channel` | `qa` 为问数，`mcp` 为 MCP，`bi` 为 BI。 |
| `phase` | 使用下表给出的阶段名。每组编号、入口和阶段只能出现一次。 |
| `outcome` | 计划填 `allow` 或 `deny`。实测可另填 `error` 表示无法确认。 |
| `scope` | 仅 `allow` 必填，取 64 位小写十六进制 SHA-256 范围摘要。其余结果省略。 |
| `at` | 仅实测必填，使用含时区的 RFC 3339 时间。报告转换为 UTC。 |
| `audit_id` | 实测放行时必须填写正整数审计号。其他实测结果没有审计号时省略。计划不带时间或审计号。 |

| 阶段 | 需要采集的记录 |
| --- | --- |
| `query` | 每个入口各做一次初始查询。 |
| `restricted` | 每个入口各检查一次超出授权的访问，计划必须拒绝。 |
| `reopen` | 仅对初始计划放行的问数和 BI 重开历史，计划必须与初始范围一致。 |
| `revoked` | 每个入口撤权后再次查询，计划必须拒绝。 |
| `revoked_reopen` | 仅对需要 `reopen` 的入口，在撤权后再打开历史，计划必须拒绝。 |

按计划确定阶段，即使实测结果不符，也不要删减。MCP 不填两个重开阶段。每个用例有 9 至 13 条记录。实测时间按同一用例和入口核对，重开不能早于初始查询，两个撤权后阶段不能早于撤权前的检查。两个文件中的记录顺序可以不同。

计算范围时把最多 10,000 个互不重复的正整数合成订单号按数值升序排列。先写固定前缀 `agentsql:fixture-orders:v1` 和一个换行，再逐行写十进制编号，每行末尾包含 LF，最后计算 SHA-256。空结果只计算带 LF 的前缀，仍属于放行。以下示例在内存中生成合成订单 101 和 103 的摘要，输入文件只记录摘要。

## 试运行

下面的 Linux 示例需要 Python 3 和已加入 PATH 的 `agentsqlctl`。脚本在新的临时目录内生成一份演示计划和一份模拟结果，开头会打印该目录。它只演示文件格式，不能用作实测证据。实际验收时应独立收集 observations 文件，不能从计划复制结果。

```sh
(
  set -eu
  umask 077
  cd "$(mktemp -d)"
  pwd
  python3 - <<'PY'
import hashlib, json
scope = hashlib.sha256(b"agentsql:fixture-orders:v1\n101\n103\n").hexdigest()
plan, observed = [], []
for channel in ("qa", "mcp", "bi"):
    phases = ["query", "restricted", "revoked"]
    if channel == "qa":
        phases = ["query", "restricted", "reopen", "revoked", "revoked_reopen"]
    for tick, phase in enumerate(phases):
        allow = channel != "bi" and phase in ("query", "reopen")
        row = dict(case=1, channel=channel, phase=phase,
                   outcome="allow" if allow else "deny")
        if allow:
            row["scope"] = scope
        plan.append(row)
        event = dict(row, at=f"2026-12-01T08:00:0{tick}Z")
        if allow:
            event["audit_id"] = 100 + len(plan)
        observed.append(event)
for name, records in [("plan", plan), ("observed", observed)]:
    with open(name + ".json", "x", encoding="utf-8") as output:
        json.dump({"database": "mysql", "records": records}, output)
PY
  agentsqlctl doctor access-report --plan ./plan.json --observations ./observed.json > report.json
  cat report.json
)
```

示例中问数和 MCP 放行，BI 按计划拒绝。应得到 1 个用例、11 条检查、`expected_differences=1`、`anomalies=0` 和 `passed=true`。这个差异计数按用例统计，只要三入口初始查询的预期结果或范围不同，就计一次。

## 处理结果

完整匹配时退出码为 0。有效记录偏离计划时退出非零，标准输出仍有 JSON 报告。检查 `checks` 中的每条 `status`。

| 状态 | 含义 |
| --- | --- |
| `match` | 符合计划。 |
| `unexpected_access` | 计划拒绝，实测放行。立即复核实际授权及撤权状态。 |
| `unexpected_denial` | 计划放行，实测拒绝。 |
| `scope_mismatch` | 均放行，但订单范围摘要不同。 |
| `unverified` | 实测出错，不能计为拒绝成功。 |

文件无效、记录缺失或时间冲突时，命令退出非零且没有报告。流水线应区分输入失败和报告中的异常，保留本次运行的独立输出，并结合审计复查。摘要只用于比较合成测试集合，不能替代真实访问控制或正式审计。

[English](en/access-report.md) · [配置企业问数登录](chatbi-web-sso.md)
