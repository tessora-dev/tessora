const {spawn}=require('node:child_process')
const assert=require('node:assert/strict')
const [mac,vm,issuer,profile,pins,mode]=process.argv.slice(2)
const voice=mode==='voice'
const lines=require('node:readline').createInterface({input:process.stdin})[Symbol.asyncIterator]()
const next=async()=>(await lines.next()).value
const child=spawn(process.env.TESSORA_TEST_CHROME,[
 ...(voice?[]:['--headless']),'--ignore-certificate-errors-spki-list='+pins,'--disable-background-networking','--no-first-run','--disable-sync','--disable-extensions','--disk-cache-size=4194304','--disable-gpu-shader-disk-cache',
 '--host-resolver-rules=MAP localhost 127.0.0.1, MAP * ~NOTFOUND, EXCLUDE 127.0.0.1','--user-data-dir='+profile,
 '--remote-debugging-pipe','about:blank'
],{stdio:['ignore','ignore','ignore','pipe','pipe']})
const pending=new Map()
let sessionId,id=0,buffer=''
const timer=setTimeout(()=>{child.kill();process.exit(2)},voice?480000:165000)
child.stdio[4].setEncoding('utf8').on('data',chunk=>{
 const msgs=(buffer+chunk).split('\0')
 buffer=msgs.pop()
 for(const str of msgs){
  const msg=JSON.parse(str)
  if(!pending.has(msg.id)) continue
  pending.get(msg.id)(msg)
  pending.delete(msg.id)
 }
})
function send(method,params={}){
 return new Promise((resolve,reject)=>{
  const key=++id
  pending.set(key,msg=>msg.error?reject(Error(method+' '+msg.error.message)):resolve(msg.result))
  child.stdio[3].write(JSON.stringify({id:key,sessionId,method,params})+'\0')
 })
}
const read=async expression=>(await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true})).result.value
const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms))
async function until(expression){
 for(let n=0;n<220;n++){
  if(await read(expression)) return
  await sleep(35)
 }
 // Never print a provider response, redirect URL or CDP session data.
 console.log('Page state:',await read("document.readyState"))
 throw Error('Timed out waiting for '+expression)
}
async function key(key){
 for(const type of ['rawKeyDown','keyUp']) await send('Input.dispatchKeyEvent',{type:key==="Enter"&&type==="rawKeyDown"?"keyDown":type,text:key==="Enter"&&type==="rawKeyDown"?"\r":"",key,code:key,windowsVirtualKeyCode:{Tab:9,Enter:13,Escape:27}[key]})
}
async function tabTo(condition){
 for(let n=0;n<20;n++){
  if(await read(condition)) return
  await key('Tab')
 }
 throw Error('Tab failed '+condition)
}
async function choose(prefix){
 await tabTo('document.activeElement.tagName==="BUTTON" && document.activeElement.textContent.startsWith('+JSON.stringify(prefix)+')')
 await key('Enter')
}

