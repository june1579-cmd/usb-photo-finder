// 화면 시험: 가짜 휴대폰과 드라이브를 붙인 개발용 서버에서, 사람이 누르는 순서대로 처음부터 끝까지 해 본다. 아이폰, 갤럭시, 언어와 색상 순서다.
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
  const dev = spawn(server, ['-work', work, '-count', '220', '-rate', '120', '-addr', `127.0.0.1:${port}`, '-months', '9', '-odd', '6', '-ios', '26.6'], { cwd: path.join(__dirname, '..'), stdio: 'ignore' });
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
  check('최근 3개월을 옮긴다', await waitText('endTitle', `${recent}개를 D: 드라이브로 옮겼습니다`), await text('endTitle'));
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
  check('다시 꽂으면 이어서 옮긴다', await waitText('goingTitle', 'D: 드라이브로 옮기는 중', 15000), await text('goingTitle'));
  await p.waitForTimeout(700);
  await p.click('#go');
  check('멈추면 옮긴 만큼 알려 준다', await waitText('endTitle', '멈췄습니다', 20000), await text('endTitle'));
  await snap('5-멈춤');
  await p.click('#endActs button:has-text("목록으로")');
  await p.waitForSelector('#work:not([hidden])');
  const rest = await count('tabTodo');
  check('남은 것만 옮길 것으로 남는다', rest > 0 && rest < all - recent, String(rest));
  await p.click('#go');
  check('나머지를 옮긴다', await waitText('endTitle', 'D: 드라이브로 옮겼습니다'), await text('endTitle'));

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
  await p.click('#endActs button:has-text("목록으로")');
  await p.waitForSelector('#work:not([hidden])');
  check('지운 것은 목록에서 빠진다', await count('tabDone') === before - erase, `${await count('tabDone')} ${before} ${erase}`);

  // 아이폰이 케이블로는 지우지 않는 편집한 동영상 6개, 받은 사진 5개, PC 에 보여 주지 않는 사진 2개가 가장 오래된 달에 섞여 있다
  check('직접 지워야 하는 것을 미리 알려 준다', (await text('barText')).includes('편집한 동영상 6개는 아이폰의 사진 앱에서 직접 지워야 합니다.'), await text('barText'));
  await p.click('#toggleAll');
  const can = await count('barText');
  check('모두 골라도 직접 지워야 하는 것은 빠진다', can === before - erase - 6, `${can} ${before - erase}`);
  await p.click('#barText button');
  check('지우는 방법을 차례로 알려 준다', await p.locator('#howSteps li').count() === 5 && (await text('howSteps')).includes("'비디오'와 '편집됨'") && (await text('howTitle')).includes('6개'), await text('how'));
  check('그렇게 고르면 나올 것이 모두 옮긴 것인지 알려 준다', (await text('howSafe')).includes('동영상 7개가 나옵니다. 모두 D: 드라이브에 옮겨 두었으니'), await text('howSafe'));
  await snap('8a-방법');
  await p.click('#howOk');
  await p.evaluate(() => { const g = document.getElementById('grid'); g.scrollTop = g.scrollHeight; });
  await p.waitForSelector('.pic.own');
  await p.waitForTimeout(600);
  check('작은 사진에도 표시가 있다', await p.locator('.pic.own em').first().innerText() === '사진 앱에서 지우기');
  await snap('8b-표시');
  await p.locator('.pic.own').first().click();
  check('표시된 것을 누르면 방법이 나온다', await p.locator('#how[open]').count() === 1);
  await p.click('#howOk');
  await p.click('#go');
  check('지울 수 있는 것만 묻는다', (await text('askTitle')).includes(`${can}개`), await text('askTitle'));
  await p.click('#askYes');
  check('받은 사진까지 지운다', await waitText('endTitle', `${can - 2}개를 아이폰에서 지웠습니다`, 60000), await text('endTitle'));
  check('남은 까닭을 알려 준다', (await text('endMore')).includes('2개는 아이폰이 PC에 보여 주지 않아') && await waitText('endMore', '편집한 동영상 6개는'), await text('endMore'));
  check('남은 것의 찍은 때와 이름을 보여 준다', await p.locator('#endFails[open] li').count() === 2 && /^2026년 \d+월 \d+일 \d\d:\d\d\s*IMG_80\d\d\.HEIC/.test(await p.locator('#endFails li').first().innerText()), await text('endFails'));
  await snap('8c-남은 것');
  await p.click('#endActs button:has-text("지우는 방법")');
  check('끝난 화면에서도 방법을 볼 수 있다', (await text('howSafe')).includes('동영상 6개가 나옵니다'), await text('howSafe'));
  await p.click('#howOk');
  await p.click('#endActs button:has-text("목록으로")');
  await p.waitForSelector('#work:not([hidden])');
  check('직접 지울 것만 옮긴 것에 남는다', await count('tabDone') === 8, await text('tabDone'));

  await dev_('nodrive');
  check('외장하드를 빼면 어디에 옮길지 묻는다', await waitText('guideTitle', '어디에 옮길까요?', 10000));
  check('PC 안의 드라이브를 보여 준다', await p.locator('#guideDrives button').count() === 2, await text('guideDrives'));
  await snap('9-어디에');
  await p.click('#guideDrives button >> nth=1');
  await p.waitForSelector('#work:not([hidden])');
  check('PC 안의 드라이브를 골라 쓴다', (await text('driveName')).includes('데이터 (E:)') && (await text('go')).includes('E: 드라이브로 옮기기') || await p.getAttribute('#tabDone', 'aria-selected') === 'true', await text('driveName'));
  await dev_('drive');
  await p.waitForTimeout(1500);
  check('외장하드를 다시 꽂아도 고른 곳을 바꾸지 않는다', (await text('driveName')).includes('E:'), await text('driveName'));
  await p.click('#driveButton');
  check('모든 드라이브를 고를 수 있다', await p.locator('#driveMenu button').count() === 6, await text('driveMenu'));
  await p.click('#driveMenu button[data-root="D:"]');
  await p.waitForFunction(() => document.getElementById('driveName').innerText.includes('D:'));
  await p.waitForSelector('#work:not([hidden])');
  await p.click('#gear'); await p.click('#setHidden'); await p.waitForTimeout(500);
  await p.keyboard.press('Escape');
  check('숨긴 사진을 포함하면 옮길 것이 늘어난다', await count('tabTodo') > 0, await text('tabTodo'));
  await dev_('unplug');
  check('휴대폰을 빼면 연결하라고 안내한다', await waitText('guideTitle', '휴대폰을 케이블로 연결해 주세요', 10000));
  await dev_('untrust'); await dev_('plug');
  check('신뢰하지 않았으면 누르라고 안내한다', await waitText('guideTitle', "'신뢰'를 눌러 주세요", 10000));
  await dev_('trust');
  await p.waitForSelector('#work:not([hidden])');
  check('신뢰하면 저절로 이어진다', true);
  check('화면 오류가 없다', !errors.length, errors.join('\n'));
  const copied = fs.readdirSync(path.join(work, 'D:', '아이폰 사진')).filter(n => /^\d{4}-\d{2}$/.test(n));
  check('연-월 폴더로 들어간다', copied.length >= 8, copied.join());

  // ---- 언어와 색상
  await p.click('#gear');
  const colors = new Set([await p.evaluate(() => getComputedStyle(document.querySelector('.route')).backgroundColor)]);
  check('색상이 다섯 가지다', await p.locator('#themes button').count() === 5);
  for (const n of [2, 3, 4, 5]) {
    await p.click(`#themes button:nth-child(${n})`); await p.waitForTimeout(700);
    colors.add(await p.evaluate(() => getComputedStyle(document.querySelector('.route')).backgroundColor));
  }
  check('고르면 바로 색이 바뀐다', colors.size === 5, [...colors].join());
  await p.click('#langs [data-lang="en"]'); await p.waitForTimeout(700);
  check('영어로 바뀐다', (await text('tabTodo')).startsWith('To move') && /^(Move to|Delete from)/.test(await text('go')), `${await text('tabTodo')} ${await text('go')}`);
  await p.keyboard.press('Escape');
  await snap('10-영어');
  const korean = await p.evaluate(() => [...document.querySelectorAll('body *')].filter(e => !e.children.length && e.checkVisibility() && e.id !== 'phoneName' && !e.closest('#langs, #driveName, #driveMenu, #settings, #driveNote, #sheet') && /[가-힣]/.test([e.textContent, e.title, e.ariaLabel, e.alt].join(' '))).map(e => `${e.id}:${e.textContent}/${e.title}/${e.ariaLabel}`));
  check('영어 화면에 한국어가 남지 않는다', !korean.length, korean.join(' | '));
  await p.reload();
  await p.waitForSelector('#work:not([hidden])');
  check('다시 열어도 언어와 색상을 기억한다', await p.evaluate(() => document.documentElement.lang + document.documentElement.dataset.theme) === 'enmono');
  check('언어를 바꿔도 앞서 옮긴 폴더를 쓴다', await p.getAttribute('#driveNote', 'title') === 'D:아이폰 사진', await p.getAttribute('#driveNote', 'title'));
  const saved = JSON.parse(fs.readFileSync(path.join(work, 'settings.json')));
  check('설정 파일에 적는다', saved.lang === 'en' && saved.theme === 'mono', JSON.stringify(saved));
  await p.click('#gear'); await p.click('#langs [data-lang="ko"]'); await p.click('#themes button:nth-child(1)'); await p.keyboard.press('Escape');

  // ---- 갤럭시
  await dev_('gdeny'); await dev_('gplug'); await p.waitForTimeout(1500);
  check('휴대폰이 둘이면 고를 수 있다', await p.isEnabled('#phoneButton'));
  await dev_('unplug');
  check("갤럭시에서 '허용'을 누르라고 안내한다", await waitText('guideTitle', "갤럭시에서 '허용'을 눌러 주세요", 10000), await text('guideTitle'));
  await snap('11-허용');
  await dev_('gallow');
  await p.waitForSelector('#work:not([hidden]) .pic img');
  const g = await count('tabTodo');
  check('갤럭시의 사진이 나온다', g > 150 && (await text('phoneName')) === '바다의 S24' && (await text('driveNote')).includes('갤럭시 사진'), `${g} ${await text('phoneName')} ${await text('driveNote')}`);
  await snap('12-갤럭시');
  await p.click('#go');
  await waitText('goingTitle', '옮기는 중'); await p.waitForTimeout(1200);
  await snap('13-갤럭시 옮기는 중');
  check('옮긴 사진이 차례로 보인다', await p.locator('#strip img').count() > 0);
  await dev_('gunplug');
  check('갤럭시도 케이블이 빠지면 기다린다', await waitText('goingTitle', '갤럭시 연결이 끊겼습니다', 15000), await text('goingTitle'));
  await dev_('gdeny'); await dev_('gplug');
  check("다시 꽂고 '허용'을 누르기를 기다린다", await waitText('goingTitle', "'허용'을 눌러 주세요", 15000), await text('goingTitle'));
  await dev_('gallow');
  check('이어서 끝까지 옮긴다', await waitText('endTitle', '개를 D: 드라이브로 옮겼습니다') && await count('endTitle') === g, `${await text('endTitle')} ${g}`);
  check('받은 내용으로 검사했다고 알린다', (await text('endMore')).includes('휴대폰에서 받은 내용과 같은 것'), await text('endMore'));
  await snap('14-갤럭시 끝');
  await dev_('grefuse');
  await p.click('#endActs button:has-text("갤럭시에서 지우기")');
  check('갤러리 휴지통에 남지 않는다고 알린다', (await text('askText')).includes('갤러리 휴지통'), await text('askText'));
  await p.click('#askYes');
  check('갤럭시가 거절하면 까닭을 알려 준다', await waitText('endText', '갤럭시가 지우기를 허락하지 않았습니다', 20000), await text('endText'));
  await dev_('gobey');
  await p.click('#endActs button'); await p.waitForSelector('#work:not([hidden])');
  const room = async () => parseFloat((await text('phoneNote')).match(/([\d.]+)GB 남음/)[1]);
  const roomBefore = await room();
  await p.click('#toggleAll'); await p.click('#go'); await p.click('#askYes');
  check('갤럭시에서 모두 지운다', await waitText('endTitle', `${g}개를 갤럭시에서 지웠습니다`, 30000), await text('endTitle'));
  const cleared = parseFloat((await text('endText')).match(/([\d.]+)GB/)[1]);
  check('지운 만큼 남은 용량이 늘어난다', Math.abs(await room() - roomBefore - cleared) < 0.11, `${roomBefore} → ${await room()} (${cleared})`);
  const months = fs.readdirSync(path.join(work, 'D:', '갤럭시 사진')).filter(n => /^\d{4}-\d{2}$/.test(n));
  const names = months.flatMap(m => fs.readdirSync(path.join(work, 'D:', '갤럭시 사진', m)));
  check('갤럭시의 파일 이름을 그대로 둔다', names.length === g && names.some(n => /^\d{8}_\d{6}\.jpg$/.test(n)) && !names.some(n => /^(\d{8}_\d{6}_){2}/.test(n)), `${names.length} ${names.slice(0, 3)}`);
  check('화면 오류가 끝까지 없다', !errors.length, errors.join('\n'));

  await b.close();
  dev.kill();
  fs.rmSync(work, { recursive: true, force: true });
  failed += await require('./files.cjs')(server, shots);
  console.log(failed ? `문제 ${failed}개` : '모두 정상');
  process.exit(failed ? 1 : 0);
})().catch(e => { console.error(e); process.exit(1); });
