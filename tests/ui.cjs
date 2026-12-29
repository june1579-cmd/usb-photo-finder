// 화면 시험: 가짜 아이폰과 외장하드를 붙인 개발용 서버에서, 사람이 누르는 순서대로 처음부터 끝까지 해 본다.
//   node tests/ui.cjs <devserver 실행 파일> [그림을 저장할 폴더]
const { spawn } = require('child_process');
const fs = require('fs'), os = require('os'), path = require('path');
let chromium;
try { ({ chromium } = require('playwright')); } catch { ({ chromium } = require('/opt/npm-tools/node_modules/playwright')); }

const [server, shots] = process.argv.slice(2);
const port = 8123, base = `http://127.0.0.1:${port}`;
const work = fs.mkdtempSync(path.join(os.tmpdir(), 'movebox-ui-'));
let failed = 0;
const check = (name, ok, more = '') => { console.log(`${ok ? '정상' : '문제'}  ${name}${ok ? '' : '  ' + more}`); if (!ok) failed++; };

(async () => {
  const dev = spawn(server, ['-work', work, '-count', '220', '-rate', '120', '-addr', `127.0.0.1:${port}`, '-months', '9'], { cwd: path.join(__dirname, '..'), stdio: 'ignore' });
  process.on('exit', () => dev.kill());
  const exe = ['/usr/bin/google-chrome', 'C:/Program Files/Google/Chrome/Application/chrome.exe'].find(p => fs.existsSync(p));
  const b = await chromium.launch({ executablePath: exe, args: ['--no-sandbox', '--no-proxy-server'] });
  const p = await b.newPage({ viewport: { width: 1180, height: 760 } });
  const errors = [];
  p.on('pageerror', e => errors.push(String(e)));
  for (let i = 0; i < 60; i++) { try { await p.goto(base); break; } catch { await p.waitForTimeout(500); } }
  const dev_ = what => p.request.get(`${base}/dev/${what}`);
  const text = id => p.locator('#' + id).innerText();
  const waitText = async (id, want, ms = 60000) => { try { await p.waitForFunction(([id, want]) => document.getElementById(id).innerText.includes(want), [id, want], { timeout: ms }); return true; } catch { return false; } };
  const count = async id => parseInt((await text(id)).replace(/[^\d]*([\d,]+)개[\s\S]*/, '$1').replace(/,/g, ''));
  const snap = async n => { if (shots) { fs.mkdirSync(shots, { recursive: true }); await p.screenshot({ path: path.join(shots, n + '.png') }); } };

  await p.waitForSelector('#work:not([hidden]) .pic img');
  const all = await count('tabTodo');
  check('아이폰의 사진이 모두 옮길 것으로 나온다', all > 180 && await count('tabDone').catch(() => 0) === 0, String(all));
  await snap('1-고르기');

  // 사진 앱의 작은 사진이 없는 HEIC 는 원본에서 만들어 보여 준다
  const list = await (await p.request.get(base + '/api/items')).json();
  const dcim = path.join(work, 'media', 'DCIM'), small = path.join(work, 'media', 'PhotoData', 'Thumbnails', 'V2', 'DCIM');
  let made = 0, blank = 0, wrong = [];
  for (let i = 0; i < list.items.length; i++) {
    const name = list.items[i][0], dir = fs.readdirSync(dcim).find(d => fs.existsSync(path.join(dcim, d, name)));
    if (!dir || fs.existsSync(path.join(small, dir, name))) continue;
    const real = fs.readFileSync(path.join(dcim, dir, name)).subarray(4, 12).toString() === 'ftypheic';
    const r = await p.request.get(`${base}/thumb/${list.v}/${i}`), b = await r.body();
    if (real ? r.status() === 200 && b[0] === 0xFF && b[1] === 0xD8 && b.length > 1000 : r.status() === 404) real ? made++ : blank++;
    else wrong.push(`${name} ${r.status()}`);
  }
  check('작은 사진이 없으면 원본에서 만든다', made > 2 && !wrong.length, `만듦 ${made}, 없음 ${blank}, 틀림 ${wrong}`);

  await p.click('#kinds [data-kind=video]');
  const videos = await count('barText');
  await p.click('#kinds [data-kind=photo]');
  const photos = await count('barText');
  check('사진과 동영상을 나눠 고른다', videos > 5 && photos + videos === all, `${photos}+${videos}`);
  await p.click('#kinds [data-kind=all]');
  await p.click('#quick [data-span="3"]');
  const recent = await count('barText');
  check('최근 3개월만 고른다', recent > 0 && recent < all, String(recent));
  const box = await p.locator('#bars').boundingBox();
  await p.mouse.move(box.x + 5, box.y + 40); await p.mouse.down(); await p.mouse.move(box.x + box.width * .3, box.y + 40, { steps: 5 }); await p.mouse.up();
  const range = await count('barText');
  check('막대를 끌어 기간을 고른다', range > 0 && range < all && await p.inputValue('#from') === '0' && +await p.inputValue('#to') < 8, String(range));
  await p.click('#quick [data-span="0"]');
  await p.locator('.pic').nth(0).click(); await p.locator('.pic').nth(3).click();
  check('작은 사진을 눌러 뺀다', await count('barText') === all - 2);
  await p.locator('.month button').first().click();
  await p.locator('.month button').first().click();
  await p.click('#toggleAll');
  check('모두 해제하면 옮기기를 누를 수 없다', await p.isDisabled('#go'));
  await p.click('#toggleAll');
  check('다시 모두 고른다', await count('barText') === all);

  await p.click('#quick [data-span="3"]');
  await p.click('#go');
  check('최근 3개월을 옮긴다', await waitText('endTitle', `${recent}개를 외장하드로 옮겼습니다`), await text('endTitle'));
  check('아이폰이 계산한 값으로 검사했다고 알린다', (await text('endMore')).includes('아이폰이 계산한 원본의 값'));
  await snap('2-끝');
  await p.click('#endActs button:has-text("닫기")');
  await p.waitForSelector('#work:not([hidden])');
  check('옮긴 것이 옮김 칸으로 넘어간다', await count('tabTodo') === all - recent && await count('tabDone') === recent);

  await p.click('#quick [data-span="0"]');
  await p.click('#go');
  await waitText('goingTitle', '옮기는 중');
  await p.waitForTimeout(1500);
  await snap('3-옮기는 중');
  await dev_('unplug');
  check('케이블이 빠지면 기다린다', await waitText('goingTitle', '아이폰 연결이 끊겼습니다', 15000), await text('goingTitle'));
  await snap('4-끊김');
  await dev_('plug');
  check('다시 꽂으면 이어서 옮긴다', await waitText('goingTitle', '외장하드로 옮기는 중', 15000), await text('goingTitle'));
  await p.waitForTimeout(700);
  await p.click('#go');
  check('멈추면 옮긴 만큼 알려 준다', await waitText('endTitle', '멈췄습니다', 20000), await text('endTitle'));
  await snap('5-멈춤');
  await p.click('#endActs button:has-text("목록으로")');
  await p.waitForSelector('#work:not([hidden])');
  const rest = await count('tabTodo');
  check('남은 것만 옮길 것으로 남는다', rest > 0 && rest < all - recent, String(rest));
  await p.click('#go');
  check('나머지를 옮긴다', await waitText('endTitle', '외장하드로 옮겼습니다'), await text('endTitle'));

  await p.click('#endActs button:has-text("아이폰에서 지우기")');
  check('지우기 전에 되돌릴 수 없다고 묻는다', (await text('askText')).includes('되살릴 수 없습니다'));
  await snap('6-묻기');
  await p.click('#askNo');
  await p.click('#endActs button:has-text("닫기")');
  await p.waitForSelector('#work:not([hidden])');
  check('다 옮기면 옮긴 것을 보여 주고, 지울 것은 고르지 않은 채 시작한다', await p.getAttribute('#tabDone', 'aria-selected') === 'true' && await p.isDisabled('#go'));
  await dev_('refuse');
  await p.locator('.month button').first().click();
  const erase = await count('barText');
  await p.click('#go'); await p.click('#askYes');
  check('아이폰이 거절하면 까닭을 알려 준다', await waitText('endText', 'iCloud', 20000), await text('endText'));
  await snap('7-거절');
  await dev_('allow');
  await p.click('#endActs button');
  await p.waitForSelector('#work:not([hidden])');
  const before = await count('tabDone');
  check('거절된 뒤에도 고른 것이 그대로 있다', await count('barText') === erase);
  await p.click('#go'); await p.click('#askYes');
  check('고른 달을 아이폰에서 지운다', await waitText('endTitle', `${erase}개를 아이폰에서 지웠습니다`, 30000), await text('endTitle'));
  await snap('8-지움');
  await p.click('#endActs button');
  await p.waitForSelector('#work:not([hidden])');
  check('지운 것은 목록에서 빠진다', await count('tabDone') === before - erase, `${await count('tabDone')} ${before} ${erase}`);

  await dev_('nodrive');
  check('외장하드를 빼면 꽂으라고 안내한다', await waitText('guideTitle', '외장하드를 PC에 꽂아 주세요', 10000));
  await dev_('drive');
  await p.waitForSelector('#work:not([hidden])');
  await p.click('#gear'); await p.click('#setHidden'); await p.waitForTimeout(500);
  await p.keyboard.press('Escape');
  check('숨긴 사진을 포함하면 옮길 것이 늘어난다', await count('tabTodo') > 0, await text('tabTodo'));
  await dev_('unplug');
  check('아이폰을 빼면 연결하라고 안내한다', await waitText('guideTitle', '아이폰을 케이블로 연결해 주세요', 10000));
  await dev_('untrust'); await dev_('plug');
  check('신뢰하지 않았으면 누르라고 안내한다', await waitText('guideTitle', "'신뢰'를 눌러 주세요", 10000));
  await dev_('trust');
  await p.waitForSelector('#work:not([hidden])');
  check('신뢰하면 저절로 이어진다', true);
  check('화면 오류가 없다', !errors.length, errors.join('\n'));
  const copied = fs.readdirSync(path.join(work, '외장하드', '아이폰 사진')).filter(n => /^\d{4}-\d{2}$/.test(n));
  check('연-월 폴더로 들어간다', copied.length >= 8, copied.join());
  await b.close();
  dev.kill();
  fs.rmSync(work, { recursive: true, force: true });
  console.log(failed ? `문제 ${failed}개` : '모두 정상');
  process.exit(failed ? 1 : 0);
})().catch(e => { console.error(e); process.exit(1); });
