// 화면 시험의 뒷부분: 드라이브의 모든 파일, 분류와 정렬, 아이폰으로 보내기. ui.cjs 가 부른다.
//   node tests/files.cjs <devserver 실행 파일> [그림을 저장할 폴더]
const { spawn } = require('child_process');
const fs = require('fs'), os = require('os'), path = require('path');
const { ask } = require('./server.cjs');
let chromium;
try { ({ chromium } = require('playwright')); } catch { ({ chromium } = require('/opt/npm-tools/node_modules/playwright')); }

module.exports = async (server, shots) => {
  let failed = 0;
  const check = (name, ok, more = '') => { console.log(`${ok ? '정상' : '문제'}  ${name}${ok ? '' : '  ' + more}`); if (!ok) failed++; };
  const port = 8125, base = `http://127.0.0.1:${port}`, work = fs.mkdtempSync(path.join(os.tmpdir(), 'movebox-files-'));
  const dev = spawn(server, ['-work', work, '-count', '90', '-rate', '300', '-addr', `127.0.0.1:${port}`, '-months', '4'], { cwd: path.join(__dirname, '..'), stdio: 'ignore' });
  process.on('exit', () => dev.kill());
  const exe = ['/usr/bin/google-chrome', 'C:/Program Files/Google/Chrome/Application/chrome.exe'].find(p => fs.existsSync(p));
  const b = await chromium.launch({ executablePath: exe, args: ['--no-sandbox', '--no-proxy-server'] });
  const p = await b.newPage({ viewport: { width: 1180, height: 760 } }), errors = [];
  p.on('pageerror', e => errors.push(e.stack || String(e)));
  for (let i = 0; i < 60; i++) { try { await p.goto(base); break; } catch { await p.waitForTimeout(500); } }
  const text = id => p.locator('#' + id).innerText(), sleep = ms => p.waitForTimeout(ms);
  const snap = async n => { if (shots) { fs.mkdirSync(shots, { recursive: true }); await p.screenshot({ path: path.join(shots, n + '.png') }); } };
  const until = async (f, ms = 15000) => { const end = Date.now() + ms; while (Date.now() < end) { if (await f()) return true; await sleep(150); } return false; };
  const names = async () => (await p.locator(await p.locator('.f-line').count() ? '.f-line' : '.f-pic').evaluateAll(l => l.sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top || a.getBoundingClientRect().left - b.getBoundingClientRect().left).map(e => e.title.split('\n')[0])));
  const total = async () => parseInt((await text('fSum')).replace(/,/g, ''));

  // ---- 휴대폰 사진의 정렬
  await p.waitForSelector('#work:not([hidden]) .pic img');
  const all = (await (await p.request.get(base + '/api/items')).json()).items, shown = async () => p.locator('.pic').evaluateAll(l => l.map(e => e.getAttribute('aria-label')));
  const heads = async () => p.locator('.month h2').evaluateAll(l => l.map(e => e.textContent));
  const new_ = await heads();
  await p.selectOption('#order', 'old'); await sleep(200);
  const old = await heads();
  check('오래된 달부터 볼 수 있다', old[0] !== new_[0] && old.join() === [...old].sort((a, b) => a.localeCompare(b, 'ko', { numeric: true })).join(), old.join());
  await p.selectOption('#order', 'big'); await sleep(200);
  const biggest = all.map(x => x[3]).sort((a, b) => b - a)[0], first = await p.locator('.pic').first().getAttribute('aria-label');
  check('큰 것부터 한 줄로 세운다', (await heads()).join() === '큰 것부터' && first.includes(await p.evaluate(n => size(n), biggest)), `${await heads()} ${first} ${biggest}`);
  await p.locator('.month button').first().click();
  check('줄 세운 채로도 모두 해제한다', await p.isDisabled('#go'));
  await p.locator('.month button').first().click();
  await p.selectOption('#order', 'name'); await sleep(200);
  const byName = await shown();
  check('이름순으로 세운다', byName.length > 10 && (await heads()).join() === '이름순', (await heads()).join());
  await snap('f0-이름순');
  await p.selectOption('#order', 'new'); await sleep(200);
  check('새것부터로 돌아온다', (await heads()).join() === new_.join());

  // ---- 드라이브의 모든 파일
  await p.click('#go');
  await until(async () => (await text('endTitle')).includes('옮겼습니다'), 60000);
  await p.click('#endActs button:has-text("닫기")');
  await p.click('#filesButton');
  const movedN = all.length;
  check('드라이브의 모든 파일이 나온다', await until(async () => await total() >= movedN + 60), await text('fSum'));
  await sleep(400); await snap('f1-모든 파일');
  const chips = async () => Object.fromEntries((await p.locator('#fKinds button').evaluateAll(l => l.map(e => [e.firstChild.textContent, +e.querySelector('em').textContent.replace(/,/g, '')]))));
  const n = await chips();
  check('종류마다 수를 보여 준다', n['문서'] === 9 && n['음악'] === 2 && n['그 밖'] === 2 && n['모두'] === n['사진'] + n['동영상'] + n['문서'] + n['음악'] + n['그 밖'], JSON.stringify(n));
  await p.click('#fKinds button:has-text("문서")');
  check('문서만 본다', await until(async () => await total() === 9) && (await names()).every(x => /\.(pdf|xlsx|hwp|pptx|txt|docx)$/.test(x)), (await names()).join());
  await p.selectOption('#fSort', 'name');
  check('이름순은 숫자를 세어 줄 세운다', await until(async () => { const l = (await names()).filter(x => x.includes('회의 기록')).map(x => /기록 (\d+)/.exec(x)[1]).join(); return l === '1,2,10'; }), (await names()).join());
  await p.selectOption('#fSort', 'size');
  await until(async () => (await names())[0].includes('(진짜 최종)'));
  check('큰 것부터 줄 세운다', (await names())[0].includes('(진짜 최종)'), (await names())[0]);
  await p.click('#fUp');
  check('거꾸로 줄 세운다', await until(async () => (await names())[0].endsWith('강습 계약서.pdf')), (await names())[0]);
  await p.click('#fKinds button:has-text("모두")');
  await p.selectOption('#fWhere', 'moved');
  check('휴대폰에서 옮긴 것만 본다', await until(async () => Math.abs(await total() - movedN) < 60 && (await names()).every(x => x.startsWith('아이폰 사진/'))), await text('fSum'));
  const moved = await total();
  await p.selectOption('#fWhere', 'rest');
  check('그 밖의 파일만 본다', await until(async () => await total() === 60), await text('fSum'));
  await p.selectOption('#fWhere', '');
  await until(async () => await total() === 60 + moved);
  await p.fill('#fFind', '바다 0');
  check('이름으로 찾는다', await until(async () => await total() === 9), await text('fSum'));
  await p.fill('#fFind', '없는 이름');
  check('없으면 없다고 알린다', await until(async () => await p.isVisible('#fEmpty')), await text('fSum'));
  await p.fill('#fFind', '');
  await until(async () => await total() === 60 + moved);
  await p.selectOption('#fSort', 'date');
  await p.click('#fLook [data-look="list"]'); await sleep(500);
  check('목록으로 본다', await p.locator('.f-line').count() > 8);
  await snap('f2-목록');
  await p.check('#fTree');
  check('폴더별로 본다', await until(async () => await p.locator('.f-folder').count() === 6), await p.locator('.f-folder').allInnerTexts().then(x => x.join()));
  await p.click('.f-folder:has-text("문서")');
  check('폴더 안으로 들어간다', await until(async () => await total() === 8 && await p.locator('.f-folder').count() === 1), await text('fSum'));
  await snap('f3-폴더');
  await p.click('.f-folder:has-text("사업 계획")'); await until(async () => await total() === 4 && await p.locator('.f-folder').count() === 0);
  check('어디인지 보인다', (await p.locator('#fPath button').allInnerTexts()).join() === '내 외장하드 (D:),문서,사업 계획', (await p.locator('#fPath button').allInnerTexts()).join());
  await p.click('#fPath button >> nth=0');
  check('처음 폴더로 돌아온다', await until(async () => await p.locator('.f-folder').count() === 6));
  await p.uncheck('#fTree');
  await p.click('#fLook [data-look="grid"]');
  await until(async () => await total() === 60 + moved);

  // 보는 사이에 파일이 생기고 없어지면 따라간다
  fs.writeFileSync(path.join(work, 'D:', '문서', '방금 만든 것.txt'), 'x');
  check('새 파일이 저절로 나온다', await until(async () => await total() === 61 + moved, 90000), await text('fSum'));
  fs.rmSync(path.join(work, 'D:', '문서', '방금 만든 것.txt'));
  check('없어진 파일이 저절로 빠진다', await until(async () => await total() === 60 + moved, 90000), await text('fSum'));

  // ---- 고르기
  await p.selectOption('#fWhere', 'rest'); await until(async () => await total() === 60);
  await p.locator('.f-pic').nth(2).click();
  await p.locator('.f-pic').nth(6).click({ modifiers: ['Shift'] });
  check('Shift 로 사이를 모두 고른다', (await text('barText')).startsWith('5개'), await text('barText'));
  await p.click('#fAll');
  check('모두 해제한다', await p.isDisabled('#go'));
  await p.click('#fAll');
  check('모두 고른다', (await text('barText')).startsWith('60개'), await text('barText'));
  await p.locator('.f-pic').nth(0).click();
  check('모두 고른 뒤 하나를 뺀다', (await text('barText')).startsWith('59개'), await text('barText'));
  await p.click('#fAll');
  await p.locator('.f-pic').nth(1).click();
  check('하나를 고르면 폴더에서 볼 수 있다', await text('also') === '폴더에서 보기', await text('also'));

  // ---- 아이폰으로 보내기
  await p.click('#go');
  check('앱을 연결하지 않았으면 먼저 연결하라고 한다', await until(() => p.isVisible('#ask')) && (await text('askTitle')).includes('먼저 연결'), await text('askTitle'));
  check('되돌릴 수 있는 일은 붉게 묻지 않는다', !await p.locator('#askYes.stop').count());
  await snap('f4-연결 먼저');
  await p.click('#askNo');
  check('고른 것은 그대로 있다', (await text('barText')).startsWith('1개'), await text('barText'));
  await p.click('#go'); await until(() => p.isVisible('#ask')); await p.click('#askYes');
  check('아이폰 앱 화면으로 간다', await until(() => p.isVisible('#cloud')));
  await p.click('#clPower');
  check('서버가 켜진다', await until(() => p.isVisible('#clCode'), 20000));
  const link = await p.evaluate(async () => { await showCode(); return code.link; });
  const qr = JSON.parse(Buffer.from(new URL(link).searchParams.get('d'), 'base64url')), near = '127.0.0.1:' + JSON.parse(fs.readFileSync(path.join(work, 'settings.json'), 'utf8')).cloud.port;
  let r = await ask(qr, near, 'POST', '/x/pair', { body: Buffer.from('{}') });
  const pair = { ...qr, ...JSON.parse(r.body) };
  await ask(pair, near, 'GET', '/x/info');
  check('연결하면 보내기 줄이 나온다', await until(() => p.isVisible('#clSendRow')));
  await snap('f5-앱 화면');
  await p.click('#clSendDrive');
  await until(() => p.isVisible('#files')); await p.selectOption('#fWhere', 'rest'); await until(async () => await total() === 60);
  await p.fill('#fFind', '바다 0'); await until(async () => await total() === 9);
  await p.click('#fAll'); await p.click('#go');
  check('줄에 서면 기다린다고 알린다', await until(async () => (await text('sendText')).includes('9개') && (await text('sendNote')).includes('무브박스를 열면')), `${await text('sendText')} ${await text('sendNote')}`);
  check('보낸 뒤에는 고른 것이 풀린다', await p.isDisabled('#go'));
  await snap('f6-보내기');
  const inbox = async (body) => JSON.parse((await ask(pair, near, body ? 'POST' : 'GET', '/x/inbox', body ? { body: Buffer.from(JSON.stringify(body)) } : {})).body);
  const gifts = (await inbox()).items || await inbox();
  check('앱이 받을 것을 본다', gifts.length === 9 && gifts.every(g => g.k === 'photo' && !JSON.stringify(g).includes('제주')), JSON.stringify(gifts).slice(0, 200));
  const got = await ask(pair, near, 'GET', '/movebox/inbox/' + gifts[0].i);
  const real = fs.readFileSync(path.join(work, 'D:', '여행', '제주 2025', gifts[0].n.normalize('NFC')));
  check('원본 그대로 받는다', got.status === 200 && got.body.equals(real), String(got.status));
  check('받는 동안 얼마나 갔는지 보인다', await until(async () => (await text('sendText')).includes('보내는 중') || (await text('sendNote')).includes('중')), await text('sendText'));
  await inbox({ done: gifts.slice(0, 8).map(g => g.i), failed: { [gifts[8].i]: 'full' } });
  check('끝나면 몇 개를 보냈는지 알린다', await until(async () => (await text('sendText')).includes('8개를 보냈습니다')), await text('sendText'));
  check('넣지 못한 것과 까닭을 알린다', (await text('sendNote')).includes('넣지 못한 것 1개') && (await text('sendNote')).includes('자리가 모자랍니다'), await text('sendNote'));
  await snap('f7-보냄');
  check('원본은 PC 에 그대로 있다', fs.existsSync(path.join(work, 'D:', '여행', '제주 2025', '바다 01.jpg')));
  await p.click('#sendStop');
  check('알림을 닫는다', await until(() => p.isHidden('#sendBar')));
  await p.fill('#fFind', ''); await until(async () => await total() === 60);
  await p.click('#also');
  check('PC 의 다른 곳에서 골라 보낸다', await until(async () => (await text('sendText')).includes('2개')), await text('sendText'));
  await p.click('#sendStop');
  check('그만 보내면 줄이 빈다', await until(() => p.isHidden('#sendBar')) && ((await inbox()).items || await inbox()).length === 0);

  // ---- 영어
  await p.click('#gear'); await p.click('#langs [data-lang="en"]'); await p.keyboard.press('Escape'); await sleep(600);
  await snap('f8-영어');
  const korean = await p.evaluate(() => [...document.querySelectorAll('#files *, footer *, header *')].filter(e => !e.children.length && e.checkVisibility() && !e.closest('#langs, #driveName, #phoneName, #driveNote, #fSheet, #fPath') && /[가-힣]/.test([e.textContent, e.ariaLabel, e.placeholder].join(' '))).map(e => `${e.id}:${e.textContent}`));
  check('영어 화면에 한국어가 남지 않는다', !korean.length, korean.join(' | '));
  await p.click('#cloudButton'); await sleep(500); await p.click('#clPower'); await sleep(500);
  check('화면 오류가 없다', !errors.length, errors.join('\n'));
  await b.close(); dev.kill(); fs.rmSync(work, { recursive: true, force: true });
  return failed;
};

if (require.main === module) module.exports(...process.argv.slice(2)).then(n => { console.log(n ? `문제 ${n}개` : '모두 정상'); process.exit(n ? 1 : 0); }).catch(e => { console.error(e); process.exit(1); });
