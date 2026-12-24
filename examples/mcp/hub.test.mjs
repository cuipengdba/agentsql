import { test } from 'node:test';
import { strict as assert } from 'node:assert';
import { createHash, generateKeyPairSync, randomBytes, sign, verify } from 'node:crypto';
import { createHub } from './hub.mjs';

const pair = () => generateKeyPairSync('rsa', { modulusLength: 2048 });
const gateways = [pair(), pair()];
const app = pair();
const encode = v => Buffer.from(JSON.stringify(v)).toString('base64url');
const decode = s => JSON.parse(Buffer.from(s, 'base64url'));
const now = () => Math.floor(Date.now() / 1000);
const employee = (sub = 'alice', tenant_id = 'east') => ({
  sub, tenant_id, employee_id: sub + '101', groups: ['sales'], sessionExpiresAt: now() + 600,
  active: true, sessionVersion: 1,
});
const binding = (name, tenant_id = 'east', mode = 'exchange') => ({
  name, mode, tenant_id, enabled: true, secretRef: 'key-' + name,
  origin: 'https://' + name + '.example.org', scope: 'query',
  issuer: 'https://app.example.org', client_id: name, kid: 'app-1',
  agent_id: 'agent-' + name, datasource_id: 'db-' + name,
  gatewayIssuer: 'https://' + name + '.example.org', audience: 'https://' + name + '.example.org/mcp',
});

function fake(t, options = {}) {
  const services = [binding('sales'), binding('audit'), binding('north', 'west'),
    binding('direct', 'east', 'direct'), binding('console', 'east', 'delegation')];
  const calls = [], events = [], used = new Set(), subjects = new Map();
  const run = createHub({ services, resolveSession: options.session ?? (s => s),
    resolveSecrets: ref => ({ privateKey: app.privateKey, agentKey: ref }),
    isEnabled: options.enabled ?? (() => true), audit: e => events.push(e) });
  const decodeApp = value => {
    const [h, body, sig] = value.slice(7).split('.');
    assert.ok(verify('RSA-SHA256', Buffer.from(h + '.' + body), app.publicKey, Buffer.from(sig, 'base64url')));
    return { typ: decode(h).typ, ...decode(body) };
  };
  t.mock.method(globalThis, 'fetch', async (url, req) => {
    const { origin, pathname: path } = new URL(url);
    const b = services.find(b => b.origin === origin);
    assert.ok(b);
    assert.equal(req.redirect, 'error');
    assert.equal(req.credentials, 'omit');
    calls.push([b.name, path]);
    const h = req.headers;
    const generation = options.generation ?? 0;
    const gateway = gateways[generation];
    const kid = 'gateway-' + generation;
    const respond = (data, status = 200) => {
      const res = Response.json(data, { status });
      Object.defineProperty(res, 'url', { value: url });
      return res;
    };
    if (path === '/api/v1/auth/delegation-jwks') {
      assert.deepEqual(h, {});
      const key = { ...gateway.publicKey.export({ format: 'jwk' }), alg: 'RS256', kid, use: 'sig' };
      return respond({ keys: options.duplicate ? [key, key] : [key] });
    }
    const consoleMode = path === '/api/v1/auth/delegation-token';
    if (!consoleMode) assert.equal(h.Authorization, 'Bearer ' + b.secretRef);
    if (path === '/mcp/2026-07-28') {
      const rpc = JSON.parse(req.body);
      assert.deepEqual(rpc.params.arguments, { datasource_id: b.datasource_id, sql: 'SELECT code' });
      const token = h[b.mode === 'delegation' ? 'X-AgentSQL-User-Authorization' : 'X-AgentSQL-CAS-Assertion'];
      let sub;
      if (b.mode === 'direct') {
        const c = decodeApp(token);
        assert.equal(c.typ, 'JWT');
        assert.equal(c.aud, b.audience);
        sub = c.sub;
      } else {
        assert.equal(subjects.get(token)?.name, b.name);
        sub = subjects.get(token).sub;
      }
      if (options.interrupt) throw new Error('fake credential must never escape');
      const tool = { decision: options.deny ? 'deny' : 'allow', data: { result: [sub, b.name] } };
      return respond({ jsonrpc: '2.0', id: 1, result: { structuredContent: tool } });
    }
    let sub, user;
    if (consoleMode) {
      assert.equal(h.Authorization, 'Bearer example-session');
      assert.equal(JSON.parse(req.body).agent_id, b.agent_id);
      user = sub = 'alice';
    } else {
      assert.equal(path, '/api/v1/auth/cas-exchange');
      const c = decodeApp(h['X-AgentSQL-Exchange-Assertion']);
      assert.equal(c.typ, 'agentsql-cas-exchange+jwt');
      assert.equal(c.tenant_id, b.tenant_id);
      assert.equal(c.agent_id, b.agent_id);
      assert.equal(c.aud, url);
      assert.ok(!used.has(c.jti));
      used.add(c.jti);
      user = c.sub;
      sub = 'cas_' + createHash('sha256').update(['agentsql/cas-bridge/v1', b.tenant_id, b.issuer, b.client_id, user].join('\0')).digest('hex');
    }
    const header = { alg: 'RS256', typ: consoleMode ? 'agentsql-delegation+jwt' : 'agentsql-cas-delegation+jwt', kid };
    const iat = now();
    const claims = { iss: b.gatewayIssuer, aud: b.audience, tid: b.tenant_id, agent_id: b.agent_id,
      sub, jti: randomBytes(16).toString('hex'), binding: 'opaque', iat, nbf: iat, exp: iat + 30, ...options.claims };
    const unsigned = encode(header) + '.' + encode(claims);
    const token = unsigned + '.' + sign('RSA-SHA256', Buffer.from(unsigned), gateway.privateKey).toString('base64url');
    subjects.set('Bearer ' + token, { name: b.name, sub: user });
    return respond(consoleMode ? { data: { token } } : { token });
  });
  return { run: (service, user) => run(service, user, 'SELECT code'), calls, events };
}

