import assert from "node:assert/strict";
import { test } from "node:test";
import {
  dollars,
  fromPcm16,
  initialLive,
  type LiveMessage,
  liveAddress,
  liveReduce,
  micRefused,
  micUnavailable,
  moves,
  serverRefused,
  timeLeft,
  toPcm16,
} from "./liveVoice.ts";

const fold = (messages: LiveMessage[], now = 0) =>
  messages.reduce((s, m) => liveReduce(s, m, now), initialLive);

test("a turn: the person is heard, the answer is said in parts, and the next turn starts clean", () => {
  const s = fold([
    { type: "ready", max_seconds: 600, max_cost_micros: 1_000_000 },
    { type: "state", state: "listening" },
    { type: "state", state: "hearing" },
    { type: "heard", text: "What is due today?", message: "m-1" },
    { type: "state", state: "thinking" },
    { type: "said", text: "Two reviews.", run: "r-1" },
    { type: "said", text: "Both by noon.", run: "r-1" },
    { type: "state", state: "speaking" },
    { type: "usage", cost_micros: 4_200 },
  ]);
  assert.equal(s.phase, "speaking");
  assert.equal(s.heard, "What is due today?");
  assert.equal(s.said, "Two reviews. Both by noon.");
  assert.equal(s.micros, 4_200);
  assert.equal(s.maxSeconds, 600);
  // Talking again clears what the agent said.
  const next = liveReduce(s, { type: "state", state: "hearing" }, 0);
  assert.equal(next.said, "");
  assert.equal(next.heard, "What is due today?");
});

test("an end says why, unless the person ended it", () => {
  assert.equal(fold([{ type: "ended", reason: "time_limit" }]).ended, "time_limit");
  assert.equal(fold([{ type: "ended", reason: "closed" }]).ended, undefined);
  assert.equal(fold([{ type: "ended", reason: "closed" }]).phase, "ended");
  assert.equal(fold([{ type: "problem", text: "Not sent" }]).problem, "Not sent");
});

test("the browser says why there is no microphone before it is asked", () => {
  assert.equal(micUnavailable({ secure: false, capable: true }), "insecure");
  assert.equal(micUnavailable({ secure: true, capable: false }), "unsupported");
  assert.equal(micUnavailable({ secure: true, capable: true, allowedHere: false }), "frame");
  assert.equal(micUnavailable({ secure: true, capable: true, permission: "denied" }), "blocked");
  assert.equal(micUnavailable({ secure: true, capable: true, permission: "prompt" }), undefined);
});

test("a refused microphone is told apart: blocked, blocked by the frame, or missing", () => {
  const named = (name: string) => Object.assign(new Error(name), { name });
  assert.equal(micRefused(named("NotAllowedError")), "blocked");
  assert.equal(micRefused(named("NotAllowedError"), false), "frame");
  assert.equal(micRefused(named("NotFoundError")), "missing");
  assert.equal(micRefused(named("NotReadableError")), "missing");
  assert.equal(micRefused({ name: "SecurityError" }), "blocked");
  assert.equal(micRefused("odd"), "failed");
});

test("the server's answer to the first ask says why it would not open", () => {
  assert.equal(serverRefused(204), undefined);
  assert.equal(serverRefused(409), "off");
  assert.equal(serverRefused(402), "spend");
  assert.equal(serverRefused(429), "busy");
  assert.equal(serverRefused(503), "provider");
  assert.equal(serverRefused(404), "failed");
});

test("time left and money spent read plainly", () => {
  const s = fold([{ type: "ready", max_seconds: 600 }], 1_000);
  assert.equal(timeLeft(s, 1_000), "10:00");
  assert.equal(timeLeft(s, 1_000 + 47_500), "9:13");
  assert.equal(timeLeft(s, 1_000 + 700_000), "0:00");
  assert.equal(timeLeft(initialLive, 0), undefined);
  assert.equal(dollars(0), "$0.00");
  assert.equal(dollars(4_200), "<$0.01");
  assert.equal(dollars(65_600), "$0.07");
});

test("audio is 16-bit little-endian PCM both ways", () => {
  const pcm = toPcm16(new Float32Array([0, 1, -1, 2, 0.5]));
  const view = new DataView(pcm);
  assert.equal(pcm.byteLength, 10);
  assert.equal(view.getInt16(2, true), 0x7fff);
  assert.equal(view.getInt16(4, true), -0x8000);
  assert.equal(view.getInt16(6, true), 0x7fff, "a sample past 1 is clipped");
  const back = fromPcm16(pcm);
  assert.equal(back.length, 5);
  assert.ok(Math.abs((back[4] ?? 0) - 0.5) < 0.001);
});

test("the socket is on the page's own origin", () => {
  assert.equal(
    liveAddress("s 1", { protocol: "https:", host: "humagen.example" }),
    "wss://humagen.example/api/v1/sessions/s%201/voice/live",
  );
  assert.equal(
    liveAddress("s1", { protocol: "http:", host: "localhost:5173" }),
    "ws://localhost:5173/api/v1/sessions/s1/voice/live",
  );
});

test("nothing waiting on a person moves", () => {
  assert.equal(moves("waiting"), false);
  assert.equal(moves("listening"), false);
  assert.equal(moves("speaking"), true);
});
