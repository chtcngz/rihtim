// Run with node --test cmd/rihtim-desktop/tests/ownrouters.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const app = readFileSync(require.resolve("../frontend/app.js"), "utf8");
const start = app.indexOf("function traefikHTML(");
const context = vm.createContext({
  __: (text, ...args) => text.replace(/\{(\d+)\}/g, (_, i) => args[i]), esc: (s) => String(s ?? ""),
  WHERE: {}, busy: () => false, traceHTML: () => "", state: { trace: { url: "" }, traefik: { data: null }, workspace: {}, services: [] },
});
vm.runInContext(app.slice(start, app.indexOf("\n}\n", start) + 3) + "\nthis.html = (services) => { state.services = services; return traefikHTML({ name: 'traefik' }); };", context);

test("a route by host name opens, and is not offered to the tracer, which follows paths only", () => {
  const html = context.html([{ name: "ui", label: "ui", route: "firma.com", url: "https://firma.com/", ownRouters: true, where: "host", localPort: 5173 }]);
  assert.match(html, /data-open="https:\/\/firma\.com\/"/);
  assert.doesNotMatch(html, /data-trace-url/);
  assert.match(context.html([{ name: "api", label: "api", route: "/api", url: "http://localhost/api/", where: "docker" }]), /data-trace-url="http:\/\/localhost\/api\/"/);
});
