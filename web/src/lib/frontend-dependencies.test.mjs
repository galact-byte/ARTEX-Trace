import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import test from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");

test("the runtime frontend does not pull in the shadcn command-line tool", () => {
  const pkg = JSON.parse(read("../../package.json"));
  const lock = JSON.parse(read("../../package-lock.json"));
  assert.equal(pkg.dependencies.shadcn, undefined);
  assert.equal(lock.packages["node_modules/shadcn"], undefined);
  assert.equal(lock.packages["node_modules/cross-spawn"], undefined);
});

test("vendored shadcn styles preserve the original licensed CSS unchanged", () => {
  const css = read("../styles/shadcn.css");
  assert.match(css, /Copyright \(c\) 2023 shadcn/);
  assert.match(css, /shadcn@4\.23\.1/);
  const body = css.slice(css.indexOf("@theme inline"));
  assert.equal(createHash("sha256").update(body).digest("hex"),
    "4c371f7a1ff5d219ae2f7ff28bd256b4346fd546fe46fbae22092e57db2f0fae");
  assert.match(read("../app/globals.css"), /@import "\.\.\/styles\/shadcn\.css"/);
});
