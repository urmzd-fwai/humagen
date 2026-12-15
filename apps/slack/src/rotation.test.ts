import assert from "node:assert/strict";
import { test } from "node:test";
import { rotatingBot, slackClient } from "./slack.ts";

test("a running client follows projected tokens and rejects another bot or workspace", async () => {
  let token = "first";
  const sent: string[] = [];
  const request = (async (url: string, init: RequestInit) => {
    const auth = new Headers(init.headers).get("authorization") ?? "";
    if (!url.endsWith("/auth.test")) sent.push(auth);
    return Response.json({
      ok: true,
      team_id: auth === "Bearer other" ? "T2" : "T1",
      user_id: auth === "Bearer different" ? "U2" : "U1",
      bot_id: "B1",
    });
  }) as unknown as typeof fetch;
  const bot = slackClient(
    rotatingBot(async () => token, "T1", request),
    { fetch: request },
  );
  await bot.call("chat.postMessage");
  token = "second\n";
  await bot.call("chat.postMessage");
  for (const invalid of ["other", "different", ""]) {
    token = invalid;
    await assert.rejects(bot.call("chat.postMessage"));
  }
  assert.deepEqual(sent, ["Bearer first", "Bearer second"]);
});
