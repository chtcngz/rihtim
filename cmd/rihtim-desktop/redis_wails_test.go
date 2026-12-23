//go:build windows && production && redisui

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	winopts "github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/stack"
)

// Only this isolated test window replaces the OS question. The rest of the
// binding, editor, ticket validation and command are the production path.
type RedisFixture struct {
	app *App
}

// This measures the fixture process tree, excluding Docker. Summed working
// sets include shared pages, so report changes, not physical RAM savings.
func (f *RedisFixture) Sample(label string) {
	var rss uint64
	var cpu float64
	count := 0
	var visit func(*process.Process)
	visit = func(p *process.Process) {
		if m, err := p.MemoryInfo(); err == nil {
			rss += m.RSS
			count++
		}
		if times, err := p.Times(); err == nil {
			cpu += times.User + times.System
		}
		children, _ := p.Children()
		for _, child := range children {
			visit(child)
		}
	}
	p, err := process.NewProcess(int32(os.Getpid()))
	if err != nil {
		return
	}
	visit(p)
	fmt.Printf("%s processes=%d RSS=%.1f MiB cumulative CPU=%.3fs goroutines=%d\n", label, count, float64(rss)/(1<<20), cpu, goruntime.NumGoroutine())
}

func (f *RedisFixture) Confirm(token, ticket string, c explorer.RedisChange) (bool, error) {
	return f.app.changeRedis(token, ticket, c, func(msg string) bool {
		if !strings.Contains(msg, "DB 0") || !strings.Contains(msg, `"`+c.Key+`"`) {
			return false
		}
		if c.Key == "sample" {
			return c.Action == "update" && c.Value == "changed"
		}
		if c.Key == "fixture:hash" {
			return c.Action == "delete" || c.Kind == "hash" && c.Field == "a" && (c.Action == "put" || c.Action == "create")
		}
		return c.Key == "fixture-only" && ((c.Action == "create" && c.Value == "temporary") ||
			(c.Action == "expire" && c.Millis == "60000" && strings.Contains(msg, "60000 ms")) ||
			c.Action == "persist" || c.Action == "delete")
	})
}

