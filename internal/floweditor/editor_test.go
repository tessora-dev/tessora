package floweditor

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	"example.com/tessora/examples/research"
	"example.com/tessora/internal/dataflow"
	"example.com/tessora/internal/verify"
	"go.yaml.in/yaml/v3"
)

func TestEditor(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("requires edition")
	}
	f, e := verify.ProfileFiles(root)
	if e != nil {
		t.Fatal(e)
	}
	demo, e := research.Load(f)
	if e != nil {
		t.Fatal(e)
	}
	var reviewer string
	p := dataflow.Profile{FlowSchema: demo.Schema, LayoutSchema: demo.Layout, Resolve: func(n dataflow.Node) (dataflow.Contract, error) {
		c, e := demo.Resolve(n)
		c.Reviewer = reviewer
		return c, e
	}}
	d := p.Open(demo.Source, demo.Positions)
	if d.Diagnostic != nil {
		t.Fatal(d.Diagnostic)
	}
	orig, layout, e := d.Export()
	if e != nil {
		t.Fatal(e)
	}
	d.Layout.Positions[0].Y += 50
	for range 2 {
		next, pos, e := d.Export()
		if e != nil || !bytes.Equal(orig, next) || bytes.Equal(layout, pos) {
			t.Fatal("layout drift", e)
		}
		d = p.Open(next, pos)
	}
	var raw any
	if e = yaml.Unmarshal(orig, &raw); e != nil {
		t.Fatal(e)
	}
	strict, e := yaml.Marshal(raw)
	if e != nil {
		t.Fatal(e)
	}
	round, _, e := p.Open(strict, nil).Export()
	if e != nil || !bytes.Equal(round, orig) {
		t.Fatal("YAML drift", e)
	}
	reviewer = "independent"
	if _, _, e = d.Export(); e == nil {
		t.Fatal("review reused")
	}
	reviewer = ""
	unknown := bytes.ReplaceAll(orig, []byte(dataflow.Language), []byte("future-9"))
	frozen := p.Open(unknown, nil)
	if _, _, e = frozen.Export(); !errors.Is(e, dataflow.ReadOnly) || !bytes.Equal(unknown, frozen.Original) {
		t.Fatal("lossy import")
	}
	for _, bad := range [][]byte{
		bytes.ReplaceAll(orig, []byte("/status"), []byte("/absent")),
		bytes.ReplaceAll(orig, []byte("/status"), []byte("/0")),
		bytes.ReplaceAll(orig, []byte(`"needs":["first"]`), []byte(`"needs":[]`)),
		bytes.ReplaceAll(orig, []byte(`"needs":[]`), []byte(`"needs":["second"]`)),
		bytes.ReplaceAll(orig, []byte(`"language":`), []byte(`"language":"x","language":`)),
		append([]byte("anchor: &b []\n"), strict...),
	} {
		if p.Open(bad, nil).Diagnostic == nil {
			t.Fatal("unsafe import")
		}
	}
	if p.Open(orig, f["engineering/acceptance/wrong-layout.json"]).Diagnostic == nil {
		t.Fatal("layout substitution")
	}
	t.Log("C430–431 canonical JSON and YAML, two exports after move", d.Graph.Digest, "changed reviewer denied, unknown bytes retained")
	t.Run("Chrome", func(t *testing.T) {
		chrome := os.Getenv("TESSORA_TEST_CHROME")
		if chrome == "" {
			t.Skip("requires Chrome")
		}
		h := Handler(p, demo.Source)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.ServeHTTP(w, r)
			if r.URL.Path == "/editor.js" {
				_, _ = w.Write([]byte(`
;(async()=>{
 for(let i=0;!doc && i<100;i++)await new Promise(r=>setTimeout(r,25))
 const original=doc.source
 const card=document.querySelector('.node')
 card.dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowRight'}))
 if(doc.layout.positions[0].x!==8)return
 for(let i=0;i<2;i++){const r=await compile(doc.layout);if(r.source!==original||r.layout.positions[0].x!==8)return}
 const future=original.replace('dataflow-1','other')
 await load(future)
 if(source.value===future && source.readOnly && el("export").disabled && !document.querySelector('.node')) document.body.dataset.success="yes"
})()
`))
			}
		}))
		defer server.Close()
		cmd := exec.CommandContext(t.Context(), chrome, "--headless", "--disable-background-networking", "--no-first-run", "--disable-sync", "--disable-extensions", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--user-data-dir="+t.TempDir(), "--virtual-time-budget=10000", "--dump-dom", server.URL)
		out, e := cmd.Output()
		if e != nil || !bytes.Contains(out, []byte(`data-success="yes"`)) {
			t.Fatal("browser flow", e)
		}
	})
}
