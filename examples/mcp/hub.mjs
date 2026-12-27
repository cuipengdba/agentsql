// Server-side HTTP MCP integration. The application owns service configuration,
// session validation, directory access and the secret store. No shared token cache.
import { createHash, createPublicKey, verify } from 'node:crypto';
import { createCASHeaders, createCASEventHeaders } from './cas-bridge.mjs';

const version = '2026-07-28';
const assertion = 'X-AgentSQL-CAS-Assertion';
const human = 'X-AgentSQL-User-Authorization';
const now = () => Math.floor(Date.now() / 1000);
const id = x => typeof x === 'string' && /^[A-Za-z0-9_.:@-]{1,128}$/.test(x);
const bearer = x => typeof x === 'string' && /^[A-Za-z0-9._~+\/=-]{1,16384}$/.test(x);
const fail = code => { throw new HubError(code); };
class HubError extends Error {}
const https = x => {
  if (typeof x !== 'string' || x.length > 2048) return false;
  try {
    const u = new URL(x);
    return u.protocol === 'https:' && !u.username && !u.password && !u.search &&
      !u.hash && !/[?#]/.test(x) && (u.href === x || u.origin === x);
  } catch { return false; }
};

const exchangePath = '/api/v1/auth/cas-exchange';
const eventPath = '/api/v1/auth/cas-session-events';
const fields = new Set(['name', 'mode', 'enabled', 'scope', 'origin', 'gatewayIssuer', 'audience',
  'issuer', 'client_id', 'kid', 'tenant_id', 'agent_id', 'datasource_id', 'secretRef', 'sessionEvents']);
const casAudience = x => typeof x === 'string' && /^[A-Za-z0-9_.:/@-]{1,256}$/.test(x);

function profileIssue(b) {
  if (!id(b.name)) return 'name';
  if (!['exchange', 'direct', 'delegation'].includes(b.mode)) return 'mode';
  if (typeof b.enabled !== 'boolean') return 'enabled';
  if (b.scope !== 'query') return 'scope';
  if (![b.tenant_id, b.agent_id, b.datasource_id].every(id)) return 'binding';
  if (!id(b.secretRef)) return 'secret_ref';
  if (!https(b.origin) || new URL(b.origin).origin !== b.origin) return 'origin';
  if ((b.mode !== 'direct' || b.gatewayIssuer !== undefined) && !https(b.gatewayIssuer)) return 'gateway_issuer';
  if ((b.mode !== 'delegation' || b.issuer !== undefined) && (!https(b.issuer) || b.issuer.includes('@'))) return 'issuer';
  if ((b.mode !== 'delegation' || b.client_id !== undefined) && !id(b.client_id)) return 'client_id';
  if ((b.mode !== 'delegation' || b.kid !== undefined) && !id(b.kid)) return 'kid';
  // CAS direct also supports an opaque resource identifier such as a URN.
  // The other modes compare a gateway JWT audience to a fixed HTTPS resource.
  if (b.mode !== 'delegation' && !casAudience(b.audience)) return 'audience';
  if (b.mode === 'direct') {
    if (/^(?:\/|\.{1,2}\/)/.test(b.audience) ||
        (/^https?:|:\/\//i.test(b.audience) && !https(b.audience))) return 'audience';
  } else if (!https(b.audience)) return 'audience';
  if (b.mode === 'exchange' && (!casAudience(b.origin + exchangePath) ||
      b.audience === b.origin + exchangePath)) return 'exchange_audience';
  if (Object.hasOwn(b, 'sessionEvents') && (b.sessionEvents !== true || b.mode === 'delegation' ||
      !casAudience(b.origin + eventPath) || b.audience === b.origin + eventPath)) return 'session_events';
}

const bridgeConfig = b => ({ ...b,
  exchange_audience: b.mode === 'exchange' ? b.origin + exchangePath : undefined,
  session_event_audience: b.sessionEvents ? b.origin + eventPath : undefined,
});

// Compile the same immutable profiles for the CLI and the runtime. Do not
// invoke resolvers, read credentials or return profile contents to the CLI.
function compileServices(services) {
  const profiles = new Map();
  const issues = [];
  if (!Array.isArray(services) || !services.length || services.length > 128) {
    return { profiles, issues: [{ index: 0, code: 'list' }] };
  }
  const refs = new Set();
  for (let i = 0; i < services.length; i++) {
    const entry = services[i];
    const report = code => issues.push({ index: i + 1, code });
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) {
      report('entry');
      continue;
    }
    if (Reflect.ownKeys(entry).some(key => !fields.has(key) ||
        !Object.hasOwn(Object.getOwnPropertyDescriptor(entry, key), 'value'))) {
      report('field');
      continue;
    }
    const b = Object.freeze({ ...entry });
    const code = profileIssue(b);
    if (code) {
      report(code);
      continue;
    }
    if (profiles.has(b.name)) report('duplicate_name');
    if (refs.has(b.secretRef)) report('duplicate_secret_ref');
    profiles.set(b.name, b);
    refs.add(b.secretRef);
  }
  return { profiles, issues };
}

export function checkHubServices(services) {
  return compileServices(services).issues;
}

// Optional receipts keep mixed deployments compatible. Only gateway-generated
// opaque IDs may enter the application log. No client fields select a trace.
const validTrace = id => typeof id === 'string' && /^mct_[0-9a-f]{32}$/.test(id);
function captureReceipt(receipt, headers, kind) {
  const trace = headers.get('X-AgentSQL-Trace-ID');
  const call = headers.get('X-AgentSQL-Call-ID');
  if (trace === null && call === null) return;
  if (!validTrace(trace) || (kind === 'query' ? !validTrace(call) : call !== null) ||
      (receipt.traceId && receipt.traceId !== trace)) {
    receipt.traceMismatch = true;
    return;
  }
  receipt.traceId = trace;
  if (kind === 'query') receipt.callId = call;
}

async function request(b, path, headers, body, kind, receipt) {
  const url = b.origin + path;
  const res = await fetch(url, {
    method: kind === 'keys' ? 'GET' : 'POST', headers, body, credentials: 'omit',
    cache: 'no-store', redirect: 'error', signal: AbortSignal.timeout(15000),
  });
  if (receipt && res.url === url && !res.redirected) captureReceipt(receipt, res.headers, kind);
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
// Bind the outbox to an application service, not to the current employee
// session. The latter has usually ended before logout delivery starts.
export function createEventSender({ services, resolveEvent, resolveSecrets }) {
  const { profiles, issues } = compileServices(services);
  if (issues.length || typeof resolveEvent !== 'function' || typeof resolveSecrets !== 'function') fail('binding');
  return async function send(name, eventID) {
    const b = profiles.get(name);
    if (!b?.enabled || !b.sessionEvents) fail('binding');
    try {
      const { privateKey, agentKey } = await resolveSecrets(b.secretRef);
      if (!bearer(agentKey)) fail('credentials');
      const headers = await createCASEventHeaders(bridgeConfig(b), privateKey, agentKey,
        ref => resolveEvent(ref, b))(eventID);
      const ack = await request(b, eventPath, headers, undefined, 'session_event');
      if (!['applied', 'unchanged', 'stale'].includes(ack?.result) || typeof ack.duplicate !== 'boolean') fail('receipt');
      return { result: ack.result, duplicate: ack.duplicate };
    } catch {
      throw new Error('AgentSQL Hub: session event not confirmed');
    }
  };
}

export function createHub({ services, resolveSession, resolveSecrets, isEnabled, audit }) {
  const { profiles, issues } = compileServices(services);
  if (issues.length) fail('binding');
  return async function query(name, session, sql) {
    const b = profiles.get(name);
    const started = performance.now();
    let stage = 'binding', outcome = 'error', issueMs, queryMs, sent;
    const receipt = {};
    try {
      if (!b?.enabled || typeof sql !== 'string' || !sql.trim() || sql.length > 65536) fail('binding');
      const current = async () => {
        if (await isEnabled(b.name) !== true) fail('disabled');
        const a = await resolveSession(session, b);
        if (a?.active !== true || a.tenant_id !== b.tenant_id || !id(a.sub) ||
            !Number.isSafeInteger(a.sessionExpiresAt) || a.sessionExpiresAt <= now()) fail('identity');
        return structuredClone(a);
      };
      const snapshot = a => JSON.stringify([a.sub, a.tenant_id, a.employee_id, a.groups, a.sessionExpiresAt,
        a.sessionVersion, ...(b.sessionEvents ? [a.sid, a.account_epoch] : [])]);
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
        }, JSON.stringify({ agent_id: b.agent_id, audience: b.audience, format: 'jwt' }), stage, receipt);
        token = res.data?.token;
      } else {
        const proof = await createCASHeaders(bridgeConfig(b), privateKey, agentKey, async () => a)(session);
        if (b.mode === 'direct') {
          headers = proof;
          end = decode(proof[assertion].split('.')[1]).exp;
        } else {
          token = (await request(b, exchangePath, proof, undefined, stage, receipt)).token;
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
      sent = performance.now();
      const reply = await request(b, '/mcp/' + version, {
        ...headers, 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream',
        'MCP-Protocol-Version': version, 'Mcp-Method': 'tools/call', 'Mcp-Name': 'query',
      }, JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: {
        name: 'query', arguments: { datasource_id: b.datasource_id, sql },
        _meta: { 'io.modelcontextprotocol/protocolVersion': version,
          'io.modelcontextprotocol/clientCapabilities': {},
          'io.modelcontextprotocol/clientInfo': { name: 'agentsql-hub', version: '1' } },
      } }), stage, receipt);
      queryMs = Math.round(performance.now() - sent);
      await recheck();
      stage = 'query';
      const tool = reply.result?.structuredContent;
      if (reply.jsonrpc !== '2.0' || reply.id !== 1 || reply.error || reply.result?.isError ||
          tool?.decision !== 'allow' || !tool.data?.result) fail('denied');
      stage = 'complete';
      outcome = 'allow';
      return tool.data.result;
    } catch (err) {
      outcome = err instanceof HubError ? err.message : stage;
      throw new Error('AgentSQL Hub: ' + outcome);
    } finally {
      try {
        const totalMs = Math.round(performance.now() - started);
        if (stage === 'issue' || stage === 'verify') issueMs ??= totalMs;
        if (sent !== undefined) queryMs ??= Math.round(performance.now() - sent);
        await audit({ service: b?.name, outcome, stage, issueMs, queryMs, totalMs, ...receipt });
      } catch { fail('audit'); }
    }
  };
}
