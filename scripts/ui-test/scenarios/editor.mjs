// The editor of a service's files: undo, folding, find and replace, and the windows that go to a file or a text.
const COMPOSE = "docker-compose.yml", OTHER = "web/index.html", MARK = "aranacak-kelime";
const disk = (S, f = COMPOSE) => S.path.join(S.project, f), read = (S, f) => S.fs.readFileSync(disk(S, f), "utf8").replaceAll("\r", "");
const text = (S) => S.p.evaluate(() => document.querySelector("#file-text")?.value ?? null);
const file = async (S, name = COMPOSE, service = "api") => { await S.open(service); await S.tab("files"); await S.p.locator(`#main :text-is("${name}")`).first().click({ timeout: 20000 }); await S.sleep(600); await S.until(name + " is in the editor", async () => (await text(S))?.length > 0); await S.p.locator("#file-text").focus(); };
// The lines that are shown: the editor's own text is always the whole one.
const lines = (S) => S.p.evaluate(() => document.querySelector('#main .gutter-inner').textContent.trim().split('\n').length);
const keys = async (S, ...ks) => { for (const k of ks) { await S.p.keyboard.press(k); await S.sleep(120); } };
const saved = (S) => S.until("the editor is saved", () => S.p.evaluate(() => !state.files.saving && !serviceDirty()), 10);
// Files are put back as they were, also where a test stops halfway; the editor lets go of what was typed.
const kept = {}, keep = (S, ...fs) => { for (const f of fs) kept[f] ??= S.fs.readFileSync(disk(S, f)); };
const back = async (S) => {
  await S.clear();
  const revert = S.p.locator('#main button:has-text("Revert"):enabled'); if (await revert.count()) { await revert.first().click(); await S.p.locator(".modal .btn:visible").last().click({ timeout: 1500 }).catch(() => 0); }
  for (const [f, b] of Object.entries(kept)) { if (!S.fs.readFileSync(disk(S, f)).equals(b)) S.fs.writeFileSync(disk(S, f), b); delete kept[f]; }
  await S.sleep(300);
};
const put = (S, f, line) => { keep(S, f); S.fs.appendFileSync(disk(S, f), line); };
const rows = (S) => S.p.evaluate(() => [...document.querySelectorAll(".gt-row")].map((r) => r.innerText.replace(/\s+/g, " ").trim()));
const count = (S) => S.p.locator(".gt-count").innerText();
const search = async (S, key, q) => { await S.p.keyboard.press(key); await S.p.locator(".gt-q").waitFor(); await S.p.locator(".gt-q").fill(q); };

