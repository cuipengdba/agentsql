# SQLBot Community v1.10.4 Q&A scoring

The baseline uses the official SQLBot Community v1.10.4 image and original clients. It covers independent Q&A, related model and data administration, MCP, and embedding. Each result applies to one exact signed AgentSQL release. A passing scenario earns its full weight. Failed and untested scenarios earn zero.

| Scope | Points | Scenarios |
| --- | ---: | --- |
| Core Q&A and integrations | 75 | Re-run each of the [original 25 scenarios](sqlbot-community-chatbi-score-v1103.md) on v1.10.4 for 3 points apiece. D4 requires live inference and failure recovery for a local model and at least one declared cloud provider. |
| Model management | 8 | OpenAI-compatible provider discovery and selection, 3 points. Workspace model scope, impact preview, and isolation during changes, 3 points. Zero, off, and clear behavior for optional model settings, 2 points. |
| Retrieval | 9 | Complete authorized metadata and ranking across data sources, 3 points. Follow-up completion and embedding input limits, 3 points. Resuming backfill after interruption or partial failure, 3 points. |
| Data and results | 8 | CSV leading zeros, timestamps, and filename extensions, 2 points. Long Excel names and exceptional values, 2 points. Consistent large integer and decimal precision across the page, history, and exports, 2 points. Units on multi-metric charts, 2 points. |

The release targets are 83 points for v4.24.0, 92 for v4.25.0, and at least 99 for v4.26.0. Every scenario is worth at least 2 points, so the 99-point threshold requires the full suite to pass. Failures involving isolation, credentials, revocation, or auditing block release. The public Demo labels its simulated model and synthetic data.

[SQLBot Community v1.10.4 release notes](https://github.com/dataease/SQLBot/releases/tag/v1.10.4) · [AgentSQL release process](RELEASE_ROUTINE.md)
