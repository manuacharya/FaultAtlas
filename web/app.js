"use strict"
const $=q=>document.querySelector(q), view=$('#view'), heading=$('#heading')
const paths={
 mission:'M3 4h7v7H3zM14 4h7v4h-7zM3 15h7v5H3zM14 12h7v8h-7z',
 lab:'M9 3h6M10 3v7L4 19q-1 2 2 2h12q3 0 2-2l-6-9V3M8 14h8',
 traces:'M2 5h11M6 10h15M6 15h7M11 20h9',
 investigation:'M17 17l5 5M19 11a8 8 0 1 1-16 0 8 8 0 1 1 16 0M7 11h2l2-4 2 8 1-4h2',
 archive:'M3 4h18v5H3zM5 9v11h14V9M10 13h4',
 play:'M6 4l13 8-13 8z', arrow:'M4 12h16m-6-6 6 6-6 6',
 map:'M9 3 2 6v15l7-3 6 3 7-3V3l-7 3zM9 3v15M15 6v15',
 gateway:'M3 6h18v5H3zM3 14h18v5H3zM6 8.5h2m-2 8h2',
 order:'M7 4H4v17h16V4h-3M8 3h8v4H8zM8 12h8M8 16h5',
 inventory:'M12 2 2 7v10l10 5 10-5V7zM2 7l10 5 10-5M12 12v10M7 4.5l10 5',
 payment:'M4 5h16q2 0 2 2v10q0 2-2 2H4q-2 0-2-2V7q0-2 2-2M2 10h20M6 15h4',
 pulse:'M2 12h5l3-9 4 18 3-9h5',check:'M4 12l5 5L20 6',
 shield:'M12 2 3 6v6q1 6 9 10 8-4 9-10V6zM8 12l3 3 5-6',
 clock:'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M12 6v6l4 2',
 alert:'M12 3 2 21h20zM12 10v4m0 3v.1',
 reset:'M3 4v6h6M3 10a9 9 0 1 1 1 8',
 download:'M12 3v12m-5-5 5 5 5-5M4 16v5h16v-5',
 offline:'M2 2l20 20M5 8q-5 5 0 10m14-2q5-5 0-10M8 11q-2 2 0 5m8-6q2-2 0-4',
 nodes:'M10 2h5v5h-5zM2 17h6v5H2zM16 17h6v5h-6zM12 7v5H5v5m7-5h7v5'
}
function icon(name,size=18){return `<svg class="icon" aria-hidden="true" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round" stroke-linecap="round"><path d="${paths[name]}"/></svg>`}
const pages={mission:'Mission Control',lab:'Chaos Laboratory',traces:'Trace Explorer',investigation:'Incident Investigation',archive:'Incident Archive'}
const names={gateway:'API Gateway',order:'Order',inventory:'Inventory',payment:'Payment'}
const nav={...pages,lab:'Chaos Lab',investigation:'Investigation',archive:'Archive'}
$('nav').innerHTML=Object.keys(nav).map(k=>`<a href="#${k}">${icon(k)}${nav[k]}</a>`).join('')
const num=(x,d=1)=>Number(x).toFixed(d), time=t=>new Date(t/1000).toISOString().slice(11,23), date=t=>new Date(t/1000).toISOString().slice(0,10)
const title=(ic,text,right='')=>`<div class="titlebar"><h2>${icon(ic)}${text}</h2>${right}</div>`
const pill=(txt,cls='')=>`<span class="pill ${cls}">${icon(cls?'alert':'check')}${txt}</span>`
const btn=(id,ic,txt,cls='',disabled=false)=>`<button data-do="${id}" class="${cls}" ${disabled?'disabled':''}>${icon(ic)}${txt}</button>`
const link=(href,txt)=>`<a class="link" href="#${href}">${txt} ${icon('arrow')}</a>`
const report=id=>`<a class="btn" href="/api/report/${id}" download>${icon('download')} Export report</a>`
const empty=(ic,txt,desc)=>`<div class="empty">${icon(ic)}<h3>${txt}</h3>${desc}</div>`
const counts=o=>`<div class="counts">${Object.entries(o).map(([k,v])=>`<div><small>${k}</small><div class="num">${v}</div></div>`).join('')}</div>`
let state,page,ref,noticeTimer,loading=false,first=true,selected='latency',trace,spanID,archive=[],runs=[],querySeq=0
function notify(text){$('#notice').textContent=text;clearTimeout(noticeTimer);noticeTimer=setTimeout(()=>$('#notice').textContent='',3500)}
async function api(path,data){
 const r=await fetch('/api/'+path,data?{method:'POST',body:JSON.stringify(data),headers:{'Content-Type':'application/json'}}:{})
 const body=await r.json()
 if(!r.ok)throw Error(body.error)
 return body
}
const running=()=>state.Run&&!state.Run.End
const healthy=()=>state.Services.every(s=>s.Healthy)
const busy=()=>state.Incident?.Status==='Monitoring recovery'
function navigate(){
 const route=location.hash.slice(1).split('/')
 page=Object.hasOwn(pages,route[0])?route[0]:'mission'
 ref=route[1];document.title='FaultAtlas · '+pages[page]
 for(const a of $('nav').children)a.classList.toggle('active',a.hash==='#'+page)
 first=true;view.innerHTML='';trace=spanID=null;window.scrollTo(0,0);render()
}
async function refresh(){
 if(loading)return
 loading=true
 try{state=await api('status');$('#connection').innerHTML='<i class="dot"></i> Local · Live';render()}
 catch(e){$('#connection').textContent='Disconnected';console.error(e)}
 finally{loading=false}
}
function render(){
 if(!state)return
 let action=''
 if(page==='mission')action=`<a class="btn" href="#lab">${icon('lab')} Chaos Lab</a>`+btn('quick','play',running()?`Running ${state.Run.Attempted}/${state.Run.Total}`:'Run traffic','primary',running())
 if(page==='lab')action=btn('reset','reset','Emergency reset','danger')
 if(page==='investigation')action=link('archive','View archive')
 const sub={mission:'Live dependency map and gateway telemetry',lab:'Generate local orders and inject bounded service faults',traces:'Inspect request paths, timing and correlated logs',investigation:'Examine the evidence behind a detection',archive:'Review previous findings, recovery checks and traffic runs'}
 heading.innerHTML=`<div><h1>${pages[page]}</h1><p>${sub[page]}</p></div><div class="row">${action}</div>`
 if(page==='mission')mission()
 if(page==='lab')lab()
 if(page==='traces'&&first)explorer()
 if(page==='investigation')investigation()
 if(page==='archive'&&first)showArchive()
 first=false
}
function contours(x,y){
 let lines=''
 for(let j=0;j<17;j++){
 let d=''
 for(let i=0;i<=120;i++){
 const a=Math.PI*i/60,r=(44+j*10)*(1+.09*Math.sin(3*a+j*.05)+.08*Math.cos(5*a)+.04*Math.sin(8*a))
 d+=(i?'L':'M')+num(x+1.3*r*Math.cos(a))+' '+num(y+.75*r*Math.sin(a))
 }
 lines+=`<path d="${d}"/>`
 }
 return `<g fill="none" stroke="#244451" opacity=".44" stroke-width=".8">${lines}</g>`
}
const terrain=contours(34,-40)+contours(817,393)
function topology(){
 const points={gateway:[104,161],order:[363,161],inventory:[710,76],payment:[710,253]}
 const f=state.Incident?.Finding,candidates=f?.Candidates||[],affected=f?.Affected||[]
 const nodeStatus=s=>!s.Healthy?'Offline':candidates.some(c=>c.Service===s.Name)?'Suspected':affected.includes(s.Name)?'Affected':'Healthy'
 let paths='',nodes=''
 for(const e of state.Edges){
 const [x,y]=points[e.From],[u,v]=points[e.To]
 const bad=affected.includes(e.To)&&affected.includes(e.From)
 const color=bad?'#ff9569':'#58dcc2'
 const d=`M${x+38} ${y} C${(x+u)/2+15} ${y} ${(x+u)/2-15} ${v} ${u-44} ${v}`
 const mid=(x+u)/2,top=(y+v)/2+(v>y?55:-55)
 paths+=`<g><title>${e.Count} calls · ${num(e.MS)} ms mean · ${num(e.Failed/e.Count*100)}% failures</title><path d="${d}" stroke="${color}" opacity=".38" stroke-width="2" fill="none"/><path class="route" d="${d}" stroke="${color}" stroke-width="2" stroke-dasharray="5 7" fill="none"/><path d="M${u-50} ${v-5}l9 5-9 5" fill="none" stroke="${color}" stroke-width="2"/><g transform="translate(${mid} ${top})"><rect x="-70" y="-13" width="140" height="41" rx="6" fill="#101e29" stroke="#2a414d"/><text class="edge" text-anchor="middle" y="3">${e.Count} req · ${num(e.MS)} ms</text><text y="19" text-anchor="middle" style="fill:${e.Failed?'var(--danger)':'#94acb8'}">${num(100*e.Failed/e.Count)}% err</text></g></g>`
 }
 for(const s of state.Services){
 const [x,y]=points[s.Name],status=nodeStatus(s),color=status==='Healthy'?'#64e4c1':status==='Affected'?'#ffb56d':'#ff7881'
 nodes+=`<a href="#traces/${s.Name}" aria-label="${names[s.Name]} traces"><g transform="translate(${x} ${y})" style="color:${color}"><title>${s.Total} requests · ${s.Active} active · P95 ${num(s.P95)} ms · ${s.Dropped} dropped</title><circle r="40" fill="currentColor" opacity=".07"/><circle r="36" stroke="currentColor" stroke-opacity=".45" fill="#0e1c25"/><circle r="29" stroke="currentColor" fill="currentColor" fill-opacity=".09" stroke-width="1.6"/><g transform="translate(-14 -14)">${icon(s.Name,28)}</g><circle cx="24" cy="-22" r="6" fill="currentColor" stroke="#0c141e" stroke-width="3"/><text class="node" text-anchor="middle" y="60">${names[s.Name]}</text><text text-anchor="middle" style="fill:currentColor" y="79">${status==='Healthy'?'✓ ':'! '}${status}</text></g></a>`
 }
 return `<section class="panel topology">${title('nodes','Service topology',pill(state.Incident?'Incident active':healthy()?'All services up':'Service offline',state.Incident||!healthy()?'bad':''))}
 <div class="map"><svg viewBox="0 0 820 360" role="group" aria-label="Observed service connections">${terrain}<g transform="translate(41 43)"><text text-anchor="middle" y="-14">N</text><path fill="#96abba" d="M0-9 7 10 0 6-7 10Z"/></g>${paths}${nodes}${state.Edges.length?'':'<text x="410" y="34" text-anchor="middle">Run traffic to discover dependencies</text>'}</svg></div>
 <div class="legend"><span><i class="key ok"></i>Healthy</span><span><i class="key warn"></i>Affected</span><span><i class="key bad"></i>Suspected / offline</span><span class="mono">${state.Edges.length} edges · last 60s</span></div></section>`
}
function chart(label,key,unit,color,mul=1){
 const a=state.Trend.map(t=>t.Stats[0][key]*mul),max=Math.max(1,...a)*1.08
 const pts=a.map((n,i)=>num(300*(60-a.length+i)/59)+','+num(49-n/max*48)).join(' ')
 return `<div class="chart"><div class="row spread"><span class="muted">${label}</span><span class="num">${num(a.at(-1))} <small>${unit}</small></span></div>
 <svg class="plot" viewBox="0 0 300 52" preserveAspectRatio="none"><defs><linearGradient id="${key}" x2="0" y2="100%"><stop stop-color="${color}" stop-opacity=".32"/><stop offset="1" stop-color="${color}" stop-opacity=".01"/></linearGradient></defs><path d="M0 8H300M0 29H300M0 50H300" stroke="#293440" stroke-dasharray="3 4"/><polygon points="${300*(60-a.length)/59},50 ${pts} 300,50" fill="url(#${key})"/><polyline points="${pts}" stroke="${color}" fill="none" stroke-width="2" stroke-linejoin="round"/></svg></div>`
}
function mission(){
 const i=state.Incident,r=state.Run
 let events=[...state.Actions]
 if(r)events.push({Time:r.Start,Text:`${r.Kind} started · ${r.Total} orders`,Type:'Simulator'})
 if(r?.End)events.push({Time:r.End,Text:`${r.Success} succeeded · ${r.Failed} failed · ${num(r.P95)} ms P95`,Type:'Simulator'})
 if(i)events.push(...i.Events.map(e=>({...e,Type:'Incident'})))
 const rows=events.sort((a,b)=>b.Time-a.Time).slice(0,4).map(e=>`<div class="event"><time>${time(e.Time)}</time>${icon(e.Type==='Incident'?'alert':e.Type?'pulse':'lab')} ${e.Text}<span class="tag">${e.Type||'Operator'}</span></div>`).join('')
 view.innerHTML=`<div class="grid">${topology()}<section class="panel signals">${title('pulse','Gateway signals','<small>10s window</small>')}
 ${chart('Request rate','Rate','req/s','#64e4c1')}${chart('P95 latency','P95','ms','#94adff')}${chart('Error rate','ErrorRate','%','#ff9669',100)}</section></div>
 <div class="grid"><section class="panel">${title('clock','Recent events','<small>UTC</small>')}${rows||empty('play','Ready for traffic','Start a run to record requests and events.')}</section>
 <section class="panel">${title('investigation','Active incident',i?pill(i.Finding.Severity,'bad'):link('archive','Archive'))}
 ${i?`<div class="pad"><h3>${i.Finding.Category}</h3><p>${i.Finding.Summary}</p><div class="gap">${link('investigation','Investigate incident')}</div></div>`:empty('shield','No active incidents','Detection is monitoring incoming traces.')}</section></div>`
}

