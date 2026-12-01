package webui

import (
	"net/http"
	"os"
	"testing"
	"time"
)

// Local-only, synthetic keyboard harness. No NF/configuration calls or secrets.
func TestCompletionBrowserFixture(t *testing.T) {
	if os.Getenv("MMT_COMPLETION_BROWSER_FIXTURE") != "1" {
		t.Skip("opt-in browser interaction fixture")
	}
	done := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/field-completion.js", Completion)
	mux.HandleFunc("/stop", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		done <- struct{}{}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<!doctype html><html><head><title>Synthetic completion tests</title></head><body>
<h1>Synthetic keyboard test — no network functions</h1>
<form id="form"><label>Example filter<input id="example" data-complete-placeholder placeholder="ngap || e1ap || nr-rrc"></label><br>
<label>Observed choice<input id="observed" list="values"></label><datalist id="values"><option value="rrc.fsm"></option><option value="rrc.security"></option></datalist><br>
<label>Instruction<input id="instruction" placeholder="Choose or type exact value"></label><br>
<label>Protected secret<input id="secret" type="password" data-complete-placeholder placeholder="NOT-A-SECRET"></label><br>
<label>Numeric example<input id="number" type="number" data-complete-placeholder placeholder="106"></label><br>
<label>JSON example<textarea id="json" data-complete-placeholder placeholder='{"type":"object"}'></textarea></label><br>
<button id="after" type="button">After fields</button></form>
<button id="caret" type="button">Put example caret at start</button><button id="selection" type="button">Select example text</button><button id="update" type="button">Replace observed suggestions</button>
<pre id="events">No events</pre>
<script src="field-completion.js"></script><script>
let counts={input:0,change:0,submit:0};
document.querySelector('#form').onsubmit=e=>{counts.submit++;e.preventDefault();};
for(const name of ['input','change'])document.addEventListener(name,e=>{if(e.target.matches('input,textarea'))counts[name]++;});
document.addEventListener('keydown',e=>{document.querySelector('#events').textContent=JSON.stringify({key:e.key,prevented:e.defaultPrevented,value:e.target.value,start:e.target.selectionStart,end:e.target.selectionEnd,counts});});
document.querySelector('#caret').onclick=()=>{const f=document.querySelector('#example');f.focus();f.setSelectionRange(0,0);};
document.querySelector('#selection').onclick=()=>{const f=document.querySelector('#example');f.focus();f.select();};
document.querySelector('#update').onclick=()=>{document.querySelector('#values').replaceChildren(new Option('mac.scheduler','mac.scheduler'));document.querySelector('#observed').focus();};
</script></body></html>`))
	})
	srv := &http.Server{Addr: "127.0.0.1:17094", Handler: mux, ReadHeaderTimeout: time.Second}
	t.Cleanup(func() { srv.Close() })
	errors := make(chan error, 1)
	go func() { errors <- srv.ListenAndServe() }()
	t.Log("Synthetic browser fixture http://127.0.0.1:17094")
	select {
	case <-done:
	case err := <-errors:
		t.Fatal(err)
	case <-time.After(8 * time.Minute):
		t.Fatal("browser fixture timeout")
	}
}
