'use strict';
const $ = id => document.getElementById(id);
const modal = document.querySelector('dialog');
const namespace = decodeURIComponent(location.pathname.split('/')[3]);
const print = x => JSON.stringify(x, null, 2);
$('scope').textContent = namespace;
let draft, selected, manifests = [], overlay = [], preview;
async function api(path, body) {
  const options = body ? {method:'POST', headers:{'Content-Type':'application/json',
    'Idempotency-Key':crypto.randomUUID(), 'X-CSRF-Token':$('csrf').value}, body:JSON.stringify(body)} : {};
  const res = await fetch('../'+path, options);
  if (res.status === 401 || res.status === 403 || res.redirected) clearPack();
  const data = await res.json();
  if (!res.ok) throw Error(res.status+' '+(data.code || print(data.diagnostics)));
  return data;
}
function action(fn) {
  return async () => {
    $('error').textContent = '';
    try { await fn(); }
    catch (e) {
      $('status').textContent = 'Review required';
      $(modal.open ? 'error' : 'report').textContent = e.message;
    }
  };
}
function button(label, fn) {
  const el = document.createElement('button');
  el.textContent = label;
  el.onclick = action(fn);
  return el;
}
function resetPreview() {
  preview = null;
  $('apply').disabled = true;
  $('report').textContent = '';
}
function stage(op) {
  const ops = JSON.parse($('ops').value);
  ops.push(op);
  $('ops').value = print(ops);
  resetPreview();
}
function choose(node) {
  selected = node;
  for (const b of document.querySelectorAll('.node')) b.classList.toggle('selected', b.dataset.id === node.id);
  const spec = manifests.find(m => m.name+'@'+m.version === node.uses);
  $('details').textContent = print({node,inputs:spec?.inputs,outputs:spec?.outputs});
  $('fields').replaceChildren();
  if (draft.evidence) return;
  for (const [field,value] of Object.entries(node.bind || {})) {
    const label = document.createElement('label'), input = document.createElement('input');
    label.textContent = field+' · '+(spec?.inputs.properties[field]?.type || 'JSON');
    input.value = print(value);
    label.append(input);
    $('fields').append(label,button('Stage binding',()=>stage({op:'setBinding',id:node.id,field,value:JSON.parse(input.value)})));
  }
  for (const [outcome,target] of Object.entries(node.edges)) {
    const select = document.createElement('select');
    select.setAttribute('aria-label',outcome+' destination');
    for (const n of draft.graph.nodes) select.add(new Option(n.id,n.id,false,n.id===target));
    $('fields').append(select,button('Redirect '+outcome,()=>stage({op:'redirectEdge',source:node.id,outcome,oldTarget:target,target:select.value})));
  }
}
function draw() {
  const canvas = $('canvas'), pos = draft.layout.positions ||= {};
  const nodes = draft.graph.nodes;
  const svg = document.createElementNS('http://www.w3.org/2000/svg','svg');
  canvas.replaceChildren(svg);
  canvas.style.transform = 'scale('+($('zoom').value)+')';
  nodes.forEach((n,i)=>{if(!Object.hasOwn(pos,n.id)) pos[n.id]=[32+260*(i%2),36+148*Math.floor(i/2)];});
  const dx = 30-Math.min(0,...nodes.map(n=>pos[n.id][0]));
  const dy = 30-Math.min(0,...nodes.map(n=>pos[n.id][1]));
  function wire(from,to,label,data) {
    if (!Object.hasOwn(pos,to)) return;
    const a=pos[from], b=pos[to];
    const x=a[0]+dx+87, y=a[1]+dy+76, u=b[0]+dx+87, v=b[1]+dy;
    const path=document.createElementNS(svg.namespaceURI,'path');
    path.setAttribute('d','M'+x+' '+y+' C'+x+' '+(y+50)+' '+u+' '+(v-50)+' '+u+' '+v+' m-4 -6 l4 6 4 -6');
    path.setAttribute('stroke',data?'#8150a5':'#187061');
    path.setAttribute('stroke-width','2');
    if(data) path.setAttribute('stroke-dasharray','4 4');
    path.setAttribute('fill','none');
    const text=document.createElementNS(svg.namespaceURI,'text');
    text.setAttribute('x',x+5); text.setAttribute('y',y+(data?34:17));
    text.textContent=label;
    svg.append(path,text);
  }
  for (const n of nodes) {
    const [x,y]=pos[n.id];
    const visits=overlay.filter(v=>v.node===n.id);
    const ports=Object.keys(n.edges);
    const title=n.id+' · '+n.kind+'\n'+(n.uses||n.sourceType||n.outcome||'')+'\n'+
      (visits.at(-1)?.state || ports.length+' out · '+ports.join(', '));
    const b=button(title,()=>choose(n));
    b.dataset.id=n.id; b.className='node'; b.title=title;
    b.style.left=x+dx+'px'; b.style.top=y+dy+'px';
    b.onkeydown=e=>{
      const move={ArrowLeft:[-12,0],ArrowRight:[12,0],ArrowUp:[0,-12],ArrowDown:[0,12]}[e.key];
      if(!move) return;
      e.preventDefault();
      pos[n.id]=[x+move[0],y+move[1]];
      resetPreview(); draw();
      canvas.querySelector('[data-id="'+n.id+'"]').focus();
    };
    canvas.append(b);
    for(const [port,to] of Object.entries(n.edges)) wire(n.id,to,port,false);
    for(const [field,val] of Object.entries(n.bind||{})) {
      const match=typeof val==='string' && val.match(/^\$nodes\.([a-z0-9_]+)\./);
      if(match) wire(match[1],n.id,field,true);
    }
  }
  if(nodes.length) choose(nodes.find(n=>n.id===selected?.id)||nodes[0]);
  else { $('fields').replaceChildren(); $('details').textContent=''; selected=null; }
}
function load(d) {
  clearInspection();
  draft=d; overlay=[]; selected=null; resetPreview();
  $('draft').value=d.id; $('ops').value='[]'; $('zoom').value=d.layout.zoom||1;
  $('title').textContent=(d.graph.name||'Import')+' · v'+d.revision+' · Disabled';
  $('status').textContent='Draft loaded';
  $('timeline').textContent='';
  $('proposal').textContent='';
  $('report').textContent=d.evidence?print(d.evidence.diagnostics):'';
  draw();
}
let packGeneration = 0, insertedInstruction;
let inspectionGeneration = 0;
function clearInspection() {
  inspectionGeneration++;
  $('timeline').textContent='';
  if (overlay.length) {
    overlay=[];
    if (draft) draw();
  }
}
$('run').oninput = clearInspection;
function clearPack() {
  clearInspection();
  packGeneration++;
  $('domainPack').hidden = true;
  $('packTitle').textContent = '';
  $('suggestions').replaceChildren();
  if ($('instruction').value === insertedInstruction) $('instruction').value = '';
  insertedInstruction = undefined;
}
$('instruction').oninput = () => { insertedInstruction = undefined; };
$('csrf').oninput = clearPack;
$('signin').onclick = clearPack;
window.addEventListener('pagehide', clearPack);

