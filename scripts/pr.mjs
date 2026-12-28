// The steps of a pull request, with short output: node scripts/pr.mjs <command>
//   check [--all]                      the local checks of what changed; only failures are printed
//   open --title T --body FILE         pushes the branch, opens the pull request, asks its owner for the review
//   state N                            one line: ready, waiting or what failed
//   log N                              the failing lines of the checks that failed
//   merge N [--message FILE] [--release]   squash; publishes nothing unless --release
// The same file is in chtcngz/rihtim and chtcngz/datacc: change both.
import { execFileSync, spawnSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { pathToFileURL } from "node:url";

const GO = "./internal/... ./cmd/relay ./cmd/engine-agent ./cmd/rihtim ./cmd/rihtim-desktop ./tools/...";
export const REPOS = {
  rihtim: {
    required: ["test", "test-windows", "gate"],
    skip: " [skip release]", // every push to main publishes without it
    checks: [
      { name: "gofmt", when: /\.go$/, run: 'v=$(sed -n "s/^go //p" go.mod); f=$("$(GOTOOLCHAIN=go$v go env GOROOT)/bin/gofmt" -l .) || exit 1; [ -z "$f" ] || { echo "$f"; exit 1; }' },
      { name: "go vet", when: /\.go$|^go\./, run: `go vet ${GO}` },
      { name: "go test", when: /\.go$|^go\.|testdata\/|^cmd\/rihtim-desktop\/frontend\//, run: `go test ${GO}` },
      { name: "frontend tests", when: /^cmd\/rihtim-desktop\/|^scripts\//, run: "node --test 'cmd/rihtim-desktop/tests/*.test.cjs'" },
      { name: "tests come with the change", when: /./, run: "go run ./tools/testgate changes -base origin/main -head HEAD" },
    ],
  },
  datacc: {
    required: ["web", "go", "apps", "docker"],
    skip: "", // a merge publishes nothing; merging release-please's own pull request does
    checks: [
      { name: "npm ci", when: /^web\//, run: "[ -d web/node_modules ] || (cd web && npm ci)" },
      { name: "typecheck", when: /^web\//, run: "cd web && npm run typecheck" },
      { name: "web tests", when: /^web\/|^scripts\//, run: "cd web && npm test" },
      // The build overwrites the committed placeholder page.
      { name: "web build", when: /^web\//, run: "cd web && npm run build; r=$?; git checkout -q -- ../internal/api/dist/index.html; exit $r" },
      { name: "go vet", when: /\.go$|^go\./, run: "go vet ./..." },
      { name: "go test", when: /\.go$|^go\./, run: "go test -race ./..." },
    ],
  },
};

/** What the checks say together. Of a check that ran twice, the newer run counts. */
export function verdict(runs, required) {
  const last = new Map();
  for (const r of [...runs].sort((a, b) => a.id - b.id)) last.set(r.name, r);
  const failed = [...last.values()].filter((r) => required.includes(r.name) && r.status === "completed" && !["success", "skipped", "neutral"].includes(r.conclusion));
  const waiting = required.filter((n) => last.get(n)?.status !== "completed");
  return { state: failed.length ? "failed" : waiting.length ? "waiting" : "green", failed, waiting };
}

/** The title on main. The number is what GitHub itself would add. */
export function mergeTitle(title, number, skip, release) {
  const plain = title.replace(/\s*\[skip release\]/g, "").replace(new RegExp(`\\s*\\(#${number}\\)$`), "");
  return `${plain} (#${number})${release ? "" : skip}`;
}

/** Merging this one publishes a version. */
export const publishes = (title) => /^chore\(main\): release /.test(title);

/** The lines of a log that tell what failed, with a few after each; at most `max`. */
export function failures(log, max = 60) {
  const lines = log.split(/\r?\n/).map((l) => l.replace(/^\d{4}-\d\d-\d\dT[\d:.]+Z /, "").replace(/\x1b\[[\d;]*m/g, ""));
  const bad = /^\s*--- FAIL|^FAIL\b|^panic:|^\s*not ok |^\s*✖ |##\[error\]|\berror TS\d+|DATA RACE|^\S+\.go:\d+:\d+: /;
  const keep = new Set();
  lines.forEach((l, i) => { if (bad.test(l)) for (let k = i; k < Math.min(i + 6, lines.length); k++) keep.add(k); });
  const out = [...keep].sort((a, b) => a - b).map((i) => lines[i].slice(0, 300)).filter((l) => l.trim() && !/^(ok|\?) +\t|^##\[(end)?group\]/.test(l));
  return out.length ? out.slice(0, max) : lines.filter((l) => l.trim()).slice(-25).map((l) => l.slice(0, 300));
}

const sh = (cmd, ...args) => execFileSync(cmd, args, { encoding: "utf8", maxBuffer: 1 << 28, stdio: ["ignore", "pipe", "pipe"] }).trim();
const gh = (...args) => { const out = sh("gh", "api", ...args); return out ? JSON.parse(out) : null; };

function main([command, ...rest]) {
  const [, owner, name] = sh("git", "remote", "get-url", "origin").match(/([^/:]+)\/([^/]+?)(?:\.git)?$/) || [];
  const repo = REPOS[name], R = `repos/${owner}/${name}`;
  if (!repo) throw Error("not a repository this script knows: " + name);
  const opt = (k) => { const i = rest.indexOf("--" + k); return i < 0 ? undefined : rest[i + 1]; };
  const file = (k) => { const f = opt(k); if (!f || !existsSync(f)) throw Error(`--${k} needs a file`); return readFileSync(f, "utf8"); };
  const number = () => { if (!/^\d+$/.test(rest[0] || "")) throw Error("which pull request? Give its number"); return rest[0]; };

  const look = (n) => {
    const pr = gh(`${R}/pulls/${n}`);
    const v = verdict(gh(`${R}/commits/${pr.head.sha}/check-runs?per_page=100`).check_runs, repo.required);
    const open = (gh(`${R}/pulls/${n}/ccr/review_threads`) || []).filter((t) => !(t.isResolved ?? t.is_resolved ?? t.resolved)).length;
    return { pr, ...v, open };
  };
  const line = (s) => `#${s.pr.number} ${s.pr.merged ? "merged" : s.pr.state}, checks ${s.state}` +
    (s.failed.length ? `: ${s.failed.map((f) => f.name).join(", ")}` : s.waiting.length ? `: ${s.waiting.join(", ")}` : "") +
    (s.pr.mergeable === false ? ", CONFLICT with main" : "") + (s.open ? `, ${s.open} open review threads` : "");

  if (command === "check") {
    sh("git", "fetch", "-q", "origin", "main");
    if (sh("git", "status", "--porcelain")) console.log("not committed yet: some checks look only at commits");
    const changed = [...new Set([...sh("git", "diff", "--name-only", "origin/main...HEAD").split("\n"), ...sh("git", "diff", "--name-only", "HEAD").split("\n")])].filter(Boolean);
    let bad = 0;
    for (const c of repo.checks) {
      if (!rest.includes("--all") && !changed.some((f) => c.when.test(f))) { console.log(`-     ${c.name}: nothing of it changed`); continue; }
      const t = Date.now(), r = spawnSync("bash", ["-c", c.run], { cwd: sh("git", "rev-parse", "--show-toplevel"), encoding: "utf8", maxBuffer: 1 << 28 });
      console.log(`${r.status ? "FAIL " : "ok   "} ${c.name} (${Math.round((Date.now() - t) / 1000)} s)`);
      if (r.status) { bad++; console.log(failures(r.stdout + "\n" + r.stderr).map((l) => "      " + l).join("\n")); }
    }
    process.exitCode = bad ? 1 : 0;
  } else if (command === "open") {
    const title = opt("title"), body = file("body"), branch = sh("git", "branch", "--show-current");
    if (!title || branch === "main" || !branch) throw Error("needs --title and a branch of its own");
    sh("git", "push", "-q", "-u", "origin", branch);
    const pr = gh("-X", "POST", `${R}/pulls`, "-f", `title=${title}`, "-f", `head=${branch}`, "-f", "base=main", "-f", `body=${body}`);
    for (const a of [[`${R}/issues/${pr.number}/assignees`, "-f", `assignees[]=${owner}`], [`${R}/pulls/${pr.number}/requested_reviewers`, "-f", `reviewers[]=${owner}`]])
      try { gh("-X", "POST", ...a); } catch { /* not possible for its own author */ }
    console.log(pr.html_url);
  } else if (command === "state") {
    console.log(line(look(number())));
  } else if (command === "log") {
    const s = look(number());
    console.log(line(s));
    for (const f of s.failed) {
      const job = f.details_url.match(/\/job\/(\d+)/)?.[1];
      console.log(`\n== ${f.name}, job ${job}`);
      if (job) console.log(failures(sh("gh", "api", `${R}/actions/jobs/${job}/logs`)).join("\n"));
    }
  } else if (command === "merge") {
    const s = look(number()), release = rest.includes("--release");
    if (s.pr.merged) return console.log(line(s));
    if (s.state !== "green" || s.open || s.pr.mergeable === false) throw Error("not merged: " + line(s));
    if (publishes(s.pr.title) && !release) throw Error("not merged: this one publishes a version. With the owner's OK for it: --release");
    const title = mergeTitle(s.pr.title, s.pr.number, repo.skip, release);
    const m = gh("-X", "PUT", `${R}/pulls/${s.pr.number}/merge`, "-f", "merge_method=squash", "-f", `sha=${s.pr.head.sha}`, "-f", `commit_title=${title}`, ...(opt("message") ? ["-f", `commit_message=${file("message")}`] : []));
    console.log(`merged as ${m.sha.slice(0, 7)}: ${title}`);
  } else throw Error("check, open, state, log or merge? See the top of scripts/pr.mjs");
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try { main(process.argv.slice(2)); } catch (e) { console.error(String(e.stderr || e.message).trim()); process.exitCode = 1; }
}
