import assert from "node:assert/strict";
import test from "node:test";

import { checkImageFile, MAX_IMAGE_BYTES, selectImageFiles } from "./image-files.ts";

const f = (name: string, type = "image/png", size = 100) => ({ name, type, size });

test("checkImageFile: 形式と大きさを検査する", () => {
  assert.equal(checkImageFile(f("a.png")), null);
  assert.equal(checkImageFile(f("a.webp", "image/webp")), null);
  assert.match(checkImageFile(f("a.gif", "image/gif"))!, /使えない形式/);
  assert.match(checkImageFile(f("big.png", "image/png", MAX_IMAGE_BYTES + 1))!, /大きすぎ/);
  assert.equal(checkImageFile(f("edge.png", "image/png", MAX_IMAGE_BYTES)), null);
});

test("selectImageFiles: 使えないものを飛ばし、空きを超えた分は案内にまとめる", () => {
  const r = selectImageFiles([f("1.png"), f("x.gif", "image/gif"), f("2.png"), f("3.png")], 2, 8);
  assert.deepEqual(r.accepted.map((x) => x.name), ["1.png", "2.png"]);
  assert.equal(r.problems.length, 2);
  assert.match(r.problems[1], /8枚まで/);
});

test("selectImageFiles: 空きが0なら何も採用しない", () => {
  const r = selectImageFiles([f("1.png")], 0, 8);
  assert.equal(r.accepted.length, 0);
  assert.equal(r.problems.length, 1);
});
