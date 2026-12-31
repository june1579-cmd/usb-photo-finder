// 앱 사용 기간 화면 시험: 가짜 아이폰과 가짜 도우미를 붙여, 로그인하고 연장하는 일을 사람이 누르는 순서대로 해 본다. Apple 에는 묻지 않는다.
//   node tests/sign.cjs <devserver 실행 파일> <fakesigner 실행 파일> [그림을 저장할 폴더] [MoveBox.ipa]
const { spawn } = require('child_process');
const fs = require('fs'), os = require('os'), path = require('path');
let chromium;
try { ({ chromium } = require('playwright')); } catch { ({ chromium } = require('/opt/npm-tools/node_modules/playwright')); }

const [server, signer, shots, ipa] = process.argv.slice(2).map(x => path.resolve(x));
const port = 8124, base = `http://127.0.0.1:${port}`;
const work = fs.mkdtempSync(path.join(os.tmpdir(), 'movebox-sign-')), store = path.join(work, 'store');
let failed = 0;
const check = (name, ok, more = '') => { console.log(`${ok ? '정상' : '문제'}  ${name}${ok ? '' : '  ' + more}`); if (!ok) failed++; };

(async () => {
  fs.mkdirSync(store);
  const dev = spawn(server, ['-work', work, '-count', '40', '-addr', `127.0.0.1:${port}`, '-app', '2026.12.31.27', '-left', '40h', '-signer', signer], { cwd: path.join(__dirname, '..'), stdio: ['ignore', 'pipe', 'pipe'], env: { ...process.env, MOVEBOX_FAKE_SIGNER: store } });
  let out = ''; for (const s of [dev.stdout, dev.stderr]) s.on('data', d => { out += d; });
  process.on('exit', () => dev.kill());
  const exe = ['/usr/bin/google-chrome', 'C:/Program Files/Google/Chrome/Application/chrome.exe'].find(p => fs.existsSync(p));
  const b = await chromium.launch({ executablePath: exe, args: ['--no-sandbox', '--no-proxy-server'] });
  const p = await b.newPage({ viewport: { width: 1180, height: 860 } });
  const errors = [], sent = [];
  p.on('pageerror', e => errors.push(String(e)));
  p.on('request', r => { if (r.method() === 'POST') sent.push(r.url() + ' ' + (r.postData() || '')); });
  for (let i = 0; i < 60; i++) { try { await p.goto(base); break; } catch { await p.waitForTimeout(500); } }
  const text = id => p.locator('#' + id).innerText();
  const until = async (name, f, ms = 15000) => { const end = Date.now() + ms; let last; while (Date.now() < end) { last = await f().catch(e => String(e)); if (last === true) { check(name, true); return true; } await p.waitForTimeout(120); } check(name, false, String(last)); return false; };
  const has = (id, want) => async () => { const t = await text(id); return t.includes(want) || t; };
  const snap = async n => { if (shots && process.argv[4]) { fs.mkdirSync(shots, { recursive: true }); await p.waitForTimeout(250); await p.screenshot({ path: path.join(shots, n + '.png') }); } };
  const app = async (q = '') => (await p.request.get(`${base}/dev/app${q}`)).json();
  const put = (n, t) => fs.writeFileSync(path.join(store, n), t);
  const days = async () => ((await app()).until - Date.now() / 1000) / 86400;

  await p.waitForSelector('#work:not([hidden])');
  await p.click('#cloudButton');
  await until('언제까지 열리는지 보인다', has('clSignState', '까지 열립니다'));
  check('아직 켜지 않았으면 켜기만 보인다', await text('clSignDo') === '자동 연장 켜기' && await p.isHidden('#clSignOff'), await text('clSignDo'));
  await snap('1-켜기 전');

  // 로그인: 틀린 암호, 틀린 번호, 문자로 받기
  await p.click('#clSignDo');
  check('로그인하는 창이 뜬다', await p.isVisible('#clEmail') && await p.isVisible('#clPass') && await p.isHidden('#clDigitsRow') && await text('clLoginTitle') === 'Apple 계정으로 로그인');
  check('암호는 가려진다', await p.getAttribute('#clPass', 'type') === 'password');
  await snap('2-로그인');
  await p.click('#clLoginGo'); check('비어 있으면 보내지 않는다', !sent.some(s => s.includes('signin')));
  await p.fill('#clEmail', 'me@movebox.invalid'); await p.fill('#clPass', 'nope'); await p.keyboard.press('Enter');
  await until('틀린 암호를 알린다', has('clLoginBad', '계정이나 암호가 맞지 않습니다'));
  check('틀린 뒤에는 암호 칸이 비고 계정은 남는다', await p.inputValue('#clPass') === '' && await p.inputValue('#clEmail') === 'me@movebox.invalid' && !await p.isDisabled('#clLoginGo'));
  await snap('3-틀린 암호');
  await p.fill('#clPass', 'right'); await p.click('#clLoginGo');
  await until('확인 번호를 묻는다', async () => await p.isVisible('#clDigits') && await text('clLoginTitle') === '확인 번호를 넣어 주세요');
  check('번호를 물을 때는 계정과 암호 칸이 없다', await p.isHidden('#clEmailRow') && await p.isHidden('#clPassRow') && await p.inputValue('#clPass') === '');
  check('번호를 받는 다른 길이 있다', (await text('clWays')).includes('•••-••••-••12로 문자 받기') && (await text('clWays')).includes('번호 다시 받기'), await text('clWays'));
  await snap('4-확인 번호');
  await p.type('#clDigits', '111111');
  await until('틀린 번호를 알린다', has('clLoginBad', '번호가 맞지 않습니다'));
  check('틀린 뒤에는 번호 칸이 빈다', await p.inputValue('#clDigits') === '');
  await snap('5-틀린 번호');
  await p.click('#clWays button >> nth=0');
  await until('문자로 받는다', has('clLoginText', '문자로 온'));
  check('문자로 받을 때는 기기로 받는 길이 있다', (await text('clWays')).includes('다른 Apple 기기로 받기'), await text('clWays'));
  await p.keyboard.type('123456');
  await until('여섯 자리를 다 넣으면 저절로 넘어가 닫힌다', async () => !await p.evaluate(() => document.getElementById('clLogin').open));
  await until('로그인하면 바로 연장한다', async () => { const d = await days(); return d > 6.9 || d; });
  await until('연장한 뒤의 화면', async () => await text('clSignDo') === '지금 연장' && await p.isVisible('#clSignOff') && (await text('clSignNote')).includes('사흘 전부터'));
  await snap('6-켜짐');
  check('암호는 한 번씩만 보낸다', sent.filter(s => s.includes('"pass":"right"')).length === 1 && sent.filter(s => /signcode/.test(s)).length === 3, sent.filter(s => /sign/.test(s)).join('\n'));

  // 지금 연장
  await app('?version=2026.12.31.27&left=60h');
  await p.click('#clSignDo');
  await until('지금 연장', async () => { const d = await days(); return d > 6.9 || d; });
  check('앱은 그대로다', (await app()).version === '2026.12.31.27');

  // 되지 않을 때
  put('fail', 'renew net'); await p.click('#clSignDo');
  await until('인터넷이 없을 때', has('clSignState', '인터넷에 연결하지 못했습니다')); check('까닭 뒤에 기한도 보인다', (await text('clSignNote')).includes('까지 열립니다'), await text('clSignNote'));
  check('다시 해 보기가 있다', await text('clSignDo') === '다시 해 보기'); check('위의 단추에 표가 난다', await p.evaluate(() => document.getElementById('cloudButton').classList.contains('bad'))); await snap('7-인터넷 없음');
  put('fail', 'renew login'); await p.click('#clSignDo');
  await until('로그인이 끝났을 때', has('clSignState', '다시 로그인해 주세요')); check('다시 로그인이 있다', await text('clSignDo') === '다시 로그인');
  put('fail', ''); await p.click('#clSignDo'); await p.fill('#clEmail', 'me@movebox.invalid'); await p.fill('#clPass', 'right'); await p.keyboard.press('Enter');
  await until('다시 확인 번호를 묻는다', async () => await p.isVisible('#clDigits') && !await p.isDisabled('#clDigits'));
  await p.click('#clLoginNo');
  await until('그만두면 닫힌다', async () => !await p.evaluate(() => document.getElementById('clLogin').open) && await p.evaluate(async () => (await (await fetch('/api/state')).json()).cloud.sign.login === null));
  await p.click('#clSignDo'); check('다시 열면 처음부터다', await p.isVisible('#clEmail') && await p.isHidden('#clDigitsRow') && await p.isHidden('#clLoginBad'));
  await p.fill('#clPass', 'right'); await p.keyboard.press('Enter'); await until('확인 번호', async () => await p.isVisible('#clDigits') && !await p.isDisabled('#clDigits')); await p.keyboard.type('123456');
  await until('다시 로그인하면 이어진다', async () => await text('clSignDo') === '지금 연장' && (await text('clSignState')).includes('까지 열립니다'));

  await p.request.get(`${base}/dev/unplug`); await p.click('#clSignDo');
  await until('아이폰이 없을 때', has('clSignState', '아이폰에 닿지 못했습니다')); await snap('8-닿지 못함');
  await p.request.get(`${base}/dev/plug`); await p.click('#clSignDo');
  await until('꽂고 다시 누르면 된다', async () => await text('clSignDo') === '지금 연장');

  // 앱을 다시 넣어야 할 때
  if (process.argv[5]) {
    fs.copyFileSync(ipa, path.join(work, 'MoveBox.ipa'));
    await until('새 판이 있다고 알린다', async () => await text('clSignDo') === '새 판 넣기' && (await text('clSignNote')).includes('새 판이 있습니다')); await snap('9-새 판');
    put('fail', 'install certs'); await p.click('#clSignDo');
    await until('인증서 자리가 없을 때', has('clSignState', '서명 인증서 자리가 없습니다')); await snap('10-인증서');
    await p.click('#clSignDo'); check('되묻는다', (await text('askTitle')).includes('인증서를 정리할까요') && (await text('askText')).includes('다시 넣어야')); await snap('11-되묻기');
    await p.click('#askYes');
    await until('정리하고 새 판을 넣는다', async () => { const a = await app(); return a.version !== '2026.12.31.27' || a.version; }); console.log('      넣은 판', (await app()).version);
    await until('넣은 뒤', async () => await text('clSignDo') === '지금 연장' && (await text('clSignNote')).includes('사흘 전부터'));
    put('fail', '');
  }

  // 아이폰에 앱이 없을 때, 영어와 어두운 색
  await app('?version='); await p.click('#clSignDo');
  if (process.argv[5]) await until('앱이 없으면 넣는다', async () => (await app()).version !== '' || '없음');
  await p.evaluate(() => { wish.lang = 'en'; draw(); }); await snap('12-영어');
  for (const id of ['clSignState', 'clSignNote', 'clSignDo', 'clSignOff']) check('영어로 나온다 ' + id, !/[가-힣]/.test(await text(id)), await text(id));
  await p.evaluate(() => openLogin()); await snap('13-영어 로그인'); check('영어로 로그인', !/[가-힣]/.test(await text('clLogin')), await text('clLogin')); await p.keyboard.press('Escape');
  await p.evaluate(() => { wish.lang = 'ko'; draw(); });
  await p.emulateMedia({ colorScheme: 'dark' }); await snap('14-어두움'); await p.evaluate(() => openLogin()); await snap('15-어두운 로그인'); await p.keyboard.press('Escape'); await p.emulateMedia({ colorScheme: 'light' });
  await p.setViewportSize({ width: 960, height: 640 }); await snap('16-작은 창');
  const wide = await p.evaluate(() => document.querySelector('.cl-main').scrollWidth - document.querySelector('.cl-main').clientWidth); check('작은 창에서도 넘치지 않는다', wide <= 0, String(wide));

  // 끄기
  await p.click('#clSignOff'); check('끄기 전에 되묻는다', (await text('askTitle')).includes('자동 연장을 끌까요')); await snap('17-끄기');
  await p.click('#askYes');
  await until('끄면 로그인이 없어진다', async () => await text('clSignDo') === '자동 연장 켜기' && !fs.existsSync(path.join(store, 'account')));
  const kept = [path.join(work, 'settings.json'), path.join(work, 'movebox_log.txt')].map(f => fs.readFileSync(f, 'utf8')).join('');
  check('암호와 계정이 PC 에 남지 않는다', !/"right"|nope|me@movebox/.test(kept)); check('화면 오류 없음', !errors.length, errors.join('\n'));
  if (failed) console.log(out.slice(-3000));
  await b.close(); dev.kill();
  console.log(failed ? `\n문제 ${failed}개` : '\n모두 정상');
  process.exit(failed ? 1 : 0);
})().catch(e => { console.error(e); process.exit(1); });
