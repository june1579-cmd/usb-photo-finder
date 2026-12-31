// 진짜 Windows 에서 진짜 프로그램(MoveBox-test.exe)을 열고, 가짜 아이폰을 붙여 드라이브·언어·색상 고르기, 옮기기, 지우기까지 해 본다.
//   node tests/windows.cjs <MoveBox-test.exe> <fakephone.exe> <fake_wpd.dll> <넣을 드라이브, 예: D:\> <결과 폴더> <fakesigner.exe> <signer.exe>
const { spawn, execFileSync } = require('child_process');
const fs = require('fs'), path = require('path'), crypto = require('crypto');
const { chromium } = require('playwright-core');

const [exe, phoneExe, dll, drive, out, fakeSigner, signer] = process.argv.slice(2).map((p, i) => i === 3 ? p : path.resolve(p));
const work = path.join(out, 'work'), media = path.join(work, 'media'), home = path.dirname(exe);
const folder = 'movebox-test\\아이폰 사진', disk = path.join(drive, folder);
fs.mkdirSync(work, { recursive: true });
fs.rmSync(path.join(drive, 'movebox-test'), { recursive: true, force: true });
let failed = 0;
const check = (name, ok, more = '') => { console.log(`${ok ? '정상' : '문제'}  ${name}${ok ? '' : '  ' + more}`); if (!ok) failed++; };
const sleep = ms => new Promise(r => setTimeout(r, ms));
const serial = execFileSync('powershell', ['-NoProfile', '-Command', `(Get-CimInstance Win32_LogicalDisk -Filter "DeviceID='${drive.slice(0, 2)}'").VolumeSerialNumber`]).toString().trim();
fs.writeFileSync(path.join(home, 'settings.json'), JSON.stringify({ serial, folder, lang: 'ko' }));

const screen = n => { try { execFileSync('powershell', ['-NoProfile', '-Command', `Add-Type -AssemblyName System.Windows.Forms,System.Drawing; $s=[System.Windows.Forms.Screen]::PrimaryScreen.Bounds; $i=New-Object System.Drawing.Bitmap $s.Width,$s.Height; [System.Drawing.Graphics]::FromImage($i).CopyFromScreen(0,0,0,0,$i.Size); $i.Save('${path.join(out, n + '.png')}')`]); } catch (e) { console.log('화면을 찍지 못함', String(e).slice(0, 200)); } };
const log = path.join(home, 'movebox_log.txt');
const server = require('./server.cjs'), extend = require('./extend.cjs'), store = path.join(work, 'signer');
fs.mkdirSync(store, { recursive: true });

