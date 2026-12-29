// The same tests on Linux, to rehearse one before Windows: Rıhtım's dev build (go build -tags dev,webkit2_41
// ./cmd/rihtim-desktop) with its page in Chromium, where a display is (Xvfb). The app's settings, engine and page are
// real; its native window is not worked, and the only dialog answered is the one that asks for a project's folder.
import { spawn } from "node:child_process"; import path from "node:path"; import { fileURLToPath } from "node:url";
const frontend = path.join(path.dirname(fileURLToPath(import.meta.url)), "../../cmd/rihtim-desktop/frontend");

/** Starts the app and a browser on its page, and gives the app's process. */
export async function start(S, log) {
  const at = "127.0.0.1:" + (S.port + 1), opt = { cwd: S.root, stdio: ["ignore", log, log], env: S.env() };
  const app = spawn(S.exe, ["-devserver", at, "-assetdir", frontend], opt);
  await S.until("the dev server", () => fetch(`http://${at}/`).then((r) => r.ok, () => false), 30);
  S.openPage = () => { try { S.page?.kill("SIGKILL"); } catch { /* it ended */ } S.page = spawn(process.env.CHROMIUM || S.chromium.executablePath(), ["--headless=new", "--no-sandbox", "--no-first-run", "--remote-debugging-port=" + S.port, "--user-data-dir=" + S.at("browser"), "--window-size=1044,988", `http://${at}/`], { stdio: "ignore" }); };
  S.openPage();
  return app;
}

/** The folder dialog waits for S.windows("choose", path), as Windows' own does. */
export const attach = async (S) => { await S.until("the backend", () => S.p.evaluate(() => !!window.go?.main?.App)); await S.p.evaluate(() => { const a = window.go.main.App; a.ChooseImportSource = () => new Promise((ok) => { window.testChoose = ok; }); }); };
export async function windows(S, what, file) {
  if (what === "list") return "";
  if (!["choose", "cancel"].includes(what)) throw Error("only on Windows: " + what);
  await S.until("the dialog", () => S.p.evaluate(() => !!window.testChoose), 8);
  await S.p.evaluate((f) => { window.testChoose(f); window.testChoose = null; }, what === "choose" ? file : "");
  return "closed";
}
