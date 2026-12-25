package transport

import (
	"os/exec"
	"strings"
	"testing"
)

// Exercise the shipped script with a small DOM and synthetic fetch responses.
// No browser, server, session or third-party Node package is needed.
func TestStudioDomainPack(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js required for Studio domain pack checks")
	}
	cmd := exec.CommandContext(t.Context(), node, "--input-type=commonjs")
	cmd.Stdin = strings.NewReader(`
const assert = require('node:assert/strict');
const fs = require('node:fs');
const html = fs.readFileSync('studio/index.html','utf8');
class Element {
  children = [];
  value = '';
  textContent = '';
  append(child) { this.children.push(child); }
  replaceChildren() { this.children = []; }
  contains(child) { return this.children.includes(child); }
  focus() { document.activeElement = this; }
  set innerHTML(_) { throw Error('unexpected HTML sink'); }
}
const elements = new Map(Array.from(html.matchAll(/id="([^"]+)"/g), m => [m[1],new Element()]));
const get = id => elements.get(id);
global.document = {getElementById:get, querySelector:()=>new Element(),
  createElement:tag=>Object.assign(new Element(),{tag})};
global.location = {pathname:'/v1/namespaces/demo/studio/'};
global.window = new EventTarget();
get('instruction').maxLength = 512;
assert.match(html, /id="domainPack"[^>]*hidden/);
get('domainPack').hidden = true;
require('./studio/studio.js');

const requests = [];
let reply;
global.fetch = (path,options) => {
  requests.push([path,options]);
  return reply;
};
const response = domainPack => ({ok:true,status:200,json:async()=>({items:[],domainPack})});
const refresh = data => { reply = data; return get('refresh').onclick(); };
const field = get('instruction');
const empty = () => {
  assert.equal(get('domainPack').hidden,true);
  assert.equal(get('packTitle').textContent,'');
  assert.equal(get('suggestions').children.length,0);
};
const payload = '<img src=x onerror=alert(1)>';
const first = {id:'a',version:'1',title:payload,suggestions:[{label:payload,instruction:'</textarea><script>boom()</script>'}]};
const second = {id:'b',version:'2',title:'Other',suggestions:[{label:'Try',instruction:'Change step'}]};
(async()=>{
  empty();
  await refresh(response());
  empty();
  await refresh(response(first));
  assert.equal(get('domainPack').hidden,false);
  assert.equal(get('packTitle').textContent,payload);
  const b = get('suggestions').children[0];
  assert.equal(b.tag,'button');
  assert.equal(b.type,'button');
  assert.equal(b.textContent,payload);
  b.onclick();
  assert.equal(field.value,first.suggestions[0].instruction);
  assert.equal(document.activeElement,field);
  assert.deepEqual(requests,[['../capabilities',{}],['../capabilities',{}]]);
  await refresh(response(second));
  assert.equal(get('packTitle').textContent,'Other');
  assert.equal(get('suggestions').children.length,1);
  b.onclick();
  assert.equal(field.value,'');
  get('suggestions').children[0].onclick();
  assert.equal(field.value,'Change step');
  field.value='My edit';
  field.oninput();
  await refresh(response());
  empty();
  assert.equal(field.value,'My edit');
  for (const bad of [null,{...first,id:' '},{...first,suggestions:[...first.suggestions,null]},
      {...first,suggestions:[{label:'x',instruction:'x'.repeat(513)}]}]) {
    await refresh(response(second));
    await refresh(response(bad));
    empty();
  }
  await refresh(response(first));
  let resolve;
  const late = refresh(new Promise(r=>resolve=r));
  empty();
  await refresh(response(second));
  resolve(response(first));
  await late;
  assert.equal(get('packTitle').textContent,'Other');
  get('csrf').value='new-token';
  get('csrf').oninput();
  assert.equal(get('csrf').value,'new-token');
  reply = {ok:false,status:401,json:async()=>{throw Error('signed out')}};
  await get('registry').onclick();
  assert.equal(get('csrf').value,'');
  assert.equal(document.activeElement,get('signin'));
  empty();
  await refresh(response(first));
  get('csrf').oninput();
  empty();
  await refresh(response(second));
  // Equal graph digests do not identify a particular execution.
  const inspect = (id,data) => {
    get('run').value=id;
    reply=data;
    return get('inspect').onclick();
  };
  const run = release => ({ok:true,json:async()=>({release,digest:'same',visits:[]})});
  const previous=inspect('a',new Promise(r=>resolve=r));
  await inspect('b',run('latest'));
  resolve(run('stale'));
  await previous;
  assert.equal(JSON.parse(get('timeline').textContent).release,'latest');
  const pending=inspect('a',new Promise(r=>resolve=r));
  get('csrf').oninput();
  resolve(run('stale'));
  await pending;
  assert.equal(get('timeline').textContent,'');
  await refresh(Promise.reject(Error('offline')));
  empty();
})().catch(e=>{console.error(e); process.exitCode=1});
`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Studio domain pack: %v\n%s", err, out)
	}
}