test('interleaved employees, tenants, targets, rotation and both existing modes', async t => {
  const options = {};
  const { run, calls, events } = fake(t, options);
  const a = employee();
  assert.deepEqual(await Promise.all([run('sales', a), run('sales', employee('bob')),
    run('north', employee('alice', 'west')), run('audit', a)]),
  [['alice','sales'], ['bob','sales'], ['alice','north'], ['alice','audit']]);
  options.generation = 1;
  assert.deepEqual(await run('sales', a), ['alice', 'sales']);
  assert.deepEqual(await run('direct', a), ['alice', 'direct']);
  assert.deepEqual(await run('console', { ...a, accessToken: 'example-session' }), ['alice', 'console']);
  assert.equal(calls.filter(([, path]) => path.endsWith('jwks')).length, 6);
  assert.doesNotMatch(JSON.stringify(events), /alice|bob|SELECT|example-session|Bearer|key-/);
  await assert.rejects(run('north', a), /identity/);
  await assert.rejects(run('unknown', a), /binding/);
});

test('service disable, session change and directory outage prevent reads', async t => {
  let n = 0;
  const opt = { enabled: () => ++n !== 2, session: a => {
    if (a.outage) throw new Error('private-directory-data');
    return a.change ? { ...a, sessionVersion: n } : a;
  } };
  const { run, calls } = fake(t, opt);
  await assert.rejects(run('sales', employee()), /disabled/);
  await assert.rejects(run('sales', { ...employee(), outage: true }), /directory/);
  await assert.rejects(run('sales', { ...employee(), change: true }), /changed/);
  assert.equal(calls.filter(([, path]) => path.startsWith('/mcp/')).length, 0);
});

test('token substitution, expiration, conflicting keys, execution failure and denial never retry', async t => {
  const options = {};
  const { run, calls } = fake(t, options);
  for (const [claims, reason] of [[{ aud: 'other' }, /audience/], [{ tid: 'west' }, /identity/],
    [{ sub: 'other' }, /identity/], [{ exp: now() }, /expiry/]]) {
    options.claims = claims;
    await assert.rejects(run('sales', employee()), reason);
  }
  options.claims = {};
  options.duplicate = true;
  await assert.rejects(run('sales', employee()), /keys/);
  options.duplicate = false;
  options.interrupt = true;
  await assert.rejects(run('sales', employee()), /AgentSQL Hub: query$/);
  options.interrupt = false;
  options.deny = true;
  await assert.rejects(run('sales', employee()), /denied/);
  assert.equal(calls.filter(([, path]) => path.startsWith('/mcp/')).length, 2);
});

test('only configured HTTPS origins and independent secret references', () => {
  for (const origin of ['http://example.org', 'https://a.example.org/query', 'https://a.example.org?x']) {
    assert.throws(() => createHub({ services: [{ ...binding('a'), origin }] }), /binding/);
  }
  assert.throws(() => createHub({ services: [binding('a'), { ...binding('b'), secretRef: 'key-a' }] }), /binding/);
});