let csrf
const prefix='/v1/namespaces/lab/'
async function visit(url) {
 await send('Page.navigate',{url})
 await until('location.origin==='+JSON.stringify(new URL(url).origin)+" && document.readyState==='complete'")
}
async function login(password){
 await send('Page.navigate',{url:mac+'/auth/login'})
 await until('location.origin==='+JSON.stringify(issuer)+" && document.querySelector('input[type=password]')")
 assert(await read("document.querySelector('input[name=login]').value='manager@example.invalid';document.querySelector('input[type=password]').value="+JSON.stringify(password)+";true"))
 await read("for(const e of document.querySelectorAll('form input')) e.dispatchEvent(new Event('input',{bubbles:true}));document.querySelector('input[type=password]').form.requestSubmit()")
 await until('location.origin==='+JSON.stringify(vm)+" && location.pathname==='/auth/callback' && document.readyState==='complete'")
 csrf=await read('JSON.parse(document.querySelector("pre")?.textContent || document.body.innerText).csrfToken')
 if(!csrf) throw Error('callback rejected')
 assert.equal(await read('fetch(location.href).then(r=>r.status)'),401)
 assert.equal(await read('document.cookie.includes("tessora")'),false)
 const {cookies}=await send('Network.getCookies',{urls:[mac,vm]})
 const valid=cookies.filter(c=>c.name==='__Host-tessora' && c.path==='/' && c.secure && c.httpOnly && c.sameSite==='Strict')
 if(valid.length!==1) throw Error('invalid host session cookie attributes')
 console.log('Dex login Mac to Linux, callback replay rejected, secure HttpOnly Strict session')
}
async function studio(origin) {
 await visit(origin+prefix+'studio/')
 await until("document.querySelector('#refresh')")
 await read("document.querySelector('#csrf').value="+JSON.stringify(csrf))
}
async function command(body,token=csrf,scope=prefix) {
 const options={method:'POST',headers:{'Content-Type':'application/json','Idempotency-Key':require('node:crypto').randomUUID(),'X-CSRF-Token':token},body:JSON.stringify(body)}
 return read("fetch("+JSON.stringify(scope+'registry/packs')+","+JSON.stringify(options)+").then(r=>r.status)")
}
async function schedule(target){
 await key('Tab')
 await until("document.activeElement.className==='skip'")
 await key('Enter')
 await until("document.activeElement.id==='workflow'")
 await read("document.querySelector('#refresh').focus()")
 await choose('Connect')
 await until("!document.querySelector('#packs').hidden")
 await choose('Domain packs')
 await until("document.querySelector('dialog').open && document.activeElement.getAttribute('role')==='status'")
 if(voice) { console.log('observe dialog'); await next() }
 await choose('Check maintenance@'+target)
 await until("document.activeElement.textContent==='1 release checked · 0 unsupported · 0 damaged'")
 if(voice) { console.log('observe preview'); await next() }
 await choose('Schedule maintenance@'+target)
 await until("document.activeElement.textContent.startsWith('Scheduled maintenance')")
 if(voice) { console.log('observe schedule'); await next() }
 await key('Escape')
 await until("!document.querySelector('dialog').open && document.activeElement.id==='packs'")
 if(voice) { console.log('observe return'); await next() }
}
async function run() {
 const list=await send('Target.getTargets')
 const page=list.targetInfos.find(p=>p.type==='page')
 sessionId=(await send('Target.attachToTarget',{targetId:page.targetId,flatten:true})).sessionId
 await send('Page.bringToFront')
 await login(await next())
 await studio(mac)
 assert.equal(await command({action:'status'}),403)
 await choose('Connect')
 await until("document.querySelector('#status').textContent.includes('capabilities installed')")
 assert(await read("document.querySelector('#packs').hidden"))
 console.log('designer refused')
 const password=await next()
 assert.equal(await command({action:'status'}),401)
 await login(password)
 await studio(mac)
 assert.equal(await command({action:'status'},'wrong'),403)
 assert.equal(await command({action:'status'},csrf,'/v1/namespaces/other/'),404)
 assert.equal(await command({action:'status'}),200)
 console.log('Session returned to Mac, wrong CSRF and wrong namespace path refused')
 const editions=await read("fetch('../registry/packs',{method:'POST',headers:{'Content-Type':'application/json','Idempotency-Key':crypto.randomUUID(),'X-CSRF-Token':document.querySelector('#csrf').value},body:JSON.stringify({action:'status'})}).then(r=>r.json()).then(r=>r.editions)")
 const stage=(revision,target)=>({action:'stage',revision,target,pin:editions.find(e=>e.selector===target).digest})
 await schedule('1.1.0')
 console.log('stage upgrade')
 await next()
 assert.equal(await command({action:'status'}),409)
 assert.equal(await command(stage(3,'maintenance@1.0.0')),409)
 console.log('Mac stale reader status and current-revision stage refused')
 await studio(vm)
 assert.equal(await command({action:'status'}),200)
 await schedule('1.0.0')
 console.log('stage rollback')
 await next()
 assert.equal(await command({action:'status'}),409)
 assert.equal(await command(stage(5,'maintenance@1.1.0')),409)
 console.log('Linux stale reader status and current-revision stage refused')
 await studio(mac)
 assert.equal(await command({action:'status'}),200)
 const check=stage(5,'maintenance@1.1.0')
 assert.equal(await command({...check,action:'preview'}),200)
 console.log('active rollback')
 await next()
 assert.equal(await command({action:'status'}),401)
 await choose('Connect')
 await until("document.activeElement.id==='signin' && !document.querySelector('#csrf').value && document.querySelector('#packs').hidden")
 console.log('revoked')
}
run().catch(err=>{console.error(err.message);process.exitCode=1}).finally(()=>{
 clearTimeout(timer)
 child.kill()
 process.stdin.destroy()
})
