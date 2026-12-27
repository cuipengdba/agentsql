import { test } from 'node:test';
import { strict as assert } from 'node:assert';
import { createHash, generateKeyPairSync, randomBytes, sign, verify } from 'node:crypto';
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { checkHubServices, createHub, createEventSender } from './hub.mjs';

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
  if (options.sessionEvents) {
    for (const b of services.filter(b => b.mode !== 'delegation')) b.sessionEvents = true;
  }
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
      const res = Response.json(data, { status, headers: options.headers?.(path) });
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
        options.observe?.(c);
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
      options.observe?.(c);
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

test('gateway receipts correlate issue and query, preserve timing on failure and ignore malformed fields', async t => {
  const trace = 'mct_' + 'a'.repeat(32), call = 'mct_' + 'b'.repeat(32);
  const options = { headers(path) {
    if (path.endsWith('jwks')) return { 'X-AgentSQL-Trace-ID': 'private-jwks-value' };
    if (path.startsWith('/mcp/')) return { 'X-AgentSQL-Trace-ID': options.swap ?? trace, 'X-AgentSQL-Call-ID': call };
    return { 'X-AgentSQL-Trace-ID': trace };
  } };
  const { run, events } = fake(t, options);
  await run('sales', employee());
  await run('console', { ...employee(), accessToken: 'example-session' });
  await run('direct', employee());
  for (const event of events) {
    assert.equal(event.traceId, trace);
    assert.equal(event.callId, call);
    assert.equal(event.stage, 'complete');
  }
  options.deny = true;
  await assert.rejects(run('sales', employee()), /denied/);
  assert.equal(events.at(-1).callId, call);
  assert.equal(events.at(-1).stage, 'query');
  options.deny = false;
  for (const value of ['private-body', call, trace + ', ' + trace]) {
    options.swap = value;
    await run('sales', employee());
    assert.equal(events.at(-1).traceMismatch, true);
    assert.equal(events.at(-1).traceId, trace);
    assert.equal(events.at(-1).callId, undefined);
  }
  options.interrupt = true;
  await assert.rejects(run('sales', employee()), /query/);
  assert.equal(events.at(-1).traceId, trace);
  assert.equal(events.at(-1).callId, undefined);
  assert.ok(Number.isInteger(events.at(-1).queryMs));
  assert.doesNotMatch(JSON.stringify(events), /private|alice|SELECT|example-session|Bearer|key-/);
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

const checkScript = fileURLToPath(new URL('./check-hub.mjs', import.meta.url));
function cli(input, exitCode, expected, args = []) {
  const child = spawnSync(process.execPath, [checkScript, ...args], {
    input, encoding: 'utf8', env: {}, timeout: 10000, windowsHide: true,
  });
  assert.ifError(child.error);
  assert.equal(child.status, exitCode);
  assert.equal(child.stderr, '');
  assert.equal(child.stdout, JSON.stringify(expected) + '\n');
}

test('offline check and runtime accept the same three profiles without I/O or resolvers', t => {
  const raw = readFileSync(new URL('./hub.example.json', import.meta.url));
  const services = JSON.parse(raw);
  const unexpected = t.mock.method(globalThis, 'fetch', () => assert.fail('unexpected fetch'));
  const resolver = t.mock.fn(() => assert.fail('unexpected resolver'));
  for (const profiles of [services, [
    { ...binding('orders'), origin: 'https://127.0.0.1:8443', gatewayIssuer: 'https://id.example.org/issuer' },
    { ...binding('inventory', 'east', 'direct'), audience: 'urn:agentsql:orders' },
    { ...binding('reports', 'east', 'delegation'), enabled: false },
  ]]) {
    assert.deepEqual(checkHubServices(profiles), []);
    assert.equal(typeof createHub({ services: profiles, resolveSession: resolver,
      resolveSecrets: resolver, isEnabled: resolver, audit: resolver }), 'function');
  }
  assert.equal(unexpected.mock.callCount(), 0);
  assert.equal(resolver.mock.callCount(), 0);
  cli(raw, 0, [{ index: 0, code: 'ok' }]);
});

test('both paths reject unsafe and inconsistent bindings without echoing fields or values', () => {
  const b = binding('redacted');
  const rows = [
    ['entry', null], ['entry', []], ['entry', 'redacted'],
    ['field', { agentKey: 'private-agent-key' }], ['field', { privateKey: 'private-app-key' }],
    ['field', { exchange_audience: 'https://redacted.example.org/wrong' }],
    ['field', { headers: { Authorization: 'private-authorization' } }],
    ['field', { path: '/mcp' }], ['field', { ['__proto__']: 'private-value' }],
    ['name', { name: 'two words' }], ['enabled', { enabled: 'yes' }],
    ['mode', { mode: 'unknown' }], ['scope', { scope: 'write' }],
    ['binding', { agent_id: '../profile' }], ['binding', { tenant_id: {} }],
    ['binding', { datasource_id: null }], ['secret_ref', { secretRef: '/secret/file' }],
    ['gateway_issuer', { gatewayIssuer: null }], ['issuer', { issuer: 'http://portal.example.org' }],
    ['client_id', { client_id: '' }], ['kid', { kid: 1 }],
    ['audience', { mode: 'direct', audience: null }],
    ['audience', { mode: 'direct', audience: 'http://insecure.example.org' }],
    ['audience', { mode: 'direct', audience: '/mcp' }],
    ['audience', { mode: 'direct', audience: 'x'.repeat(257) }],
    ['audience', { audience: 'urn:agentsql:orders' }],
    ['audience', { mode: 'delegation', audience: 'https://user:private@example.org/mcp' }],
    ['exchange_audience', { audience: b.origin + '/api/v1/auth/cas-exchange' }],
    ['exchange_audience', { origin: 'https://[::1]:8443' }],
    ...['http://a.example.org', 'https://a.example.org/', 'https://a.example.org/base',
      'https://u:private@a.example.org', 'https://a.example.org?', 'https://a.example.org#',
      'https://a.example.org/../', 'https://a.example.org\n', 'https://a.example.org:443',
      { toString: 'private-error' }].map(origin => ['origin', { origin }]),
  ];
  const services = rows.map(([code, patch]) => code === 'entry' ? patch : { ...b, ...patch });
  const expected = rows.map(([code], i) => ({ index: i + 1, code }));
  assert.deepEqual(checkHubServices(services), expected);
  for (const service of services) assert.throws(() => createHub({ services: [service] }), /^Error: binding$/);
  cli(JSON.stringify(services), 1, expected);
  let touched = false;
  const secret = { ...b, get privateKey() { touched = true; } };
  assert.throws(() => createHub({ services: [secret] }), /binding/);
  assert.equal(touched, false);
});

test('duplicates are reported by one-based index, including disabled entries', () => {
  const services = [binding('sales'), { ...binding('stock'), name: 'sales', enabled: false },
    { ...binding('finance'), secretRef: 'key-sales' }, binding('sales')];
  const issues = [{ index: 2, code: 'duplicate_name' }, { index: 3, code: 'duplicate_secret_ref' },
    { index: 4, code: 'duplicate_name' }, { index: 4, code: 'duplicate_secret_ref' }];
  assert.deepEqual(checkHubServices(services), issues);
  assert.throws(() => createHub({ services }), /binding/);
  cli(JSON.stringify(services), 1, issues);
});

test('CLI limits bytes and item count, checks UTF-8, and reports only fixed file codes', () => {
  const services = Array.from({ length: 128 }, (_, n) => binding('service-' + n));
  const full = JSON.stringify(services).padEnd(256 * 1024);
  cli(full, 0, [{ index: 0, code: 'ok' }]);
  cli(full + ' ', 2, [{ index: 0, code: 'size' }]);
  for (const input of [{ private: 'hidden' }, [], [...services, binding('extra')]]) {
    assert.throws(() => createHub({ services: input }), /binding/);
    cli(JSON.stringify(input), 2, [{ index: 0, code: 'list' }]);
  }
  for (const input of ['', '["private-error"', '{"token":"hidden"}[]',
    Buffer.from([0x5b, 0x22, 0xff, 0x22, 0x5d])]) {
    cli(input, 2, [{ index: 0, code: 'format' }]);
  }
  cli('[{"name":"first","na\\u006de":"second"}]', 2, [{ index: 0, code: 'duplicate_field' }]);
  cli('[]', 2, [{ index: 0, code: 'format' }], ['private-path']);
});

test('session outbox isolates its route and returns only acknowledged results', async t => {
  const b = { ...binding('sales'), sessionEvents: true };
  const sid = randomBytes(16).toString('hex');
  let ref;
  const base = { sub: 'alice', tenant_id: b.tenant_id, agent_id: b.agent_id,
    datasource_id: b.datasource_id, client_id: b.client_id, account_epoch: 8 };
  let event, ack, sent = 0;
  const send = createEventSender({ services: [b, binding('stock')],
    resolveSecrets: () => ({ privateKey: app.privateKey, agentKey: 'example' }),
    resolveEvent: (id, service) => id === ref && service.name === b.name && event });
  t.mock.method(globalThis, 'fetch', async (url, req) => {
    sent++;
    assert.equal(url, b.origin + '/api/v1/auth/cas-session-events');
    assert.equal(req.method, 'POST');
    assert.equal(req.credentials, 'omit');
    assert.equal(req.redirect, 'error');
    assert.equal(req.body, undefined);
    assert.deepEqual(Object.keys(req.headers).sort(), ['Authorization', 'X-AgentSQL-Session-Event']);
    const [h, p, sig] = req.headers['X-AgentSQL-Session-Event'].slice(7).split('.');
    assert.ok(verify('RSA-SHA256', Buffer.from(h + '.' + p), app.publicKey, Buffer.from(sig, 'base64url')));
    assert.equal(decode(h).typ, 'agentsql-cas-session+jwt');
    const { iat, nbf, exp, ...claims } = decode(p);
    assert.equal(iat, nbf);
    assert.equal(exp, iat + 60);
    assert.deepEqual(claims, { ...event, iss: b.issuer, aud: url });
    const res = Response.json(ack);
    Object.defineProperty(res, 'url', { value: url });
    return res;
  });
  ack = { result: 'applied', duplicate: false, extra: 'not for logging' };
  for (const patch of [{ action: 'login', sid, session_until: now() + 900 }, { action: 'logout', sid },
    { action: 'disable', account_epoch: 9 }, { action: 'enable', account_epoch: 10 }]) {
    base.event_id = ref = randomBytes(16).toString('hex');
    event = { ...base, ...patch };
    assert.deepEqual(await send('sales', ref), { result: 'applied', duplicate: false });
  }
  ack = { result: 'applied', duplicate: true };
  assert.deepEqual(await send('sales', ref), ack);
  ref = randomBytes(16).toString('hex');
  event = { ...base, event_id: ref, action: 'disable', account_epoch: 7 };
  ack = { result: 'stale', duplicate: false };
  assert.deepEqual(await send('sales', ref), ack);
  ack = { duplicate: false };
  await assert.rejects(send('sales', ref), /not confirmed/);
  await assert.rejects(send('stock', ref), /binding/);
  for (const patch of [{ action: 'login', sid }, { action: 'logout' }, { action: 'enable', sid },
    { action: 'login', sid, session_until: now() + 90000 }, { action: 'disable', tenant_id: 'west' },
    { action: 'enable', account_epoch: 0 }, { action: 'enable', client_id: 'other' }]) {
    event = { ...base, event_id: ref, ...patch };
    await assert.rejects(send('sales', ref), /not confirmed/);
  }
  assert.equal(sent, 7);
});

test('direct and exchanged access bind the registered session and recheck it', async t => {
  const a = { ...employee(), sid: 'a'.repeat(32), account_epoch: 4 };
  const proofs = [];
  const { run, calls, events } = fake(t, { sessionEvents: true, observe: p => proofs.push(p) });
  for (const service of ['direct', 'sales']) {
    await assert.rejects(run(service, employee()), /issue/);
    assert.deepEqual(await run(service, a), ['alice', service]);
  }
  assert.equal(proofs.length, 2);
  for (const p of proofs) {
    assert.equal(p.sid, a.sid);
    assert.equal(p.account_epoch, 4);
  }
  assert.equal(calls.length, 4);
  assert.ok(!JSON.stringify(events).includes(a.sid));
  assert.deepEqual(checkHubServices([{ ...binding('other', 'east', 'delegation'), sessionEvents: true }]),
    [{ index: 1, code: 'session_events' }]);
  assert.deepEqual(checkHubServices([{ ...binding('sales'), sessionEvents: false }]),
    [{ index: 1, code: 'session_events' }]);
});

test('no query after an application login changes during exchange', async t => {
  let n = 0;
  const { run, calls } = fake(t, { sessionEvents: true,
    session: () => ({ ...employee(), account_epoch: 7, sid: (++n === 1 ? 'a' : 'b').repeat(32) }) });
  await assert.rejects(run('sales', {}), /changed/);
  assert.equal(calls.some(([, path]) => path.startsWith('/mcp/')), false);
});
