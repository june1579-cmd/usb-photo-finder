// 진짜 Windows 의 진짜 프로그램에서 아이폰 앱의 사용 허가를 연장해 본다. windows.cjs 가 부른다.
// Apple 노릇은 가짜 도우미(cmd/fakesigner)가 하고, 앱을 넣는 일은 진짜 도우미(signer)가 진짜 방법으로 가짜 아이폰에 한다.
const fs = require('fs'), path = require('path');
const { execFileSync } = require('child_process');

module.exports = async (p, t) => {
  const { check, sleep, shot, screen, text, home, store, phoneExe, door } = t;
  const put = (n, s) => fs.writeFileSync(path.join(store, n), s);
  const app = async (q = '') => (await fetch(`${door}/app${q}`)).json();
  const days = async () => ((await app()).until - Date.now() / 1000) / 86400;
  const until = async (name, f, ms = 30000) => { const end = Date.now() + ms; let last; while (Date.now() < end) { last = await f().catch(e => String(e)); if (last === true) { check(name, true); return true; } await sleep(300); } check(name, false, String(last)); return false; };
  const renewed = async () => { const d = await days(); return d > 6.9 || `${d}일`; };
  const called = () => { try { const s = fs.readFileSync(path.join(store, 'calls'), 'utf8').trim().split(/\s+/).join(' '); fs.rmSync(path.join(store, 'calls')); return s; } catch { return ''; } };
  const again = async q => { await fetch(`${door}/unplug`); await sleep(2500); await app(q); await fetch(`${door}/plug`); }; // 뺐다가 다시 꽂으면 앱을 새로 살핀다

  if (await p.isHidden('#cloud')) await p.click('#cloudButton');
  await until('앱이 언제까지 열리는지 보인다', async () => (await text('clSignState')).includes('까지 열립니다') || text('clSignState'));
  check('켜기 전에는 아무것도 시키지 않는다', called() === '');
  await p.click('#clSignDo'); await p.fill('#clEmail', 'me@movebox.invalid'); await p.fill('#clPass', 'right'); await shot('20-로그인'); await p.keyboard.press('Enter');
  await until('확인 번호를 묻는다', async () => await p.isVisible('#clDigits') && !await p.isDisabled('#clDigits')); await shot('21-확인 번호'); await p.keyboard.type('123456');
  await until('로그인하면 바로 연장한다', renewed); await until('연장한 뒤', async () => await text('clSignDo') === '지금 연장' || text('clSignDo'));
  check('허가만 넣고 앱은 건드리지 않는다', called() === 'login renew' && (await app()).version === '2026.12.31.27'); await shot('22-자동 연장'); screen('화면-자동 연장');

  await again('?version=2026.12.31.27&left=60h');
  await until('사흘이 남지 않으면 알아서 연장한다', renewed, 60000); const one = called(); check('Apple 에는 한 번만 묻는다', one === 'renew', one);

  // 이 폴더의 앱이 더 새 판이면 케이블로 넣는다
  execFileSync(phoneExe, ['-ipa', path.join(home, 'MoveBox.ipa'), '-app', '2026.12.31.99']);
  await until('새 판을 알아서 넣는다', async () => (await app()).version === '2026.12.31.99' || (await app()).version, 60000); const two = called(); check('한 번만 넣는다', two === 'install', two);
  await until('넣은 뒤', async () => (await text('clSignNote')).includes('사흘 전부터') || text('clSignNote')); await shot('23-새 판');

  // 애플이 막은 계정: 거듭하지 않고 알린다
  await again('?version=2026.12.31.99&left=50h&permit=-402620380');
  await until('막힌 것을 알린다', async () => (await text('clSignState')).includes('막았습니다') || text('clSignState'), 60000); await sleep(1500); screen('화면-알림'); await shot('24-막힘');
  await sleep(25000); const three = called(); check('막힌 뒤에는 거듭 묻지 않는다', three === 'renew', three);
  await app('?version=2026.12.31.99&left=50h'); await p.click('#clSignDo'); await until('풀린 뒤 누르면 이어진다', renewed);

  // 창을 닫아도 남아서 연장한다. 끄면 로그인이 없어진다
  const now = () => t.left() === null;
  execFileSync('taskkill', ['/PID', String(t.app.pid)]); await sleep(2500); check('알아서 연장하기로 했으면 창을 닫아도 끝나지 않는다', now()); screen('화면-연장하며 숨음');
  await again('?version=2026.12.31.99&left=60h'); await until('창이 없어도 연장한다', renewed, 60000);
  require('child_process').spawn(t.exe, [], { stdio: 'ignore' }); await sleep(4000);
  await p.click('#clSignOff'); await p.click('#askYes'); await until('끄면 로그인이 없어진다', async () => await text('clSignDo') === '자동 연장 켜기' && !fs.existsSync(path.join(store, 'account')));
  const kept = [path.join(home, 'settings.json'), path.join(home, 'movebox_log.txt')].map(f => fs.readFileSync(f, 'utf8')).join('');
  check('암호와 계정이 PC 에 남지 않는다', !/"right"|me@movebox/.test(kept));
  await p.click('#cloudButton').catch(() => {});
};
