// Server-side adapter for applications that already authenticate through CAS.
// Never expose this function as a user-supplied claims signing endpoint.
// Resolve the employee and groups from the current trusted server session
// and business directory on every call. Keep both returned headers private.
import { sign } from 'node:crypto';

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
  const header = part({ alg: 'RS256', typ: 'JWT', kid });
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
    const payload = part({ iss: issuer, aud: audience, client_id, sub, employee_id, groups: [...groups],
      tenant_id, agent_id, datasource_id, iat, nbf: iat, exp: iat + 60 });
    const message = header + '.' + payload;
    const signature = sign('RSA-SHA256', Buffer.from(message), key).toString('base64url');
    return {
      'Authorization': 'Bearer ' + agentKey,
      'X-AgentSQL-CAS-Assertion': 'Bearer ' + message + '.' + signature,
    };
  };
}
