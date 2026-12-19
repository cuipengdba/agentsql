const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const ui = fs.readFileSync(path.resolve(__dirname, '../../internal/chatbi/ui/login-session.js'));
const helper = import('data:text/javascript;base64,'+ui.toString('base64'));

test('Q&A requires a session and observes the initial-password flag even on HTTP 200', async () => {
  const {loginIssue,workspaceIssue}=await helper;
  assert.equal(loginIssue({access_token:'sample',need_change_pwd:true}),'initialPassword');
  for(const access_token of [null,undefined,'',' ','bad\r\n',{},123])assert.equal(loginIssue({access_token}),'invalidSession');
  assert.equal(loginIssue({access_token:'example-token'}),'');
  for(const [status,reason] of [[401,'sessionExpired'],[403,'workspaceDenied'],[429,'loginBusy'],[503,'workspaceFailed']])
    assert.equal(workspaceIssue({status}),reason);
});

test('Q&A can boot without preferences and detects unavailable or silently discarded session writes', async () => {
  const {preference,readSession,saveSession}=await helper;
  assert.equal(preference('theme'),undefined);
  assert.equal(readSession(),'');
  assert.equal(saveSession('sample'),false);
  try{
    global.sessionStorage={setItem(){}, getItem(){return null}};
    assert.equal(saveSession('sample'),false);
    const map=new Map();
    global.sessionStorage={setItem:(k,v)=>map.set(k,v),getItem:k=>map.get(k),removeItem:k=>map.delete(k)};
    assert.equal(saveSession('sample'),true);
    assert.equal(readSession(),'sample');
    assert.equal(saveSession(''),true);
    assert.equal(map.size,0);
  }finally{delete global.sessionStorage}
});
