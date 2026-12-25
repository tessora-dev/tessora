package transport

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
)

func TestPackBrowser(t *testing.T) {
	chrome := os.Getenv("TESSORA_TEST_CHROME")
	if chrome == "" {
		t.Skip("set TESSORA_TEST_CHROME")
	}
	l := managedLab(t)
	script, e := assets.ReadFile("studio/studio.js")
	check(t, e)
	html, e := assets.ReadFile("studio/index.html")
	check(t, e)
	base := "/v1/namespaces/" + l.scope.Namespace + "/studio/"
	api := MountAPI(http.NotFoundHandler(), nil, l.api, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Headless Chrome clamps the top-level window to 500px. Render the
		// embedded HTML in a test-only frame. Production forbids framing.
		if r.URL.Path == "/narrow" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><body><iframe width="320" height="760" src="` + base + `"></iframe></body>`))
			return
		}
		if r.URL.Path == base {
			w.Header().Set("Content-Type", "text/html")
			w.Write(html)
			return
		}
		if r.URL.Path == base+"studio.js" {
			w.Header().Set("Content-Type", "text/javascript")
			w.Write(script)
			w.Write([]byte(`
;(async()=>{
 const mark=x=>parent.document.body.dataset.step=x+"-"+innerWidth
 mark('connect')
 await $('refresh').onclick()
 if($('packs').hidden) return
 $('packs').focus()
 await $('packs').onclick()
 const find=label=>Array.from($('packages').querySelectorAll('button')).find(b=>b.textContent.startsWith(label))
 mark('focus')
 if(!modal.open || document.activeElement.getAttribute('role')!=='status') return
 if(innerWidth!==320 || modal.scrollWidth>modal.clientWidth || document.documentElement.scrollWidth>innerWidth) return
 mark('preview')
 await find('Check').onclick()
 if(!document.activeElement.textContent.includes('0 unsupported')) return
 mark('schedule')
 const schedule=find('Schedule')
 await Promise.all([schedule.onclick(),schedule.onclick()])
 if(!$('packages').textContent.includes('Scheduled maintenance@1.1.0')) return
 mark('cancel')
 await find('Cancel').onclick()
 if(!$('packages').textContent.includes('Schedule cleared')) return
 mark('close')
 $('close').onclick()
 if(document.activeElement!==$('packs')) return
 mark('cancel event')
 await $('packs').onclick()
 modal.requestClose()
 if(modal.open || document.activeElement!==$('packs')) return
 mark('late response')
 const saved=window.fetch
 let deliver
 window.fetch=()=>new Promise(done=>{deliver=done})
 const stale=$('packs').onclick()
 window.fetch=saved
 await $('packs').onclick()
 deliver({ok:true,json:async()=>({state:{revision:111},editions:[]})})
 await stale
 if(!$('packages').textContent.includes('Revision 3 ') || $('packages').textContent.includes('111')) return
 mark('success')
})()
`))
			return
		}
		r.Header.Set("Authorization", "Bearer "+l.sessions["john"].Token)
		api.ServeHTTP(w, r)
	}))
	defer srv.Close()
	cmd := exec.CommandContext(t.Context(), chrome, "--headless", "--disable-background-networking", "--no-first-run", "--disable-sync", "--disable-extensions", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--user-data-dir="+t.TempDir(), "--window-size=320,760", "--virtual-time-budget=10000", "--dump-dom", srv.URL+"/narrow")
	out, err := cmd.Output()
	check(t, err)
	if !bytes.Contains(out, []byte(`data-step="success-320"`)) {
		for _, line := range bytes.Split(out, []byte("\n")) {
			if bytes.Contains(line, []byte("data-step")) || bytes.Contains(line, []byte("id=\"report\"")) || bytes.Contains(line, []byte("id=\"error\"")) {
				t.Log(string(line))
			}
		}
		t.Fatal("pack browser check failed")
	}
	l.count("pack_event WHERE ns=$1", 3)
}
