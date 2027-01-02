package transport

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Item 47. A draft patch that does not compile answers with every bind
// problem of the candidate, in the compiler's order, and changes nothing.
func TestStudioPatchListsEveryBindProblem(t *testing.T) {
	l := versionLab(t)
	_, g := l.forkGraph()
	draft := l.call("bob", "drafts", obj{"graph": g}, 200)
	path := "drafts/" + draft["id"].(string)
	set := func(id, field, value string) obj {
		return obj{"op": "setBinding", "id": id, "field": field, "value": value}
	}
	three := []obj{
		set("done", "length", "$nodes.count.output.price"),
		set("count", "text", "$input.price"),
		set("echo", "text", "$nodes.count.output.length"),
	}
	// The order is the compiler's, along the flow, not that of the operations.
	want := []string{"UNKNOWN_PORT count /bind/text", "PATH_UNAVAILABLE echo /bind/text", "UNKNOWN_PORT done /bind/length"}
	for _, preview := range []bool{true, false} {
		for _, ops := range [][]obj{three, three[:1]} {
			got := l.call("bob", path+"/patch", obj{"baseRevision": 1, "preview": preview, "operations": ops}, 422)
			list, _ := got["diagnostics"].([]any)
			var names []string
			for _, item := range list {
				d := item.(obj)
				place := d["pointer"].(string)
				names = append(names, d["code"].(string)+" "+d["node"].(string)+" "+place[strings.Index(place, "/bind"):])
				if d["message"] == "" {
					t.Fatal("a problem without a message", got)
				}
			}
			expect := want
			if len(ops) == 1 {
				expect = want[2:]
			}
			if strings.Join(names, "\n") != strings.Join(expect, "\n") {
				t.Fatalf("preview %v: got %v want %v", preview, names, expect)
			}
		}
	}
	// Authorization still comes before any diagnostic.
	if got := l.call("may", path+"/patch", obj{"baseRevision": 1, "preview": true, "operations": three}, 403); got["diagnostics"] != nil {
		t.Fatal("a reader saw diagnostics", got)
	}
	if l.call("bob", path, nil, 200)["revision"] != 1.0 {
		t.Fatal("a refused patch changed the draft")
	}
	l.count("draft WHERE ns=$1", 1)
}

