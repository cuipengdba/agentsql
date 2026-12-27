import {loginIssue,saveSession} from './login-session.js';

// Clear the fragment before touching the network. No query string or
// caller-controlled redirect is needed for this fixed Q&A return page.
const params=new URLSearchParams(location.hash.slice(1));
history.replaceState(null,'','/sso/callback');
const en=navigator.language.toLowerCase().startsWith('en');
if(en){
  document.documentElement.lang='en';
  document.title='AgentSQL · Sign in';
  document.querySelector('a').textContent='Return to sign-in';
  document.querySelector('#status').textContent='Checking your Q&A account…';
}
try{
  const code=params.get('code'),state=params.get('state');
  const valid=x=>typeof x==='string'&&/^[A-Za-z0-9_-]{43}$/.test(x);
  if(!valid(code)||!valid(state)||params.size!==2)throw new Error();
  const res=await fetch('/sso/callback',{method:'POST',credentials:'same-origin',redirect:'error',
    headers:{'Content-Type':'application/json'},body:JSON.stringify({code,state})});
  if(!res.ok)throw new Error();
  const {code:status,data}=await res.json();
  if(status!==0||loginIssue(data)||!saveSession(data.access_token))throw new Error();
  location.replace('/');
}catch{
  document.querySelector('#status').textContent=en?
    'Could not sign in. Start again from your company application or ask an administrator to check the identity link and workspace membership.':
    '统一登录未完成。请从原系统重新进入，或请管理员核对人员关联和工作空间成员资格。';
}
