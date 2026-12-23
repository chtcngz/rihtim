// Execute user-supplied regular expressions off the UI thread. The caller
// terminates this worker if a pathological expression exceeds its budget.
function jsonPath(root, path) {
  if (path[0] !== "$") throw Error("JSONPath must start with $");
  let values = [root], rest = path.slice(1);
  while (rest) {
    const part = /^(?:\.([\w$-]+|\*)|\[(\d+|\*)\]|\['([^']+)'\]|\["([^"]+)"\])/.exec(rest);
    if (!part) throw Error("Supported JSONPath: $.field, [index], ['field'] and [*]");
    const key = part[1] ?? part[2] ?? part[3] ?? part[4];
    values = values.flatMap(v => {
      if (v === null || typeof v !== "object") return [];
      if (key === "*" && !part[3] && !part[4]) return Object.values(v);
      return Object.hasOwn(v, key) ? [v[key]] : [];
    });
    rest = rest.slice(part[0].length);
  }
  return values;
}
function matching(mode, query, records) {
  const regex = mode === "regex" ? new RegExp(query, "iu") : null;
  if (mode === "path") jsonPath({}, query);
  return records.map(({text, value}) => {
    if (regex) return regex.test(text);
    if (mode !== "path") return text.toLowerCase().includes(query.toLowerCase());
    let json;
    try { json = JSON.parse(value); } catch { return false; }
    return jsonPath(json, query).length > 0;
  });
}
self.onmessage = e => {
  try { self.postMessage({hits:matching(e.data.mode, e.data.query, e.data.records)}); }
  catch (err) { self.postMessage({error:err.message}); }
};
