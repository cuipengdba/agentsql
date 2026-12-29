// Only names and verified questions from already authorized metric definitions
// participate. A selected metric still goes through the fixed-metric confirmation.
export function overlappingMetrics(question, items) {
  const q=question.toLowerCase(), hits=new Map();
  for (const item of items) {
    for (const term of [item.name,...(item.verified_questions||[])]) {
      const key=term?.trim().toLowerCase();
      if (!key||!q.includes(key)) continue;
      if(!hits.has(key))hits.set(key,new Map());
      hits.get(key).set(String(item.id),item);
    }
  }
  const matched=new Map();
  for (const group of hits.values()) if(group.size>1)for(const [id,item]of group)matched.set(id,item);
  return [...matched.values()].sort((a,b)=>String(a.id).localeCompare(String(b.id)));
}

export function questionReview({get:$,node,language,api,library,status,changed}) {
  const tr=(cn,en)=>language()==='en'?en:cn;
  const gate=$('question-options'), form=$('question-choices');
  let turn=0, busy=false, cancel;
  function clear(){
    turn++;busy=false;cancel?.abort();
    if(gate.open)gate.close();
    form.replaceChildren();form.onsubmit=null;
  }
  gate.oncancel=e=>{e.preventDefault();clear();};
  async function check(review,valid,send){
    if (busy||gate.open||library()===null)return;
    busy=true;
    const id=++turn,kb=library(), source=encodeURIComponent(review.source);
    const current=()=>turn===id&&valid()&&kb===library();
    cancel=new AbortController();
    const signal=cancel.signal;
    async function read(){
      const [topics,items]=await Promise.all([
        api('/agentsql/question-options/'+source,{question:review.question},'POST',signal),
        kb?[]:api('/agentsql/metrics/available/'+source,undefined,'GET',signal)
      ]);
      return {...topics,metrics:overlappingMetrics(review.question,items)};
    }
    function fail(){
      if(turn!==id)return;
      clear();status(tr('无法确认当前表、字段或指标。请重新检查数据源后发送。','Unable to verify your table, fields or metric. Check the source and send again.'),true);
    }
    try{
      const topics=await read();
      if(!current()){if(turn===id)clear();return;}
      if(!topics.tables?.length&&!topics.dates?.length&&!topics.metrics.length){busy=false;return send();}
      const elements=[];
      form.replaceChildren(node('h2',tr('确认这次要查什么','Confirm what to query')),node('p',review.question));
      function choose(title,options,kind){
        const line=node('label',title),list=node('select');
        const none=node('option',tr('请选择','Choose one'));none.value='';list.append(none);
        for(const option of options){
          const item=node('option',option.text);item.value=option.value;list.append(item);
        }
        line.append(list);form.append(line);elements.push({list,kind,line});return list;
      }
      let metric;
      if(topics.metrics.length)metric=choose(tr('同一术语对应多个指标','Several definitions match'),[
        {text:tr('保留自由提问','Keep free-form question'),value:'free'},
        ...topics.metrics.map(m=>({text:m.name+' · v'+m.version+' · '+m.aggregation+' · #'+m.id,value:String(m.id)}))
      ],'metric');
      const tables=(topics.tables||[]).map(group=>choose(tr('同名表','Table'),group.map(text=>({text,value:text})),'table'));
      const dates=topics.dates?.length&&choose(tr('按哪个日期统计','Date field'),topics.dates.map(text=>({text,value:text})),'date');
      function update(){
        const fixed=metric?.value&&metric.value!=='free';
        for(const {list,kind,line} of elements){
          line.hidden=!!fixed&&kind!=='metric';list.required=!line.hidden;
        }
        if(dates){
          for (const opt of dates.options) {
            opt.disabled=!!opt.value&&tables.some(t=>t.value&&Array.from(t.options).some(o=>o.value&&opt.value.startsWith(o.value+'.'))&&!opt.value.startsWith(t.value+'.'));
            if(opt.disabled&&opt.selected)dates.value='';
          }
        }
      }
      elements.forEach(({list})=>{list.onchange=update;});update();
      const stop=node('button',tr('取消','Cancel'),'secondary');stop.type='button';stop.onclick=clear;
      const go=node('button',tr('确认并继续','Confirm and continue'),'primary');go.type='submit';
      form.append(node('p',tr('选定的表和日期会写入提问。固定指标按发布定义计算。','Table and date choices are added to the question. Fixed metrics follow their published definition.')),stop,go);
      gate.showModal();
      form.onsubmit=async event=>{
        event.preventDefault();if(!current()||go.disabled)return;
        go.disabled=true;
        const pinned=elements.map(({list})=>list.value);
        try{
          const latest=await read();
          if(turn!==id)return;
          if(!current()||!gate.open||JSON.stringify(latest)!==JSON.stringify(topics)||elements.some(({list},i)=>list.value!==pinned[i])){
            clear();return changed();
          }
          const chosen=metric?.value;
          if(chosen&&chosen!=='free'){
            const item=topics.metrics.find(m=>String(m.id)===chosen);
            const picker=$('question-metric');
            const option=Array.from(picker.options).find(o=>o.value===chosen&&o.dataset.version===String(item.version));
            if(!option||$('question-metric-box').hidden){clear();return changed();}
            clear();picker.value=chosen;picker.dispatchEvent(new Event('change'));$('question-form').requestSubmit();return;
          }
          const hint=elements.filter(x=>x.kind!=='metric').map(({list,kind})=>
            (kind==='date'?tr('时间字段','Date field'):tr('使用表','Table'))+'「'+list.value+'」').join('，');
          const question=review.question+(hint?'\n'+hint:'');
          clear();
          if(question.length>$('question').maxLength)return changed();
          return send(question);
        }catch{fail();}
      };
    }catch{fail();}
  }
  return {check,clear};
}

