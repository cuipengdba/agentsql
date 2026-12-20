const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const ui = file => fs.readFileSync(path.resolve(__dirname, '../../internal/chatbi/ui', file), 'utf8');
const helper = import('data:text/javascript;base64,' + Buffer.from(ui('model-form.js')).toString('base64'));

test('model form rejects 100 before submitting and accepts both boundaries and default', async () => {
  const {tokenLimitValid} = await helper;
  for (const value of ['', ' ', -1, 1, 100, 127, 128.5, 16385, 'NaN', 'Infinity']) {
    assert.equal(tokenLimitValid(value), false, String(value));
  }
  for (const value of ['0', 128, 2048, 16384]) assert.equal(tokenLimitValid(value), true);
  const form = ui('app.js').split("$('model-form').onsubmit=")[1].split("$('variable-search-form')")[0];
  assert.match(form, /if\(!checkModelTokens\(\)\)\{[^}]*return;\}[\s\S]*await api\(path,update,method\)/);
});

test('model form distinguishes gateway identity from provider rejection and unknown save outcome', async () => {
  const {modelIssue} = await helper;
  for (const [status, text] of [[401,'modelsLoginAgain'],[403,'modelsForbidden'],[409,'modelsConflict'],[422,'modelsInvalid']]) {
    assert.equal(modelIssue({status}, 'save'), text);
  }
  assert.equal(modelIssue(new TypeError('secret'), 'save'), 'modelsSaveUnknown');
  assert.equal(modelIssue({status:502,reason:'credentials'},'check'),'modelsCheckKey');
  assert.equal(modelIssue({status:502,reason:'network'},'check'),'modelsCheckNetwork');
  assert.equal(modelIssue({status:502,reason:'untrusted'},'check'),'modelsProbeFailed');
  assert.equal(modelIssue({status:502,reason:'credentials'},'save'),'modelsSaveUnknown');
});

test('model endpoint hints reject misplaced credentials and unsupported remote HTTP', async () => {
  const {modelAddressValid} = await helper;
  for (const value of ['https://model.example/v1','http://localhost:8001/v1','http://127.0.0.1','http://[::1]']) {
    assert.equal(modelAddressValid(value), true);
  }
  for (const value of ['http://remote.example','file:///etc','https://a@api.example','https://api.example?secret=a','https://m.example/#f','https://']) {
    assert.equal(modelAddressValid(value), false);
  }
  assert.equal(modelAddressValid('http://internal.example/v1', true), true);
});

test('native editor preserves the complete provider set and server parameter ranges', async () => {
  const {tokenLimitValid,modelSupplierRules} = await helper;
  const suppliers=ui('index.html').split('<select id="model-supplier">')[1].split('</select>')[0];
  assert.deepEqual([...suppliers.matchAll(/<option value="(\d+)"/g)].map(m=>Number(m[1])),[1,2,3,4,5,6,7,8,9,10,13,15]);
  for (const id of [1,2,3,4,5,6,7,8,9,10,13,15]) {
    const rules=modelSupplierRules(id);
    assert.equal(rules.maxTemperature,[1,4,5,7].includes(id)?2:1);
    for (const n of [-1,0,1,100,127,128,16384,16385,32768,32769]) {
      assert.equal(tokenLimitValid(String(n),String(id)), n===0 || (id===5 ? n>=1&&n<=32768 : n>=128&&n<=16384));
    }
  }
});

test('login guidance covers native, provider discovery, mapping and workspace model routes only', async () => {
  const {isModelRequest,discoveryIssue,modelIssue}=await helper;
  for(const path of ['/agentsql/model','/agentsql/models','/agentsql/models/10/check','/system/aimodel/models',
    '/system/aimodel/17/ws_mapping','/system/workspace/9007199254740993/model'])assert.equal(isModelRequest(path),true);
  for(const path of ['/system/workspace','/system/workspace/1/users','/agentsql/modelx','/chat/list','/system/aimodelx'])assert.equal(isModelRequest(path),false);
  for (const [reason,label] of [['credentials','modelsDiscoverCredentials'],['address','modelsDiscoverAddress'],
      ['unsupported','modelsDiscoverUnsupported'],['timeout','modelsDiscoverTimeout'],['invalid','modelsDiscoverInvalid'],
      ['failed','modelsDiscoveryFailed'],['other','modelsDiscoveryFailed']])assert.equal(discoveryIssue(reason),label);
  for(const status of [408,500,502,503,504])assert.equal(modelIssue({status},'save'),'modelsSaveUnknown');
  assert.equal(modelIssue({status:503},'read'),'modelsServiceFailed');
  assert.equal(modelIssue({status:404},'read'),'modelsGone');
  assert.equal(modelIssue({status:400},'save'),'modelsInvalid');
});

test('save and probe use the current editor, require confirmation and discard late responses',()=>{
  const html=ui('index.html'),app=ui('app.js');
  assert.match(html,/id="model-save"[^>]*disabled/);
  assert.match(app,/modelsEpoch\+\+;modelProbe=null;[\s\S]*modelSelected='new'/);
  assert.match(app,/modelProbe===probe[\s\S]*result\?\.reachable===true/);
  assert.match(app,/modelWrite===request[\s\S]*modelRevision=null/);
  assert.match(app,/saved=await api\(path,update,method\)===true/);
  const submit=app.split("$('model-form').onsubmit=")[1].split("$('variable-search-form')")[0];
  assert.equal((submit.match(/await api\(path,update,method\)/g)||[]).length,1);
  assert.doesNotMatch(submit,/error\.message|response\.text\(\)|console\./);
});
