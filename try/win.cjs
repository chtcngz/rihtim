// Temporary: starts the trial exe as it is and works its window through WebView2's debugging port.
const { chromium } = require('playwright-core'), { spawn, execFileSync, spawnSync } = require('child_process'), fs = require('fs'), path = require('path');
const out = path.resolve('out'); fs.mkdirSync(out, { recursive: true });
const W = n => new Promise(r => setTimeout(r, n)), lines = [];
const log = (...a) => { console.log(...a); lines.push(a.join(' ')); fs.writeFileSync(path.join(out, 'results.txt'), lines.join('\n')); };
const screen = n => execFileSync('powershell', ['-NoProfile', '-Command', `Add-Type -A System.Windows.Forms,System.Drawing;$b=[Windows.Forms.SystemInformation]::VirtualScreen;$m=New-Object Drawing.Bitmap $b.Width,$b.Height;[Drawing.Graphics]::FromImage($m).CopyFromScreen($b.Location,[Drawing.Point]::Empty,$b.Size);$m.Save('${path.join(out, n + '.png')}')`]);
const page = b => b.contexts().flatMap(c => c.pages()).find(x => x.url().includes('wails'));
(async () => {
  const app = spawn(process.argv[2], [], { env: { ...process.env, WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: '--remote-debugging-port=9333' } });
  app.on('exit', c => log('exe exited', c));
  let b; for (let i = 0; i < 40 && !b; i++) { await W(1000); b = await chromium.connectOverCDP('http://127.0.0.1:9333').catch(() => null); if (b && !page(b)) { log('pages', b.contexts().flatMap(c => c.pages()).map(x => x.url()).join(' ')); await b.close(); b = null; } }
  screen('0-acilis'); if (!b) throw Error('no window');
  const p = page(b); await W(3000);
  log('open', await p.locator('.ws-switch-btn').innerText()); screen('1-ilk');
  await p.click('.stack-actions .btn.primary');
  let ok; for (let i = 0; i < 60 && !ok; i++) { await W(5000); ok = /13\/13/.test(await p.locator('.ws-switch-btn').innerText()); }
  log('all running', ok); screen('2-calisiyor');
  for (const k of ['postgres', 'redis', 'kafka']) try {
    await p.evaluate(() => document.querySelector('[data-xp-hide]')?.click()); await W(500);
    await p.evaluate(k => document.querySelector(`[data-select="${k}"]`).click(), k); await W(1500);
    await p.locator('main [data-xp-open]').first().click(); await W(12000);
    const f = p.frames().filter(x => x !== p.mainFrame() && x.url().startsWith('http://127')).pop(); log(k, 'frame', !!f);
    if (k === 'postgres') { await f.locator('.tree-row-table:has-text("customers")').first().dblclick({ timeout: 15000 }); await W(2500); log(k, 'rows', await f.locator('.grid-row').count()); }
    if (k === 'redis') log(k, 'types', (await f.locator('body').innerText()).match(/\d+ shown[^\n]*/));
    if (k === 'kafka') { await f.locator('#topics button:has-text("orders")').first().click({ timeout: 15000 }); await W(2000); await f.locator('#last').click(); await W(2000); log(k, 'messages', await f.locator('#records summary').count()); }
    screen('3-' + k);
  } catch (e) { log(k, 'FAILED', e.message.split('\n')[0]); screen('3-' + k); }
  log(spawnSync('docker', ['ps', '-a', '--format', '{{.Names}} {{.Image}} {{.Status}}'], { encoding: 'utf8', env: { ...process.env, DOCKER_HOST: 'npipe:////./pipe/docker_engine', DOCKER_TLS_VERIFY: '', DOCKER_CERT_PATH: '' } }).stdout);
  app.kill(); process.exit(0);
})().catch(e => { log('FAILED', e.message); process.exit(1); });
