// Run with node --test cmd/rihtim-desktop/tests/plugins.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const script = readFileSync(require.resolve("../frontend/plugins.js"), "utf8");

function extensions(api = {}) {
  const listeners = {};
  const events = { addEventListener(name, callback) { listeners[name] = callback; } };
  const context = vm.createContext({
    window: events, document: events, state: { tasks: [] },
    api: () => api, $: () => null, toast() {}, esc: String, clearTimeout,
  });
  vm.runInContext(readFileSync(require.resolve("../frontend/i18n.js"), "utf8"), context);
  vm.runInContext(script + "\nthis.model = EXT;", context);
  context.click = (id, ext) => {
    context.state.view = "extensions";
    return listeners.click({ target: { closest: () => ({ dataset: { id, ext } }) } });
  };
  return context;
}

test("RedisInsight install waits for acceptance and honors cancellation", async () => {
  const installs = [];
  const ui = extensions({
    InstallExtension(id) { installs.push(id); },
    Extensions() { return []; },
  });
  ui.askConfirm = async () => false;
  await ui.click("redisinsight", "install");
  assert.deepEqual(installs, []);
  ui.askConfirm = async () => true;
  await ui.click("redisinsight", "install");
  assert.deepEqual(installs, ["redisinsight"]);
});

test("a running extension task blocks repeat actions until it finishes", async () => {
  const actions = [];
  const ui = extensions({
    SetExtensionRunning(id, on) { actions.push([id, on]); },
    Extensions() { return []; },
  });
  ui.state.tasks = [{ service: "ext:akhq", running: true }];
  await ui.click("akhq", "stop");
  assert.deepEqual(actions, []);
  ui.state.tasks[0].running = false;
  await ui.click("akhq", "stop");
  await ui.click("akhq", "start");
  assert.deepEqual(actions, [["akhq", false], ["akhq", true]]);
});

test("a repaint during save cannot bring back the old broker list", async () => {
  const x = { id: "akhq", needs: ["kafka"], manual: [] };
  const connection = { name: "test", bootstrap: "kafka:29092" };
  let saves = 0;
  const ui = extensions({
    SetExtensionManual() { saves++; },
    Extensions() {
      // A status event can render the previous list before the new snapshot arrives.
      ui.extSettings(x);
      return [{ ...x, manual: [connection] }];
    },
  });
  ui.extManualDraft(x).push(connection);
  const saving = ui.extCall("SetExtensionManual", x.id, [connection]);
  await ui.extCall("SetExtensionManual", x.id, []);
  await saving;
  assert.equal(saves, 1);
  const current = ui.extFind(x.id);
  assert.match(ui.extSettings(current), /value="kafka:29092"/);
  assert.equal(ui.extManualCanSave(current), false);
  assert.equal(ui.extensionBusy(x.id), false);
});

test("failed saves keep the connection draft", async () => {
  const x = { id: "akhq", needs: ["kafka"] };
  const ui = extensions({
    SetExtensionManual() { throw Error("busy"); },
    Extensions() { return [x]; },
  });
  const draft = ui.extManualDraft(x);
  draft.push({ name: "test", bootstrap: "kafka:29092" });
  await ui.extCall("SetExtensionManual", x.id, draft);
  assert.equal(ui.extManualDraft(x), draft);
  assert.equal(ui.extManualCanSave(x), true);
});

test("a workspace switch invalidates an in-flight snapshot and the previous address", async () => {
  let finish;
  const ui = extensions({ Extensions: () => new Promise(resolve => { finish = resolve; }) });
  ui.model.ws.akhq = { bootstrap: "old:9092" };
  const loading = ui.loadExtensions();
  ui.resetExtensionWorkspace();
  finish([{ id: "akhq" }]);
  await loading;
  assert.equal(ui.model.list, null);
  assert.equal(ui.model.ws.akhq, undefined);
});

test("invalid, current and occupied extension ports stay disabled after a repaint", () => {
  const ui = extensions();
  const x = { id: "akhq", port: 8085 };
  ui.model.portCheck.akhq = { port: 8086, free: false };
  for (const value of ["", "0", "-1", "1.5", "65536", "8085", "8086"]) {
    assert.equal(ui.extCanMove(x, value), false, value);
  }
  assert.equal(ui.extCanMove(x, "8087"), true);
});

test("the page lists what can be installed, and nothing built in", () => {
  const ui = extensions();
  const main = { querySelector: () => null, querySelectorAll: () => [] };
  Object.assign(ui, { IC: {}, document: { activeElement: null } });
  ui.state.view = "extensions";
  ui.state.workspace = { gatewayKind: "traefik" };
  ui.model.list = [{ id: "akhq", name: "AKHQ", version: "1", state: "available", description: "", needs: ["kafka"] }];
  ui.paintExtensions(main);
  assert.equal(main.innerHTML.match(/class="ext-card/g).length, 1);
  assert.match(main.innerHTML, /AKHQ/);
  assert.doesNotMatch(main.innerHTML, /Traefik Studio|NATS|Built/);
});
