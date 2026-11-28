import { auth } from "./auth.ts";
import assert from "node:assert/strict";
import test from "node:test";

function browser(hash = "") {
  const store = () => {
    const values = new Map();
    return {
      getItem: (key) => values.get(key) ?? null,
      setItem: (key, value) => values.set(key, value),
      removeItem: (key) => values.delete(key),
    };
  };
  globalThis.localStorage = store();
  globalThis.sessionStorage = store();
  globalThis.document = { cookie: "" };
  const location = { hash, pathname: "/tasks", search: "?view=active" };
  globalThis.window = {
    location,
    history: {
      replaceState: (_, __, url) => {
        location.hash = "";
        location.replaced = url;
      },
    },
  };
}

test("desktop launch consumes a private session fragment and removes it from the address", () => {
  const token = "a1".repeat(32);
  browser("#desktop_session=" + token);
  localStorage.setItem("artex_token", "old-password-session");
  assert.equal(auth.getToken(), token);
  assert.equal(window.location.hash, "");
  assert.equal(window.location.replaced, "/tasks?view=active");
  assert.equal(localStorage.getItem("artex_desktop_session"), null);
  assert.equal(auth.getToken(), token, "refresh uses this window's session");
});

test("a new desktop launch replaces a previous session", () => {
  browser("#desktop_session=" + "b2".repeat(32));
  sessionStorage.setItem("artex_desktop_session", "a1".repeat(32));
  assert.equal(auth.getToken(), "b2".repeat(32));
});

test("a malformed fragment cannot override a Web login", () => {
  browser("#desktop_session=short");
  localStorage.setItem("artex_token", "web-token");
  assert.equal(auth.getToken(), "web-token");
});

test("the ordinary Web entry still requires a login", () => {
  browser();
  assert.equal(auth.getToken(), null);
  auth.setToken("web-token");
  assert.equal(auth.getToken(), "web-token");
  auth.clearToken();
  assert.equal(auth.getToken(), null);
});
