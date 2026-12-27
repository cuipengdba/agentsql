// Server-side adapter for applications that already authenticate through CAS.
// Never expose this function as a user-supplied claims signing endpoint.
// Resolve the employee and groups from the current trusted server session
// and business directory on every call. Keep both returned headers private.
import { randomBytes, sign } from 'node:crypto';

const id = /^[A-Za-z0-9_.:@-]{1,128}$/;
const employee = /^[A-Za-z0-9_-]{1,64}$/;
const valid = (value, pattern = id) =>
  typeof value === 'string' && pattern.test(value) && !/[\r\n]/.test(value);
const part = value => Buffer.from(JSON.stringify(value)).toString('base64url');
const alias = value => valid(value, /^[a-f0-9]{32}$/);
const epoch = value => Number.isSafeInteger(value) && value > 0;

function binding(config, key, agentKey) {
  const { issuer, audience, client_id, kid, tenant_id, agent_id, datasource_id } = config;
  if (!valid(issuer, /^https:\/\/[^\s?#@]+$/) || !valid(audience, /^[A-Za-z0-9_.:/@-]{1,256}$/) ||
      ![client_id, kid, tenant_id, agent_id, datasource_id].every(value => valid(value)) ||
      !valid(agentKey, /^[^\s,]{1,512}$/) ||
      key?.type !== 'private' || key.asymmetricKeyType !== 'rsa' ||
      key.asymmetricKeyDetails.modulusLength < 2048 || key.asymmetricKeyDetails.modulusLength > 4096 ||
      key.asymmetricKeyDetails.publicExponent !== 65537n) {
    throw new Error('Invalid bridge binding');
  }
  const exchange = config.exchange_audience;
  if (exchange !== undefined && (!valid(exchange, /^https:\/\/[A-Za-z0-9_.:/@-]{1,248}$/) ||
      new URL(exchange).username || new URL(exchange).password || exchange === audience)) {
    throw new Error('Invalid exchange audience');
  }
  const events = config.session_event_audience;
  if (events !== undefined && (!valid(events, /^https:\/\/[A-Za-z0-9_.:/-]{1,248}$/) ||
      new URL(events).href !== events || events === audience || events === exchange)) {
    throw new Error('Invalid session event audience');
  }
  return { issuer, audience, client_id, kid, tenant_id, agent_id, datasource_id, exchange, events };
}

function signedHeaders(key, agentKey, headerName, header, claims) {
  const message = header + '.' + part(claims);
  const signature = sign('RSA-SHA256', Buffer.from(message), key).toString('base64url');
  return { Authorization: 'Bearer ' + agentKey, [headerName]: 'Bearer ' + message + '.' + signature };
}

// Called by a trusted application outbox worker, never a browser or an MCP tool.
// The worker retains the stable event ID and facts, not the signed headers.
export function createCASEventHeaders(config, key, agentKey, resolveEvent) {
  const { issuer, events, client_id, kid, tenant_id, agent_id, datasource_id } = binding(config, key, agentKey);
  if (!events || typeof resolveEvent !== 'function') throw new Error('Session events not configured');
  const header = part({ alg: 'RS256', typ: 'agentsql-cas-session+jwt', kid });
  return async function headersForEvent(eventID) {
    if (!alias(eventID)) throw new Error('Invalid event reference');
    const e = await resolveEvent(eventID);
    const iat = Math.floor(Date.now() / 1000);
    if (!e || e.event_id !== eventID || e.tenant_id !== tenant_id || e.agent_id !== agent_id ||
        e.datasource_id !== datasource_id || e.client_id !== client_id || !valid(e.sub) ||
        !epoch(e.account_epoch) || !['login', 'logout', 'disable', 'enable'].includes(e.action)) {
      throw new Error('Invalid event binding');
    }
    const login = e.action === 'login';
    const session = login || e.action === 'logout';
    if ((session ? !alias(e.sid) : e.sid !== undefined) ||
        (login ? !epoch(e.session_until) || e.session_until <= iat || e.session_until > iat + 86400
          : e.session_until !== undefined)) throw new Error('Invalid event session');
    return signedHeaders(key, agentKey, 'X-AgentSQL-Session-Event', header, {
      iss: issuer, aud: events, client_id, sub: e.sub, tenant_id, agent_id, datasource_id,
      iat, nbf: iat, exp: iat + 60, event_id: eventID, action: e.action, account_epoch: e.account_epoch,
      ...(session && { sid: e.sid }), ...(login && { session_until: e.session_until }),
    });
  };
}

export function createCASHeaders(config, key, agentKey, resolveCurrentEmployee) {
  const { issuer, audience, client_id, kid, tenant_id, agent_id, datasource_id, exchange, events } =
    binding(config, key, agentKey);
  if (typeof resolveCurrentEmployee !== 'function') throw new Error('Invalid bridge binding');
  const header = part({ alg: 'RS256', typ: exchange ? 'agentsql-cas-exchange+jwt' : 'JWT', kid });
  return async function headersForSession(serverSession) {
    const account = await resolveCurrentEmployee(serverSession);
    if (!account || account.active !== true) throw new Error('No active session');
    const { sub, employee_id, groups } = account;
    if (!valid(sub) || !valid(employee_id, employee) || !Array.isArray(groups) ||
        groups.length < 1 || groups.length > 32 || new Set(groups).size !== groups.length ||
        !groups.every(value => valid(value))) {
      throw new Error('Missing or ambiguous application identity');
    }
    const iat = Math.floor(Date.now() / 1000);
    const end = account.sessionExpiresAt;
    if ((exchange || events || end !== undefined) && (!Number.isSafeInteger(end) || end <= iat)) {
      throw new Error('Active session expiry required');
    }
    if (events && (!alias(account.sid) || !epoch(account.account_epoch))) throw new Error('Missing session identity');
    return signedHeaders(key, agentKey, exchange ? 'X-AgentSQL-Exchange-Assertion' : 'X-AgentSQL-CAS-Assertion',
      header, { iss: issuer, aud: exchange ?? audience, client_id, sub, employee_id, groups: [...groups],
      ...(events && { sid: account.sid, account_epoch: account.account_epoch }),
      ...(exchange && { jti: randomBytes(16).toString('hex') }),
      tenant_id, agent_id, datasource_id, iat, nbf: iat, exp: Math.min(iat + 60, end ?? Infinity) });
  };
}
