// npm test
import test from "node:test";
import assert from "node:assert/strict";
import { explain } from "./api.js";
import { STATUS, canCancel, pages, time } from "./format.js";

test("an error says what failed", () => {
  assert.match(explain(409, "DELETE", "/catalog/products/3"), /yapılamaz.*409, DELETE \/api\/catalog\/products\/3/);
  assert.match(explain(500, "GET", "/orders"), /Sunucu hatası/);
});

test("the last page holds the rest, and there is always one", () => {
  assert.deepEqual([pages(0, 20), pages(20, 20), pages(21, 20)], [1, 1, 2]);
});

test("an order on its way cannot be cancelled", () => {
  assert.deepEqual(Object.keys(STATUS).filter(canCancel), ["new", "paid", "packed"]);
  assert.equal(time(null), "–");
});
