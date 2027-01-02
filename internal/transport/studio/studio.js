'use strict';
const $ = id => document.getElementById(id);
const modal = document.querySelector('dialog');
const namespace = decodeURIComponent(location.pathname.split('/')[3]);
const print = x => JSON.stringify(x, null, 2);
$('scope').textContent = namespace;
let draft, selected, manifests = [], overlay = [], preview, problems = [], stagedNodes = [];
let editorEpoch=0, sessionEpoch=0, panelEpoch=0, savedDraft, cleanLayout;
const pendingKeys=new Map();
async function api(path, body, key) {
  const session=sessionEpoch;
  const options = body ? {method:'POST', headers:{'Content-Type':'application/json',
    'Idempotency-Key':key || crypto.randomUUID(), 'X-CSRF-Token':$('csrf').value}, body:JSON.stringify(body)} : {};
  const res = await fetch('../'+path, options);
  if (session!==sessionEpoch) throw Error('Session changed');
  if (res.status === 401 || res.status === 403 || res.redirected) {
    // A registry or inspection refusal need not revoke draft editing.
    // Re-check both scope and draft with the current session before retaining edits.
    const current=draft;
    if (res.status===403 && !res.redirected && current) {
      clearInspection();
      $('packs').hidden=true;
      panelEpoch++;
      if(modal.open) modal.close();
      $('refresh').focus();
      $('packages').replaceChildren();
      let authorized=false;
      try {
        const check=await fetch('../drafts/'+encodeURIComponent(current.id),{cache:'no-store',redirect:'error'});
        authorized=check.ok && (await check.json()).id===current.id;
      } catch {}
      if(session!==sessionEpoch || current!==draft) throw Error('Session changed');
      if(authorized) throw Error('Action denied. Your draft edits are still available.');
    }
    signOut();
    $('signin').focus();
    throw Error('Reconnect to load your authorized workspace.');
  }
  const data = await res.json();
  if (session!==sessionEpoch) throw Error("Session changed");
  if (!res.ok) {
    const failure=Error(res.status+' '+(data.code || print(data.diagnostics)));
    if (Array.isArray(data.diagnostics)) failure.diagnostics=data.diagnostics;
    throw failure;
  }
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
// The problems of the last preview stay marked while fixes are staged. The
// next preview, another draft or a sign-out replaces them. Marking changes
// the nodes and fields in place, so a value being typed and the focus stay.
const problemsOf = id => problems.filter(d => d.node === id);
// The part of a pointer after /nodes/N. The candidate orders nodes by ID, so N is not a position in the draft.
const problemPlace = d => String(d.pointer).replace(/^\/nodes\/\d+/, '');
// The names under /bind: the field, then where in its value the problem is.
function problemPath(d) {
  const place = problemPlace(d);
  return place.startsWith('/bind/') ? place.slice(6).split('/').map(v => v.replace(/~1/g,'/').replace(/~0/g,'~')) : [];
}
const problemField = d => problemPath(d)[0] ?? null;
const problemText = d => (Object.hasOwn(d,'staged') ? 'Staged '+JSON.stringify(d.staged)+': ' : '')+
  (problemPath(d).length > 1 ? problemPath(d).slice(1).join('/')+': ' : '')+
  d.message+(d.legal?.length ? ' (expected '+d.legal.join(', ')+')' : '');
function nodeTitle(n) {
  const ports = Object.keys(n.edges), wrong = problemsOf(n.id).length;
  return n.id+' · '+n.kind+(stagedNodes.includes(n) ? ' · staged' : '')+'\n'+(n.uses||n.sourceType||n.outcome||'')+'\n'+
    (wrong ? wrong+(wrong>1 ? ' problems' : ' problem')+' in preview' :
     overlay.filter(v=>v.node===n.id).at(-1)?.state || ports.length+' out · '+ports.join(', '));
}
function markNode(b, n) {
  b.textContent = b.title = nodeTitle(n);
  b.classList.toggle('problem', problemsOf(n.id).length > 0);
}
function markFields() {
  const fields = $('fields');
  for (const el of fields.querySelectorAll('.problem')) el.remove();
  for (const input of fields.querySelectorAll('[aria-invalid]')) {
    input.removeAttribute('aria-invalid');
    input.removeAttribute('aria-describedby');
  }
  if (!selected || !draft || draft.evidence) return;
  const inputs = new Map();
  for (const label of fields.querySelectorAll('label[data-field]')) inputs.set(label.dataset.field, label);
  // A problem with no field here: the whole bind, an input that is not bound, an edge.
  const rest = document.createElement('ul');
  rest.className = 'problem';
  problemsOf(selected.id).forEach((d, i) => {
    const label = inputs.get(problemField(d));
    const text = document.createElement(label ? 'small' : 'li');
    if (!label) {
      text.textContent = (problemPlace(d).slice(1) || 'node')+': '+problemText(d);
      rest.append(text);
      return;
    }
    const input = label.querySelector('input');
    text.className = 'problem';
    text.id = 'problem-'+i;
    text.textContent = problemText(d);
    input.setAttribute('aria-invalid','true');
    input.setAttribute('aria-describedby',((input.getAttribute('aria-describedby') || '')+' '+text.id).trim());
    label.append(text);
  });
  if (rest.childElementCount) fields.prepend(rest);
}
// The value each staged operation leaves in a field, as the server applies
// them: a removed node takes its staged values with it, and a node that is
// added brings its own.
function stagedValues(ops) {
  const values = new Map(), key = (id, field) => JSON.stringify([id, field]);
  for (const o of Array.isArray(ops) ? ops : []) {
    if (o?.op === 'setBinding') values.set(key(o.id, o.field), o.value);
    else if (o?.op === 'removeNode') {
      for (const k of [...values.keys()]) if (JSON.parse(k)[0] === o.id) values.delete(k);
    } else if ((o?.op === 'addNode' || o?.op === 'insertBefore') && o.node && typeof o.node.bind === 'object') {
      for (const [field, value] of Object.entries(o.node.bind || {})) values.set(key(o.node.id, field), value);
    }
  }
  return {has:(id, field) => values.has(key(id, field)), get:(id, field) => values.get(key(id, field))};
}
// The nodes the staged operations add, as they are after every operation.
function stagedAdditions(ops) {
  const added = new Map();
  for (const o of Array.isArray(ops) ? ops : []) {
    const n = o?.node;
    if ((o?.op === 'addNode' || o?.op === 'insertBefore') && typeof n?.id === 'string' && n.edges && typeof n.edges === 'object')
      added.set(n.id, structuredClone(n));
    else if (o?.op === 'removeNode') added.delete(o.id);
    else if (o?.op === 'setBinding' && added.has(o.id)) (added.get(o.id).bind ||= {})[o.field] = o.value;
  }
  return [...added.values()];
}
// A node with problems that exists only in the staged operations is drawn
// under the draft's nodes, so that its problems have a node and fields to be
// marked on. It is not part of the draft or of its layout.
function drawStaged() {
  const canvas = $('canvas');
  // A node that stays keeps its button, and with it the focus.
  const old = new Map([...canvas.querySelectorAll('.node.staged')].map(b => [b.dataset.id, b]));
  const pos = draft?.layout.positions || {}, at = (draft?.graph.nodes || []).map(n => pos[n.id]).filter(Boolean);
  const dx = 30-Math.min(0,...at.map(v => v[0])), dy = 30-Math.min(0,...at.map(v => v[1]));
  const top = Math.max(-112,...at.map(v => v[1]))+148;
  (draft ? stagedNodes : []).forEach((n, i) => {
    const b = old.get(n.id) || document.createElement('button');
    old.delete(n.id);
    b.onclick = action(()=>choose(n));
    b.dataset.id = n.id; b.className = 'node staged'; markNode(b, n);
    b.classList.toggle('selected', selected?.id === n.id);
    b.style.left = 32+dx+200*i+'px'; b.style.top = top+dy+'px';
    if (!b.isConnected) canvas.append(b);
  });
  for (const b of old.values()) b.remove();
}
function showProblems(list, ops) {
  // The inspector shows the draft. Name the staged value a problem is about.
  const staged = stagedValues(ops);
  problems = list.map(d => staged.has(d.node, problemField(d)) ? {...d, staged:staged.get(d.node, problemField(d))} : d);
  stagedNodes = [];
  if (!draft) return;
  const known = id => draft.graph.nodes.some(n => n.id === id);
  stagedNodes = stagedAdditions(ops).filter(n => !known(n.id) && problemsOf(n.id).length);
  for (const b of document.querySelectorAll('.node:not(.staged)')) {
    const n = draft.graph.nodes.find(n => n.id === b.dataset.id);
    if (n) markNode(b, n);
  }
  drawStaged();
  // The inspector is on a staged node. If the node is in this answer too, the
  // inspector stays as it is, with what is being typed in it. If it is gone,
  // the inspector moves to a node of the draft.
  if (selected && !known(selected.id)) {
    const same = stagedNodes.find(n => n.id === selected.id);
    if (same) selected = same;
    else if (draft.graph.nodes.length) return choose(draft.graph.nodes[0]);
  }
  markFields();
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
    label.dataset.field = field;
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
  markFields();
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
    const b=button('',()=>choose(n));
    b.dataset.id=n.id; b.className='node'; markNode(b,n);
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
  drawStaged();
  if(nodes.length) choose(nodes.find(n=>n.id===selected?.id)||stagedNodes.find(n=>n.id===selected?.id)||nodes[0]);
  else { $('fields').replaceChildren(); $('details').textContent=''; selected=null; }
}
function load(d) {
  editorEpoch++; panelEpoch++;
  if(modal.open) modal.close();
  savedDraft=structuredClone(d);
  $('versions').disabled=!!d.evidence;
  clearInspection();
  draft=d; overlay=[]; selected=null; problems=[]; stagedNodes=[]; resetPreview();
  $('draft').value=d.id; $('ops').value='[]'; $('zoom').value=d.layout.zoom||1;
  $('title').textContent=(d.graph.name||'Import')+' · v'+d.revision+' · Disabled';
  $('status').textContent='Draft loaded';
  $('timeline').textContent='';
  $('proposal').textContent='';
  $('report').textContent=d.evidence?print(d.evidence.diagnostics):'';
  draw();
  cleanLayout=print(d.layout);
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
function signOut(keepInput=false) {
  if (keepInput!==true) $('csrf').value='';
  sessionEpoch++; editorEpoch++; panelEpoch++;
  draft=savedDraft=selected=undefined; overlay=[]; manifests=[]; problems=[]; stagedNodes=[];
  clearPack(); resetPreview(); pendingKeys.clear();
  if (modal.open) modal.close();
  for (const id of ['canvas','palette','packages','fields']) $(id).replaceChildren();
  for (const id of ['title','details','proposal','heading','error','status']) $(id).textContent='';
  for (const id of ['draft','run','json','instruction']) $(id).value='';
  $('ops').value='[]';
  $('versions').disabled=true;
}
function clearPack() {
  $('packs').hidden=true;
  $('versions').hidden=true;
  clearInspection();
  packGeneration++;
  $('domainPack').hidden = true;
  $('packTitle').textContent = '';
  $('suggestions').replaceChildren();
  if ($('instruction').value === insertedInstruction) $('instruction').value = '';
  insertedInstruction = undefined;
}
$('instruction').oninput = () => { insertedInstruction = undefined; };
$('csrf').oninput = () => signOut(true);
$('signin').onclick = signOut;
window.addEventListener('pagehide', signOut);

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
  $('versions').hidden=data.workflowVersions!==true;
  $('packs').hidden=data.packManagement!==true;
  showPack(data.domainPack);
  $('status').textContent=manifests.length+' capabilities installed';
}
$('refresh').onclick=action(palette);
async function changeDraft(path,body) {
  const epoch=++editorEpoch;
  panelEpoch++;
  const request=body && path+print(body);
  if(request && !pendingKeys.has(request)) pendingKeys.set(request,crypto.randomUUID());
  const result=await api(path,body,request ? pendingKeys.get(request) : undefined);
  if(request) pendingKeys.delete(request);
  if(epoch===editorEpoch) load(result);
}
$('draft').oninput=()=>{editorEpoch++;};
$('open').onclick=action(()=>changeDraft('drafts/'+encodeURIComponent($('draft').value)));
$('new').onclick=action(async()=>{
  const graph={apiVersion:'wf/v1',kind:'Workflow',namespace,name:'untitled',version:'1.0.0',start:'split',
    nodes:[{id:'split',kind:'fork',pair:'join',edges:{left:'echo',right:'count'}},
      {id:'echo',kind:'task',uses:'text.echo@1.0.0',bind:{text:'$input.text'},edges:{ok:'join'}},
      {id:'count',kind:'task',uses:'text.length@1.0.0',bind:{text:'$input.text'},edges:{ok:'join'}},
      {id:'join',kind:'join',pair:'split',edges:{ok:'done'}},
      {id:'done',kind:'end',edges:{},outcome:'COMPLETED',bind:{text:'$nodes.echo.output.text',length:'$nodes.count.output.length'}}]};
  const positions={split:[150,0],echo:[0,140],count:[300,140],join:[150,280],done:[150,420]};
  await changeDraft('drafts',{graph,layout:{positions}});
});
$('zoom').oninput=()=>{if(draft){draft.layout.zoom=Number($('zoom').value);resetPreview();draw();}};
$('ops').oninput=resetPreview;
function patch() {
  return {baseRevision:draft.revision,operations:JSON.parse($('ops').value),layout:draft.layout};
}
$('preview').onclick=action(async()=>{
  resetPreview();
  const current=draft, body=patch(), key=print(body);
  // An answer is for this draft and these operations, or it is dropped: the
  // operations may have changed, or be half typed, while it was on its way.
  const stale=()=>{
    if(current!==draft) return true;
    try { return key!==print(patch()); } catch { return true; }
  };
  let result;
  try { result=await api('drafts/'+draft.id+'/patch',{...body,preview:true}); }
  catch (e) {
    if(stale()) return;
    // Mark every problem on its node and field. The report still lists them all.
    showProblems(e.diagnostics || [], body.operations);
    throw e;
  }
  if(stale()) return;
  showProblems([]);
  preview=key; $('apply').disabled=false;
  $('report').textContent=print({diff:result.diff,graph:result.graph});
});
$('apply').onclick=action(async()=>{
  if(!preview || preview!==print(patch())) return;
  $('apply').disabled=true;
  await changeDraft('drafts/'+draft.id+'/patch',patch());
});
$('inspect').onclick=action(async()=>{
  clearInspection();
  const generation=inspectionGeneration, id=$('run').value, current=draft;
  const run=await api('studio/runs/'+encodeURIComponent(id));
  if (generation!==inspectionGeneration || current!==draft || id!==$('run').value) return;
  $('timeline').textContent=print(run);
  if(draft){overlay=run.digest===draft.digest?run.visits:[];draw();}
});
$('close').onclick=()=>{panelEpoch++;modal.close();};
function dialog(title,source) {
  panelEpoch++;
  $('packages').removeAttribute?.('aria-busy');
  $('heading').textContent=title;
  $('source').hidden=!source; $('packages').replaceChildren();
  if (!modal.open) modal.showModal();
}
// Changes are intents for the next host startup. Browser code never loads a pack.
async function packPage(message='') {
  const epoch=++panelEpoch;
  const path='registry/packs';
  const {state,editions}=await api(path,{action:'status'});
  if(epoch!==panelEpoch || $('packs').hidden) return;
  dialog('Domain packs',false);
  const page=panelEpoch, panel=$('packages');
  const current=()=>page===panelEpoch && modal.open;
  const note=document.createElement('p');
  note.setAttribute('role','status');
  note.tabIndex=-1;
  note.textContent=message || 'Changes take effect only after an operator restarts the host with the selected edition.';
  panel.append(note);
  const revision=state.revision;
  const details=document.createElement('small');
  details.textContent='Revision '+revision+' · '+state.action+' by '+state.actor+' · '+new Date(state.changedAt).toLocaleString();
  panel.append(details);
  let busy=false;
  async function perform(body, done) {
    if(busy || !current()) return;
    const token=path+print(body);
    if(!pendingKeys.has(token)) pendingKeys.set(token,crypto.randomUUID());
    busy=true;
    panel.setAttribute('aria-busy','true');
    try {
      const result=await api(path,body,pendingKeys.get(token));
      pendingKeys.delete(token);
      if(current()) await done(result);
    } finally {
      busy=false;
      if(page===panelEpoch) panel.removeAttribute('aria-busy');
    }
  }
  for(const edition of editions) {
    const active=state.active===edition.selector, pending=state.pending===edition.selector;
    const card=document.createElement('article'), title=document.createElement('strong');
    card.className='edition';
    title.textContent=edition.title+' '+edition.version;
    const badge=document.createElement('span');
    badge.textContent=active?'Active':pending?'Scheduled':'Available';
    card.append(title,badge);
    const readers=document.createElement('p');
    readers.textContent=Object.keys(edition.readers || {}).join(' · ') || 'Base reader';
    const pin=document.createElement('details'), label=document.createElement('summary'), value=document.createElement('code');
    label.textContent='Manifest SHA-256';
    value.textContent=edition.digest;
    pin.append(label,value);
    card.append(readers,pin);
    panel.append(card);
    if(active) continue;
    if(pending) {
      card.append(button('Cancel scheduled change',()=>perform({action:'cancel',revision},
        ()=>packPage('Schedule cleared. The active edition is unchanged.'))));
    } else if(!state.pending) {
      const target=edition.selector, pin=edition.digest;
      const result=document.createElement('div');
      const inspect=button('Check '+target,()=>perform({action:'preview',revision,target,pin},report=>{
        const summary=document.createElement('p');
        summary.tabIndex=-1;
        summary.textContent=report.checked+(report.checked===1?' release':' releases')+' checked · '+report.unsupported+' unsupported · '+report.broken+' damaged';
        result.replaceChildren(summary);
        if(!report.unsupported && !report.broken) {
          result.append(button('Schedule '+target,()=>perform({action:'stage',revision,target,pin},
            ()=>packPage('Scheduled '+target+'. Restart the host with this edition to activate it.'))));
        }
        summary.focus();
      }));
      card.append(inspect,result);
    }
  }
  note.focus();
}
$('packs').onclick=action(()=>packPage());
modal.oncancel=()=>{panelEpoch++;};
$('registry').onclick=action(async()=>{
  const epoch=++panelEpoch;
  const data=await api('registry');
  if(epoch!==panelEpoch) return;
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
  await changeDraft('drafts/import',{format:$('format').value,source});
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

// Editing a draft, saving an immutable snapshot and publishing a release are
// separate operations. Only the first two belong to this designer surface.
function changes(left,right,path='',lines=[]) {
  if (left===right) return lines;
  if (left && right && typeof left==='object' && typeof right==='object' &&
      Array.isArray(left)===Array.isArray(right)) {
    for (const k of new Set([...Object.keys(left),...Object.keys(right)]))
      changes(Object.hasOwn(left,k)?left[k]:undefined,Object.hasOwn(right,k)?right[k]:undefined,
        path+'/'+k,lines);
  } else {
    const value=v=>v===undefined?'(absent)':JSON.stringify(v);
    lines.push(path+'\n− '+value(left)+'\n+ '+value(right));
  }
  return lines;
}
function cleanForHistory() {
  if (!draft || draft.evidence || $('versions').hidden) throw Error('Open a native draft first.');
  const staged=JSON.parse($('ops').value);
  if (!Array.isArray(staged) || staged.length || cleanLayout!==print(draft.layout))
    throw Error('Apply or discard staged changes before opening history.');
}
async function historyPage(before,notice='') {
  cleanForHistory();
  const current=draft, path='drafts/'+encodeURIComponent(current.id)+'/versions';
  const epoch=++panelEpoch;
  const data=await api(path,{action:'list',before});
  if(epoch!==panelEpoch || current!==draft) return;
  cleanForHistory();
  if(data.revision!==current.revision) throw Error('Draft changed. Reopen it before comparing.');
  dialog('Version history',false);
  const page=panelEpoch, panel=$('packages');
  const active=()=>page===panelEpoch && modal.open && current===draft;
  const close=$('close');
  let selection=0, busy=false;
  const info=document.createElement('p'), list=document.createElement('div');
  const diff=document.createElement('pre'), controls=document.createElement('div');
  info.setAttribute('role','status'); diff.tabIndex=0; diff.setAttribute('aria-label','Version differences');
  info.textContent=notice+' Draft r'+current.revision+' · '+(data.head?'Latest v'+data.head:'No saved versions')+
    ' · '+(data.pack||'Core')+' '+data.packVersion;
  async function mutate(body) {
    if(!active() || busy) return;
    cleanForHistory();
    busy=true; selection++;
    close.disabled=save.disabled=true;
    modal.oncancel=e=>e.preventDefault();
    const token=path+print(body);
    if(!pendingKeys.has(token)) pendingKeys.set(token,crypto.randomUUID());
    try {
      const result=await api(path,body,pendingKeys.get(token));
      if(!active()) return;
      if(body.action==='copy') {
        const copy=await api('drafts/'+encodeURIComponent(result.id));
        if(!active()) return;
        pendingKeys.delete(token);
        load(copy);
        $('status').textContent='Copied the applied revision. Save a version in this new disabled draft.';
        $('draft').focus();
        return;
      }
      pendingKeys.delete(token);
      if(body.action==='save') {
        await historyPage(undefined,(result.created?'Saved v':'Already saved as v')+result.version+'.');
      } else {
        load(result);
        $('status').textContent='Restored v'+body.version+' as a new disabled draft. Original unchanged.';
        $('draft').focus();
      }
    } finally {
      busy=false;
      close.disabled=false; save.disabled=data.restoreOnly;
      modal.oncancel=()=>{panelEpoch++;};
    }
  }
  const save=button('Save version',()=>mutate({action:'save',parent:data.head,baseRevision:current.revision}));
  save.id='saveVersion';
  save.disabled=data.restoreOnly;
  if(data.restoreOnly) info.textContent+=' · Previous pack version. Copy the current draft or restore a compatible snapshot to continue.';
  panel.append(info,save,list,controls,diff);
  if(data.restoreOnly) {
    const copy=button('Copy current draft',()=>{
      if(active() && window.confirm('Copy applied revision '+current.revision+' into a new disabled draft? The original history stays unchanged.'))
        return mutate({action:'copy',baseRevision:current.revision,parent:data.head});
    });
    info.after(copy);
  }
  list.className='versionList';
  async function compare(version,against) {
    if(!active() || busy) return;
    const ticket=++selection;
    controls.replaceChildren(); diff.textContent='Loading…';
    const read=version=>api(path,{action:'read',version});
    const [a,b]=await Promise.all([read(version),against?read(against):savedDraft]);
    if(!active() || selection!==ticket) return;
    const delta=changes({graph:a.graph,layout:a.layout},{graph:b.graph,layout:b.layout});
    const caption='v'+version+' → '+(against?'v'+against:'draft r'+current.revision);
    diff.textContent=[caption,a.digest===b.digest?'Execution unchanged':'Execution changed',
      'Execution digest · '+a.digest+' → '+b.digest,'Lock · '+a.lockDigest,
      ...(against?changes(a.lock,b.lock,'/dependencies'):[]),...(delta.length?delta:['No design changes'])].join('\n');
    const restore=button('Restore v'+version+' to new draft',()=>{
      if(active() && ticket===selection && window.confirm('Create a new disabled draft from v'+version+'? The original and all runs stay unchanged.'))
        return mutate({action:'restore',version});
    });
    restore.id='restoreVersion';
    controls.append(restore);
    if(version!==data.head) controls.append(button('Compare to v'+data.head,()=>compare(version,data.head)));
    if (data.head>1) {
      const target=document.createElement('input');
      target.type='number'; target.min='1'; target.max=String(data.head);
      target.setAttribute('aria-label','Comparison version number');
      target.value=String(against || (version===data.head?1:data.head));
      controls.append(target,button('Compare versions',()=>{
        const n=target.valueAsNumber;
        if(!target.checkValidity() || !Number.isInteger(n) || n===version)
          throw Error('Choose a different saved version.');
        return compare(version,n);
      }));
    }
    diff.focus();
  }
  for(const v of data.versions) {
    const row=button('v'+v.version+' · r'+v.revision+' · '+v.author+'\n'+
      new Date(v.savedAt).toISOString()+' · '+v.digest.slice(0,10),()=>compare(v.version));
    row.dataset.version=v.version;
    list.append(row);
  }
  const last=data.versions.at(-1);
  if(last?.version>1) list.append(button('Older versions',()=>active() && !busy && historyPage(last.version)));
  if(before) list.append(button('Latest versions',()=>active() && !busy && historyPage()));
  (data.restoreOnly?info.nextElementSibling:save).focus();
}
$('versions').onclick=action(()=>historyPage());