func TestRedisWindow(t *testing.T) {
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	root := t.TempDir()
	project := fmt.Sprintf("redisui%d", time.Now().UnixNano())
	for name, data := range map[string]string{
		"rihtim.yaml":  "project: " + project + "\ncompose:\n  files: [compose.yaml]\n",
		"compose.yaml": "services:\n  cache:\n    image: redis:7-alpine\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cli := func(args ...string) string {
		b, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, b)
		}
		return strings.TrimSpace(string(b))
	}
	id := cli("run", "--pull=never", "-p", "127.0.0.1::6379", "-d", "--label", "com.docker.compose.project="+project, "--label", "com.docker.compose.service=cache", "redis:7-alpine", "redis-server", "--requirepass", project)
	if len(id) != 64 {
		t.Fatal(id)
	}
	defer cli("rm", "-fv", id)
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if cli("exec", "-e", "REDISCLI_AUTH="+project, id, "redis-cli", "SET", "sample", "initial") != "OK" {
		t.Fatal("seed")
	}
	a := &App{contexts: docker.DefaultManager(), stack: s}
	fixture := &RedisFixture{a}
	cfg, _ := json.Marshal(map[string]string{"root": root, "id": id, "perf": os.Getenv("RIHTIM_REDIS_PERF"), "address": cli("port", id, "6379/tcp"), "password": project})
	html := `<!doctype html><html><head><meta charset="utf-8"><link rel="stylesheet" href="/redis.css"></head><body>
 <script src="/redis.js"></script><script src="/redis-tools.js"></script><script>
 const state={workspace:` + string(cfg) + `};
 const __=s=>s,esc=s=>String(s).replaceAll("<","&lt;");
 const api=()=>({...window.go.main.App,RedisChange:window.go.main.RedisFixture.Confirm});
 const on=(name,fn)=>window.runtime.EventsOn(name,fn);
 const wait=async f=>{for(let n=0;n<150;n++){if(f())return;await new Promise(r=>setTimeout(r,60));}throw Error(document.body.innerText.slice(0,500));};
 async function check(){
 const sample=window.go.main.RedisFixture.Sample;
 const sleep=ms=>new Promise(r=>setTimeout(r,ms));
 if(state.workspace.perf){
   await sleep(1500);
   await sample("baseline");
 }
 await openRedisView(state.workspace.id,"cache");
 const get=s=>document.querySelector(s);
 await wait(()=>get(".rv-keys button"));
 get(".rv-keys button").click();
 await wait(()=>get(".rv-value pre")?.textContent==="initial");
 if(get(".rv-actions").hidden)throw Error("missing edit grant");
 get('[data-change="update"]').click();
 get(".rv-edit textarea").value="changed";
 get(".rv-edit form").requestSubmit();
 await wait(()=>get(".rv-value pre")?.textContent==="changed");
 const submit=async(action,input)=>{
   const btn=get(action==="create"?"[data-create]":'[data-change="'+action+'"]');
   if(btn.disabled||btn.hidden||btn.closest("[hidden]"))throw Error("unavailable "+action);
   btn.click();
   const form=get(".rv-edit form");
   for(const [name,text] of Object.entries(input)){
     form.elements[name].value=text;
     form.elements[name].dispatchEvent(new Event("change"));
   }
   form.requestSubmit();
   await wait(()=>!get(".rv-edit")&&!redisView.loading&&(action==="delete"||redisView.page?.ticket));
 };
 await submit("create",{key:"fixture-only",value:"temporary"});
 if(get(".rv-value pre").textContent!=="temporary")throw Error("create");
 await submit("expire",{millis:"60000"});
 if(!(Number(redisView.page.ttl)>0))throw Error("expiry");
 await submit("persist",{});
 if(redisView.page.ttl!=="-1")throw Error("persist");
 await submit("delete",{});
 if(get(".rv-keys").textContent.includes("fixture-only"))throw Error("delete");
 await submit("create",{kind:"hash",key:"fixture:hash",field:"a",value:"temporary"});
 get(".rv-row-actions button").click();
 if(get(".rv-edit [name=field]").value!=="a"||get(".rv-edit textarea[name=value]").value!=="temporary")throw Error("prefill");
 get(".rv-edit textarea[name=value]").value="updated";
 get(".rv-edit form").requestSubmit();
 await wait(()=>!get(".rv-edit")&&!redisView.loading&&redisView.page?.ticket);
 if(!get(".rv-value").textContent.includes("updated"))throw Error("hash edit");
 get(".rv-bar input").click();
 await wait(()=>get(".rv-keys summary"));
 if(get(".rv-keys summary").textContent!=="fixture:")throw Error("folder");
 get(".rv-keys details button").click();
 await wait(()=>redisView.page?.ticket);
 await submit("delete",{});
 for(const tool of ["stats","memory","slow","console"]){
   get('[data-tool="'+tool+'"]').click();
   if(tool==="console")get(".rv-extra form").requestSubmit();
   await wait(()=>get(".rv-report td"));
   if(tool==="console"&&!get(".rv-report").textContent.includes("PONG"))throw Error("console");
   get(".rv-extra").close();
   await wait(()=>!get(".rv-extra"));
 }
 get('[data-tool="sub"]').click();
 get('.rv-extra [name="channel"]').value="test";
 get(".rv-extra form").requestSubmit();
 await wait(()=>get(".rv-extra output").textContent==="Subscribed");
 get(".rv-extra [data-stop]").click();
 get(".rv-extra").close();
 await wait(()=>!get(".rv-extra"));
 if(state.workspace.perf){
   await sample("open");
   await sleep(5000);
   await sample("idle-5s");
   const times=[];
   for(let n=0;n<50;n++){
     const start=performance.now();
     await api().RedisRead(redisView.session.token,{db:0,pattern:"*",cursor:"0"});
     times.push(performance.now()-start);
   }
   times.sort((a,b)=>a-b);
   await sample("50 scans p50="+times[24].toFixed(1)+"ms p95="+times[47].toFixed(1)+"ms");
   for(let n=0;n<50;n++){
     closeRedisView();
     await openRedisView(state.workspace.id,"cache");
     await wait(()=>get(".rv-keys button"));
   }
   await sample("50 reopens");
 }
 closeRedisView();
 if(state.workspace.perf){await sleep(1500); await sample("closed");}
 redisConnection();
 const login=get(".rv-extra form");
 login.elements.address.value=state.workspace.address;
 login.elements.username.value="default";
 login.elements.password.value=state.workspace.password;
 login.requestSubmit();
 await wait(()=>get(".rv-keys button"));
 get(".rv-keys button").click();
 await wait(()=>get(".rv-value pre")?.textContent==="changed");
 closeRedisView();
 return "ok";
 }
 </script></body></html>`
	files := fstest.MapFS{"index.html": {Data: []byte(html)}}
	for _, name := range []string{"redis.js", "redis-tools.js", "redis.css"} {
		b, e := assets.ReadFile("frontend/" + name)
		if e != nil {
			t.Fatal(e)
		}
		files[name] = &fstest.MapFile{Data: b}
	}
	result := make(chan string, 1)
	err = wails.Run(&options.App{Title: "Redis UI test", StartHidden: true, Width: 1080, Height: 720,
		Windows:     &winopts.Options{WebviewUserDataPath: filepath.Join(root, "webview")},
		AssetServer: &assetserver.Options{Assets: files}, Bind: []any{a, fixture},
		OnStartup: func(ctx context.Context) {
			a.ctx = ctx
			runtime.EventsOnce(ctx, "redis-test", func(data ...interface{}) { result <- fmt.Sprint(data[0]); runtime.Quit(ctx) })
			go func() {
				select {
				case <-time.After(70 * time.Second):
					runtime.Quit(ctx)
				case <-ctx.Done():
				}
			}()
		},
		OnDomReady: func(ctx context.Context) {
			runtime.WindowExecJS(ctx, `check().then(r=>window.runtime.EventsEmit("redis-test",r)).catch(e=>window.runtime.EventsEmit("redis-test",String(e.stack||e)+" "+document.body.innerText.slice(0,500)))`)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-result:
		if r != "ok" {
			t.Fatal(r)
		}
	default:
		t.Fatal("WebView timed out")
	}
	if cli("exec", "-e", "REDISCLI_AUTH="+project, id, "redis-cli", "GET", "sample") != "changed" {
		t.Fatal("independent read failed")
	}
	if cli("exec", "-e", "REDISCLI_AUTH="+project, id, "redis-cli", "EXISTS", "fixture-only") != "0" {
		t.Fatal("temporary value left")
	}
}
