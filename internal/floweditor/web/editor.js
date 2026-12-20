'use strict';
const el = id => document.getElementById(id);
const source = el('source'), plane = el('plane'), svg = plane.querySelector('svg');
let doc, previous, serial = 0;
function status(text, bad = false) {
  el('status').textContent = text;
  el('status').className = bad ? 'bad' : '';
}
function invalidate() {
  serial++;
  doc = null;
  el('export').disabled = el('layout').disabled = true;
  plane.replaceChildren(svg);
  svg.replaceChildren();
  el('review').replaceChildren();
  el('name').textContent = 'Graph';
  el('change').textContent = el('digest').textContent = '';
  status('Compile to preview');
}
function element(tag, text) {
  const n = document.createElement(tag);
  n.textContent = text;
  return n;
}
function render(model) {
  const plan = JSON.parse(model.source).plan;
  const positions = new Map(model.layout.positions.map(p => [p.node, p]));
  el('name').textContent = plan.id + ' · ' + plan.nodes.length + ' nodes';
  el('digest').textContent = model.layout.plan;
  const changed = previous && model.target !== previous.target;
  el('change').textContent = changed ? 'Changed · new review needed' : 'Draft only';
  const before = new Map((previous?.review || []).map(r => [r.Node, r]));
  for (const row of model.review) {
    const line = element('details', '');
    const old = before.get(row.Node);
    before.delete(row.Node);
    const values = Object.entries(row).map(([k, v]) =>
      k + '  ' + (old && old[k] !== v ? old[k] + ' → ' : '') + (v === '' ? '—' : v));
    line.append(element('summary', row.Node + ' · ' + row.Effect + ' · ' + row.Estimated +
       ' estimated / ' + row.Maximum + ' maximum μUSD'), element('pre', values.join('\n')));
    el('review').append(line);
  }
  for (const name of before.keys()) el('review').append(element('p', name + ' removed'));
  previous = model;
  function edges() {
    svg.replaceChildren();
    for (const n of plan.nodes) for (const id of n.needs) {
      const a = positions.get(id), b = positions.get(n.id);
      const path = document.createElementNS(svg.namespaceURI, 'path');
      const x = a.x + 192, y = a.y + 50, end = b.y + 50;
      path.setAttribute('d', 'M' + x + ' ' + y + ' C' + (x + 44) + ' ' + y + ' ' +
        (b.x - 44) + ' ' + end + ' ' + b.x + ' ' + end);
      svg.append(path);
    }
  }
  for (const node of plan.nodes) {
    const card = element('button', node.id), p = positions.get(node.id);
    card.className = 'node';
    card.append(element('small', node.effect + ' · ' + node.binding.slice(7,19)),
      element('small', node.needs.length ? 'After ' + node.needs.join(', ') : 'Entry'));
    function move(x, y) {
      p.x = Math.max(0, Math.round(x));
      p.y = Math.max(0, Math.round(y));
      card.style.left = p.x + 'px';
      card.style.top = p.y + 'px';
    }
    let start;
    card.onpointerdown = e => {
      card.setPointerCapture(e.pointerId);
      start = [p.x - e.clientX, p.y - e.clientY];
    };
    card.onpointermove = e => {
      if (card.hasPointerCapture(e.pointerId)) {
        move(e.clientX + start[0], e.clientY + start[1]);
        edges();
      }
    };
    card.onkeydown = e => {
      const delta = {ArrowLeft:[-8,0], ArrowRight:[8,0], ArrowUp:[0,-8], ArrowDown:[0,8]}[e.key];
      if (delta) {
        e.preventDefault();
        move(p.x + delta[0],p.y + delta[1]);
        edges();
      }
    };
    move(p.x,p.y);
    plane.append(card);
  }
  edges();
}
async function compile(layout) {
  invalidate();
  const id = serial;
  try {
    const r = await fetch('/compile', {method:'POST',headers:{'Content-Type':'application/json'},
      body:JSON.stringify({source:source.value,layout})});
    const model = await r.json();
    if (serial !== id) return;
    if (model.diagnostic) {
      source.readOnly = model.diagnostic.includes('read only');
      status(model.diagnostic,true);
      return;
    }
    render(model);
    doc = model;
    el('export').disabled = el('layout').disabled = false;
    status('Compiled');
    return model;
  } catch {
    if (serial === id) status('Unable to compile',true);
  }
}
async function load(text) {
  source.readOnly = false;
  source.value = text;
  await compile();
}
async function save(layout) {
  if (!doc) return;
  const model = await compile(doc.layout);
  if (!model) return;
  const file = element('a','');
  file.href = URL.createObjectURL(new Blob([layout ? JSON.stringify(model.layout) : model.source], {type:'application/json'}));
  file.download = layout ? 'layout.json' : 'flow.json';
  file.click();
  setTimeout(() => URL.revokeObjectURL(file.href),1000);
}
source.oninput = invalidate;
el('compile').onclick = () => compile();
el('export').onclick = () => save(false);
el('layout').onclick = () => save(true);
el('import').onchange = async e => { if (e.target.files.length) await load(await e.target.files[0].text()); };
el('positions').onchange = async e => {
  if (!e.target.files.length) return;
  try { await compile(JSON.parse(await e.target.files[0].text())); }
  catch { status('Invalid layout',true); }
};
el('reset').onclick = async () => load(await (await fetch('/sample')).text());
el('reset').click();
