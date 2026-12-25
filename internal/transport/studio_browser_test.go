package transport

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"example.com/tessora/internal/registry"
)

// Optional browser gate. Only the local test handler supplies the synthetic
// session. Neither cookies nor worker credentials are passed to Chrome.
func TestStudioBrowser(t *testing.T) {
	chrome := os.Getenv("TESSORA_TEST_CHROME")
	if chrome == "" {
		t.Skip("set TESSORA_TEST_CHROME to a local Chrome executable")
	}
	l := studioLab(t)
	d, err := registry.TextDigest()
	check(t, err)
	l.call("john", "registry", obj{"action": "install", "digest": d}, 200)
	base := "/v1/namespaces/" + l.scope.Namespace + "/studio/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == base+"studio.js" {
			b, e := assets.ReadFile("studio/studio.js")
			if e != nil {
				http.Error(w, "missing script", 500)
				return
			}
			w.Header().Set("Content-Type", "text/javascript")
			w.Write(b)
			w.Write([]byte(`
;(async()=>{
 await document.getElementById('refresh').onclick()
 await document.getElementById('new').onclick()
 const node=document.querySelector('.node')
 node.dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowRight'}))
 await document.getElementById('preview').onclick()
 await document.getElementById('apply').onclick()
 if(document.querySelectorAll('.node').length!==5) return
 document.getElementById('instruction').value='Insert echo before count'
 await document.getElementById('propose').onclick()
 if(!document.getElementById('proposal').textContent.includes('COMPLETED') ||
    !document.getElementById('title').textContent.includes('v2')) return
 await document.getElementById('preview').onclick()
 await document.getElementById('apply').onclick()
 // Drive the real DOM with controlled, reversed responses for the same graph.
 const originalFetch=window.fetch, inspect=$('inspect'), input=$('run')
 let respond
 const reply=name=>({ok:true,json:async()=>({digest:draft.digest,release:name,
   visits:[{node:draft.graph.nodes[0].id,state:name}]})})
 window.fetch=()=>new Promise(r=>respond=r)
 input.value='a'
 const late=inspect.onclick()
 window.fetch=async()=>reply('LATEST')
 input.value='b'
 await inspect.onclick()
 respond(reply('STALE'))
 await late
 if(JSON.parse($('timeline').textContent).release!=='LATEST' ||
    !document.querySelector('.node').textContent.includes('LATEST')) return
 input.dispatchEvent(new Event('input'))
 if($('timeline').textContent || document.querySelector('.node').textContent.includes('LATEST')) return
 // A response in flight cannot restore an overlay after changing drafts or losing access.
 for (const reason of ['draft','denied']) {
   window.fetch=()=>new Promise(r=>respond=r)
   const old=inspect.onclick()
   if(reason==='draft') load({...draft, id:'replacement'})
   else {
     window.fetch=async()=>({ok:false,status:403,json:async()=>({code:'DENIED'})})
     await $('registry').onclick()
   }
   respond(reply('STALE'))
   await old
   if($('timeline').textContent || document.querySelector('.node').textContent.includes('STALE')) return
 }
 window.fetch=originalFetch
 if(document.querySelectorAll('.node').length===6 &&
 document.getElementById('title').textContent.includes('v3') &&
 document.querySelectorAll('#palette button').length===2) document.body.dataset.success='yes'
})()
`))
			return
		}
		r.Header.Set("Authorization", "Bearer "+l.sessions["bob"].Token)
		l.api.ServeHTTP(w, r)
	}))
	defer srv.Close()
	cmd := exec.CommandContext(t.Context(), chrome, "--headless", "--disable-background-networking", "--no-first-run", "--disable-sync", "--disable-extensions", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--user-data-dir="+t.TempDir(), "--virtual-time-budget=10000", "--dump-dom", srv.URL+base)
	out, err := cmd.Output()
	check(t, err)
	if !bytes.Contains(out, []byte(`data-success="yes"`)) {
		t.Fatal("Studio browser check failed", strings.TrimSpace(string(out)))
	}
	l.count("draft WHERE ns=$1 AND revision=3", 1)
}
