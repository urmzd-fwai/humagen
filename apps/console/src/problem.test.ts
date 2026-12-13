import assert from "node:assert/strict";
import { test } from "node:test";
import { problemCode, problemDetail } from "./problem.ts";

test("an error body is read by its detail and code", () => {
  const body = {
    type: "https://docs.withhumagen.com/api/problems/#version_conflict",
    title: "Conflict",
    status: 409,
    detail: "the corpus was changed by someone else; reload and try again",
    code: "version_conflict",
    error: "the corpus was changed by someone else; reload and try again",
  };
  assert.equal(problemDetail(body), body.detail);
  assert.equal(problemCode(body), "version_conflict");
});

test("a server older than problem details is read by its error", () => {
  assert.equal(problemDetail({ error: "not found" }), "not found");
  assert.equal(problemCode({ error: "not found" }), undefined);
});

test("a body that says nothing gives nothing", () => {
  for (const body of [
    null,
    undefined,
    "a proxy's page",
    {},
    { detail: "", error: "" },
    { code: 7 },
  ]) {
    assert.equal(problemDetail(body), undefined);
    assert.equal(problemCode(body), undefined);
  }
});