// Studio marks each problem of a preview on its node and on its field, keeps
// the marks while a fix is staged and drops them after a preview that passes.
func TestStudioBrowserMarksProblems(t *testing.T) {
	chrome := os.Getenv("TESSORA_TEST_CHROME")
	if chrome == "" {
		t.Skip("set TESSORA_TEST_CHROME to a local Chrome executable")
	}
	l := versionLab(t)
	base := "/v1/namespaces/" + l.scope.Namespace + "/studio/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != base+"studio.js" {
			r.Header.Set("Authorization", "Bearer "+l.sessions["bob"].Token)
			l.api.ServeHTTP(w, r)
			return
		}
		b, e := assets.ReadFile("studio/studio.js")
		if e != nil {
			http.Error(w, "missing script", 500)
			return
		}
		w.Header().Set("Content-Type", "text/javascript")
		w.Write(b)
		w.Write([]byte(`
;(async()=>{
 const fail=why=>{document.body.dataset.failure=why}
 const node=id=>document.querySelector('.node[data-id="'+id+'"]')
 const field=name=>document.querySelector('#fields label[data-field="'+name+'"] input')
 const set=(id,field,value)=>({op:'setBinding',id,field,value})
 const ops=list=>{$('ops').value=JSON.stringify(list);$('ops').oninput()}
 await $('refresh').onclick()
 await $('new').onclick()
 if(document.querySelectorAll('.node').length!==5 || document.querySelector('.problem')) return fail('start')

 // Three bind problems on three nodes come back from one preview.
 ops([set('done','length','$nodes.count.output.price'),set('echo','text','$input.price'),
      set('count','text','$nodes.echo.output.text')])
 // A value being typed in the inspector, with the focus in it, while the answer arrives.
 await node('echo').onclick()
 const typing=field('text')
 typing.value='"typing"'
 typing.focus()
 await $('preview').onclick()
 if(!$('apply').disabled || !$('report').textContent.startsWith('422')) return fail('accepted')
 for(const place of ['/bind/length','/bind/text','UNKNOWN_PORT','PATH_UNAVAILABLE'])
   if(!$('report').textContent.includes(place)) return fail('report lacks '+place)
 if(document.querySelectorAll('.node.problem').length!==3) return fail('marked nodes')
 for(const id of ['echo','count','done'])
   if(!node(id).textContent.includes('1 problem in preview') || node(id).title!==node(id).textContent) return fail('node '+id)
 for(const id of ['split','join'])
   if(node(id).classList.contains('problem') || node(id).textContent.includes('problem')) return fail('clean node '+id)
 if(field('text')!==typing || typing.value!=='"typing"' || document.activeElement!==typing ||
    typing.getAttribute('aria-invalid')!=='true') return fail('marking replaced the field being typed in')

 // The field carries the message, and a field without a problem carries none.
 await node('done').onclick()
 const wrong=field('length'), fine=field('text')
 const note=document.getElementById(wrong.getAttribute('aria-describedby'))
 if(wrong.getAttribute('aria-invalid')!=='true' || !note || !wrong.closest('label').contains(note) ||
    note.textContent!=='Staged "$nodes.count.output.price": unknown or optional output (expected length)')
   return fail('field mark')
 if(fine.hasAttribute('aria-invalid') || fine.hasAttribute('aria-describedby')) return fail('clean field')
 if(document.querySelectorAll('#fields .problem').length!==1) return fail('one note')

 // Staging a fix keeps the other marks and the value being typed.
 await node('echo').onclick()
 field('text').value='"typed"'
 stage(set('done','length','$nodes.count.output.length'))
 if(document.querySelectorAll('.node.problem').length!==3 || field('text').value!=='"typed"' ||
    field('text').getAttribute('aria-invalid')!=='true') return fail('staging cleared marks')

 // Another kind of problem stands alone, on its node, without a field.
 ops([{op:'redirectEdge',source:'join',outcome:'ok',oldTarget:'done',target:'absent'}])
 await $('preview').onclick()
 if(document.querySelectorAll('.node.problem').length!==1 || !node('join').textContent.includes('1 problem in preview'))
   return fail('stale marks')
 await node('join').onclick()
 const rest=document.querySelector('#fields ul.problem')
 if(!rest || rest.children.length!==1 || !rest.textContent.startsWith('edges/ok: missing target')) return fail('node problem')
 await node('echo').onclick()
 if(document.querySelector('#fields .problem') || document.querySelector('#fields [aria-invalid]')) return fail('echo still marked')

 // A node that exists only in the staged operations is drawn under the
 // draft's nodes, with its problems on it and on its fields.
 ops([{op:'insertBefore',id:'echo',incoming:[{source:'split',outcome:'left'}],
       node:{id:'extra',kind:'task',uses:'text.echo@1.0.0',edges:{ok:'echo'},bind:{other:1}}}])
 await $('preview').onclick()
 const extra=node('extra')
 if(!$('report').textContent.includes('missing required input') || !$('report').textContent.includes('unknown task input'))
   return fail('staged node report')
 if(document.querySelectorAll('.node').length!==6 || document.querySelectorAll('.node.problem').length!==1 || !extra ||
    !extra.classList.contains('staged') || !extra.classList.contains('problem') ||
    !extra.textContent.includes('extra · task · staged') || !extra.textContent.includes('2 problems in preview'))
   return fail('staged node: '+extra?.textContent)
 await extra.onclick()
 const other=field('other'), why=other && document.getElementById(other.getAttribute('aria-describedby'))
 if(!why || !why.textContent.startsWith('Staged 1: unknown task input') || !extra.classList.contains('selected'))
   return fail('staged field: '+why?.textContent)
 const lack=document.querySelector('#fields ul.problem')
 if(!lack || lack.children.length!==1 || !lack.textContent.startsWith('bind/text: missing required input')) return fail('staged missing input')
 if(draft.graph.nodes.some(n=>n.id==='extra') || Object.hasOwn(draft.layout.positions,'extra')) return fail('staged node in the draft')
 // A redraw keeps it, selected.
 draw()
 if(!node('extra') || !node('extra').classList.contains('selected') || !field('other')) return fail('redraw lost the staged node')

 // A problem inside a field's value is marked on the field and says where.
 await node('echo').onclick()
 showProblems([{code:'INVALID_SCHEMA',node:'echo',pointer:'/nodes/1/bind/text/a~1b/c',message:'wrong'}],[])
 const deep=document.getElementById(field('text').getAttribute('aria-describedby'))
 if(!deep || deep.textContent!=='a/b/c: wrong' || node('extra')) return fail('deep pointer: '+deep?.textContent)

 // The next answer takes the staged node away, also with the inspector on it.
 ops([{op:'addNode',node:{id:'lone',kind:'task',uses:'text.echo@1.0.0',edges:{ok:'done'},bind:{text:'$input.price'}}}])
 await $('preview').onclick()
 if(!node('lone')) return fail('second staged node: '+$('report').textContent.slice(0,300))
 await node('lone').onclick()
 // The same staged node in the next answer keeps its button and the
 // inspector, with the value being typed and the focus.
 const kept=node('lone'), typed=field('text')
 typed.value='"typing again"'
 typed.focus()
 await $('preview').onclick()
 if(node('lone')!==kept || !kept.classList.contains('selected') || !kept.classList.contains('problem') || field('text')!==typed ||
    typed.value!=='"typing again"' || document.activeElement!==typed) return fail('an answer replaced the inspector of a staged node')
 kept.focus()
 await $('preview').onclick()
 if(node('lone')!==kept || document.activeElement!==kept) return fail('an answer took the focus from a staged node')

 // A preview that passes removes every mark.
 ops([set('done','length','$nodes.count.output.price'),set('echo','text','$input.price')])
 await $('preview').onclick()
 if(document.querySelectorAll('.node.problem').length!==2 || document.querySelectorAll('.node').length!==5 ||
    document.querySelectorAll('.node.selected').length!==1 || document.querySelector('.node.staged')) return fail('two marks')
 ops([])
 await $('preview').onclick()
 if($('apply').disabled || document.querySelector('.problem') || document.querySelector('[aria-invalid]') ||
    node('echo').textContent.includes('problem')) return fail('marks outlived a good preview')

 // The staged value named on a field is the one the server checked: a node
 // that is removed and added again does not keep the value staged before.
 ops([set('echo','text','VALID'),{op:'removeNode',id:'echo'},
      {op:'addNode',node:{id:'echo',kind:'task',uses:'text.echo@1.0.0',edges:{ok:'join'},bind:{text:'$input.price'}}}])
 await $('preview').onclick()
 await node('echo').onclick()
 const again=document.getElementById(field('text').getAttribute('aria-describedby'))
 if(!again || !again.textContent.startsWith('Staged "$input.price": unknown run input')) return fail('staged value of a node added again: '+again?.textContent)

 // An answer that arrives after the operations changed is dropped, whole.
 const real=window.fetch
 const hold=()=>{
   let release
   window.fetch=(...a)=>String(a[0]).includes('/patch') && !release ? new Promise(ok=>{release=()=>ok(real(...a))}) : real(...a)
   return ()=>{window.fetch=real;release()}
 }
 let release=hold()
 ops([set('echo','text','$input.price')])
 let slow=$('preview').onclick()
 ops([])
 await $('preview').onclick()
 const good=$('report').textContent
 if($('apply').disabled || good.startsWith('422')) return fail('second preview')
 $('status').textContent='as it was'
 release()
 await slow
 if($('apply').disabled || $('report').textContent!==good || $('status').textContent!=='as it was' ||
    document.querySelector('.problem')) return fail('a late answer replaced a newer one')
 release=hold()
 ops([set('echo','text','$input.price')])
 slow=$('preview').onclick()
 $('ops').value='['
 $('ops').oninput()
 release()
 await slow
 if($('report').textContent!=='' || document.querySelector('.problem')) return fail('a late answer met half typed operations: '+$('report').textContent)

 // Opening another draft does not carry marks over.
 ops([set('echo','text','$input.price')])
 await $('preview').onclick()
 if(document.querySelectorAll('.node.problem').length!==1) return fail('one mark')
 await $('new').onclick()
 if(document.querySelector('.problem') || document.querySelector('[aria-invalid]')) return fail('marks on a new draft')
 document.body.dataset.success='yes'
})()
`))
	}))
	defer srv.Close()
	cmd := exec.CommandContext(t.Context(), chrome, "--headless", "--disable-background-networking", "--no-first-run", "--disable-sync", "--disable-extensions", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--user-data-dir="+t.TempDir(), "--virtual-time-budget=10000", "--dump-dom", srv.URL+base)
	out, err := cmd.Output()
	check(t, err)
	if !bytes.Contains(out, []byte(`data-success="yes"`)) {
		at := bytes.Index(out, []byte("data-failure"))
		if at < 0 {
			at = 0
		}
		t.Fatal("Studio did not mark the problems", strings.TrimSpace(string(out[at:min(len(out), at+400)])))
	}
	l.count("draft WHERE ns=$1", 2)
}
