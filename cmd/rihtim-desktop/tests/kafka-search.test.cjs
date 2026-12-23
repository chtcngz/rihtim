const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const {readFileSync} = require("node:fs");
const load = name => readFileSync(require.resolve("../../kafka-agent/"+name+".js"), "utf8");
test("JSONPath and regex keep null, false and empty matches distinct from missing fields",()=>{
  const ctx={self:{}};
  vm.runInNewContext(load("matcher"),ctx);
  const records=['{"a":[{"b":false}]}','{"a":[{"b":null}]}','{"a":[{}]}','plain'].map(value=>({value,text:value}));
  assert.deepEqual([...ctx.matching("path","$.a[*].b",records)],[true,true,false,false]);
  assert.deepEqual([...ctx.matching("regex","^PLAIN$",records)],[false,false,false,true]);
  assert.throws(()=>ctx.matching("regex","[",records));
  assert.throws(()=>ctx.matching("path","$..[?(",records));
});
test("pretty JSON preserves raw integers and quoted punctuation",()=>{
  const ctx={};
  const src=load("extras");
  vm.runInNewContext(src.slice(src.indexOf("function pretty"),src.indexOf("function tree")),ctx);
  const formatted=ctx.pretty('{"n":9007199254740993,"s":"{,}"}');
  assert.match(formatted,/9007199254740993/);
  assert.match(formatted,/"{,}"/);
});
