# Verify MCP user delegation with a public key

[Chinese](../mcp-delegation-jwt.md) · [Row filtering](mcp-row-access.md) · [CAS access](mcp-cas-bridge.md)

v8.10.7 lets a backend verify a short-lived delegation with a public key. The gateway holds the signing key. Keep user credentials and stateful MCP sessions separate even when people share an Agent.

Legacy delegation remains the default, up to 30 minutes. Opt-in JWTs last at most five minutes. Both expire with the parent login. An application using CAS alone can still sign its own 90-second assertion for the gateway. Never combine these user credentials.

Trusted login → gateway delegation → Agent Key and user token → live permissions → SQL filters → audit.

## 1. Configure the gateway

Back up the configuration. Set up least-privilege MySQL or PostgreSQL row access and check that all affected HTTP MCP clients support two headers. Merge these fields into the existing gateway configuration.

```yaml
server:
  console_enabled: true
mcp:
  delegation:
    require_human_token: true
    jwt:
      enabled: true
      issuer: https://gateway.example.org
      audience: https://gateway.example.org/mcp
      kid: gateway-01
      private_key_file: /run/secrets/agentsql-delegation.pem
```

- Use a dedicated RSA key, 2048–4096 bits, exponent 65537. Mount an unencrypted PKCS#8 PEM privately for the service user with mode 0400 or 0600. Keep it separate from CAS application keys, TLS, release credentials and the Agent Key. Never put private material in YAML or source control.
- Pin an HTTPS issuer and one HTTPS resource per deployment. Both ordinary MCP endpoints serve that resource. Replicas need matching keys, gateway secrets and shared sessions. Require HTTPS at ingress, forward both credentials and suppress their logging.
- Restart and check the public-only set at `GET /api/v1/auth/delegation-jwks`. Disabled gateways do not serve the set. Invalid enabled configurations prevent startup. Test on your own gateway. The public demo is static.

## 2. Issue and use

With query permission, sign in to the console and open task grants → MCP user identity delegation. Select an Agent and JWT, check the destination and issue. Or use your own console login with this endpoint.

```http
POST /api/v1/auth/delegation-token
Authorization: Bearer <person-console-token>
Content-Type: application/json

{"agent_id":"agent-1","format":"jwt","audience":"https://gateway.example.org/mcp"}
```

Keep `data.token` only in short-lived backend memory. Use `data.token_id` for correlation. Sending only the Agent ID requests the original format. On each request to `/mcp` or `/mcp/2026-07-28` send both headers.

```http
Authorization: Bearer <agent-key>
X-AgentSQL-User-Authorization: Bearer <delegation-jwt>
```

## 3. Verify, rotate and revoke

1. Pin the public key or the JWKS URL for the trusted issuer. Use a standard verifier and require one matching `kid`, RS256 and `typ=agentsql-delegation+jwt`. Ignore token-supplied URLs. Cache public keys for at most 60 seconds and stop on an unknown key or failed refresh after expiry.
2. Verify issuer, one audience, tenant (`tid`), subject (`sub`), `agent_id`, `jti`, and `iat = nbf ≤ now < exp ≤ iat + 300`. Treat claims as readable, the token as sensitive and `binding` as opaque. Never use this as a console login or OAuth access token.
3. Prepublish the next public key in `jwt.verification_keys`, a map from a new unique ID to a full PUBLIC KEY PEM string. Restart all replicas and wait for caches. Switch the active ID and private file, retaining the old public key under its old ID. Remove after old tokens expire. At most four additional keys are allowed. On compromise retire immediately, restart all replicas and confirm rejection.
4. Revoke in the issuing session via task grants or `POST /api/v1/auth/delegation-token/revoke` with `{"token":"<delegation-jwt>"}`. Parent logout and loss of query permission also block subsequent use. Reinitialize on user change. Local signature checks cannot detect live revocations. The gateway still checks access online.
5. Check two sales users and one manager against the same orders query. Verify individual, regional and tenant isolation, then revoke one token and verify denial. For 401 check expiry, session and Agent. For 403 check audience and access. For 503 check the audit store.

[JWT best practices](https://www.rfc-editor.org/rfc/rfc8725.html) · [JWKS](https://www.rfc-editor.org/rfc/rfc7517.html#section-5)
