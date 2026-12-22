//go:build desktop && production && labwebview

package main

import (
	"context"
	"encoding/json"
	"fmt"
	win "golang.org/x/sys/windows"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/fstest"
	"time"

	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wr "github.com/wailsapp/wails/v2/pkg/runtime"
)

type LabResult struct{ result chan string }

func (r *LabResult) Finish(s string) {
	select {
	case r.result <- s:
	default:
	}
}

// Exercise the embedded panel and actual Wails bindings in an isolated WebView2 profile.
func TestLabWebView(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := win.NewLazySystemDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if int32(hr) < 0 {
		t.Fatalf("CoInitializeEx: %x", hr)
	}
	defer ole.NewProc("CoUninitialize").Call()
	root := t.TempDir()
	t.Setenv("AppData", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/openapi.json" {
			fmt.Fprint(w, `{"openapi":"3.0.0","components":{"schemas":{"Greeting":{"type":"object","properties":{"greeting":{"type":"string"}}}}},"paths":{"/hello":{"get":{"summary":"demo","responses":{"200":{"content":{"application/json":{"schema":{"$ref":"#/components/schemas/Greeting"}}}}}}}}}`)
			return
		}
		if r.URL.Path == "/hello" {
			fmt.Fprint(w, "webview-response")
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	yaml := fmt.Sprintf("project: demo\nservices:\n  api:\n    image: demo\n    local_port: %d\n    env:\n      DB_HOST: db\n    compose:\n      depends_on: [db]\n  db:\n    image: postgres\n    port: 5432\n", port)
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	a := &App{stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}
	defer a.labProxy.Stop()
	if _, e := a.LabInspect(root); e != nil {
		t.Fatal(e)
	}
	path, _ := json.Marshal(root)
	html := `<!doctype html><html><head></head><body><main></main><script src="/lab.js"></script><script>
 const LANG="tr",state={view:"tools",workspace:{root:` + string(path) + `},services:[],selected:"api"},TL={tool:"lab"};
 const __=String,esc=String,api=()=>window.go.main.App,askConfirm=async()=>true;
 const q=s=>document.querySelector(s);
 async function wait(check){for(let i=0;i<160;i++){if(check())return;await new Promise(r=>setTimeout(r,50));}throw Error("timeout "+document.body.innerText.slice(-200));}
 async function click(s){await wait(()=>q(s)&&!q(s).disabled&&!q("section")?.inert);q(s).click();}
 window.addEventListener("load",async()=>{
 try{
  await wait(()=>window.go?.main?.App);
  await renderLab(q("main"));
  await wait(()=>q("[data-node]"));
  await click('[data-labtab="1"]');await wait(()=>q("tbody")?.textContent.includes("DB_HOST"));
  await click('[data-labtab="2"]');await click("[data-discover]");await click("[data-ops] button");await click("[data-send]");
  await wait(()=>q("pre")?.textContent.includes("webview-response"));
  await wait(()=>q("details")?.textContent.includes("greeting"));
  await click('[data-labtab="3"]');await click("[data-start]");await click("[data-session] button");
  await wait(()=>!q("[data-session] button"));
  await click('[data-labtab="4"]');await click("[data-create]");await click("summary");await click("[data-recover]");
  await wait(()=>q(".lab-message").textContent.includes(".recovered-"));
  await click("[data-fork]");await wait(()=>q(".lab-message").textContent.includes(".recovery-"));
  const confirm=q("[data-confirm]");
  if(!q("[data-replace]").disabled)throw Error("in-place guard missing");
  confirm.value="wrong";confirm.oninput();
  if(!q("[data-replace]").disabled)throw Error("accepted mismatched name");
  confirm.value="demo";confirm.oninput();
  if(q("[data-replace]").disabled)throw Error("matching project not accepted");
  await window.go.main.LabResult.Finish("ok");
 }catch(e){window.go.main.LabResult.Finish(String(e));}
 });
 </script></body></html>`
	script, err := assets.ReadFile("frontend/lab.js")
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{"index.html": {Data: []byte(html)}, "lab.js": {Data: script}}
	r := &LabResult{make(chan string, 1)}
	done := make(chan string, 1)
	profile := t.TempDir()
	// WebView's child processes release their profile asynchronously after Quit.
	t.Cleanup(func() {
		end := time.Now().Add(10 * time.Second)
		for time.Now().Before(end) {
			if os.RemoveAll(profile) == nil {
				return
			}
			time.Sleep(150 * time.Millisecond)
		}
	})
	err = wails.Run(&options.App{Title: "Rıhtım isolated test", StartHidden: true, Width: 1100, Height: 800, Windows: &windows.Options{WebviewUserDataPath: profile}, AssetServer: &assetserver.Options{Assets: files}, Bind: []any{a, r}, OnStartup: func(ctx context.Context) {
		a.ctx = ctx
		go func() {
			select {
			case s := <-r.result:
				done <- s
			case <-time.After(45 * time.Second):
				done <- "webview timeout"
			}
			wr.Quit(ctx)
		}()
	}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-done:
		if msg != "ok" {
			t.Fatal(msg)
		}
	default:
		t.Fatal("webview closed before completion")
	}
}