(async () => {
  const phone = spawn(phoneExe, ['-media', media, '-album', '260', '-rate', '90', '-control', '127.0.0.1:27999', '-backup', '60', '-app', '2026.12.31.27', '-left', '40h'], { stdio: 'inherit' });
  await sleep(6000);
  const app = spawn(exe, [], { env: { ...process.env, MOVEBOX_TEST_WPD: dll, FAKE_PHONE: path.join(media, 'DCIM'), MOVEBOX_TEST_SIGNER: fakeSigner, MOVEBOX_FAKE_SIGNER: store, MOVEBOX_REAL_SIGNER: signer }, stdio: 'ignore' });
  let gone = null;
  app.on('exit', c => { gone = c; });
  const opened = Date.now();
  let b;
  for (let i = 0; i < 80 && !b; i++) { try { b = await chromium.connectOverCDP('http://127.0.0.1:9333'); } catch { await sleep(500); } }
  if (!b) throw new Error('창이 열리지 않음 ' + gone);
  let p;
  for (let i = 0; i < 40 && !p; i++) { p = b.contexts()[0].pages().find(x => /wails/.test(x.url())); if (!p) await sleep(250); }
  await p.waitForSelector('#work:not([hidden]) .pic img', { timeout: 60000 });
  console.log(`창이 열리고 목록이 나오기까지 ${((Date.now() - opened) / 1000).toFixed(1)}초, ${p.url()}`);
  const text = id => p.locator('#' + id).innerText();
  const waitText = async (id, want, ms = 120000) => { try { await p.waitForFunction(([id, want]) => document.getElementById(id).innerText.includes(want), [id, want], { timeout: ms }); return true; } catch { return false; } };
  const count = async id => parseInt((await text(id)).replace(/[^\d]*([\d,]+)개[\s\S]*/, '$1').replace(/,/g, ''));
  const shot = n => p.screenshot({ path: path.join(out, n + '.png') }).catch(() => {});

  await sleep(1500);
  screen('화면-1');
  await shot('1-고르기');
  check('드라이브와 폴더를 기억한다', (await p.getAttribute('#driveNote', 'title')).endsWith(folder), await p.getAttribute('#driveNote', 'title'));
  const all = await count('tabTodo');
  check('목록이 나온다', all > 200, String(all));
  for (let y = 0; y < 9000; y += 300) { await p.evaluate(y => { document.getElementById('grid').scrollTop = y; }, y); await sleep(80); }
  await sleep(1500);
  await shot('1-끝까지 내림');
  await p.evaluate(() => { document.getElementById('grid').scrollTop = 0; });
  await p.click('#driveButton'); await sleep(600);
  check('Windows 드라이브까지 모두 고를 수 있다', (await text('driveMenu')).includes('(C:)') && (await text('driveMenu')).includes(`(${drive.slice(0, 2)})`), await text('driveMenu'));
  await shot('1-드라이브'); await p.keyboard.press('Escape');
  await p.click('#gear');
  for (const [n, name] of [[2, '밤하늘'], [3, '숲'], [4, '자두'], [5, '흑백'], [1, '바다']]) { await p.click(`#themes button:nth-child(${n})`); await sleep(500); await shot('색상-' + name); }
  await p.click('#langs [data-lang="en"]'); await sleep(900);
  check('영어로 바뀐다', (await text('go')).startsWith('Move to drive'), await text('go'));
  await p.keyboard.press('Escape'); screen('화면-영어');
  await p.click('#gear'); await p.click('#langs [data-lang="ko"]'); await sleep(600); await p.keyboard.press('Escape');
  await p.click('#go');
  await waitText('goingTitle', '옮기는 중', 15000);
  await sleep(2500);
  await shot('2-옮기는 중'); screen('화면-2');
  await fetch('http://127.0.0.1:27999/unplug');
  check('케이블이 빠지면 기다린다', await waitText('goingTitle', '아이폰 연결이 끊겼습니다', 20000), await text('goingTitle'));
  await fetch('http://127.0.0.1:27999/plug');
  check('다시 꽂으면 이어서 끝까지 옮긴다', await waitText('endTitle', ' 드라이브로 옮겼습니다', 180000), await text('endTitle'));
  check('모두 옮겼다', await count('endTitle') === all, await text('endTitle'));
  await shot('3-끝'); screen('화면-3');
  console.log('      ' + (await text('endText')) + ' ' + (await text('endMore')));

  // 드라이브의 모든 파일이 아이폰의 원본과 같은지 따로 견준다
  const sha = f => crypto.createHash('sha1').update(fs.readFileSync(f)).digest('hex');
  const walk = d => fs.readdirSync(d, { withFileTypes: true }).flatMap(e => e.isDirectory() ? walk(path.join(d, e.name)) : [path.join(d, e.name)]);
  const originals = new Map([...walk(path.join(media, 'DCIM')), ...walk(path.join(media, 'PhotoData', 'Mutations'))].filter(f => !/\.(AAE|plist)$/i.test(f)).map(f => [sha(f), f]));
  const copies = walk(disk).filter(f => !f.includes('.movebox'));
  const bad = copies.filter(f => !originals.has(sha(f)));
  check('복사본이 모두 원본과 같다', !bad.length && copies.length >= all, `${bad.length}/${copies.length}`);
  check('받다 만 파일이 남지 않는다', !copies.some(f => f.endsWith('.moving')));
  const one = copies.find(f => /IMG_\d+\.HEIC$/.test(f)), st = fs.statSync(one), src = fs.statSync(originals.get(sha(one)));
  check('찍은 날짜로 적힌다', Math.abs(st.mtimeMs - src.mtimeMs) < 2000 && Math.abs(st.birthtimeMs - src.mtimeMs) < 2000, `${st.mtime} ${st.birthtime} ${src.mtime}`);
  console.log(`      파일 ${copies.length}개, 예: ${path.relative(disk, one)}`);

  await p.click('#endActs button:has-text("아이폰에서 지우기")');
  await sleep(300); await shot('4-묻기');
  await p.click('#askYes');
  check('아이폰에서 지운다', await waitText('endTitle', '개를 아이폰에서 지웠습니다', 120000), await text('endTitle') + ' ' + await text('endText'));
  await shot('5-지움');
  check('모두 지웠다', await count('endTitle') === all, await text('endTitle') + ' ' + await text('endMore'));
  const left = walk(path.join(media, 'DCIM')).filter(f => !/\.AAE$/i.test(f));
  check('숨긴 사진만 아이폰에 남는다', left.length > 0 && left.length < 12, String(left.length));
  check('드라이브의 복사본은 그대로다', walk(disk).filter(f => !f.includes('.movebox')).length === copies.length);

  await server(p, { check, sleep, shot, screen, text, waitText, drive, disk, home, exe, app, copies: copies.length, left: () => gone });
  await extend(p, { check, sleep, shot, screen, text, home, exe, app, store, phoneExe, door: 'http://127.0.0.1:27999', left: () => gone });

  execFileSync('taskkill', ['/PID', String(app.pid)]); // 창 닫기 단추와 같은 신호
  for (let i = 0; i < 40 && gone === null; i++) await sleep(250);
  check('창을 닫으면 끝난다', gone === 0, String(gone));
  const said = fs.readFileSync(log, 'utf8');
  console.log('---- 기록 ----\n' + said);
  fs.copyFileSync(log, path.join(out, 'movebox_log.txt'));
  check('사진 앱의 작은 사진이 없으면 원본에서 만든다', +(/파일에서 만듦 (\d+)/.exec(said) || [])[1] > 0);
  phone.kill();
  fs.rmSync(path.join(drive, 'movebox-test'), { recursive: true, force: true });
  fs.rmSync(work, { recursive: true, force: true });
  console.log(failed ? `문제 ${failed}개` : '모두 정상');
  process.exit(failed ? 1 : 0);
})().catch(e => {
  console.error(e);
  screen('실패');
  try { console.log('---- 기록 ----\n' + fs.readFileSync(log, 'utf8')); } catch { console.log('기록이 없음'); }
  process.exit(1);
});
