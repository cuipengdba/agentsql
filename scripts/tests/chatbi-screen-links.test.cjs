'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const {createHash}=require('node:crypto');
const fs=require('node:fs'),path=require('node:path');
const source=name=>fs.readFileSync(path.join(__dirname,'../../internal/chatbi/ui/',name),'utf8');
const address=code=>'data:text/javascript;base64,'+Buffer.from(code).toString('base64');
const qrURL=address(source('screen-qr.js'));
const helpers=import(address(source('screen-links.js').replace("'./screen-qr.js'",JSON.stringify(qrURL))));
const id='a'.repeat(64);

test('build a same-origin screen address without carrying the page query, language, fragment or credentials',async()=>{
  const {screenURL,screenLinkID}=await helpers;
  assert.equal(screenURL('https://example.test/chat/?ignored=1#ignored',id),'https://example.test/chat/?screen_link='+id);
  for(const value of [id.slice(1),id.toUpperCase(),[id],id+'?x=1',''])assert.equal(screenLinkID(value),false);
  for(const base of ['file:///tmp/page','https://user@example.test/chat/','javascript:alert(0)'])assert.throws(()=>screenURL(base,id));
  for(const name of ['screen-links.js','screen-qr.js'])assert.doesNotMatch(source(name),/innerHTML|outerHTML|sessionStorage|localStorage|fetch\(|https?:\/\/|console\./);
});

test('eight or fewer unique decimal recipients, signed 64-bit range and a bounded integer TTL',async()=>{
  const {audience}=await helpers;
  assert.deepEqual(audience(' 2， 9007199254740993 ','168'),{viewers:['2','9007199254740993'],ttl_hours:168});
  assert.equal(audience('1,2,3,4,5,6,7,8','1').viewers.length,8);
  for(const v of ['2,2','1,2,3,4,5,6,7,8,9','-2','','1,','01','9223372036854775808'])assert.equal(audience(v,'24'),null);
  for(const ttl of ['169','0','01','1.5','NaN',''])assert.equal(audience('2',ttl),null);
});

test('offline Model 2 QR matrices match independent reference fixtures across version boundaries',async()=>{
  const {qrMatrix}=await import(qrURL);
  const vectors=[
    [106,6,'595fcc45b860ad8ca2eee22b0df61f8e9911e3565cad08c2beb67fcbbd666dff'],
    [107,8,'8ec7ab2d51379e15ad35fbc790fb97adb39e9576d9574e58efebdf5150aa426f'],
    [153,10,'c6058940d32c83fe6eae1bb80ffede758811912c6045795bfff093d387644121'],
    [214,12,'d34aee47b3d82b1f6f22ddc5190f6000dc5134cec232b4ddd86964410d555ec9'],
    [288,15,'e6c994cd18d587b7598d04c86bd9eb06781ce9215bf493b54d4309ed41ad577d'],
    [666,20,'59adb13f3da5bfbfad392435beeadd847d22d2683d52a6de3758266a701a68be']
  ];
  for(const [length,version,digest] of vectors){
    const grid=qrMatrix('A'.repeat(length));
    assert.equal(grid.length,17+4*version);
    assert.equal(createHash('sha256').update(JSON.stringify(grid)).digest('hex'),digest);
  }
  assert.equal(qrMatrix('A'.repeat(667)),null);
  assert.equal(qrMatrix(''),null);
});

test('link actions discard late authorization responses when the board closes',async t=>{
  const {setupScreenLinks}=await helpers;
  global.document={documentElement:{lang:'en'}};
  t.after(()=>{delete global.document;});
  const board={id:id.slice(0,32),revision:7};
  function node(tag,textContent){
    return {tag,textContent,children:[],append(...items){this.children.push(...items);},
      after(element){this.afterItem=element;},replaceChildren(...items){this.children=items;}};
  }
  const toolbar=node('toolbar'),pending=[];
  const manager=setupScreenLinks({node,toolbar,active:()=>true,selected:()=>board,
    closeSharing:()=>manager.clear(),status(){},api:(path,data,method,signal)=>new Promise(resolve=>pending.push({path,signal,resolve}))});
  assert.equal(toolbar.afterItem.hidden,true);
  const loading=toolbar.children[0].onclick();
  assert.equal(pending[0].path,'/agentsql/dashboards/'+board.id+'/link');
  manager.clear();assert.ok(pending[0].signal.aborted);
  pending[0].resolve({revision:0,active:false});await loading;
  assert.equal(toolbar.afterItem.children.length,0);
  assert.equal(toolbar.afterItem.hidden,true);
});
