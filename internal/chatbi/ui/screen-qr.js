// QR Model 2, byte mode, ECC level M. Keep the URL on the device. No remote
// renderer, font, script, image, analytics request or token is involved.
// Entries are version, alignment centers, short data bytes, short block count,
// long block count, and check bytes per block.
const variants=[
  [6,[6,34],27,4,0,16], [8,[6,24,42],38,2,2,22], [10,[6,28,50],43,4,1,26],
  [12,[6,32,58],36,6,2,22], [15,[6,26,48,70],41,5,5,24], [20,[6,34,62,90],41,3,13,26]
];

function product(a,b){
  let result=0;
  for(;b;b>>=1){
    if(b&1)result^=a;
    a=(a<<1)^((a&128)?0x11d:0);
  }
  return result;
}

function checks(data,count){
  let generator=[1],power=1;
  for(let i=0;i<count;i++){
    const next=generator.concat(0);
    generator.forEach((value,j)=>{next[j+1]^=product(value,power);});
    generator=next;power=product(power,2);
  }
  const remainder=Array(count).fill(0);
  for(const value of data){
    const factor=value^remainder.shift();
    remainder.push(0);
    for(let i=0;i<count;i++)remainder[i]^=product(factor,generator[i+1]);
  }
  return remainder;
}

function words(bytes,[version,,size,short,long,check]){
  const bits=[],capacity=size*short+(size+1)*long;
  function put(value,count){
    for(let i=count-1;i>=0;i--)bits.push(value>>i&1);
  }
  put(4,4);put(bytes.length,version<10?8:16);
  for(const value of bytes)put(value,8);
  put(0,4);
  const data=[];
  for(let i=0;i<bits.length;i+=8)data.push(bits.slice(i,i+8).reduce((a,b)=>2*a+b,0));
  for(let i=0;data.length<capacity;i++)data.push(i%2?0x11:0xec);
  const blocks=[],parity=[],output=[];
  let offset=0;
  for(let i=0;i<short+long;i++){
    const end=offset+size+(i<short?0:1);
    const block=data.slice(offset,end);
    blocks.push(block);parity.push(checks(block,check));offset=end;
  }
  for(let i=0;i<=size;i++)for(const block of blocks)if(i<block.length)output.push(block[i]);
  for(let i=0;i<check;i++)for(const block of parity)output.push(block[i]);
  return output;
}

function remainder(value,degree,polynomial){
  let result=value<<degree;
  for(let i=degree+5;i>=degree;i--)if(result&(1<<i))result^=polynomial<<(i-degree);
  return value<<degree|result;
}

function pattern([version,centers],mask){
  const n=version*4+17;
  const grid=Array.from({length:n},()=>Array(n));
  function set(x,y,dark){if(x>=0&&y>=0&&x<n&&y<n)grid[y][x]=!!dark;}
  for(let i=0;i<n;i++){set(6,i,i%2===0);set(i,6,i%2===0);}
  function square(x,y,radius){
    for(let a=-radius;a<=radius;a++)for(let b=-radius;b<=radius;b++){
      const d=Math.max(Math.abs(a),Math.abs(b));
      set(x+a,y+b,radius===4?d!==2&&d!==4:d!==1);
    }
  }
  square(3,3,4);square(3,n-4,4);square(n-4,3,4);
  for(const x of centers)for(const y of centers){
    if((x===6&&(y===6||y===n-7))||(y===6&&x===n-7))continue;
    square(x,y,2);
  }
  if(version>=7){
    const code=remainder(version,12,0x1f25);
    for(let i=0;i<18;i++){
      const a=n-11+i%3,b=Math.floor(i/3),bit=code>>i&1;
      set(a,b,bit);set(b,a,bit);
    }
  }
  const format=remainder(mask,10,0x537)^0x5412;
  for(let i=0;i<15;i++){
    const bit=format>>i&1;
    if(i<8)set(8,i<6?i:i+1,bit);
    else set(8,n-15+i,bit);
    if(i<8)set(n-1-i,8,bit);
    else set(i===8?7:14-i,8,bit);
  }
  set(8,n-8,true);
  return grid;
}

const masks=[
  (x,y)=>(x+y)%2, (x,y)=>y%2, x=>x%3, (x,y)=>(x+y)%3,
  (x,y)=>(Math.floor(y/2)+Math.floor(x/3))%2, (x,y)=>x*y%2+x*y%3,
  (x,y)=>(x*y%2+x*y%3)%2, (x,y)=>((x+y)%2+x*y%3)%2
];

function score(grid){
  const n=grid.length;
  let sum=0,dark=0;
  function line(row){
    let run=0,last;
    for(const value of row){
      run=value===last?run+1:1;last=value;
      if(run>=5)sum+=run===5?3:1;
    }
    const text=row.map(Number).join('');
    for(let i=0;i<=n-11;i++){
      const sequence=text.slice(i,i+11);
      if(sequence==='10111010000'||sequence==='00001011101')sum+=40;
    }
  }
  for(let y=0;y<n;y++){
    line(grid[y]);line(grid.map(row=>row[y]));
    for(let x=0;x<n;x++){
      const value=grid[y][x];
      if(value)dark++;
      if(x&&y&&value===grid[y-1][x]&&value===grid[y][x-1]&&value===grid[y-1][x-1])sum+=3;
    }
  }
  return sum+10*Math.floor(Math.abs(20*dark/(n*n)-10));
}

export function qrMatrix(value){
  if(typeof value!=='string'||!value||value.length>666)return null;
  const bytes=new TextEncoder().encode(value);
  const variant=variants.find(([v,,size,short,long])=>bytes.length+(v<10?2:3)<=size*short+(size+1)*long);
  if(!variant)return null;
  const encoded=words(bytes,variant);
  let best=null,penalty=Infinity;
  for(const [index,mask] of masks.entries()){
    const grid=pattern(variant,index),n=grid.length;
    let bit=0,up=true;
    for(let right=n-1;right>0;right-=2){
      if(right===6)right--;
      for(let i=0;i<n;i++){
        const y=up?n-1-i:i;
        for(let x=right;x>=right-1;x--){
          if(grid[y][x]!==undefined)continue;
          const value=encoded[bit>>3]>>(7-bit%8)&1;
          grid[y][x]=!!(value^(mask(x,y)===0?1:0));
          bit++;
        }
      }
      up=!up;
    }
    if(bit<encoded.length*8)return null;
    const weight=score(grid);
    if(weight<penalty){best=grid;penalty=weight;}
  }
  return best;
}

export function linkQR(node,url,label){
  const grid=qrMatrix(url);
  if(!grid)return null;
  const canvas=node('canvas'),unit=6;
  canvas.width=canvas.height=(grid.length+8)*unit;
  canvas.setAttribute('role','img');canvas.setAttribute('aria-label',label);
  const ctx=canvas.getContext('2d');
  if(!ctx)return null;
  ctx.fillStyle='#fff';ctx.fillRect(0,0,canvas.width,canvas.height);
  ctx.fillStyle='#000';
  grid.forEach((row,y)=>row.forEach((value,x)=>{if(value)ctx.fillRect((x+4)*unit,(y+4)*unit,unit,unit);}));
  return canvas;
}
