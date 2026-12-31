// 진짜 Windows 의 진짜 프로그램이 연 '아이폰 앱' 서버에, 아이폰 앱처럼 네트워크로 말을 걸어 본다. windows.cjs 가 부른다.
const https = require('https'), crypto = require('crypto'), fs = require('fs'), path = require('path');
const { execFileSync, spawn } = require('child_process');

const hash = b => crypto.createHash('sha256').update(b).digest('hex');
const mac = (k, s) => crypto.createHmac('sha256', k).update(s).digest();
const enc = (s, slash) => [...Buffer.from(s)].map(c => /[A-Za-z0-9\-_.~]/.test(String.fromCharCode(c)) || (c === 47 && !slash) ? String.fromCharCode(c) : '%' + c.toString(16).toUpperCase().padStart(2, '0')).join('');

// 앱과 같은 서명(AWS Signature Version 4)을 여기서 따로 만들어 쓴다
function ask(pair, at, method, key, { query = {}, body = Buffer.alloc(0), headers = {} } = {}) {
  const now = new Date().toISOString().replace(/[-:]|\.\d+/g, ''), scope = `${now.slice(0, 8)}/us-east-1/s3/aws4_request`;
  const q = Object.entries(query).map(([k, v]) => `${enc(k, true)}=${enc(v, true)}`).sort().join('&');
  const h = { host: at, 'x-amz-content-sha256': hash(body), 'x-amz-date': now }, names = Object.keys(h).sort().join(';');
  const text = [method, enc(key), q, ...Object.keys(h).sort().map(k => `${k}:${h[k]}`), '', names, h['x-amz-content-sha256']].join('\n');
  let k = 'AWS4' + pair.s;
  for (const part of scope.split('/')) k = mac(k, part);
  const sign = mac(k, ['AWS4-HMAC-SHA256', now, scope, hash(text)].join('\n')).toString('hex');
  return new Promise((ok, no) => {
    const [host, port] = at.split(':');
    const r = https.request({ host, port, method, path: enc(key) + (q ? '?' + q : ''), rejectUnauthorized: false, headers: { ...h, ...headers, 'content-length': body.length, authorization: `AWS4-HMAC-SHA256 Credential=${pair.k}/${scope}, SignedHeaders=${names}, Signature=${sign}`, 'x-movebox-device': 'windows-test', 'x-movebox-name': 'iPhone14%2C2' } }, res => {
      const mark = crypto.createHash('sha256').update(res.socket.getPeerCertificate().raw || '').digest('base64url'), out = [];
      res.on('data', d => out.push(d)); res.on('end', () => ok({ status: res.statusCode, headers: res.headers, body: Buffer.concat(out), mark }));
    });
    r.on('error', no); r.end(body);
  });
}

