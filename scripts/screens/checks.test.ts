import assert from "node:assert/strict";
import { test } from "node:test";
import { DESKTOP, judge, LANDSCAPE, PHONE, type Snapshot } from "./checks.ts";

const box = (left: number, top: number, w: number, h: number) => ({
  left,
  top,
  right: left + w,
  bottom: top + h,
});

const good: Snapshot = {
  width: 390,
  height: 844,
  scrollWidth: 390,
  titles: ["Inbox"],
  texts: [
    { text: "Inbox", boxes: [box(20, 40, 80, 30)], main: true },
    { text: "Needs you", boxes: [box(20, 80, 90, 18)], main: true },
  ],
  controls: [
    {
      label: "Open Inbox",
      box: box(260, 76, 110, 44),
      size: { width: 110, height: 44 },
      inline: false,
    },
    { label: "the docs", box: box(40, 120, 50, 16), size: { width: 50, height: 16 }, inline: true },
  ],
};

const checks = (s: Snapshot, rules = PHONE) => judge(s, rules).map((p) => p.check);

test("a page that fits passes every check", () => {
  assert.deepEqual(judge(good, PHONE), []);
  assert.deepEqual(judge(good, DESKTOP), []);
});

test("a page wider than the window fails, and sub-pixel rounding does not", () => {
  assert.deepEqual(checks({ ...good, scrollWidth: 402 }), ["overflow"]);
  assert.deepEqual(checks({ ...good, scrollWidth: 390.4 }), []);
});

test("a page needs exactly one h1", () => {
  assert.deepEqual(checks({ ...good, titles: [] }), ["title"]);
  assert.deepEqual(checks({ ...good, titles: ["Home", "Inbox"] }), ["title"]);
});

test("on a phone, text or a control past the 16px gutter fails; on a desktop it is not checked", () => {
  const text = {
    ...good,
    texts: [
      ...good.texts,
      { text: "Posted in Launch", boxes: [box(300, 100, 80, 16)], main: true },
    ],
  };
  assert.deepEqual(checks(text), ["gutter"]);
  const control = {
    ...good,
    controls: [
      ...good.controls,
      { label: "Menu", box: box(8, 8, 44, 44), size: { width: 44, height: 44 }, inline: false },
    ],
  };
  assert.deepEqual(checks(control), ["gutter"]);
  assert.deepEqual(checks(control, DESKTOP), []);
});

test("a control under 24px on either side fails, and a link inside a sentence is exempt", () => {
  const small = {
    ...good,
    controls: [
      { label: "Pin", box: box(40, 200, 20, 20), size: { width: 20, height: 20 }, inline: false },
    ],
  };
  assert.deepEqual(checks(small), ["target"]);
  assert.deepEqual(checks(small, DESKTOP), ["target"]);
  const thin = {
    ...good,
    controls: [
      {
        label: "Needs you · 1",
        box: box(40, 200, 120, 20),
        size: { width: 120, height: 20 },
        inline: false,
      },
    ],
  };
  assert.deepEqual(checks(thin), ["target"]);
  const inline = {
    ...good,
    controls: [
      { label: "here", box: box(40, 200, 20, 16), size: { width: 20, height: 16 }, inline: true },
    ],
  };
  assert.deepEqual(checks(inline), []);
});

test("on a touch screen a control is at least 44px, and a field's text at least 16px", () => {
  const tab = {
    ...good,
    controls: [
      { label: "Inbox", box: box(40, 200, 80, 36), size: { width: 80, height: 36 }, inline: false },
    ],
  };
  assert.deepEqual(checks(tab), ["target"], "36px is too small for a finger");
  assert.deepEqual(checks(tab, LANDSCAPE), ["target"], "a phone on its side too");
  assert.deepEqual(checks(tab, DESKTOP), [], "a mouse needs 24px");
  const field = (font: number) => ({
    ...good,
    controls: [
      {
        label: "Message",
        box: box(20, 600, 340, 44),
        size: { width: 340, height: 44 },
        inline: false,
        font,
      },
    ],
  });
  assert.deepEqual(checks(field(14)), ["zoom"], "Safari zooms into a field under 16px");
  assert.deepEqual(checks(field(16)), []);
  assert.deepEqual(checks(field(14), DESKTOP), [], "a desktop does not zoom");
});

test("a control's whole size is what counts, so a tab half scrolled out of its strip is not too small", () => {
  const tab = {
    ...good,
    controls: [
      { label: "Inbox", box: box(370, 60, 8, 36), size: { width: 64, height: 36 }, inline: false },
    ],
  };
  assert.deepEqual(checks(tab, DESKTOP), []);
});

test("text covering other text in the main column fails; lines that only touch, or text outside it, do not", () => {
  const covered = {
    ...good,
    texts: [
      { text: "Field offsite", boxes: [box(20, 100, 200, 18)], main: true },
      { text: "Posted in Field", boxes: [box(150, 104, 120, 16)], main: true },
    ],
  };
  assert.deepEqual(checks(covered), ["overlap"]);
  const touching = {
    ...good,
    texts: [
      { text: "First line", boxes: [box(20, 100, 200, 18)], main: true },
      { text: "Second line", boxes: [box(20, 117, 200, 18)], main: true },
    ],
  };
  assert.deepEqual(checks(touching), []);
  const outside = { ...good, texts: covered.texts.map((t) => ({ ...t, main: false })) };
  assert.deepEqual(checks(outside), []);
});

test("a menu or a list that opens over the page covers it by design, but its own lines must not cover each other", () => {
  const over = {
    ...good,
    texts: [
      { text: "Needs you", boxes: [box(20, 100, 200, 18)], main: true },
      { text: "@helper", boxes: [box(20, 102, 120, 18)], main: true, layer: "completion" },
    ],
  };
  assert.deepEqual(checks(over), []);
  const within = {
    ...good,
    texts: [
      { text: "@helper", boxes: [box(20, 100, 200, 18)], main: true, layer: "completion" },
      { text: "@lead", boxes: [box(40, 104, 120, 16)], main: true, layer: "completion" },
    ],
  };
  assert.deepEqual(checks(within), ["overlap"]);
});

test("the phone drawer button cannot cover a page control", () => {
  const filter = {
    label: "All",
    box: box(20, 67, 44, 44),
    size: { width: 44, height: 44 },
    inline: false,
    pageControl: true,
  };
  const drawerButton = box(16, 67, 44, 44);
  assert.deepEqual(checks({ ...good, drawerButton, controls: [filter] }), ["overlap"]);
  assert.deepEqual(
    checks({
      ...good,
      drawerButton,
      controls: [{ ...filter, box: box(60, 67, 44, 44) }],
    }),
    [],
  );
});

test("the jump button must clear every visible transcript line across layers", () => {
  const thread = (left: number): Snapshot => ({
    ...good,
    texts: [
      {
        text: "Keep it under 50 words",
        main: true,
        transcript: true,
        boxes: [box(20, 100, 260, 18), box(20, 124, 200, 18)],
      },
    ],
    controls: [
      {
        label: "Jump to latest",
        box: box(left, 120, 44, 44),
        size: { width: 44, height: 44 },
        inline: false,
        threadJump: true,
      },
    ],
  });
  assert.deepEqual(checks(thread(174)), ["overlap"]);
  assert.deepEqual(checks(thread(228)), []);
});
