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

export function createCASHeaders(config, key, agentKey, resolveCurrentEmployee) {
  const { issuer, audience, client_id, kid, tenant_id, agent_id, datasource_id } = config;
  if (typeof resolveCurrentEmployee !== 'function' ||
      !valid(issuer, /^https:\/\/[^\s?#@]+$/) || !valid(audience, /^[A-Za-z0-9_.:/@-]{1,256}$/) ||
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
    if ((exchange || end !== undefined) && (!Number.isSafeInteger(end) || end <= iat)) {
      throw new Error('Active session expiry required');
    }
    const payload = part({ iss: issuer, aud: exchange ?? audience, client_id, sub, employee_id, groups: [...groups],
      ...(exchange && { jti: randomBytes(16).toString('hex') }),
      tenant_id, agent_id, datasource_id, iat, nbf: iat, exp: Math.min(iat + 60, end ?? Infinity) });
    const message = header + '.' + payload;
    const signature = sign('RSA-SHA256', Buffer.from(message), key).toString('base64url');
    return {
      'Authorization': 'Bearer ' + agentKey,
      [exchange ? 'X-AgentSQL-Exchange-Assertion' : 'X-AgentSQL-CAS-Assertion']: 'Bearer ' + message + '.' + signature,
    };
  };
}