const rangeText=(window,unknown)=>window?window.column+' · ['+window.start+', '+window.end+')':unknown;

export function calendarRange(month,today){
  if(month){
    if(!/^\d{4}-(0[1-9]|1[0-2])$/.test(month))return null;
    const d=new Date(month+'-01T00:00:00Z');
    d.setUTCMonth(d.getUTCMonth()+1);
    return [month+'-01',d.toISOString().slice(0,10)];
  }
  const d=new Date(Date.UTC(today.getFullYear(),today.getMonth(),today.getDate()));
  const end=d.toISOString().slice(0,10);
  d.setUTCDate(d.getUTCDate()-30);
  return [d.toISOString().slice(0,10),end];
}

export function metricCalendar({get:$,node,language,invalidate}){
  const tr=(cn,en)=>language()==='en'?en:cn;
  const area=node('div',undefined,'metric-calendar');
  $('question-metric').after(area);
  let read=()=>undefined;
  function draw(item,preset){
    read=()=>undefined;area.replaceChildren();area.hidden=true;
    const columns=item?.calendar_columns;
    if(!columns?.length)return;
    area.hidden=false;
    const field=node('select');
    for(const name of ['',...columns]){
      const choice=node('option',name||tr('全部可见时间','All visible dates'));choice.value=name;field.append(choice);
    }
    const dates=node('div'),month=node('input'),from=node('input'),end=node('input');
    month.type='month';from.type=end.type='date';
    function labeled(key,input){
      const el=node('label',key);el.append(input);return el;
    }
    const last=node('button',tr('近 30 个完整日','Previous 30 complete days'),'secondary');last.type='button';
    function set(values){if(values){[from.value,end.value]=values;invalidate();}}
    month.onchange=()=>set(calendarRange(month.value,new Date()));
    last.onclick=()=>{month.value='';set(calendarRange('',new Date()));};
    from.oninput=end.oninput=()=>{month.value='';invalidate();};
    field.onchange=()=>{dates.hidden=!field.value;invalidate();};
    dates.append(labeled(tr('自然月','Month'),month),last,labeled(tr('开始日（含）','Start (inclusive)'),from),
      labeled(tr('结束日（不含）','End (exclusive)'),end),
      node('small',tr('按数据库会话时区统计，最长五年。','Database session time zone. Five years maximum.')));
    area.append(labeled(tr('按日期筛选','Filter by date'),field),dates);
    if(preset&&columns.includes(preset.column)){field.value=preset.column;set([preset.start,preset.end]);}
    dates.hidden=!field.value;
    read=()=>!field.value?undefined:from.value&&end.value&&from.value<end.value?{column:field.value,start:from.value,end:end.value}:null;
  }
  return {draw,read:()=>read()};
}

export function renderBasis(r,node,en){
  const tr=(cn,us)=>en?us:cn;
  const block=node('details',undefined,'answer-basis'),unknown=tr('未知','Unknown');
  const b=r.basis,m=r.metric;
  const label={count:tr('记录数','Rows'),count_distinct:tr('去重计数','Distinct values'),count_values:tr('非空计数','Non-null count'),
    sum:tr('合计','Sum'),avg:tr('平均','Average'),max:tr('最大','Maximum'),min:tr('最小','Minimum')}[b?.aggregate||m?.aggregate]||unknown;
  block.append(node('summary',tr('回答口径','Calculation details')+' · '+(m?m.name+' v'+m.version+' · ':'')+label));
  const fields=[
    [tr('统计区间与日期字段','Dates and field'),rangeText(m?.window,m?tr('全部可见时间','All visible dates'):unknown)],
    [tr('指标筛选','Metric filter'),m?(m.window?tr('上列日期范围，含开始不含结束','Date range above, exclusive end'):tr('无附加条件','None')):unknown],
    [tr('结果截断','Truncated'),r.data?.truncated===true?tr('是','Yes'):r.data?.truncated===false?tr('否','No'):unknown],
    [tr('数据读取','Read'),b?.cache==='live'&&b.queried_at?tr('实时重查','Live query')+' · '+new Date(b.queried_at).toLocaleString():b?.cache==='hit'&&b.stored_at?tr('缓存','Cache')+' · '+new Date(b.stored_at).toLocaleString():unknown]
  ];
  for(const [title,value]of fields)block.append(node('div',title+' · '+value));
  block.append(node('small',tr('以本次受权查询为准。读取时间不代表业务数据已更新至该时刻。','Read time measures retrieval, not business freshness.')));
  return block;
}

export function compareBasis(pair,en){
  const tr=(cn,us)=>en?us:cn;
  if(!pair.card?.id||pair.card.id!==pair.answer?.id)return null;
  const describe=m=>[
    'v'+m.version,m.aggregate||tr('未知','Unknown'),rangeText(m.window,tr('全部可见时间','All visible dates')),
    m.window?tr('仅日期范围','Date range only'):tr('无附加条件','No extra filter'),
    m.cache==='hit'&&m.stored_at?m.stored_at:tr('无缓存时间依据','Cache time unknown')
  ];
  const a=describe(pair.card),b=describe(pair.answer);
  const fields=en?['Version','Aggregation','Date field & range','Filters','Cache']:['版本','聚合','时间字段与范围','筛选','缓存'];
  return fields.map((name,i)=>({name,card:a[i],answer:b[i],different:a[i]!==b[i]}));
}

