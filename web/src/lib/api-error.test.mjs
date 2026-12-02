import { ApiError, isNotFoundError } from "./api-error.ts";
import assert from "node:assert/strict";
import test from "node:test";

test("ApiError keeps the HTTP status and message", () => {
  const error = new ApiError("task not found", 404);
  assert.equal(error.status, 404);
  assert.equal(error.message, "task not found");
  assert.ok(error instanceof Error);
});

test("only a 404 counts as a missing resource", () => {
  assert.equal(isNotFoundError(new ApiError("x", 404)), true);
  assert.equal(isNotFoundError(new ApiError("x", 500)), false);
  assert.equal(isNotFoundError(new Error("network down")), false);
  assert.equal(isNotFoundError(undefined), false);
});
