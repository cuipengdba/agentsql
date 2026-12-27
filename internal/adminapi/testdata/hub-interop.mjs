// Ephemeral synthetic accounts supplied by the isolated database test.
import { createPrivateKey } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { createHub } from '../../../examples/mcp/hub.mjs';

const input = JSON.parse(readFileSync(0, 'utf8'));
const key = createPrivateKey(Buffer.from(input.key, 'base64'));
const accounts = [['sampleAlice', 'E101', 'sales'], ['sampleBob', 'E102', 'sales'], ['sampleCarol', 'E103', 'east']];
const end = Math.floor(Date.now() / 1000) + 50;
const events = [];
const run = createHub({
  services: [{ name: 'orders', mode: 'exchange', enabled: true, scope: 'query', origin: input.origin,
    audience: 'https://gateway.example.org/mcp', gatewayIssuer: 'https://identity.example.org',
    issuer: input.issuer, client_id: input.client, kid: 'test', secretRef: 'appOrders',
    tenant_id: input.tenant, agent_id: input.agent_id, datasource_id: input.ds }],
  resolveSession(i) {
    const [sub, employee_id, group] = accounts[i];
    return { active: true, tenant_id: input.tenant, sub, employee_id, groups: [group], sessionExpiresAt: end };
  },
  resolveSecrets() { return { privateKey: key, agentKey: input.agent }; },
  isEnabled: () => true, audit: event => events.push(event),
});
// Two concurrent reads for the same employee must be distinguishable.
await Promise.all([0, 1, 2, 0].map(async i => {
  const data = await run('orders', i, input.sql);
  const ids = (data.Rows ?? data.rows).map(row => row[0]).sort();
  if (JSON.stringify(ids) !== JSON.stringify(input.expected[i])) throw new Error('Unexpected filtered rows');
}));
const valid = id => typeof id === 'string' && /^mct_[0-9a-f]{32}$/.test(id);
if (events.length !== 4 || events.some(e => e.outcome !== 'allow' || e.traceMismatch ||
    !valid(e.traceId) || !valid(e.callId)) ||
    new Set(events.flatMap(e => [e.traceId, e.callId])).size !== 8) {
  throw new Error('Missing or repeated gateway receipt');
}
console.log('HUB_TLS_CAS_JWKS_MCP=PASS ' + events.map(e => e.issueMs + '/' + e.queryMs).join(' ') + ' issue/query ms');
console.log(JSON.stringify(events.map(({ traceId, callId }) => [traceId, callId])));
