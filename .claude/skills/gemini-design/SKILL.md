---
name: gemini-design
description: Redesign or review a screen of Rıhtım or datacc together with Gemini (Neon model, in the browser). Use whenever the look, layout, colors, texts or ease of use of a screen is to be designed, reworked or improved ("ekran tasarımını değiştir", "ekranı elden geçir", "Gemini'ye sor"), even when Gemini is not named. Not for a small fix whose result is already clear.
---

# Designing a screen with Gemini

Gemini criticizes and proposes; you decide, build and check. Limits, to save tokens: **at most 4 screens a message and 3 rounds**
(critique, your objections, the finished screens). Look at whole screenshots yourself only where text cannot answer.

## 1. Take the screens

Run the app with sample data, enough to fill the screen (10 or more rows): skill `screenshots`, whose `open()` gives the page for `grab`. Everything on it goes to Google: never real data,
names or addresses. Keep a "before" picture of each screen at `deviceScaleFactor: 2`, same data and window size as the later "after".

Gemini's page fetches nothing from outside. [draw.cjs](draw.cjs) turns a screen open in Playwright into a short script that draws
it again there (about 5,000 characters a screen, text and places true, icons as squares):

```js
const { grab, script } = require("<repository>/.claude/skills/gemini-design/draw.cjs");
fs.writeFileSync("/tmp/draw.js", script([await grab(page, "table"), await grab(page, "redis", { only: ".content" })]));   // viewport about 1200x700
```

- Draw the whole window once; for the other screens give `only` with a selector of the part in question (about half the size).
- You read the script once and type it once: never print it a second time.
- In the same tab, later scripts are made with `script(screens, { again: true })`.
- Gradients, outer shadows and `::before`/`::after` are not drawn. Where the change is made of those, say so in words.

## 2. Open Gemini

In the desktop app's built-in browser, which is signed in: `https://gemini.google.com/app`, one chat for the whole job.
Put the focus into the message box and wait 3 s; before that the model's button is empty. Then
`document.querySelector('[data-test-id=bard-mode-menu-button]').innerText` must say **Neon**; otherwise choose it in that menu.
If Neon or the browser cannot be reached, tell the user. Do not go on with another model on your own.

## 3. Ask

Run the content of `/tmp/draw.js` with `javascript_tool`; it answers "2 of 2" when the pictures are in. Then the text:

```js
const ed = document.querySelector('.ql-editor[contenteditable=true]'); ed.focus();
document.execCommand('insertText', false, `...`); await new Promise(r => setTimeout(r, 500));
document.querySelector('button[aria-label="Mesaj gönder"], button[aria-label="Send message"]').click();
```

An answer takes about a minute, and a heading stands there while Gemini thinks. Wait 25 s, then run this until `done` is true
(with 200 instead of 400 when you asked for a short answer):

```js
let last = '', same = 0; const t0 = Date.now();
while (Date.now() - t0 < 25000 && same < 2) { await new Promise(r => setTimeout(r, 3000));
  const n = [...document.querySelectorAll('model-response')].pop()?.innerText || ''; same = n.length > 400 && n === last ? same + 1 : 0; last = n; }
({ done: same > 1, last })
```

The first message says, in this order:
- what the tool is, who uses the screen and for what, and what bothers the user, in their words;
- the pictures are drawings: small squares stand for icons, and shadows and gradients are missing, and "…" may be the drawing's;
- what must stay: theme colors, row height, features, and choices the user already made;
- the answer wanted: **at most 8 changes by importance, each with its place, exact size and reason; no matters of taste, nothing
  that cannot be seen in the picture**, and a score for each screen, to compare with round 3. Texts of the interface word by word, when they are part of the job.

## 4. Argue, then build

- Check each claim against the real screen and the code; Gemini counts and measures wrongly at times. Round 2 is only what you
  do not agree with, and why. Take nothing just because Gemini said it, and hide no feature that is used often.
- A new layout: show the user 2 drafts as pictures and let them choose before you build. Smaller improvements: build, then show.
- Try the result narrow and wide, dark and light, in both languages, with no, little and much data. Tests as the repository asks.

## 5. Show

1. **First Gemini**: the finished screens in the same chat (round 3), and fix what it is right about.
2. **Then the user**: before and after side by side for each screen, what changed in a line each, and which of Gemini's ideas you left out
   and why. Merge a changed design after their OK.

The same skill is in the rihtim and datacc repositories. When a step or trap changes, change both.
