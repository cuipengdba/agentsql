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