const scenarios={
 baseline:['shield','Healthy baseline','Clear all faults','',0,0,0],
 latency:['clock','Inventory latency','Delay stock checks','inventory',50,350,220],
 failure:['payment','Payment failure','Return HTTP 503','payment',1,100,100],
 offline:['offline','Service unavailable','Stop one process','inventory',0,0,0],
 timeout:['alert','Downstream timeout','Exceed 400 ms deadline','inventory',500,900,650],
 compound:['nodes','Compound incident','Slow stock + payment errors','inventory',150,350,200]
}
const input=(key,label,min,max,value)=>`<label>${label}<input id="${key}" type="number" required min="${min}" max="${max}" value="${value}" ${max?'':'disabled'}></label>`
function choices(){
 const [,,desc,t,lo,hi,val]=scenarios[selected]
 $('#choices').innerHTML=Object.entries(scenarios).map(([k,s])=>`<button data-do="select" data-key="${k}" class="${selected===k?'selected':''}">${icon(s[0])}<span>${s[1]}<small>${s[2]}</small></span></button>`).join('')
 $('#params').innerHTML=`<label>Target service<select id="target" ${selected==='offline'?'':'disabled'}><option value="${t}">${selected==='compound'?'Inventory + Payment':names[t]||'All services'}</option>${selected==='offline'?'<option value="payment">Payment</option>':''}</select></label>${input('seconds','Duration (s)',2,120,60)}${input('intensity',selected==='failure'?'Errors (%)':'Delay (ms)',lo,hi,val)}`
}
function lab(){
 if(first){
 view.innerHTML=`<div class="grid lab"><div class="stack"><section class="panel">${title('lab','Failure scenarios','<small>01 / CONTROL</small>')}<div class="pad"><div class="scenarios" id="choices"></div><div id="params" class="form gap"></div>
 <div class="row gap">${btn('apply','lab','Apply scenario','primary')}${btn('experiment','play','Apply & run')}</div></div></section>
 <section class="panel">${title('play','Traffic simulator','<small>02 / WORKLOAD</small>')}<div class="pad"><div class="form" id="config">${input('Total','Orders',1,1000,120)}${input('Clients','Clients',1,50,6)}${input('Rate','Rate (req/s)',1,150,12)}${input('Timeout','Timeout (ms)',100,3000,1500)}${input('Seed','Seed',0,1e9,42)}</div><div class="gap row">${btn('traffic','play','Run traffic','primary')}<small>POST /orders → API Gateway</small></div></div></section></div>
 <div class="stack" id="impact"></div></div>`
 choices()
 }
 const f=state.Fault,r=state.Run,i=state.Incident,s=state.Services[0]
 for(const k of ['experiment','traffic','apply'])$(`[data-do="${k}"]`).disabled=k==='apply'?busy():!!running()
 $('#impact').innerHTML=`<section class="panel">${title('pulse','Live impact',pill(busy()?'Recovering':i?'Degraded':f.Scenario?'Fault active':'Baseline',busy()?'warn':i?'bad':f.Scenario?'warn':''))}
 <div class="pad"><h3>${f.Scenario?scenarios[f.Scenario][1]+' · '+Math.max(0,Math.ceil((f.Until/1000-Date.now())/1000))+'s left':'No injected faults'}</h3><p>${f.Scenario?names[f.Target]+' · '+(f.Intensity?f.Intensity+(f.Scenario==='failure'?'%':' ms'):'Offline'):'Services are operating under normal controls.'}</p>
 <div class="gap">${counts({'Rate / s':num(s.Rate),'P95 ms':num(s.P95),Errors:num(s.ErrorRate*100)+'%'})}</div></div>
 ${state.Services.map(v=>`<div class="item">${icon(v.Name)} ${names[v.Name]}<small class="right">${v.Window} req · ${v.Dropped} drops</small><span class="${v.Healthy?'ok':'bad'}">${v.Healthy?'Up':'Down'}</span></div>`).join('')}</section>
 <section class="panel">${title('traces',r?r.Kind+' run':'Traffic run',link('traces','Explore traces'))}<div class="pad">
 ${r?`<div class="row spread"><span>${r.End?'Completed':'In progress'}</span><code>${r.Attempted} / ${r.Total}</code></div><progress max="${r.Total}" value="${r.Attempted}"></progress>${counts({Success:r.Success,Failed:r.Failed,Timeouts:r.Timeouts})}`:'Choose a workload and run traffic.'}</div></section>
 <section class="panel pad"><div class="row spread">${btn('verify','shield',busy()?'Verifying…':'Restore & verify','primary',!i||running())}${i?link('investigation','Investigate'):link('archive','History')}</div><p>Resolution requires four health checks and 12 fresh, complete requests below ${state.Limits.Latency} ms.</p></section>`
}
async function action(b){
 const cmd=b.dataset.do
 if(cmd==='select'){selected=b.dataset.key;choices();return}
 if(cmd==='search'){await search();return}
 if(cmd==='trace'){await openTrace(b.dataset.id);return}
 if(cmd==='span'){spanID=b.dataset.id;waterfall();return}
 if(!cmd)return
 if(['traffic','experiment','apply'].includes(cmd)){
 for(const el of document.querySelectorAll(cmd==='traffic'?'#config input':cmd==='apply'?'#params input':'.form input'))if(!el.reportValidity())return
 }
 b.disabled=true
 try{
 if(['apply','experiment'].includes(cmd))await api('fault',{Scenario:selected,Target:$('#target').value,Seconds:+$('#seconds').value,Intensity:+$('#intensity').value})
 if(['quick','traffic','experiment'].includes(cmd))await api('traffic',cmd==='quick'?{Total:120,Clients:6,Rate:12,Timeout:1500,Seed:42}:Object.fromEntries([...document.querySelectorAll('#config input')].map(x=>[x.id,+x.value])))
 if(['verify','reset'].includes(cmd))await api(cmd,{})
 notify(({verify:'Checking recovery with 12 orders',reset:'Faults cleared and services restored',apply:'Scenario applied'})[cmd]||'Traffic started')
 await refresh()
 }finally{b.disabled=false}
}
document.addEventListener('click',e=>{const b=e.target.closest('[data-do]');if(b)action(b).catch(e=>notify(e.message))})
function explorer(){
 view.innerHTML=`<div class="tools"><input aria-label="Trace ID" placeholder="Search trace ID or prefix" id="search"><select aria-label="Service" id="service"><option value="">All services</option>${Object.entries(names).map(([k,v])=>`<option value="${k}">${v}</option>`).join('')}</select><select aria-label="Status" id="status"><option value="">All statuses</option><option value="error">Failed</option><option value="ok">Successful</option><option value="slow">Slow</option><option value="incomplete">Incomplete</option></select>${btn('search','investigation','Search','primary')}</div><div class="grid traces gap"><section class="panel" id="results"></section><div class="stack" id="detail"></div></div>`
 if(Object.hasOwn(names,ref))$('#service').value=ref
 else if(ref)$('#search').value=ref
 $('#search').onkeydown=e=>{if(e.key==='Enter')search()}
 $('#service').onchange=$('#status').onchange=()=>search()
 search()
}
async function search(){
 const seq=++querySeq
 try{
 const rows=await api('traces?'+new URLSearchParams({id:$('#search').value.trim(),service:$('#service').value,status:$('#status').value}))
 if(page!=='traces'||seq!==querySeq)return
 $('#results').innerHTML=title('traces','Requests',`<small>${rows.length} shown</small>`)+`<div class="scroll">${rows.map(t=>`<button data-do="trace" data-id="${t.ID}" class="trace"><span class="row spread"><code>${t.ID.slice(0,13)}…</code><span class="mono ${t.Code===200?'ok':'bad'}">${t.Code||'Gap'}${t.Missing?' !':''}</span></span><span class="row spread"><time>${time(t.Start)}</time><small>${num(t.MS)} ms</small></span></button>`).join('')}</div>`
 if(rows.length)await openTrace(rows[0].ID)
 else $('#detail').innerHTML=empty('traces','No matching traces','Try another filter or run traffic in the lab.')
 }catch(e){notify(e.message)}
}
async function openTrace(id){
 const seq=++querySeq
 const rows=await api('traces?id='+id)
 if(page!=='traces'||seq!==querySeq)return
 trace=rows[0];if(!trace){notify('Trace expired');return}
 spanID=(trace.Spans.find(s=>s.Error&&s.Kind==='client'&&s.Peer!=='order')||trace.Spans[0]).ID
 for(const el of document.querySelectorAll('.trace'))el.classList.toggle('selected',el.dataset.id===id)
 waterfall()
}
function waterfall(){
 const t=trace,sp=t.Spans.find(s=>s.ID===spanID),spanTime=Math.max(1,t.End-t.Start)
 const map=new Map(t.Spans.map(s=>[s.ID,s]))
 function row(s){
 let depth=0,parent=s.Parent
 while(map.has(parent)&&depth<t.Spans.length){depth++;parent=map.get(parent).Parent}
 return `<button class="span ${s.ID===spanID?'selected':''}" data-do="span" data-id="${s.ID}"><span style="padding-left:${depth*12}px">${depth?'└ ':''}${s.Kind==='client'?'→ '+s.Peer:names[s.Service]} <small class="${s.Error?'bad':''}">${s.Code}</small></span><div class="track"><div class="bar" style="left:${(s.Start-t.Start)*100/spanTime}%;width:${(s.End-s.Start)*100/spanTime}%;color:var(--${s.Error?'danger':s.Kind==='client'?'blue':'mint'})"></div></div><span style="text-align:right">${num(s.MS,2)} ms</span></button>`
 }
 $('#detail').innerHTML=`<section class="panel">${title('traces','Span waterfall',pill(t.Code+' · '+(t.Error||'OK'),t.Error?'bad':''))}
 <div class="item"><code class="tag">${t.ID}</code><small class="right">${t.Spans.length} spans</small></div>
 ${t.Missing?`<div class="pad warn">Missing · ${t.Missing.join(', ')}</div>`:''}
 <div class="overflow"><div class="scale"><span>Service / HTTP</span><div class="row spread"><span>0 ms</span><span>${num(spanTime/2000)}</span><span>${num(spanTime/1000)} ms</span></div><span style="text-align:right">Duration</span></div>
 ${t.Spans.map(row).join('')}</div><div class="details pad">${Object.entries({Operation:sp.Op,'Span ID':sp.ID,'Parent ID':sp.Parent||'Root',Kind:sp.Kind,Dependency:sp.Peer||'—',Error:sp.Error||'None'}).map(([k,v])=>`<div><small>${k}</small><br>${v}</div>`).join('')}</div></section>
 <section class="panel">${title('archive','Correlated logs','<small>UTC</small>')}${t.Logs.slice().reverse().map(l=>`<div class="log"><time>${time(l.Time)}</time><span class="${l.Error?'bad':'ok'}">${l.Severity}</span><span>${l.Service}</span><span>${l.Message} ${l.Error}</span></div>`).join('')}</section>`
}
async function investigation(){
 let i=state.Incident
 if((ref&&String(i?.ID)!==ref)||!i){
 if(!first&&!document.querySelector('#view [data-do=verify]'))return
 const list=await api('incidents')
 if(page!=='investigation')return
 i=ref?list.find(it=>String(it.ID)===ref):list[0]
 }
 if(!i){view.innerHTML=empty('shield','No incidents recorded',link('lab','Run a scenario'));return}
 const f=i.Finding,r=i.Recovery,done=i.Status==='Resolved'
 const events=[...(f.Events||[]),...i.Events].sort((a,b)=>a.Time-b.Time)
 view.innerHTML=`<div class="grid case"><div class="stack">
 <section class="panel">${title('alert','Incident · '+time(i.ID)+' UTC',pill(i.Status,done?'':busy()?'warn':'bad'))}
 <div class="pad"><div class="row"><span class="${f.Severity==='Critical'?'bad':'warn'}">${f.Severity}</span><h3>${f.Category}</h3></div>
 <p>${f.Affected.map(k=>names[k]).join(' / ')}</p>
 <div class="gap">${counts({'Observed':f.Count,'Failed':f.Failed,'P95 ms':num(f.P95),'Slow':f.Slow,'Timeouts':f.Timeout,'Incomplete':f.Incomplete})}</div></div></section>
 <section class="panel">${title('nodes','Root-cause evidence','<small>Ranked findings</small>')}<div class="pad"><h3>${f.Summary}</h3></div>
 ${(f.Candidates||[]).map((c,j)=>`<div class="pad border"><div class="row spread"><h2>${j+1}. ${names[c.Service]}</h2>${pill(c.Level,'warn')}</div><div class="routeText">${c.Path||'Health probes only'}</div>
 ${[[c.Slow,'slow responses'],[c.Local,'local errors'],[c.Timeout,'client timeouts'],[c.Connection,'connection failures'],[c.Unavailable,'failed probes']].filter(([n])=>n).map(([n,label])=>n+' '+label).join(' · ')}
 ${c.Peak?`<p>Peak ${num(c.Peak)} ms · ${c.Reference?'Healthy P95 '+num(c.Reference)+' ms':'No reference'}</p>`:''}
 ${c.Trace?`<div class="gap">${link('traces/'+c.Trace,'Inspect trace '+c.Trace.slice(0,12))}</div>`:''}</div>`).join('')}
 <div class="pad border"><h3>Limits of the evidence</h3><p>${(f.Missing||[]).join(' ')} Timing and dependency order support a hypothesis. Shared resource contention can also delay services.</p></div></section></div>
 <div class="stack"><section class="panel">${title('shield','Recovery',report(i.ID))}<div class="pad">${r?`<h3 class="${done?'ok':'warn'}">${i.Verified} / ${r.Total} verified · ${num(i.VerificationMS/1000,2)} s</h3><p>${i.Health.filter(h=>h.Healthy).length}/4 services up · ${r.Failed} errors · Client P95 ${num(r.P95)} ms</p>`:'Clear faults and restore services, then verify with fresh orders.'}
 ${!done?`<div class="gap">${btn('verify','shield','Restore & verify','primary',running())}</div>`:''}</div></section>
 <section class="panel">${title('clock','Incident timeline','<small>UTC</small>')}<div class="timeline">${events.map(e=>`<div class="step ${e.Trace?'measured':''}"><time>${time(e.Time)}</time>${e.Trace?link('traces/'+e.Trace,e.Text):e.Text}</div>`).join('')}</div></section></div></div>`
}
async function showArchive(){
 ;[archive,runs]=await Promise.all([api('incidents'),api('runs')])
 if(page!=='archive')return
 view.innerHTML=`<div class="tools"><input id="find" placeholder="Search service, incident ID or finding" aria-label="Search archive"><select id="filter" aria-label="Incident state"><option value="">All incidents</option><option>Resolved</option><option>Open</option></select></div>
 <section class="panel gap">${title('archive','Investigation history',`<small>${archive.length} incident${archive.length===1?"":"s"}</small>`)}<div id="records"></div></section>
 <section class="panel gap">${title('pulse','Workload benchmarks','<small>Last 100 runs</small>')}<div class="overflow"><table><thead><tr>${['Start UTC','Run','Orders','Clients','Passed','Failed','Timeouts','Req/s','P50 ms','P95 ms','Complete'].map(k=>`<th>${k}</th>`).join('')}</tr></thead><tbody>${runs.map(r=>`<tr>${[time(r.Start),r.Kind,r.Total,r.Clients,r.Success,r.Failed,r.Timeouts,num(r.Throughput),num(r.Median),num(r.P95),r.Complete+'/'+r.Total].map(v=>`<td>${v}</td>`).join('')}</tr>`).join('')}</tbody></table></div></section>`
 $('#find').oninput=$('#filter').onchange=records;records()
}
function records(){
 const term=$('#find').value.toLowerCase(),filter=$('#filter').value
 $('#records').innerHTML=archive.filter(i=>(!filter||(filter==='Resolved')===(i.Status==='Resolved'))&&(i.ID+' '+JSON.stringify(i.Finding)).toLowerCase().includes(term)).map(i=>`<div class="archive"><a href="#investigation/${i.ID}"><code>${date(i.ID)} · ${time(i.ID)}</code><p class="mono">#${i.ID}</p></a><a href="#investigation/${i.ID}"><h3>${i.Finding.Category}</h3><p>${i.Finding.Summary}</p></a><div>${pill(i.Status,i.Status==='Resolved'?'':'warn')}<p>${i.Verified} verified</p></div>${report(i.ID)}</div>`).join('')||empty('archive','No matching incidents',link('lab','Start an experiment'))
}
window.addEventListener('hashchange',navigate)
navigate();refresh();setInterval(refresh,1000)
