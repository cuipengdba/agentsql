import { generateKeyPairSync, verify } from 'node:crypto';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createCASHeaders } from './cas-bridge.mjs';

const { publicKey, privateKey } = generateKeyPairSync('rsa', { modulusLength: 2048 });
const config = { issuer: 'https://portal.example.org', audience: 'urn:agentsql:orders',
  client_id: 'portal', kid: 'active', tenant_id: 'tenant_default', agent_id: 'reader', datasource_id: 'orders' };
test('only the server directory sets the user and groups', async () => {
  let active = true;
  const resolve = session => session.id === 'signed-in' &&
    { active, sub: 'u01', employee_id: 'E101', groups: ['sales'] };
  const headers = createCASHeaders(config, privateKey, 'example', resolve);
  const session = { id: 'signed-in', groups: ['manager'], employee_id: 'E999' };
  const result = await headers(session);
  const [h, p, sig] = result['X-AgentSQL-CAS-Assertion'].slice(7).split('.');
  assert.ok(verify('RSA-SHA256', Buffer.from(h + '.' + p), publicKey, Buffer.from(sig, 'base64url')));
  const claims = JSON.parse(Buffer.from(p, 'base64url'));
  assert.equal(claims.employee_id, 'E101');
  assert.deepEqual(claims.groups, ['sales']);
  assert.equal(claims.exp - claims.iat, 60);
  assert.equal(claims.agent_id, config.agent_id);
  active = false;
  await assert.rejects(headers(session));
  await assert.rejects(headers({ id: 'unknown' }));
});
test('refuse incomplete identity and wrong signing configuration', async () => {
  assert.throws(() => createCASHeaders(config, publicKey, 'example', () => {}));
  for (const bad of [{ groups: [] }, { groups: ['a', 'a'] }, { employee_id: 'E 101' }, { sub: '' }]) {
    const headers = createCASHeaders(config, privateKey, 'example',
      () => ({ active: true, sub: 'u', employee_id: 'E101', groups: ['a'], ...bad }));
    await assert.rejects(headers({}));
  }
});
