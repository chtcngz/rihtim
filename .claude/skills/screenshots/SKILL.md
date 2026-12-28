---
name: screenshots
description: Start Rıhtım or datacc with sample data and take pictures of its screens (dark, light, narrow, Turkish) with one command. Use whenever you want to see a screen, check how a change of the interface looks, need before and after pictures, or need the running app in a browser ("ekran görüntüsü al", "nasıl görünüyor", "önce/sonra"). Use it instead of writing a Playwright script. In rihtim, pass or fail tests of the real window are the skill ui-test.
---

# Pictures of the real app

```bash
node scripts/shots.mjs up                                   # once: sample servers, build, start (about 20 s; prints the screens)
node scripts/shots.mjs <screen…> --theme dark,light --size wide,narrow    # → /tmp/shots/sheet.png
node scripts/shots.mjs down                                 # at the end
```

| | Screens |
| --- | --- |
| rihtim | `api`, `db:env`, `api:logs` (service:tab); `nav:config`, `nav:docker:images`, `nav:settings` |
| datacc | `table:orders`, `sql:select 1`, `redis`, `key:user:1`, `api`; after `up kafka nats` also `kafka`, `nats` |

- **Look at one sheet**, not at each picture: a run puts all its pictures on one. First one theme and size; the others once, at the end.
- The lines printed name page errors and a page that is too wide: read those before the picture.
- For a person: `--single --scale 2 --out <folder>`, the same names before and after the change. rihtim also takes `--lang en,tr`.
- After a change: in rihtim's frontend just take the picture again; for Go code, and anything in datacc, `up` again.
- A state behind clicks: `--steps /tmp/s.mjs` with `export default async (page) => { await page.getByText("Export").click(); }`.
- In a script of your own: `const { page, close } = await open({ screen, theme, size: [1200, 700] })` from `scripts/shots.mjs`.
- A new screen that needs its own way in goes into `go` of `scripts/shots-app.mjs`.

In a cloud container first:

```bash
mkdir -p /etc/docker; [ -f /etc/docker/daemon.json ] || echo '{"registry-mirrors":["https://mirror.gcr.io"]}' > /etc/docker/daemon.json
docker info >/dev/null 2>&1 || (dockerd >/tmp/dockerd.log 2>&1 &)
# rihtim only:
apt-get update -qq && apt-get install -y -qq libwebkit2gtk-4.1-dev libgtk-3-dev libayatana-appindicator3-dev xvfb >/dev/null
```

`FAIL`: rihtim's log is `/tmp/rihtim-shots.log`, datacc's `/tmp/datacc-shots.log`. The window, tray and file dialogs are not real here.

The skill and `scripts/shots.mjs` are the same in rihtim and datacc: change both. `scripts/shots-app.mjs` is each one's own.
