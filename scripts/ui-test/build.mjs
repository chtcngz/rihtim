// node build.mjs <rihtim source folder> <out.exe>
// The desktop app as it is released, but its page can be driven (WebView2 debugging port 9333) and it
// is its own single instance next to an installed Rıhtım. The source folder is not changed: main.go
// is replaced with -overlay, Wails with a patched copy through -modfile.
import { execFileSync } from "node:child_process";
import * as fs from "node:fs"; import path from "node:path"; import os from "node:os";
const [, , src, out] = process.argv; if (!src || !out) { console.error("node build.mjs <source> <out.exe>"); process.exit(2); }
const go = process.env.GO || "go", S = path.resolve(src), tmp = fs.mkdtempSync(path.join(os.tmpdir(), "rihtim-build-"));
const run = (...a) => execFileSync(go, a, { cwd: S, env: { ...process.env, GOWORK: "off" }, encoding: "utf8", stdio: ["ignore", "pipe", "inherit"] }).trim();
const once = (t, a, b) => { if (t.split(a).length !== 2) throw Error("expected once: " + a); return t.replace(a, () => b); };
try {
  run("mod", "download", "github.com/wailsapp/wails/v2");
  const wails = path.join(tmp, "wails"); fs.cpSync(run("list", "-m", "-f", "{{.Dir}}", "github.com/wailsapp/wails/v2"), wails, { recursive: true });
  const fe = path.join(wails, "internal/frontend/desktop/windows/frontend.go"); fs.chmodSync(fe, 0o666);
  const anchor = "chromium := edge.NewChromium()";
  let t = fs.readFileSync(fe, "utf8"); const at = t.includes(anchor) ? anchor : t.match(/^\s*chromium\.DataPath = .*$/m)?.[0]; if (!at) throw Error("Wails changed: no place for the debugging port");
  fs.writeFileSync(fe, once(t, at, at + '\n\tchromium.AdditionalBrowserArgs = append(chromium.AdditionalBrowserArgs, "--remote-debugging-port="+cmp.Or(os.Getenv("RIHTIM_TEST_PORT"), "9333"), "--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding")\n').replace(/import \(/, 'import (\n\t"cmp"' + (/^\s*"os"$/m.test(t) ? "" : '\n\t"os"')));
  const main = path.join(S, "cmd/rihtim-desktop/main.go"), m2 = path.join(tmp, "main.go");
  fs.writeFileSync(m2, fs.readFileSync(main, "utf8").replace(/(UniqueId:\s*)"[^"]+"/, '$1"rihtim-desktop-ui-test"'));
  fs.writeFileSync(path.join(tmp, "overlay.json"), JSON.stringify({ Replace: { [main]: m2 } }));
  fs.copyFileSync(path.join(S, "go.mod"), path.join(tmp, "go.mod")); fs.copyFileSync(path.join(S, "go.sum"), path.join(tmp, "go.sum"));
  run("mod", "edit", "-replace=github.com/wailsapp/wails/v2=" + wails, path.join(tmp, "go.mod"));
  // go.work (Rıhtım's own go-webview2) and -modfile exclude each other: the copy is put in here instead.
  const wv = path.join(S, "third_party/go-webview2"); if (fs.existsSync(wv)) run("mod", "edit", "-replace=github.com/wailsapp/go-webview2=" + wv, path.join(tmp, "go.mod"));
  run("build", "-modfile=" + path.join(tmp, "go.mod"), "-overlay=" + path.join(tmp, "overlay.json"), "-tags", "desktop,production", "-ldflags", "-s -w -H windowsgui", "-o", path.resolve(out), "./cmd/rihtim-desktop");
  console.log("built " + path.resolve(out));
} finally { fs.rmSync(tmp, { recursive: true, force: true }); }