export default [
  { name: "undo takes typing back step by step, redo brings it again", after: back, async run(S) {
    await file(S); const was = await text(S); await keys(S, "Control+End"); await S.p.keyboard.type("# birinci"); await S.sleep(1200); await S.p.keyboard.press("Enter"); await S.p.keyboard.type("# ikinci"); const full = await text(S);
    S.must(full.endsWith("# birinci\n# ikinci"), "typed: " + full.slice(-40)); let steps = 0;
    while (await text(S) !== was && steps++ < 40) await keys(S, "Control+z"); S.same(await text(S), was, "after undo:"); S.must(steps > 1, "one undo took everything back");
    for (let i = 0; i < 40 && await text(S) !== full; i++) await keys(S, "Control+Shift+z"); S.same(await text(S), full, "after redo:"); S.same(read(S).includes("birinci"), false, "undo wrote the file:"); } },
  { name: "undo also takes back a replaced selection and a cut line", after: back, async run(S) {
    await file(S); const was = await text(S); await keys(S, "Control+Home", "Shift+End"); await S.p.keyboard.type("x"); S.must((await text(S)).startsWith("x\n"), "the selection was not replaced"); for (let i = 0; i < 5 && await text(S) !== was; i++) await keys(S, "Control+z"); S.same(await text(S), was, "after undo:"); } },
  { name: "folding hides a block and does not change the file", after: back, async run(S) {
    await file(S); const was = await text(S), all = await lines(S), marks = () => S.p.locator("#main .fm:visible").count(), folded = () => S.p.locator("#main .fm.folded").count(); S.must(await marks() > 2, "fold marks: " + await marks());
    await S.p.locator("#main .fm:visible").nth(1).click(); await S.until("one block is folded", async () => await folded() === 1, 5); S.must(await lines(S) < all, "no line is hidden"); S.same(await text(S), was, "what would be saved:");
    await S.p.locator("#main .fm.folded").first().click(); await S.until("unfolded", async () => await folded() === 0, 5); S.same(await text(S), was, "after unfolding:");
    await S.p.locator("#file-text").focus(); await keys(S, "Control+Shift+-"); await S.until("all is folded", async () => await lines(S) < all / 2, 5); await S.shot("editor-folded");
    await keys(S, "Control+Shift+="); await S.until("all is open", async () => await lines(S) === all, 5); S.must(!await S.p.locator('#main button:has-text("Revert"):enabled').count(), "folding counts as a change"); } },
  { name: "a folded block is saved whole", after: back, async run(S) {
    keep(S, COMPOSE); await file(S); const was = read(S); await keys(S, "Control+Shift+-"); await S.sleep(400); S.must(await lines(S) < was.split("\n").length / 2, "nothing is folded"); await keys(S, "Control+End"); await S.p.keyboard.press("Enter"); await S.p.keyboard.type("# sonda"); await S.p.keyboard.press("Control+s");
    await S.until("saved", () => /# sonda/.test(read(S)), 8); await saved(S); S.same(read(S).replace(/\n?# sonda/, "").trimEnd(), was.trimEnd(), "the rest of the file:"); } },
  { name: "find counts the matches, replace changes one, then all, and undo takes it back", after: back, async run(S) {
    await file(S); const was = await text(S), n = was.split("busybox").length - 1, bar = S.p.locator(".code-find"); S.must(n > 2, "busybox in the file: " + n);
    await keys(S, "Control+f"); await bar.locator(".code-find-q").fill("BUSYBOX"); await S.until("every match is counted", async () => new RegExp(`\\b${n}\\b`).test(await bar.locator(".code-find-n").innerText()), 5);
    await bar.locator("[data-find=case]").click(); await S.until("none in capitals", async () => !new RegExp(`\\b${n}\\b`).test(await bar.locator(".code-find-n").innerText()), 5); await bar.locator("[data-find=case]").click(); await bar.locator("[data-find=close]").click();
    await S.p.locator("#file-text").focus(); await keys(S, "Control+r"); await bar.locator(".code-find-q").fill("busybox"); await bar.locator(".code-find-rq").fill("kutu"); await bar.locator("[data-find=replace]").click();
    await S.until("one is replaced", async () => (await text(S)).split("kutu").length === 2, 5); await bar.locator("[data-find=all]").click(); await S.until("all are replaced", async () => !(await text(S)).includes("busybox"), 5); S.same((await text(S)).split("kutu").length - 1, n);
    await bar.locator("[data-find=close]").click(); await S.p.locator("#file-text").focus(); for (let i = 0; i < 6 && await text(S) !== was; i++) await keys(S, "Control+z"); S.same(await text(S), was, "after undo:"); } },
  { name: "Ctrl+N finds a file by a few letters and opens it", after: back, async run(S) {
    await S.open("api"); await S.tab("logs"); await search(S, "Control+n", "dockcomp"); await S.until("the file is listed", async () => (await rows(S)).some((r) => r.includes(COMPOSE)), 8); await S.shot("editor-goto"); await S.p.keyboard.press("Enter"); await S.until("the file is open", async () => (await text(S))?.includes("services:"), 10);
    await S.p.keyboard.press("Control+n"); await S.p.locator(".gt-q").fill("boyle-bir-dosya-yok"); await S.until("nothing found is said", async () => !(await rows(S)).length && /nothing|no /i.test(await S.p.locator(".gt-list").innerText()), 5); } },
  { name: "Ctrl+E goes back to the file before", after: back, async run(S) {
    await file(S, "index.html", "web"); await file(S); await S.p.keyboard.press("Control+e"); await S.p.locator(".gt-q").waitFor(); const r = await rows(S); S.must(r.length > 1 && r[0].includes(COMPOSE) && r[1].includes("index.html"), "recent: " + r.slice(0, 4).join(" ; "));
    await S.p.keyboard.press("Enter"); await S.until("the page is open", async () => /</i.test(await text(S) ?? ""), 8); } },
  { name: "Ctrl+Shift+F finds a text in every file, with case, words and a file mask", after: back, async run(S) {
    put(S, COMPOSE, `\n# ${MARK} bir\n# ${MARK.toUpperCase()} iki\n`); put(S, OTHER, `\n<!-- ${MARK}ler -->\n`); await S.open("api");
    const is = (n, files, what) => S.until(what, async () => new RegExp(`^${n} match(es)? in ${files} file`).test(await count(S)), 8);
    await search(S, "Control+Shift+f", MARK); await is(3, 2, "three matches in two files"); await S.shot("editor-find-in-files");
    await S.p.locator('[data-gt-tog="case"]').click(); await is(2, 2, "two with the case"); await S.p.locator('[data-gt-tog="word"]').click(); await is(1, 1, "one whole word"); await S.p.locator('[data-gt-tog="case"]').click(); await S.p.locator('[data-gt-tog="word"]').click();
    await S.p.locator(".gt-mask").fill("*.html"); await is(1, 1, "one in the page"); await S.p.locator(".gt-mask").fill("");
    await S.p.locator('[data-gt-tog="regex"]').click(); await S.p.locator(".gt-q").fill("aranacak-\\w+ (bir|iki)"); await is(2, 1, "two by the expression"); await S.p.locator(".gt-q").fill("(["); await S.until("a wrong expression is told", async () => await S.p.locator(".gt-list .error").count() > 0, 5); await S.p.locator('[data-gt-tog="regex"]').click();
    await S.p.locator(".gt-q").fill(MARK); await is(3, 2, "three again"); await S.p.locator(".gt-q").press("Enter"); await S.until("the match is open in the editor", async () => (await text(S))?.includes(MARK), 8); } },
  { name: "Ctrl+Shift+R replaces in files, leaves out what was taken off the list, and asks first", after: back, async run(S) {
    put(S, COMPOSE, `\n# ${MARK} bir\n# ${MARK} iki\n`); put(S, OTHER, `\n<!-- ${MARK} uc -->\n`); await S.open("api");
    await search(S, "Control+Shift+r", MARK); await S.until("three matches", async () => /^3 matches in 2 files/.test(await count(S)), 8); await S.p.locator(".gt-rq").fill("yeni-kelime");
    const i = (await rows(S)).findIndex((r) => /iki/.test(r)); await S.p.locator(".gt-row").nth(i).hover(); await S.p.locator(`[data-gt-exclude="${i}"]`).click(); await S.until("one is left out", async () => /1 left out/.test(await count(S)), 5);
    await S.p.locator('[data-gt-replace="all"]').click(); await S.p.locator("[data-cf=no]").click(); S.must(!/yeni-kelime/.test(read(S) + read(S, OTHER)), "Cancel replaced it");
    await S.p.locator('[data-gt-replace="all"]').click(); await S.p.locator("[data-cf=yes]").click(); await S.until("both files changed", () => /yeni-kelime bir/.test(read(S)) && /yeni-kelime uc/.test(read(S, OTHER)), 8); S.must(new RegExp(MARK + " iki").test(read(S)), "the one left out changed too"); } },
  { name: "a file saved by another program meanwhile: shown where nothing was typed, not lost by a save", limit: 80, after: back, async run(S) {
    keep(S, COMPOSE); await file(S); S.fs.appendFileSync(disk(S), "\n# disaridan"); await S.tab("logs"); await S.tab("files"); await S.until("the editor shows it", async () => (await text(S))?.endsWith("# disaridan"), 8);
    await S.p.locator("#file-text").focus(); await keys(S, "Control+End"); await S.p.keyboard.type("\n# iceriden"); S.fs.appendFileSync(disk(S), "\n# yine-disaridan"); await S.p.keyboard.press("Control+s"); await S.p.locator("[data-cf=no]").click({ timeout: 8000 }); await S.sleep(500);
    S.must(/yine-disaridan/.test(read(S)) && !/iceriden/.test(read(S)), "No wrote the file"); S.must((await text(S)).endsWith("# iceriden"), "No lost what was typed"); S.must(/changed outside/.test(await S.txt()), "nothing says it was not saved"); await S.shot("editor-outside");
    await S.click("Revert"); await S.until("Revert shows the file as it is", async () => (await text(S)).endsWith("# yine-disaridan"), 5);
    await S.p.locator("#file-text").focus(); await keys(S, "Control+End"); await S.p.keyboard.type("\n# son"); await S.p.keyboard.press("Control+s"); await S.until("saved without a question", () => /# son$/.test(read(S)), 8); await saved(S);
    await S.p.keyboard.type("\n# bir daha"); await S.p.keyboard.press("Control+s"); await S.until("and again", () => /# bir daha$/.test(read(S)), 8); await saved(S); } },
  { name: "a column is selected with the mouse and the keys, typed over, copied, and undone", after: back, async run(S) {
    await file(S); const was = await text(S), box = await S.p.locator("#file-text").boundingBox(), start = was.split("\n").slice(0, 3), n = (re) => text(S).then((v) => v.split("\n").slice(0, 3).filter((l) => re.test(l)).length);
    const [lh, cw] = await S.p.evaluate(() => { const t = document.querySelector("#file-text"); t.scrollTop = 0; return [edLine(), edCharWidth(t.closest(".code-editor"))]; }), at = (l, c) => [box.x + 12 + c * cw, box.y + 8 + (l + .5) * lh];
    const drag = async () => { await S.p.keyboard.down("Alt"); await S.p.mouse.move(...at(0, 0)); await S.p.mouse.down(); await S.p.mouse.move(...at(2, 0), { steps: 4 }); await S.p.mouse.up(); await S.p.keyboard.up("Alt"); };
    await drag(); await S.p.keyboard.type("zz "); S.same(await n(/^zz /), 3, "lines typed in: " + start.join(" / ")); await S.shot("editor-column");
    await keys(S, "Shift+Home", "Control+c", "End", "Control+v"); S.same(await n(/^zz .*zz $/), 3, "lines with the copied piece:"); for (let i = 0; i < 8 && await text(S) !== was; i++) await keys(S, "Control+z"); S.same(await text(S), was, "after undo:");
    await keys(S, "Escape", "Control+Home", "Alt+Shift+Insert", "Shift+ArrowDown", "Shift+ArrowDown"); await S.p.keyboard.type("q"); S.same(await n(/^q/), 3, "lines of the column mode:"); await keys(S, "Control+z", "Escape", "Alt+Shift+Insert"); S.same(await text(S), was, "after undo:"); } },
  { name: "Go to line, and every size of the window", after: back, async run(S) {
    await file(S); await keys(S, "Control+g"); const q = S.p.locator(".code-goto-q"); await q.fill("9"); await q.press("Enter"); await S.sleep(300); S.same(await S.p.evaluate(() => { const t = document.querySelector("#file-text"); return t.value.slice(0, t.selectionStart).split("\n").length; }), 9, "the line:");
    await S.layout("editor", async () => { await S.p.locator("#file-text").focus(); await keys(S, "Control+r"); }); } },
];
