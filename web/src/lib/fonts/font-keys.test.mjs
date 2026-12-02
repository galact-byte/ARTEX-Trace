import { AVAILABLE_FONT_KEYS, DEFAULT_FONT_KEY, normalizeFontKey } from "./font-keys.ts";
import assert from "node:assert/strict";
import test from "node:test";

test("only fonts backed by a distinct font file are selectable", () => {
  assert.deepEqual([...AVAILABLE_FONT_KEYS].sort(), ["geist", "geistMono", "geistPixelSquare"]);
  assert.equal(DEFAULT_FONT_KEY, "geist");
});

test("an available stored font is kept", () => {
  assert.equal(normalizeFontKey("geistMono"), "geistMono");
  assert.equal(normalizeFontKey("geistPixelSquare"), "geistPixelSquare");
});

test("a stored font that no longer exists falls back to the default", () => {
  assert.equal(normalizeFontKey("inter"), "geist");
  assert.equal(normalizeFontKey("playfairDisplay"), "geist");
});

test("empty or invalid stored values fall back to the default", () => {
  assert.equal(normalizeFontKey(""), "geist");
  assert.equal(normalizeFontKey(null), "geist");
  assert.equal(normalizeFontKey(undefined), "geist");
  assert.equal(normalizeFontKey("__proto__"), "geist");
});