module.exports = async (p, t) => {
  const { check, sleep, shot, screen, text, drive, disk, home } = t, base = path.dirname(disk);
  const api = body => p.evaluate(async b => { const r = await fetch('/api/cloud', { method: 'POST', body: JSON.stringify(b) }); return r.status + ' ' + (r.ok ? '' : await r.text()); }, body);
  const state = () => p.evaluate(async () => (await (await fetch('/api/state')).json()).cloud);
  const until = async (name, f, ms = 60000) => { const end = Date.now() + ms; let last; while (Date.now() < end) { last = await f(); if (last) return last; await sleep(400); } check(name, false, '기다려도 안 됨'); return null; };

  await p.click('#endActs button.main').catch(() => {});
  await sleep(1500);
  await p.click('#cloudButton'); await sleep(900); await shot('6-서버 꺼짐');
  await p.click('#clPower');
  await p.waitForSelector('#clCode:not([hidden])', { timeout: 40000 });
  await sleep(1500); await shot('7-서버 켜짐'); screen('화면-서버');
  const scan = async () => JSON.parse(Buffer.from(new URL(await p.evaluate(async () => { await showCode(); return code.link; })).searchParams.get('d'), 'base64url'));
  const qr = await scan(), near = '127.0.0.1:' + qr.a[0].split(':')[1];
  console.log(`      연결할 자리 ${qr.a.join(', ')}`);

  // QR 은 이 아이폰의 열쇠를 받아 가는 데에만, 한 번만 쓰인다
  let r = await ask(qr, near, 'GET', '/x/info'); check('QR 만으로는 들어올 수 없다', r.status === 403, `${r.status} ${r.body}`);
  await until('옛 판의 앱이 찍으면 화면에 알린다', async () => (await text('clSideNote')).includes('옛 판'), 8000); await shot('7-옛 앱이 찍음');
  r = await ask(qr, qr.a[0], 'POST', '/x/pair', { body: Buffer.from('{}') }); check('QR 로 제 열쇠를 받는다', r.status === 200, `${r.status} ${r.body}`);
  const pair = { ...qr, ...JSON.parse(r.body) }; check('받은 열쇠는 QR 에 든 것과 다르다', pair.k !== qr.k && pair.s !== qr.s && pair.s.length === 40, pair.k);
  r = await ask(pair, qr.a[0], 'GET', '/x/info');
  check('네트워크 주소로 앱이 연결된다', r.status === 200, `${r.status} ${r.body}`);
  check('QR 의 지문과 인증서가 같다', r.mark === qr.f, r.mark);
  check('답에 무슨 프로그램인지 적지 않는다', !r.headers.server, String(r.headers.server));
  const twice = [await ask(qr, near, 'POST', '/x/pair', { body: Buffer.from('{}') }), await ask(qr, near, 'GET', '/x/info')].map(x => x.status); check('연결을 마친 QR 은 다시 쓸 수 없다', twice.join() === '403,403', twice.join());
  const ring = fs.readFileSync(path.join(process.env.LOCALAPPDATA, 'MoveBox', 'server', 'keys.json'), 'utf8'); check('쓴 QR 은 PC 에도 남지 않는다', !ring.includes(qr.k) && ring.includes(pair.k));
  const info = JSON.parse(r.body); check('드라이브의 자리를 알려 준다', info.total > 0 && info.free > 0, JSON.stringify(info));
  await until('연결한 아이폰이 보인다', async () => (await text('clPhones')).includes('iPhone 13 Pro'), 8000);
  check('찍은 뒤에는 QR 이 닫힌다', await p.isHidden('#clCode'));

  // 사진 하나를 올린다
  const photo = crypto.randomBytes(3_456_789), when = Date.UTC(2026, 11, 29, 2, 30, 0), key = '/movebox/photos/2026-12/20261229_113000_IMG_7777.HEIC';
  r = await ask(pair, near, 'PUT', key, { body: photo, headers: { 'if-none-match': '*', 'x-movebox-time': String(when) } });
  check('사진을 올린다', r.status === 200, `${r.status} ${r.body}`);
  check('받은 내용의 검사값을 돌려준다', Buffer.from(r.headers['x-amz-checksum-sha256'] || '', 'base64').toString('hex') === hash(photo));
  const at = path.join(disk, '2026-12', '20261229_113000_IMG_7777.HEIC');
  check('드라이브에 원본 그대로 있다', fs.existsSync(at) && hash(fs.readFileSync(at)) === hash(photo), at);
  check('찍은 날짜로 적힌다', Math.abs(fs.statSync(at).mtimeMs - when) < 2100, String(fs.statSync(at).mtime));
  check('있는 사진을 덮어쓰지 않는다', (await ask(pair, near, 'PUT', key, { body: Buffer.from('x'), headers: { 'if-none-match': '*' } })).status === 412);
  r = await ask(pair, near, 'POST', '/x/sum', { body: Buffer.from(JSON.stringify({ keys: ['photos/2026-12/20261229_113000_IMG_7777.HEIC'] })) });
  check('드라이브에서 다시 읽어 확인한다', JSON.parse(r.body)[0].h === hash(photo), String(r.body));
  const wrong = await ask({ ...pair, s: 'x' }, near, 'GET', key); check('열쇠가 다르면 내주지 않는다', wrong.status === 403, String(wrong.status));

  // 나누어 올리기
  const piece = 5 << 20, big = crypto.randomBytes(piece * 2 + 777), film = '/movebox/photos/2026-12/20261229_114500_IMG_7778.MOV';
  r = await ask(pair, near, 'POST', film, { query: { uploads: '' }, headers: { 'x-movebox-piece': String(piece), 'x-movebox-time': String(when) } });
  const id = /<UploadId>(.*?)</.exec(r.body.toString())[1], tags = [];
  for (let i = 0; i < 3; i++) tags[i] = (await ask(pair, near, 'PUT', film, { query: { partNumber: String(i + 1), uploadId: id }, body: big.subarray(i * piece, (i + 1) * piece) })).headers.etag;
  r = await ask(pair, near, 'POST', film, { query: { uploadId: id }, body: Buffer.from('<CompleteMultipartUpload>' + tags.map((e, i) => `<Part><PartNumber>${i + 1}</PartNumber><ETag>${e}</ETag></Part>`).join('') + '</CompleteMultipartUpload>') });
  const movie = path.join(disk, '2026-12', '20261229_114500_IMG_7778.MOV');
  check('큰 동영상을 나누어 올린다', r.status === 200 && hash(fs.readFileSync(movie)) === hash(big), `${r.status} ${r.body}`);

  // 파일 보관함
  await ask(pair, near, 'PUT', '/movebox/files/강습 자료/계약서: 최종?.txt', { body: Buffer.from('내용') });
  r = await ask(pair, near, 'GET', '/movebox', { query: { 'list-type': '2', prefix: 'files/', delimiter: '/' } });
  check('폴더 목록이 나온다', r.body.toString().includes('files/강습 자료/'), String(r.body));
  r = await ask(pair, near, 'GET', '/movebox/files/강습 자료/계약서: 최종?.txt'); check('Windows 에서 못 쓰는 글자도 그대로 돌아온다', r.body.toString() === '내용', String(r.status));
  const where = await state(); console.log(`      폴더 ${where.folder}`);

  // 케이블로 옮겨 둔 사진이 앱에서도 보이게 목록을 만든다
  const seen = await until('옮겨 둔 사진의 목록을 만든다', async () => { const i = JSON.parse((await ask(pair, near, 'GET', '/x/info')).body); return i.waiting === 0 && i.indexed > 200 && i; }, 180000);
  if (seen) console.log(`      앱에서 볼 수 있는 사진 ${seen.indexed}장`);
  r = await ask(pair, near, 'GET', '/movebox', { query: { 'list-type': '2', prefix: '.movebox/thumb/' } }); check('작은 사진 묶음이 있다', (r.body.toString().match(/<Contents>/g) || []).length > 2);
  const hidden = execFileSync('cmd', ['/c', 'attrib', path.join(drive, where.folder, '.movebox')]).toString(); check('기록 폴더는 숨어 있다', /H/.test(hidden.slice(0, 20)), hidden);

  // 드라이브의 모든 파일: PC 화면과 아이폰 앱에서 보고, PC 에서 아이폰으로 보낸다
  const trip = path.join(drive, '가족 여행'), walk = d => fs.readdirSync(d, { withFileTypes: true }).flatMap(e => e.isDirectory() ? walk(path.join(d, e.name)) : [path.join(d, e.name)]);
  fs.mkdirSync(path.join(trip, '아주 깊은 곳'), { recursive: true });
  const real = f => { const b = Buffer.alloc(12), h = fs.openSync(f, 'r'); fs.readSync(h, b, 0, 12, 0); fs.closeSync(h); return b.subarray(4).toString() === 'ftypheic'; }; // 시험용 사진 가운데 진짜 HEIC 는 몇 장뿐이다
  const heic = walk(disk).find(f => /\.HEIC$/i.test(f) && real(f)), moved = walk(disk).filter(f => !f.includes('.movebox')).length;
  fs.copyFileSync(heic, path.join(trip, '바다.heic')); fs.writeFileSync(path.join(trip, '아주 깊은 곳', '일정표.txt'), '일정');
  fs.writeFileSync(path.join(trip, '숨긴 것.txt'), 'x'); execFileSync('attrib', ['+h', '+s', path.join(trip, '숨긴 것.txt')]);
  const files = q => p.evaluate(async q => (await fetch('/api/files?' + new URLSearchParams(q))).json(), q);
  const whole = await until('드라이브의 모든 파일을 살핀다', async () => { const f = await files({ most: '2000' }); return !f.busy && f.items.some(x => x.p === '가족 여행/아주 깊은 곳/일정표.txt') && f; }, 90000);
  check('휴대폰에서 옮긴 것과 그 밖의 파일을 나눈다', (await files({ where: 'moved', most: '1' })).total === moved && (await files({ where: 'rest', most: '1' })).total === whole.total - moved, `${moved} ${whole.total}`);
  check('숨긴 파일과 Windows 의 폴더는 나오지 않는다', !whole.items.some(x => /숨긴 것|System Volume|RECYCLE|\.movebox/i.test(x.p)), whole.items.map(x => x.p).filter(x => /숨긴|System|RECYCLE|movebox\//i.test(x)).slice(0, 5).join());
  const tile = await p.evaluate(async () => { const r = await fetch('/api/files/pic?p=' + encodeURIComponent('가족 여행/바다.heic')), b = new Uint8Array(await r.arrayBuffer()); return [r.status, b[0], b.length]; });
  check('드라이브의 HEIC 도 작은 사진을 보여 준다', tile[0] === 200 && tile[1] === 0xFF && tile[2] > 800, tile.join());
  await p.click('#filesButton'); await p.waitForSelector('#files:not([hidden]) .f-pic img', { timeout: 20000 }); await sleep(2500); await shot('8-모든 파일'); screen('화면-모든 파일');
  await p.selectOption('#fSort', 'name'); await p.click('#fLook [data-look="list"]'); await sleep(1200); await shot('8-모든 파일 목록');
  r = await ask(pair, near, 'GET', '/x/drive', { query: { kind: 'doc', find: '일정표' } });
  const sheet = JSON.parse(r.body).items; check('앱에서도 드라이브의 모든 파일이 보인다', sheet.length === 1 && sheet[0].p === '가족 여행/아주 깊은 곳/일정표.txt', String(r.body).slice(0, 300));
  check('앱에서 파일을 연다', (await ask(pair, near, 'GET', '/movebox/drive/' + sheet[0].p)).body.toString() === '일정');
  check('앱에서 숨긴 파일은 열 수 없다', (await ask(pair, near, 'GET', '/movebox/drive/가족 여행/숨긴 것.txt')).status === 404);
  check('앱에서는 드라이브의 파일을 바꾸거나 지울 수 없다', [(await ask(pair, near, 'PUT', '/movebox/drive/' + sheet[0].p, { body: Buffer.from('x') })).status, (await ask(pair, near, 'DELETE', '/movebox/drive/' + sheet[0].p)).status].every(c => c >= 400) && fs.readFileSync(path.join(trip, '아주 깊은 곳', '일정표.txt'), 'utf8') === '일정');
  const sent = await p.evaluate(async () => (await fetch('/api/files', { method: 'POST', body: JSON.stringify({ do: 'send', paths: ['가족 여행/바다.heic', '가족 여행/아주 깊은 곳/일정표.txt'] }) })).status);
  const gifts = JSON.parse((await ask(pair, near, 'GET', '/x/inbox')).body);
  check('PC 에서 고른 것을 앱이 받는다', sent === 204 || sent === 200 ? gifts.length === 2 && hash((await ask(pair, near, 'GET', '/movebox/inbox/' + gifts.find(g => g.k === 'photo').i)).body) === hash(fs.readFileSync(heic)) : false, `${sent} ${JSON.stringify(gifts)}`);
  await until('보내는 모습이 보인다', async () => !await p.isHidden('#sendBar'), 8000); await shot('8-보내기');
  await ask(pair, near, 'POST', '/x/inbox', { body: Buffer.from(JSON.stringify({ done: gifts.map(g => g.i) })) });
  await until('다 보내면 알린다', async () => (await text('sendText')).includes('보냈습니다'), 8000); await shot('8-보냄'); await p.click('#sendStop'); await sleep(500);
  check('보낸 뒤에도 원본은 그대로 있다', fs.existsSync(path.join(trip, '바다.heic')));
  await p.click('#cloudButton'); await sleep(700);

  // 아이폰 전체 백업
  await p.click('#clBackupDo'); await sleep(700); await shot('8-백업');
  const done = await until('전체 백업을 마친다', async () => { const b = (await state()).backup; return b.state === 'done' && b || b.state === 'failed' && b; }, 90000);
  check('전체 백업', done && done.state === 'done' && done.size > 0, JSON.stringify(done));
  await sleep(1800); await shot('9-백업 끝');
  const folder = fs.readdirSync(path.join(drive, where.folder)).find(n => /백업|Backups/.test(n)), unit = fs.readdirSync(path.join(drive, where.folder, folder))[0], kept = path.join(drive, where.folder, folder, unit);
  check('백업에 있어야 할 것이 있다', ['Manifest.plist', 'Manifest.db', 'Status.plist', 'Info.plist'].every(n => fs.existsSync(path.join(kept, n))), fs.readdirSync(kept).slice(0, 8).join(' '));
  console.log('      복원하기: ' + await api({ do: 'restore' }));
  const apple = path.join(process.env.USERPROFILE, 'Apple', 'MobileSync', 'Backup', unit);
  check("'Apple 기기' 앱의 목록에서 이 백업이 보인다", fs.existsSync(path.join(apple, 'Manifest.plist')), apple);
  fs.rmdirSync(apple);

  // 밖에서 사용: 로그인 주소가 나오는 데까지
  await p.click('#clOutOn');
  const out = await until('밖에서 사용: 로그인 주소가 나온다', async () => { const o = (await state()).outside; return (o.step === 'login' && o.url || o.step === 'failed' && '실패 ' + o.problem); }, 60000);
  check('밖에서 사용: 로그인 주소', /^https:\/\/login\.tailscale\.com\//.test(out || ''), String(out));
  const called = fs.readFileSync(path.join(process.env.LOCALAPPDATA, 'MoveBox', 'server', 'tailscale', 'name'), 'utf8'); check('밖에서 사용: 주소에 무슨 프로그램인지 드러나지 않는다', /^pc-[0-9a-f]{8}$/.test(called), called);
  await shot('10-밖에서 사용'); await p.click('#clOutOn'); await sleep(1500);

  // Windows 와 함께 시작, 방화벽
  await p.click('#clAutoOn'); await sleep(900);
  const run = execFileSync('reg', ['query', 'HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Run', '/v', 'MoveBox']).toString(); check('Windows 와 함께 시작한다', run.includes('--tray'), run);
  await p.click('#clAutoOn'); await sleep(900);
  check('켜 두는 동안 PC 가 잠들지 않게 한다', (await state()).awake === true);
  await p.click('#clAwakeOn'); await sleep(700); const asleep = JSON.parse(fs.readFileSync(path.join(home, 'settings.json'), 'utf8')).cloud.sleep;
  check('절전을 막지 않게 바꿀 수 있다', asleep === true && (await state()).awake === false, String(asleep)); await p.click('#clAwakeOn'); await sleep(500);
  let rule = ''; for (let i = 0; i < 20 && !rule; i++) { try { rule = execFileSync('netsh', ['advfirewall', 'firewall', 'show', 'rule', 'name=MoveBox', 'verbose']).toString(); } catch { await sleep(500); } }
  check('방화벽을 열어 둔다', rule.includes('MoveBox-test.exe'), rule.slice(0, 400));
  const from = (/RemoteIP:\s*(.+(?:\r?\n\s{10,}\S+)*)/.exec(rule) || [])[1] || ''; console.log(`      방화벽이 받는 자리 ${from.replace(/\s+/g, ' ')}`);
  check('방화벽은 집과 가게의 공유기 안에서 오는 것만 받는다', /LocalSubnet/i.test(from) && /192\.168\.0\.0/.test(from) && !/\bAny\b/i.test(from), from);
  const doors = execFileSync('powershell', ['-NoProfile', '-Command', `Get-NetTCPConnection -State Listen -OwningProcess ${t.app.pid} -ErrorAction SilentlyContinue | ForEach-Object { $_.LocalPort } | Sort-Object -Unique`]).toString().trim().split(/\s+/).filter(Boolean);
  check('열어 둔 창구는 앱 서버 하나다', doors.join() === near.split(':')[1], doors.join());
  try { execFileSync('netsh', ['advfirewall', 'firewall', 'delete', 'rule', 'name=MoveBox']); } catch { /* 없으면 그만 */ }

  // 창을 닫아도 남아 있고, 다시 열면 그 창이 나온다
  check('창이 보인다', visible());
  execFileSync('taskkill', ['/PID', String(t.app.pid)]); await sleep(2500);
  check('서버를 켜 두면 창을 닫아도 끝나지 않는다', t.left() === null, String(t.left()));
  check('창이 숨는다', !visible(), ''); screen('화면-창 닫음');
  check('숨어 있어도 앱이 연결된다', (await ask(pair, near, 'GET', '/x/info')).status === 200);
  const second = spawn(t.exe, [], { stdio: 'ignore' }); await new Promise(ok => { second.on('exit', ok); setTimeout(ok, 15000); });
  await sleep(1500); check('다시 실행하면 창이 나온다', visible(), '');
  check('두 번 켜져도 서버는 하나다', JSON.parse(fs.readFileSync(path.join(home, 'settings.json'), 'utf8')).cloud.port === +near.split(':')[1]);
  await api({ do: 'off' }); await sleep(800);
  let off = 0; try { await ask(pair, near, 'GET', '/x/info'); } catch { off = 1; } check('끄면 연결되지 않는다', off === 1);
  const shut = execFileSync('powershell', ['-NoProfile', '-Command', `(Get-NetTCPConnection -State Listen -OwningProcess ${t.app.pid} -ErrorAction SilentlyContinue | Measure-Object).Count`]).toString().trim(); check('끄면 열린 창구가 하나도 없다', shut === '0', shut);
  await p.click('#cloudButton').catch(() => {});

  function visible() {
    const code = `Add-Type 'using System;using System.Runtime.InteropServices;public class W{[DllImport("user32.dll",CharSet=CharSet.Unicode)]public static extern IntPtr FindWindow(string c,string n);[DllImport("user32.dll")]public static extern bool IsWindowVisible(IntPtr h);}'; [W]::IsWindowVisible([W]::FindWindow('MoveBoxWindow',[NullString]::Value))`;
    return execFileSync('powershell', ['-NoProfile', '-Command', code]).toString().trim() === 'True';
  }
};

module.exports.ask = ask;
