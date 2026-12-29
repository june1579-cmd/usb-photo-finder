// 시험장: QEMU 안의 진짜 Windows 에서 도는 무브박스에 접속해, 가상 갤럭시로 처음부터 끝까지 눌러 본다.
//   node tests/lab/galaxy.cjs <서버 주소> <가상 갤럭시 조작 주소> <갤럭시 폴더> <결과 폴더>
const fs = require('fs'), path = require('path'), crypto = require('crypto');
const { chromium } = require('playwright-core');
const [base, control, phone, out] = process.argv.slice(2);
let failed = 0;
const check = (name, ok, more = '') => { console.log(`${ok ? '정상' : '문제'}  ${name}${ok ? '' : '  ' + more}`); if (!ok) failed++; };
const sleep = ms => new Promise(r => setTimeout(r, ms));
const hand = what => fetch(`${control}/${what}`);

(async () => {
  fs.mkdirSync(out, { recursive: true });
  const b = await chromium.launch({ executablePath: '/usr/bin/google-chrome', args: ['--no-sandbox'] });
  const p = await b.newPage({ viewport: { width: 1180, height: 760 }, locale: 'ko-KR' });
  const errors = []; p.on('pageerror', e => errors.push(String(e)));
  await p.goto(base);
  await fetch(base + '/api/settings', { method: 'POST', body: JSON.stringify({ lang: 'ko' }) }); // 시험장의 Windows 는 영어판이다
  const text = id => p.locator('#' + id).innerText();
  const waitText = async (id, want, ms = 60000) => { try { await p.waitForFunction(([id, want]) => document.getElementById(id).innerText.includes(want), [id, want], { timeout: ms }); return true; } catch { return false; } };
  const count = async id => parseInt((await text(id)).replace(/[^\d]*([\d,]+)개[\s\S]*/, '$1').replace(/,/g, ''));
  const shot = n => p.screenshot({ path: path.join(out, n + '.png') });

  check("처음에는 '허용'을 누르라고 안내한다", await waitText('guideTitle', "갤럭시에서 '허용'을 눌러 주세요", 40000), await text('guideTitle'));
  await shot('1-허용');
  let at = Date.now();
  await hand('allow');
  const ready = await p.waitForSelector('#guideDrives:not([hidden]) button, #work:not([hidden]) .pic', { timeout: 60000 }).then(() => true, () => false);
  check("'허용'을 누르면 다시 꽂지 않아도 목록을 읽는다", ready, await text('guideTitle'));
  if (!ready) { await hand('unplug'); await sleep(3000); await hand('plug'); await p.waitForSelector('#guideDrives:not([hidden]) button', { timeout: 60000 }); }
  console.log(`      허용에서 목록까지 ${((Date.now() - at) / 1000).toFixed(1)}초`);
  check('외장하드가 없으면 PC 의 드라이브를 고르게 한다', await waitText('guideTitle', '어디에 옮길까요?'), await text('guideTitle'));
  await shot('2-어디에');
  await p.locator('#guideDrives button', { hasText: '(C:)' }).click();
  await p.waitForSelector('#work:not([hidden]) .pic img', { timeout: 60000 });
  const walk = d => fs.readdirSync(d, { withFileTypes: true }).flatMap(e => e.isDirectory() ? walk(path.join(d, e.name)) : [path.join(d, e.name)]);
  const hidden = /\/\.|\/Android\/|\/Music\/|숨긴 폴더|빈 파일|\.pdf$/;
  const sources = () => walk(phone).filter(f => !hidden.test(f));
  const all = await count('tabTodo');
  check('갤럭시의 사진과 동영상이 모두 나온다', all === sources().length && (await text('phoneName')).includes('Galaxy S24'), `${all} ${sources().length} ${await text('phoneName')}`);
  await sleep(4000);
  const seen = await p.evaluate(() => [...document.querySelectorAll('.pic')].map(e => { const i = e.querySelector('img'); return i ? i.naturalWidth : 0; }));
  check('작은 사진이 보인다', seen.filter(w => w > 0).length > seen.length / 2, `${seen.filter(w => w > 0).length}/${seen.length}`);
  await shot('3-고르기');
  const folder = await p.getAttribute('#driveNote', 'title');
  check('내 사진 폴더에 넣는다', /Users\\[^\\]+\\Pictures\\갤럭시 사진$/.test(folder), folder);

  await p.click('#go');
  await waitText('goingTitle', '옮기는 중');
  await sleep(1500);
  await shot('4-옮기는 중');
  await hand('unplug');
  const waits = await waitText('goingTitle', '갤럭시 연결이 끊겼습니다', 30000);
  check('케이블이 빠지면 기다린다', waits, await text('goingTitle'));
  if (!waits) { // 멈춘 까닭을 남긴다
    await sleep(15000);
    console.log(await fetch(base + '/stacks', { signal: AbortSignal.timeout(8000) }).then(r => r.text(), String));
  }
  await sleep(2000);
  await hand('plug');
  for (let i = 1; waits && i <= 9; i++) { // 아무 때나 뽑았다 꽂기를 되풀이한다
    if (!await waitText('goingTitle', '드라이브로 옮기는 중', 40000)) { check(`${i}번째 이어 옮기기`, (await text('endTitle')).includes('옮겼습니다'), await text('goingTitle')); break; }
    await sleep(300 + 900 * Math.random());
    if ((await text('endTitle')).includes('옮겼습니다')) break;
    await hand('unplug');
    if (!await waitText('goingTitle', '갤럭시 연결이 끊겼습니다', 15000)) { check(`${i}번째 뽑기`, (await text('endTitle')).includes('옮겼습니다'), await text('goingTitle')); await hand('plug'); break; }
    if (i % 3) await sleep(2500 * Math.random());
    await hand('plug');
    console.log(`      ${i}번째 뽑았다 꽂음 ${await text('facts')}`.replace(/\s+/g, ' '));
  }
  check('다시 꽂으면 이어서 끝까지 옮긴다', await waitText('endTitle', '로 옮겼습니다', waits ? 240000 : 40000) && await count('endTitle') === all, `${await text('endTitle')} ${all}`);
  await shot('5-끝');
  console.log('      ' + (await text('endText')) + ' ' + (await text('endMore')));

  const names = async url => { const r = await (await fetch(url)).text(); return [...r.matchAll(/<a href="([^"]+)"/g)].map(m => m[1]); };
  const root = `${base}/disk/` + folder.replace(/^C:\\/, '').split('\\').map(encodeURIComponent).join('/') + '/';
  const copies = new Map();
  for (const m of (await names(root)).filter(n => /^\d{4}-\d{2}\/$/.test(n))) for (const f of await names(root + m)) copies.set(m + decodeURIComponent(f), crypto.createHash('sha1').update(Buffer.from(await (await fetch(root + m + f)).arrayBuffer())).digest('hex'));
  const originals = new Map(sources().map(f => [crypto.createHash('sha1').update(fs.readFileSync(f)).digest('hex'), f]));
  check('복사본이 모두 원본과 한 바이트도 다르지 않다', copies.size === all && [...copies.values()].every(h => originals.has(h)) && new Set(copies.values()).size === originals.size, `${copies.size}/${all}`);

  const room = async () => parseFloat((await text('phoneNote')).match(/([\d.]+)GB 남음/)[1]);
  const before = await room();
  await p.click('#endActs button:has-text("갤럭시에서 지우기")');
  await p.click('#askYes');
  check('갤럭시에서 지운다', await waitText('endTitle', `${all}개를 갤럭시에서 지웠습니다`, 120000), `${await text('endTitle')} ${await text('endText')} ${await text('endMore')}`);
  await shot('6-지움');
  const cleared = parseFloat((await text('endText')).match(/([\d.]+)GB/)[1]);
  check('지운 만큼 남은 용량이 늘어난다', Math.abs(await room() - before - cleared) < 0.11, `${before} → ${await room()} (${cleared})`);
  check('휴대폰에서 정말 사라졌다', sources().length === 0, String(sources().length));
  check('고르지 않은 것은 그대로다', walk(phone).length === 9, String(walk(phone)));
  check('화면 오류가 없다', !errors.length, errors.join('\n'));
  console.log('---- 기록 ----\n' + await (await fetch(base + '/log')).text());
  await b.close();
  console.log(failed ? `문제 ${failed}개` : '모두 정상');
  process.exit(failed ? 1 : 0);
})().catch(async e => { console.error(e); try { console.log('---- 기록 ----\n' + await (await fetch(base + '/log')).text()); } catch { /* 서버가 없음 */ } process.exit(1); });
