// Server-side HTTP MCP integration. The application owns service configuration,
// session validation, directory access and the secret store. No shared token cache.
import { createHash, createPublicKey, verify } from 'node:crypto';
import { createCASHeaders } from './cas-bridge.mjs';

const version = '2026-07-28';
const assertion = 'X-AgentSQL-CAS-Assertion';
const human = 'X-AgentSQL-User-Authorization';
const now = () => Math.floor(Date.now() / 1000);
const id = x => typeof x === 'string' && /^[A-Za-z0-9_.:@-]{1,128}$/.test(x);
const bearer = x => typeof x === 'string' && /^[A-Za-z0-9._~+\/=-]{1,16384}$/.test(x);
const fail = code => { throw new HubError(code); };
class HubError extends Error {}
const https = x => {
  try {
    const u = new URL(x);
    return u.protocol === 'https:' && !u.username && !u.password && !u.search &&
      !u.hash && !/[?#]/.test(x) && (u.href === x || u.origin === x);
  } catch { return false; }
};

function profile(binding) {
  const b = Object.freeze({ ...binding });
  if (!['exchange', 'direct', 'delegation'].includes(b.mode) || !id(b.name) ||
      ![b.tenant_id, b.agent_id, b.datasource_id, b.secretRef].every(id) ||
      !https(b.origin + '/') || new URL(b.origin).origin !== b.origin ||
      b.scope !== 'query' || typeof b.enabled !== 'boolean' ||
      (b.mode !== 'direct' && (!https(b.gatewayIssuer) || !https(b.audience))) ||
      (b.mode !== 'delegation' && (!https(b.issuer) || !id(b.client_id) || !id(b.kid)))) fail('binding');
  return b;
}

async function request(b, path, headers, body, kind) {
  const url = b.origin + path;
  const res = await fetch(url, {
    method: kind === 'keys' ? 'GET' : 'POST', headers, body, credentials: 'omit',
    cache: 'no-store', redirect: 'error', signal: AbortSignal.timeout(15000),
  });
  if (res.url !== url || res.redirected || res.status !== 200 ||
      !/^application\/json\b/i.test(res.headers.get('content-type') ?? '')) {
    await res.body?.cancel();
    fail(res.status === 401 ? 'identity' : res.status === 403 ? 'forbidden' : kind);
  }
  let size = 0;
  const chunks = [];
  for await (const chunk of res.body) {
    size += chunk.length;
    if (size > (kind === 'query' ? 4194304 : 65536)) fail(kind);
    chunks.push(chunk);
  }
  return JSON.parse(Buffer.concat(chunks).toString('utf8'));
}

function decode(part) {
  const data = Buffer.from(part, 'base64url');
  if (data.toString('base64url') !== part) fail('signature');
  return JSON.parse(data.toString('utf8'));
}

async function verifyGateway(b, token, account) {
  if (!bearer(token) || token.split('.').length !== 3) fail('signature');
  const [header, payload, sig] = token.split('.');
  const h = decode(header);
  const cas = b.mode === 'exchange';
  if (!id(h.kid) || h.alg !== 'RS256' || Object.keys(h).length !== 3 ||
      h.typ !== (cas ? 'agentsql-cas-delegation+jwt' : 'agentsql-delegation+jwt')) fail('signature');
  const jwks = await request(b, '/api/v1/auth/delegation-jwks', {}, undefined, 'keys');
  const keys = jwks.keys.filter(key => key.kid === h.kid);
  if (keys.length !== 1 || keys[0].alg !== 'RS256' || keys[0].use !== 'sig' ||
      keys[0].kty !== 'RSA' || keys[0].e !== 'AQAB' || keys[0].d) fail('keys');
  const key = createPublicKey({ key: keys[0], format: 'jwk' });
  const bits = key.asymmetricKeyDetails.modulusLength;
  if (bits < 2048 || bits > 4096 ||
      !verify('RSA-SHA256', Buffer.from(header + '.' + payload), key, Buffer.from(sig, 'base64url'))) fail('signature');
  const p = decode(payload);
  const sub = cas ? 'cas_' + createHash('sha256').update(
    ['agentsql/cas-bridge/v1', b.tenant_id, b.issuer, b.client_id, account.sub].join('\0')).digest('hex') : account.sub;
  if (p.iss !== b.gatewayIssuer || p.aud !== b.audience) fail('audience');
  if (p.sub !== sub || p.tid !== b.tenant_id || p.agent_id !== b.agent_id ||
      !/^[0-9a-f]{32}$/.test(p.jti) || !p.binding) fail('identity');
  if (![p.iat, p.exp].every(Number.isSafeInteger) || p.iat !== p.nbf || p.iat > now() || p.exp <= now() ||
      p.exp - p.iat > (cas ? 60 : 300) || p.exp > account.sessionExpiresAt) fail('expiry');
  return p.exp;
}

// Each resolver receives a trusted server-side context and a fixed profile.
// Return the validated employee snapshot, never claims supplied by the model.
export function createHub({ services, resolveSession, resolveSecrets, isEnabled, audit }) {
  const profiles = new Map();
  const refs = new Set();
  for (const entry of services) {
    const b = profile(entry);
    if (profiles.has(b.name) || refs.has(b.secretRef)) fail('binding');
    profiles.set(b.name, b);
    refs.add(b.secretRef);
  }
  return async function query(name, session, sql) {
    const b = profiles.get(name);
    const started = performance.now();
    let stage = 'binding', outcome = 'error', issueMs, queryMs;
    try {
      if (!b?.enabled || typeof sql !== 'string' || !sql.trim() || sql.length > 65536) fail('binding');
      const current = async () => {
        if (await isEnabled(b.name) !== true) fail('disabled');
        const a = await resolveSession(session, b);
        if (a?.active !== true || a.tenant_id !== b.tenant_id || !id(a.sub) ||
            !Number.isSafeInteger(a.sessionExpiresAt) || a.sessionExpiresAt <= now()) fail('identity');
        return structuredClone(a);
      };
      const snapshot = a => JSON.stringify([a.sub, a.tenant_id, a.employee_id, a.groups, a.sessionExpiresAt, a.sessionVersion]);
      stage = 'directory';
      const a = await current();
      stage = 'credentials';
      const { agentKey, privateKey } = await resolveSecrets(b.secretRef);
      if (!bearer(agentKey)) fail(stage);
      let end = a.sessionExpiresAt;
      let headers = { Authorization: 'Bearer ' + agentKey };
      let token;
      stage = 'issue';
      if (b.mode === 'delegation') {
        if (!bearer(a.accessToken)) fail('identity');
        const res = await request(b, '/api/v1/auth/delegation-token', {
          Authorization: 'Bearer ' + a.accessToken, 'Content-Type': 'application/json',
        }, JSON.stringify({ agent_id: b.agent_id, audience: b.audience, format: 'jwt' }), stage);
        token = res.data?.token;
      } else {
        const cfg = { ...b, exchange_audience: b.mode === 'exchange' ? b.origin + '/api/v1/auth/cas-exchange' : undefined };
        const proof = await createCASHeaders(cfg, privateKey, agentKey, async () => a)(session);
        if (b.mode === 'direct') {
          headers = proof;
          end = decode(proof[assertion].split('.')[1]).exp;
        } else {
          token = (await request(b, '/api/v1/auth/cas-exchange', proof, undefined, stage)).token;
        }
      }
      if (b.mode !== 'direct') {
        stage = 'verify';
        end = await verifyGateway(b, token, a);
        headers[b.mode === 'exchange' ? assertion : human] = 'Bearer ' + token;
      }
      issueMs = Math.round(performance.now() - started);
      const recheck = async () => {
        stage = 'directory';
        if (snapshot(a) !== snapshot(await current())) fail('changed');
        if (now() >= end) fail('expiry');
      };
      await recheck();
      stage = 'query';
      const sent = performance.now();
      const reply = await request(b, '/mcp/' + version, {
        ...headers, 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream',
        'MCP-Protocol-Version': version, 'Mcp-Method': 'tools/call', 'Mcp-Name': 'query',
      }, JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: {
        name: 'query', arguments: { datasource_id: b.datasource_id, sql },
        _meta: { 'io.modelcontextprotocol/protocolVersion': version,
          'io.modelcontextprotocol/clientCapabilities': {},
          'io.modelcontextprotocol/clientInfo': { name: 'agentsql-hub', version: '1' } },
      } }), stage);
      queryMs = Math.round(performance.now() - sent);
      await recheck();
      const tool = reply.result?.structuredContent;
      if (reply.jsonrpc !== '2.0' || reply.id !== 1 || reply.error || reply.result?.isError ||
          tool?.decision !== 'allow' || !tool.data?.result) fail('denied');
      outcome = 'allow';
      return tool.data.result;
    } catch (err) {
      outcome = err instanceof HubError ? err.message : stage;
      throw new Error('AgentSQL Hub: ' + outcome);
    } finally {
      try {
        await audit({ service: b?.name, outcome, issueMs, queryMs, totalMs: Math.round(performance.now() - started) });
      } catch { fail('audit'); }
    }
  };
}
