// Which categories a change touches (map.json). A file no rule knows, shared code included, runs
// everything: a test too many costs minutes, one too few costs a release.
import { readFileSync } from "node:fs";
export const map = JSON.parse(readFileSync(new URL("./map.json", import.meta.url), "utf8"));

/** A glob with **, * and {a,b} as a regular expression over a path with forward slashes. */
export function glob(g) {
  let r = "", depth = 0;
  for (let i = 0; i < g.length; i++) {
    const c = g[i];
    if (g.startsWith("**/", i)) { r += "(?:.*/)?"; i += 2; }
    else if (g.startsWith("**", i)) { r += ".*"; i++; }
    else if (c === "*") r += "[^/]*";
    else if (c === "{") { r += "(?:"; depth++; }
    else if (c === "}" && depth) { r += ")"; depth--; }
    else if (c === "," && depth) r += "|";
    else r += c.replace(/[.+?^$()|[\]\\]/g, "\\$&");
  }
  return new RegExp("^" + r + "$");
}

/** The categories the changed files of a repo touch, each with the files that brought it. */
export function impact(repo, files, m = map) {
  const rules = m.repos[repo];
  if (!rules) throw Error(`no map for "${repo}": ${Object.keys(m.repos).join(", ")}`);
  const why = {}, all = Object.keys(m.categories), unknown = [];
  const add = (c, f) => (why[c] ??= []).push(f);
  for (const f of files.map((x) => x.trim().replaceAll("\\", "/")).filter(Boolean)) {
    const rule = rules.find(([g]) => glob(g).test(f));
    if (!rule) { unknown.push(f); all.forEach((c) => add(c, f)); }
    else rule[1].filter((c) => c !== "none").forEach((c) => add(c, f));
  }
  for (const c of m.core) why[c] ??= ["(always)"];
  return { categories: all.filter((c) => why[c]), why, unknown };
}
