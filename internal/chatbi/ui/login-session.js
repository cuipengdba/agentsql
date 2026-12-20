const key='agentsql-chatbi-token';
export function loginIssue(data){
  if(data?.need_change_pwd===true)return 'initialPassword';
  return typeof data?.access_token==='string' && /^[\x21-\x7e]+$/.test(data.access_token)?'':'invalidSession';
}
export function workspaceIssue(error){
  if(error?.status===401)return 'sessionExpired';
  if(error?.status===403)return 'workspaceDenied';
  if(error?.status===429)return 'loginBusy';
  return 'workspaceFailed';
}
export function readSession(){
  try{return sessionStorage.getItem(key)||'';}catch{return '';}
}
export function saveSession(value){
  try{
    if(value)sessionStorage.setItem(key,value);
    else sessionStorage.removeItem(key);
    return readSession()===value;
  }catch{return false;}
}
export function preference(name,value){
  try{
    if(value===undefined)return localStorage.getItem(name);
    localStorage.setItem(name,value);
  }catch{ /* Preferences are optional. Never substitute them for session storage. */ }
}
