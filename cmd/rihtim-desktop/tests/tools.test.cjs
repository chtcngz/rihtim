// Run with node --test cmd/rihtim-desktop/tests/tools.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

// The certificate generator (tools.js) with the page, the dialogs and the Go side stood in for.
const src = readFileSync(require.resolve("../frontend/tools.js"), "utf8");
const pem = (kind, text) => `-----BEGIN ${kind}-----\n${text}\n-----END ${kind}-----\n`;

function load() {
  const h = { calls: [], toasts: [], form: null, confirm: true, folder: "/certs", there: [], n: 0 };
  const body = { innerHTML: "", querySelector: () => null };
  const context = vm.createContext({
    __: (s, ...a) => s.replace(/\{(\d+)\}/g, (_, i) => String(a[Number(i)])),
    esc: (s) => String(s ?? "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/"/g, "&quot;"),
    state: { view: "tools" },
    document: { addEventListener() {}, getElementById: (id) => (id === "tl-body" ? body : null), querySelector: () => null, querySelectorAll: () => [] },
    toast: (...a) => h.toasts.push(a),
    askConfirm: async (title) => { h.calls.push(["confirm", title]); return h.confirm; },
    dkForm: (f) => { h.form = f; },
    clearTimeout, setTimeout,
    api: () => ({
      IssueRootCertificate: async (r) => { h.calls.push(["root", r]); h.n++; return { cert: pem("CERTIFICATE", "R" + h.n), key: pem("RSA PRIVATE KEY", "K" + h.n) }; },
      RootSubject: async () => ({ cn: "Dev Root", o: "Acme", isCA: true, notAfter: "2036-01-01T00:00:00Z" }),
      ChoosePEMFile: async () => ({ path: "/mine.crt", text: pem("CERTIFICATE", "MINE") }),
      ChooseCertFolder: async () => h.folder,
      CertFilesExist: async () => h.there,
      SaveCertificate: async (dir, name, cert, key) => { h.calls.push(["save", dir, name, cert, key]); return { cert: `${dir}/${name}.crt`, key: `${dir}/${name}.key` }; },
    }),
  });
  vm.runInContext(src + "\nthis.h = { TL, tlClick };", context);
  h.TL = context.h.TL;
  h.click = (act) => { const b = { dataset: { tl: act } }; return context.h.tlClick({ target: { closest: () => b } }); };
  h.html = () => body.innerHTML;
  h.saves = () => h.calls.filter((c) => c[0] === "save");
  h.create = async (v = {}) => {
    await h.click("new-root");
    const given = Object.fromEntries(h.form.fields.map((f) => [f.key, f.value]));
    return h.form.submit({ ...given, cn: "Dev Root", ...v });
  };
  return h;
}

test("a new root signs at once and asks to be saved until it is", async () => {
  const h = load();
  await h.create();
  const [, req] = h.calls.find((c) => c[0] === "root");
  assert.equal(req.keyBits, 4096);
  assert.equal(req.days, 3650);
  assert.equal(h.TL.ca.cert, pem("CERTIFICATE", "R1"));
  assert.equal(h.TL.ca.key, pem("RSA PRIVATE KEY", "K1"));
  assert.equal(h.TL.form.o, "Acme");
  assert.match(h.html(), /data-tl="save-root"/);
  await h.click("save-root");
  assert.deepEqual(h.saves()[0], ["save", "/certs", "Dev_Root", pem("CERTIFICATE", "R1"), pem("RSA PRIVATE KEY", "K1")]);
  assert.doesNotMatch(h.html(), /data-tl="save-root"/);
  assert.match(h.html(), /\/certs\/Dev_Root\.key/);
});

test("an unsaved root can still be saved after another one is chosen or it is cleared", async () => {
  for (const act of ["pick-cert", "clear-cert", "clear-key"]) {
    const h = load();
    await h.create();
    await h.click(act);
    assert.match(h.html(), /data-tl="save-root"/, act);
    assert.match(h.html(), /Dev Root/, act);
    await h.click("save-root");
    assert.equal(h.saves()[0][4], pem("RSA PRIVATE KEY", "K1"), act);
    assert.doesNotMatch(h.html(), /Dev_Root\.crt/, act + ": the saved note is about the root in use");
  }
});

test("saving a root that is turned down keeps it unsaved", async () => {
  const h = load();
  await h.create();
  h.folder = "";
  await h.click("save-root");
  h.folder = "/certs"; h.there = ["/certs/Dev_Root.key"]; h.confirm = false;
  await h.click("save-root");
  assert.equal(h.saves().length, 0);
  assert.match(h.html(), /data-tl="save-root"/);
});

test("a second root replaces an unsaved one only when that is agreed to", async () => {
  const h = load();
  await h.create();
  h.confirm = false;
  await assert.rejects(h.create({ cn: "Other" }));
  assert.equal(h.TL.newRoot.cn, "Dev Root");
  h.confirm = true;
  await h.create({ cn: "Other" });
  assert.equal(h.TL.newRoot.cn, "Other");
  await h.click("save-root");
  h.calls.length = 0;
  await h.create({ cn: "Third" });
  assert.equal(h.calls.some((c) => c[0] === "confirm"), false);
});

test("what the root's form cannot take is said in the app's language, before Go is asked", async () => {
  for (const [v, say] of [[{ cn: "" }, /CN/], [{ c: "TUR" }, /two-letter/], [{ c: "Ş" }, /two-letter/], [{ days: 0 }, /36500/], [{ days: 36501 }, /36500/], [{ days: 1.5 }, /36500/]]) {
    const h = load();
    await assert.rejects(h.create(v), say, JSON.stringify(v));
    assert.equal(h.calls.length, 0, JSON.stringify(v));
  }
});

test("an error of the root before does not stay with the new one", async () => {
  const h = load();
  h.TL.error = "the root key does not belong to the root certificate";
  await h.create();
  assert.doesNotMatch(h.html(), /does not belong/);
});