function showPack(pack) {
  const text = value => typeof value === 'string' && value.trim().length > 0;
  const field = $('instruction');
  if (!pack || ![pack.id, pack.version, pack.title].every(text) ||
      !Array.isArray(pack.suggestions) || !pack.suggestions.length ||
      !pack.suggestions.every(s => text(s?.label) && text(s.instruction) &&
        s.instruction.length <= field.maxLength)) return;

  $('packTitle').textContent = pack.title;
  for (const {label, instruction} of pack.suggestions) {
    const b = document.createElement('button');
    b.type = 'button';
    b.textContent = label;
    b.onclick = () => {
      if (!$('suggestions').contains(b)) return;
      field.value = instruction;
      insertedInstruction = field.value;
      field.focus();
    };
    $('suggestions').append(b);
  }
  $('domainPack').hidden = false;
}
async function palette() {
  clearPack();
  const generation = packGeneration;
  const data=await api('capabilities');
  if (generation !== packGeneration) return;
  $('palette').replaceChildren(); manifests=[];
  for(const {package:pkg} of data.items) for(const m of pkg.manifests) {
    manifests.push(m);
    const text=m.name+'\n'+m.inputs.type+' · '+m.effect+'\n'+pkg.isolation+'\n'+pkg.cost;
    const b=button(text,()=>{
      $('details').textContent=print(m);
      if(!selected || draft.evidence || !m.name.startsWith('text.')) return;
      const incoming=[];
      for(const n of draft.graph.nodes) for(const [outcome,to] of Object.entries(n.edges))
        if(to===selected.id) incoming.push({source:n.id,outcome});
      if(!incoming.length) throw Error('Choose a destination with an incoming edge.');
      stage({op:'insertBefore',id:selected.id,incoming,node:{id:'step_'+crypto.randomUUID().slice(0,8),
        kind:'task',uses:m.name+'@'+m.version,edges:{ok:selected.id},bind:{text:'$input.text'}}});
    });
    $('palette').append(b);
  }
  showPack(data.domainPack);
  $('status').textContent=manifests.length+' capabilities installed';
}
$('refresh').onclick=action(palette);
$('open').onclick=action(async()=>load(await api('drafts/'+encodeURIComponent($('draft').value))));
$('new').onclick=action(async()=>{
  const graph={apiVersion:'wf/v1',kind:'Workflow',namespace,name:'untitled',version:'1.0.0',start:'split',
    nodes:[{id:'split',kind:'fork',pair:'join',edges:{left:'echo',right:'count'}},
      {id:'echo',kind:'task',uses:'text.echo@1.0.0',bind:{text:'$input.text'},edges:{ok:'join'}},
      {id:'count',kind:'task',uses:'text.length@1.0.0',bind:{text:'$input.text'},edges:{ok:'join'}},
      {id:'join',kind:'join',pair:'split',edges:{ok:'done'}},
      {id:'done',kind:'end',edges:{},outcome:'COMPLETED',bind:{text:'$nodes.echo.output.text',length:'$nodes.count.output.length'}}]};
  const positions={split:[150,0],echo:[0,140],count:[300,140],join:[150,280],done:[150,420]};
  load(await api('drafts',{graph,layout:{positions}}));
});
$('zoom').oninput=()=>{if(draft){draft.layout.zoom=Number($('zoom').value);resetPreview();draw();}};
$('ops').oninput=resetPreview;
function patch() {
  return {baseRevision:draft.revision,operations:JSON.parse($('ops').value),layout:draft.layout};
}
$('preview').onclick=action(async()=>{
  resetPreview();
  const current=draft, body=patch(), key=print(body);
  const result=await api('drafts/'+draft.id+'/patch',{...body,preview:true});
  if(current!==draft || key!==print(patch())) return;
  preview=key; $('apply').disabled=false;
  $('report').textContent=print({diff:result.diff,graph:result.graph});
});
$('apply').onclick=action(async()=>{
  if(!preview || preview!==print(patch())) return;
  $('apply').disabled=true;
  load(await api('drafts/'+draft.id+'/patch',patch()));
});
$('inspect').onclick=action(async()=>{
  clearInspection();
  const generation=inspectionGeneration, id=$('run').value, current=draft;
  const run=await api('studio/runs/'+encodeURIComponent(id));
  if (generation!==inspectionGeneration || current!==draft || id!==$('run').value) return;
  $('timeline').textContent=print(run);
  if(draft){overlay=run.digest===draft.digest?run.visits:[];draw();}
});
$('close').onclick=()=>modal.close();
function dialog(title,source) {
  $('heading').textContent=title;
  $('source').hidden=!source; $('packages').replaceChildren();
  modal.showModal();
}
$('registry').onclick=action(async()=>{
  const data=await api('registry');
  dialog('Signed packages',false);
  for(const item of data.items){
    const info=document.createElement('pre');
    info.textContent=print(item); $('packages').append(info);
    for (const m of item.package.manifests) {
      const label=document.createElement('label'), candidate=document.createElement('textarea'), output=document.createElement('pre');
      label.textContent='Proposed '+m.name+' manifest'; candidate.value=print(m); candidate.rows=4;
      label.append(candidate);
      $('packages').append(label,button('Check compatibility',async()=>{
        const diff=await api('registry/compare',{digest:item.package.digest,capability:m.name+'@'+m.version,candidate:JSON.parse(candidate.value)});
        output.textContent=diff.compatible?'Contract unchanged':'Incompatible fields · '+diff.incompatible.join(', ');
      }),output);
    }
    if(item.status==='PUBLISHED') $('packages').append(button('Install package',async()=>{
      await api('registry',{action:'install',digest:item.package.digest});
      modal.close();await palette();
    }));
  }
});
$('import').onclick=()=>dialog('Import for review',true);
$('submit').onclick=action(async()=>{
  const source=$('json').value; $('json').value='';
  const result=await api('drafts/import',{format:$('format').value,source});
  modal.close();load(result);
});

$('propose').onclick=action(async()=>{
  if (!draft || draft.evidence) throw Error('Open a native draft first.');
  if (JSON.parse($('ops').value).length) throw Error('Review or clear the staged operations first.');
  const current=draft, instruction=$('instruction').value;
  $('proposal').textContent='';
  const result=await api('drafts/'+draft.id+'/design',{baseRevision:draft.revision,instruction});
  if (draft!==current || instruction!==$('instruction').value || JSON.parse($('ops').value).length) return;
  if (result.status==='PROPOSED') {
    resetPreview();
    $('ops').value=print(result.operations);
    $('status').textContent='Proposal staged. Preview the diff before applying.';
  }
  $('proposal').textContent=print({status:result.status,rule:result.rule,diagnostics:result.diagnostics,
    simulated:result.simulation?.status,costMicroUSD:result.costMicroUSD,diff:result.diff});
});
