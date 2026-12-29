'use strict';
// 화면. 프로그램의 상태(/api/state)를 되풀이해 읽어 그리고, 고른 것을 돌려보낸다.

const $ = id => document.getElementById(id);
const num = n => n.toLocaleString('ko-KR');

function size(n) {
  const unit = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 999.5 && i < 4) { n /= 1000; i++; }
  return (i < 2 || n >= 100 ? Math.round(n) : n.toFixed(1)) + unit[i];
}

function span(sec) {
  const m = Math.round(sec / 60);
  if (sec < 50) return '1분 안에';
  if (m < 60) return `약 ${Math.max(1, m)}분`;
  return `약 ${Math.floor(m / 60)}시간${m % 60 ? ` ${m % 60}분` : ''}`;
}

function put(node, text) { if (node.textContent !== text) node.textContent = text; }
function show(node, on) { if (node.hidden === on) node.hidden = !on; }

// 받침에 맞는 토씨
function josa(word, withFinal, without) {
  const c = word.charCodeAt(word.length - 1);
  if (c >= 0xAC00 && c <= 0xD7A3) return word + ((c - 0xAC00) % 28 ? withFinal : without);
  return word + (/[013678LMNRlmnr]$/.test(word) ? withFinal : without); // MB, GB 는 '바이트'라 받침이 없다
}

const VIDEO = 1, LIVE = 2, EDITED = 4, HIDDEN = 8;

let S = null;                 // 프로그램의 상태
let I = [];                   // 사진들: [이름, 표시, 찍은 시각(초), 크기, 길이]
let M = '';                   // 옮긴 것인지: '0'과 '1'의 줄
let itemsV = -1, movedV = -1;
let month = [];               // 사진마다 몇 번째 달인지
let months = [];              // [{key, y, m}]
let tab = 'todo', kind = 'all', from = 0, to = 0;
let flip = new Set();         // 처음과 달리 고른 것. 옮길 것은 모두 골라 두고, 지울 것은 하나도 고르지 않은 채 시작한다
let lastMove = [];            // 방금 옮기라고 한 것
let seen = [];                // 지금 화면에 보이는 사진 번호(최근 것부터)
let sent = '';                // 마지막 오류 안내

async function post(where, body = {}) {
  const r = await fetch('/api/' + where, { method: 'POST', body: JSON.stringify(body) });
  if (!r.ok) throw new Error(await r.text());
  await tick();
}

// ---------------------------------------------------------------- 상태 읽기

let ticking = null;
function tick() {
  if (!ticking) ticking = read().finally(() => { ticking = null; });
  return ticking;
}

async function read() {
  const next = await (await fetch('/api/state')).json();
  const v = next.library ? next.library.v : -1;
  if (v !== itemsV) {
    const data = v < 0 ? { items: [] } : await (await fetch('/api/items')).json();
    if (v >= 0 && data.v !== v) return;
    I = data.items; itemsV = v; movedV = -1; M = '';
    flip = new Set(); lastMove = [];
    sortMonths();
  }
  const slow = next.phase === 'moving' && Date.now() - read.at < 900;
  if (next.library && next.movedV !== movedV && !slow) {
    read.at = Date.now();
    const data = await (await fetch('/api/moved')).json();
    if (data.marks.length === I.length || !data.marks) { M = data.marks; movedV = data.v; S = next; tally(); layout(); }
  }
  S = next;
  draw();
}
read.at = 0;

function sortMonths() {
  const keys = new Map();
  month = I.map(r => { const d = new Date(r[2] * 1000); return d.getUTCFullYear() * 12 + d.getUTCMonth(); });
  for (const k of month) keys.set(k, 1);
  let all = [...keys.keys()].sort((a, b) => a - b);
  if (all.length && all[all.length - 1] - all[0] < 160) { // 비어 있는 달도 자리를 둔다
    const lo = all[0], hi = all[all.length - 1];
    all = Array.from({ length: hi - lo + 1 }, (_, i) => lo + i);
  }
  const at = new Map(all.map((k, i) => [k, i]));
  month = month.map(k => at.get(k));
  months = all.map(k => ({ key: k, y: Math.floor(k / 12), m: k % 12 + 1 }));
  from = 0; to = Math.max(0, months.length - 1);
  for (const id of ['from', 'to']) $(id).replaceChildren(...months.map((x, i) => new Option(`${x.y}년 ${x.m}월`, i)));
}

// ---------------------------------------------------------------- 세기

const moved = i => M[i] === '1';
const allowed = i => S.settings.hidden || !(I[i][1] & HIDDEN);
const kindOk = i => kind === 'all' || !!(I[i][1] & VIDEO) === (kind === 'video');

let total = { todo: [0, 0], done: [0, 0] };
let bars = [];
function tally() {
  total = { todo: [0, 0], done: [0, 0] };
  bars = months.map(() => ({ a: 0, b: 0, n: 0 }));
  if (!S) return;
  for (let i = 0; i < I.length; i++) {
    if (!allowed(i)) continue;
    const t = total[moved(i) ? 'done' : 'todo'];
    t[0]++; t[1] += I[i][3];
    if (!kindOk(i)) continue;
    const b = bars[month[i]];
    b[moved(i) ? 'b' : 'a'] += I[i][3];
    if (moved(i) === (tab === 'done')) b.n++;
  }
}

const isOn = i => flip.has(i) !== (tab === 'todo');
function turnOn(i, on) { on === (tab === 'todo') ? flip.delete(i) : flip.add(i); }

function chosen() {
  const ids = [];
  let bytes = 0, big = 0;
  for (const i of seen) if (isOn(i)) { ids.push(i); bytes += I[i][3]; if (I[i][3] >= 4 * 2 ** 30 - 1) big++; }
  return { ids, bytes, big };
}

// ---------------------------------------------------------------- 사진 줄 세우기. 보이는 줄만 그려 수만 장이어도 가볍다

const GAP = 5, HEAD = 58;
let rows = [], cols = 1, tile = 120, live = new Map();

function layout() {
  if (!S || !I.length) { rows = []; seen = []; return; }
  const box = $('grid'), width = box.clientWidth - 46;
  if (width < 50) return;
  cols = Math.max(3, Math.round((width + GAP) / (124 + GAP)));
  tile = (width - GAP * (cols - 1)) / cols;
  seen = [];
  rows = [];
  let y = 0;
  const groups = months.map(() => []);
  for (let i = I.length - 1; i >= 0; i--) {
    if (month[i] >= from && month[i] <= to && kindOk(i) && allowed(i) && moved(i) === (tab === 'done')) groups[month[i]].push(i);
  }
  for (let g = groups.length - 1; g >= 0; g--) {
    const ids = groups[g];
    if (!ids.length) continue;
    rows.push({ y, h: HEAD, head: g, ids });
    y += HEAD;
    for (let k = 0; k < ids.length; k += cols) { rows.push({ y, h: tile, ids: ids.slice(k, k + cols) }); y += tile + GAP; }
    for (const i of ids) seen.push(i);
  }
  $('sheet').style.height = y + 16 + 'px';
  for (const n of live.values()) n.remove();
  live.clear();
  paint();
}

function paint() {
  const box = $('grid'), top = box.scrollTop - 500, end = box.scrollTop + box.clientHeight + 700;
  let lo = 0, hi = rows.length;
  while (lo < hi) { const mid = (lo + hi) >> 1; if (rows[mid].y + rows[mid].h < top) lo = mid + 1; else hi = mid; }
  const keep = new Set();
  for (let r = lo; r < rows.length && rows[r].y < end; r++) {
    keep.add(r);
    if (!live.has(r)) { const n = rows[r].head === undefined ? pics(rows[r]) : heading(rows[r]); live.set(r, n); $('sheet').append(n); }
  }
  for (const [r, n] of live) if (!keep.has(r)) { for (const img of n.querySelectorAll('img')) img.src = ''; n.remove(); live.delete(r); }
}

function heading(row) {
  const n = document.createElement('div');
  n.className = 'row month';
  n.style.cssText = `top:${row.y}px;height:${row.h}px`;
  const x = months[row.head], h = document.createElement('h2'), s = document.createElement('span'), b = document.createElement('button');
  h.textContent = `${x.y}년 ${x.m}월`;
  s.textContent = `${num(row.ids.length)}개, ${size(row.ids.reduce((t, i) => t + I[i][3], 0))}`;
  const all = () => row.ids.every(isOn);
  b.textContent = all() ? '이 달 모두 해제' : '이 달 모두 선택';
  b.onclick = () => { const on = !all(); for (const i of row.ids) turnOn(i, on); repaint(); };
  n.append(h, s, b);
  return n;
}

const pad = n => String(n).padStart(2, '0');
function when(sec) {
  const d = new Date(sec * 1000);
  return `${d.getUTCFullYear()}년 ${d.getUTCMonth() + 1}월 ${d.getUTCDate()}일 ${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}`;
}

let anchor = -1;
function pics(row) {
  const n = document.createElement('div');
  n.className = 'row pics';
  n.style.cssText = `top:${row.y}px;height:${row.h}px;grid-template-columns:repeat(${cols},${tile}px)`;
  for (const i of row.ids) {
    const [name, flags, at, bytes, len] = I[i];
    const b = document.createElement('button');
    b.className = 'pic';
    b.setAttribute('role', 'checkbox');
    b.setAttribute('aria-checked', isOn(i));
    b.title = `${name}\n${when(at)}\n${size(bytes)}`;
    b.setAttribute('aria-label', `${name}, ${when(at)}, ${size(bytes)}`);
    const img = document.createElement('img');
    img.alt = ''; img.decoding = 'async'; img.draggable = false;
    img.onerror = () => { if (!img.src.includes('/thumb/')) return; const t = document.createElement('span'); t.className = 'no'; t.textContent = name.split('.').pop().toUpperCase(); img.replaceWith(t); };
    img.src = `/thumb/${itemsV}/${i}`;
    b.append(img);
    const mark = flags & VIDEO ? `${Math.floor(len / 60)}:${pad(len % 60)}` : flags & LIVE ? '라이브' : flags & EDITED ? '편집함' : '';
    if (mark) { const s = document.createElement('small'); s.textContent = mark; b.append(s); }
    b.onclick = e => {
      const on = !isOn(i);
      if (e.shiftKey && anchor >= 0) {
        const p = seen.indexOf(anchor), q = seen.indexOf(i);
        if (p >= 0) for (const k of seen.slice(Math.min(p, q), Math.max(p, q) + 1)) turnOn(k, on);
        repaint();
      } else {
        turnOn(i, on);
        b.setAttribute('aria-checked', on);
        const head = [...live].find(([r]) => rows[r].head === month[i]);
        if (head) { const h = heading(rows[head[0]]); head[1].replaceWith(h); live.set(head[0], h); }
        foot();
      }
      anchor = i;
    };
    n.append(b);
  }
  return n;
}

function repaint() { for (const n of live.values()) n.remove(); live.clear(); paint(); foot(); }

// ---------------------------------------------------------------- 달마다 막대

function chart(box, years, dim) {
  const top = Math.max(1, ...bars.map(b => b.a + b.b));
  if (box.childElementCount !== bars.length) {
    box.replaceChildren(...bars.map(() => { const d = document.createElement('div'); d.innerHTML = '<i class="a"></i><i class="b"></i>'; return d; }));
  }
  bars.forEach((b, i) => {
    const d = box.children[i], [a, c] = d.children;
    const h = n => n ? Math.max(1.5, n / top * 100) + '%' : '0';
    a.style.height = h(b.a); c.style.height = h(b.b);
    d.className = dim && (i < from || i > to) ? 'out' : '';
  });
  box.className = 'bars' + (dim ? tab === 'done' ? ' seedone' : ' seetodo' : '');
  const step = box.childElementCount > 1 ? box.children[1].offsetLeft - box.children[0].offsetLeft : 0;
  let lastX = -99;
  years.replaceChildren(...months.flatMap((x, i) => {
    if (i && months[i - 1].y === x.y) return [];
    const left = i * step;
    if (left - lastX < 46) return [];
    lastX = left;
    const s = document.createElement('span'); s.textContent = `${x.y}년`; s.style.left = left + 'px'; return [s];
  }));
}

function tip(i) {
  const x = months[i];
  put($('tip'), x ? `${x.y}년 ${x.m}월  ${num(bars[i].n)}개, ${size(tab === 'done' ? bars[i].b : bars[i].a)}` : from || to < months.length - 1 ? '' : months.length > 1 ? '막대를 끌어 기간을 고를 수 있습니다' : '');
}

let drag = -1;
function barAt(e) {
  const box = $('bars'), n = box.childElementCount;
  if (!n) return -1;
  const x = e.clientX - box.getBoundingClientRect().left;
  for (let i = 0; i < n; i++) if (x < box.children[i].offsetLeft - box.children[0].offsetLeft + box.children[i].offsetWidth + 1) return i;
  return n - 1;
}
$('chart').addEventListener('pointerdown', e => {
  drag = barAt(e);
  if (drag < 0) return;
  $('chart').setPointerCapture(e.pointerId);
  const same = from === drag && to === drag;
  period(same ? 0 : drag, same ? months.length - 1 : drag); // 고른 달을 다시 누르면 전체로 돌아간다
});
$('chart').addEventListener('pointermove', e => {
  const i = barAt(e);
  if (i < 0) return;
  if (drag >= 0 && e.buttons) { if (i !== drag || from !== to) period(Math.min(i, drag), Math.max(i, drag)); }
  tip(i);
});
$('chart').addEventListener('pointerup', () => { drag = -1; });
$('chart').addEventListener('pointerleave', () => tip(-1));

function period(a, b) {
  if (a === from && b === to) return;
  from = a; to = b;
  $('grid').scrollTop = 0;
  layout(); draw();
}

// ---------------------------------------------------------------- 그리기

const views = ['guide', 'work', 'going', 'ending'];
function view(name) { for (const v of views) show($(v), v === name); }

function draw() {
  if (!S) return;
  route();
  const busy = S.phase === 'moving' || S.phase === 'erasing';
  if (busy) { view('going'); going(); }
  else if (S.result) { view('ending'); ending(); }
  else if (S.phase !== 'ready' || !S.drive || !S.counted || !S.library) { view('guide'); guide(); }
  else {
    const was = $('work').hidden;
    view('work');
    if (was) { if (tab === 'todo' && !total.todo[0] && total.done[0]) { tab = 'done'; flip = new Set(); } tally(); layout(); }
    work();
  }
  show($('bar'), !busy && !$('work').hidden || busy);
  foot();
}

function bar(box, parts, whole, label) {
  parts.forEach(([name, n], i) => {
    let e = box.children[i];
    if (!e) { e = document.createElement('i'); box.append(e); }
    e.className = name;
    e.style.width = Math.max(0, n / whole * 100) + '%';
  });
  while (box.children.length > parts.length) box.lastChild.remove();
  box.setAttribute('aria-label', label);
}

function route() {
  const p = S.phone, d = S.drive, busy = S.phase === 'moving' || S.phase === 'erasing';
  put($('phoneName'), p ? p.name : '아이폰');
  put($('phoneNote'), p ? `${p.model}, ${size(p.free)} 남음` : '연결을 기다립니다');
  if (p) {
    const todo = total.todo[1], done = total.done[1], used = p.total - p.free;
    bar($('phoneTank'), [['other', Math.max(0, used - todo - done)], ['done', done], ['todo', todo]], p.total, `${size(p.total)} 중 ${size(used)} 사용, 그중 옮길 것 ${size(todo)}`);
  } else bar($('phoneTank'), [], 1, '');
  put($('driveName'), d ? `${d.label || '외장하드'} (${d.root.replace(/\\$/, '')})` : '외장하드');
  const plan = S.phase === 'moving' ? Math.max(0, S.move.total - S.move.bytes) : S.phase === 'ready' && !S.result && tab === 'todo' && !$('work').hidden ? chosen().bytes : 0;
  put($('driveNote'), d ? `${size(d.free)} 남음, '${S.settings.folder}' 폴더` : '연결을 기다립니다');
  if (d) {
    const got = S.phase === 'moving' ? S.move.bytes : 0;
    bar($('driveTank'), [['other', d.total - d.free], ['done', got], ['plan', Math.min(plan, d.free - got)]], d.total, `${size(d.total)} 중 ${size(d.total - d.free)} 사용`);
  } else bar($('driveTank'), [], 1, '');
  $('driveButton').disabled = busy;
  $('gear').disabled = busy;
  const flow = S.phase === 'moving' && !S.move.wait && !S.move.checking && !S.move.stopping;
  document.body.dataset.link = p && d ? 'on' : 'off';
  document.body.dataset.flow = flow ? 'on' : 'off';
  put($('speed'), flow && S.move.speed > 1e5 ? `초당 ${size(S.move.speed)}` : '');
}

const reading = { folders: '폴더를 여는 중입니다.', files: '사진과 동영상을 세는 중입니다.', list: '찍은 날짜를 확인하는 중입니다.', edits: '편집한 사진을 찾는 중입니다.' };

function guide() {
  let title, text, fine = '', button = '', action = null, progress = -1, step;
  if (S.phase === 'apple') {
    step = 'apple';
    if (S.starting) { title = "'Apple 기기' 앱을 여는 중입니다"; text = '이 앱이 열려 있어야 아이폰과 케이블로 통할 수 있습니다. 열린 창은 그대로 두세요.'; }
    else {
      title = "이 PC에 'Apple 기기' 앱이 필요합니다";
      text = 'Apple이 만든 무료 앱입니다. 처음 한 번만 설치하고 열어 주세요. 열리면 여기서 저절로 이어집니다.';
      button = 'Microsoft Store에서 받기'; action = () => post('install');
      fine = '이미 설치했다면 시작 메뉴에서 한 번 열어 주세요. 아이튠즈가 있으면 그것도 됩니다.';
    }
  } else if (S.phase === 'trust') {
    step = 'phone';
    title = "아이폰에서 '신뢰'를 눌러 주세요";
    text = "'이 컴퓨터를 신뢰하겠습니까?'가 나오면 '신뢰'를 누르고 암호를 입력해 주세요.";
    fine = '창이 보이지 않으면 잠금을 풀고 케이블을 뺐다가 다시 꽂아 주세요.';
  } else if (S.phase === 'locked') {
    step = 'phone';
    title = '아이폰 잠금을 풀어 주세요';
    text = '잠금을 풀면 바로 사진 목록을 읽습니다.';
  } else if (S.phase === 'reading') {
    step = 'reading';
    const r = S.reading || {};
    title = '사진 목록을 읽는 중입니다';
    text = reading[r.stage] || '아이폰과 이야기하는 중입니다.';
    progress = r.total ? r.done / r.total : 0;
  } else if (S.phase === 'phone' || !S.library) {
    step = 'phone';
    title = '아이폰을 케이블로 연결해 주세요';
    text = '충전할 때 쓰는 케이블이면 됩니다. 연결하면 바로 사진 목록을 읽습니다.';
    fine = '꽂았는데도 그대로면 아이폰 잠금을 풀고 케이블을 다시 꽂아 주세요.';
  } else if (!S.drive) {
    step = 'drive';
    title = '외장하드를 PC에 꽂아 주세요';
    text = '꽂으면 저절로 나타납니다.';
    button = '폴더 직접 고르기'; action = () => post('folder');
    fine = 'PC 안의 폴더로 옮기려면 폴더를 직접 골라 주세요.';
  } else {
    step = 'reading';
    title = '외장하드를 살펴보는 중입니다';
    text = '이미 옮긴 사진을 가려내고 있습니다.';
  }
  put($('guideTitle'), title); put($('guideText'), text); put($('guideFine'), fine); put($('guideButton'), button);
  show($('guideButton'), !!button); $('guideButton').onclick = action;
  show($('guideTrack'), progress >= 0); $('guideTrack').firstElementChild.style.width = progress * 100 + '%';
  const part = (name, on, want) => { const e = document.querySelector('.' + name); e.classList.toggle('on', on); e.classList.toggle('want', want); };
  const phoneOk = step === 'reading' || step === 'drive';
  part('g-phone', phoneOk, step === 'phone'); part('g-wire1', phoneOk, step === 'phone');
  part('g-pc', step !== 'apple', step === 'apple');
  part('g-wire2', !!S.drive, step === 'drive'); part('g-drive', !!S.drive, step === 'drive');
}

function work() {
  for (const t of ['todo', 'done']) {
    const b = $(t === 'todo' ? 'tabTodo' : 'tabDone');
    b.setAttribute('aria-selected', tab === t);
    put(b.children[1], num(total[t][0]) + '개');
    put(b.children[2], !total[t][0] ? t === 'todo' ? '모두 옮겼습니다' : '아직 없습니다' : t === 'todo' ? size(total[t][1]) : `아이폰에 ${size(total[t][1])}`);
  }
  $('grid').dataset.tab = tab;
  chart($('bars'), $('years'), true);
  if (drag < 0 && !$('chart').matches(':hover')) tip(-1);
  for (const b of $('kinds').children) b.setAttribute('aria-pressed', b.dataset.kind === kind);
  $('from').value = from; $('to').value = to;
  for (const b of $('quick').children) {
    const n = +b.dataset.span, start = n ? Math.max(0, thisMonth() - n + 1) : 0;
    b.setAttribute('aria-pressed', from === start && to === months.length - 1 && (n || !start) && !(n && start === 0 && months.length <= n && from === 0 && to === months.length - 1));
    b.disabled = !!n && thisMonth() - n + 1 >= months.length;
  }
  show($('toggleAll'), seen.length > 0);
  $('tabTodo').onclick = () => turn('todo');
  $('tabDone').onclick = () => turn('done');
  show($('sheet'), seen.length > 0); show($('empty'), !seen.length);
  if (!seen.length) blank();
}

// thisMonth 는 달력의 이번 달이 막대의 몇 번째인지다.
function thisMonth() {
  const d = new Date();
  return months.length ? d.getFullYear() * 12 + d.getMonth() - months[months.length - 1].key + months.length - 1 : 0;
}

function turn(t) { if (tab === t) return; tab = t; flip = new Set(); $('grid').scrollTop = 0; tally(); layout(); draw(); }

function blank() {
  let t, p;
  if (tab === 'done') {
    if (total.done[0]) { t = '이 조건에 맞는 것이 없습니다'; p = '기간을 넓히거나 종류를 바꿔 보세요.'; }
    else { t = '아직 옮긴 것이 없습니다'; p = '외장하드로 옮긴 사진은 여기에 모입니다. 여기서 골라 아이폰에서 지울 수 있습니다.'; }
  } else if (total.todo[0]) { t = '이 조건에 맞는 것이 없습니다'; p = '기간을 넓히거나 종류를 바꿔 보세요.'; }
  else if (total.done[0]) { t = '모두 외장하드에 있습니다'; p = '아이폰의 자리를 비우려면 위의 옮긴 것을 눌러 골라 지울 수 있습니다.'; }
  else { t = '아이폰에 사진이 없습니다'; p = '사진을 찍은 뒤 다시 연결해 주세요.'; }
  $('empty').innerHTML = '<h2></h2><p></p>';
  put($('empty').children[0], t); put($('empty').children[1], p);
}

function foot() {
  const text = $('barText'), go = $('go');
  text.className = '';
  if (S.phase === 'moving') {
    text.textContent = S.move.stopping ? '' : '멈춰도 지금까지 옮긴 것은 그대로 남고, 다음에 이어서 옮깁니다.';
    go.textContent = '멈추기'; go.className = 'main quiet'; go.disabled = S.move.stopping; go.onclick = () => post('stop');
    return;
  }
  if (S.phase === 'erasing') {
    text.textContent = '지우는 동안 아이폰 케이블을 빼지 마세요.';
    go.textContent = '멈추기'; go.className = 'main quiet'; go.disabled = false; go.onclick = () => post('stop');
    return;
  }
  if ($('work').hidden) return;
  const c = chosen(), n = c.ids.length, d = S.drive;
  put($('toggleAll'), n ? '모두 해제' : '모두 선택');
  $('toggleAll').onclick = () => { for (const i of seen) turnOn(i, !n); repaint(); };
  const say = (strong, rest) => { text.replaceChildren(); if (strong) { const b = document.createElement('b'); b.textContent = strong; text.append(b); } text.append(rest); };
  if (tab === 'todo') {
    go.textContent = '외장하드로 옮기기'; go.className = 'main';
    const lack = c.bytes * 1.002 + 50e6 - d.free;
    go.disabled = !n || lack > 0;
    if (!n) say('', seen.length ? '옮길 것을 골라 주세요.' : '');
    else if (lack > 0) { text.className = 'bad'; say(`${size(lack)} 모자랍니다`, '외장하드의 남은 공간보다 많이 골랐습니다. 기간을 줄이거나 사진만 골라 보세요.'); }
    else {
      const fat = /^FAT/i.test(d.fs) && c.big;
      say(`${num(n)}개, ${size(c.bytes)}`, fat ? `FAT32 드라이브라서 4GB가 넘는 동영상 ${c.big}개는 옮기지 못합니다.` : `옮기는 데 ${span(c.bytes / pace())} 걸립니다.`.replace('안에 걸립니다', '안에 끝납니다'));
    }
    go.onclick = () => { lastMove = c.ids; act(() => post('move', { ids: c.ids })); };
  } else {
    go.textContent = '아이폰에서 지우기'; go.className = 'main stop'; go.disabled = !n;
    say(n ? `${num(n)}개, ${size(c.bytes)}` : '', n ? '외장하드에 검사를 마친 복사본이 있습니다.' : seen.length ? '아이폰에서 지울 것을 골라 주세요. 외장하드의 복사본은 그대로 있습니다.' : '');
    go.onclick = () => askErase(c.ids);
  }
  if (sent) { text.className = 'bad'; text.textContent = sent; }
}

async function act(f) {
  sent = '';
  try { await f(); } catch (e) { sent = '지금은 할 수 없습니다. 아이폰과 외장하드가 연결되어 있는지 확인해 주세요.'; foot(); setTimeout(() => { sent = ''; foot(); }, 6000); }
}

// 예상 시간은 지난번에 잰 속도로 셈한다. 처음에는 라이트닝 케이블의 보통 속도로 본다.
function pace() { const v = +remember('pace'); return v > 5e6 ? v : 30e6; }
function remember(key, value) {
  try { if (value === undefined) return localStorage.getItem(key); localStorage.setItem(key, value); } catch { /* 없어도 된다 */ }
  return null;
}

function askErase(ids) {
  const bytes = ids.reduce((t, i) => t + I[i][3], 0);
  $('askTitle').textContent = `아이폰에서 ${num(ids.length)}개를 지울까요?`;
  $('askText').textContent = `${size(bytes)}가 비워집니다. 외장하드의 복사본은 원본과 같은지 검사를 마쳤습니다.\n\nPC에서 지운 사진은 '최근 삭제된 항목'에 남지 않아 아이폰에서 되살릴 수 없습니다. 지운 뒤에는 외장하드에 있는 것이 하나뿐인 사본이 됩니다.`;
  $('askYes').textContent = '지우기';
  $('askYes').onclick = () => { $('ask').close(); act(() => post('erase', { ids })); };
  $('askNo').onclick = () => $('ask').close();
  $('ask').showModal();
  $('askNo').focus();
}

const waiting = {
  phone: ['아이폰 연결이 끊겼습니다', '케이블을 다시 꽂으면 이어서 옮깁니다.'],
  locked: ['아이폰이 잠겨 있습니다', '잠금을 풀면 이어서 옮깁니다.'],
  trust: ["아이폰에서 '신뢰'를 눌러 주세요", '누르면 이어서 옮깁니다.'],
  drive: ['외장하드 연결이 끊겼습니다', '다시 꽂으면 이어서 옮깁니다.'],
};

let stripped = -1;
function going() {
  const facts = [];
  let part = 0, title, name = '';
  if (S.phase === 'moving') {
    const m = S.move;
    part = m.total ? m.bytes / m.total : 0;
    const w = waiting[m.wait];
    title = m.stopping ? '멈추는 중입니다. 받은 파일의 검사를 마치고 끝냅니다' : w ? w[0] : m.checking ? '외장하드에 제대로 들어갔는지 검사하는 중' : '외장하드로 옮기는 중';
    name = w && !m.stopping ? w[1] : m.name;
    facts.push(['옮긴 것', `${num(m.done)} / ${num(m.items)}개`], ['용량', `${size(m.bytes)} / ${size(m.total)}`]);
    if (!w && !m.checking && !m.stopping && m.speed > 1e5) facts.push(['남은 시간', span(m.left)]);
    chart($('bars2'), $('years2'), false);
    show($('strip'), true); show(document.querySelector('#going .slim'), true);
    if (m.last >= 0 && m.last !== stripped) {
      stripped = m.last;
      const img = document.createElement('img');
      img.alt = ''; img.className = 'new'; img.onerror = () => img.remove(); img.src = `/thumb/${itemsV}/${m.last}`;
      $('strip').prepend(img);
      while ($('strip').childElementCount > 60) $('strip').lastChild.remove();
    }
  } else {
    const e = S.erase;
    part = e.total ? e.done / e.total : 0;
    title = e.done ? '아이폰에서 지우는 중' : '지울 사진을 아이폰에서 찾는 중';
    facts.push(e.done ? ['지운 것', `${num(e.done)} / ${num(e.total)}개`] : ['살펴본 파일', `${num(e.found)}개`]);
    show($('strip'), false); show(document.querySelector('#going .slim'), false);
  }
  const n = Math.floor(part * 100);
  put($('percent'), n + '%'); put($('goingTitle'), title); put($('goingName'), name);
  $('track').setAttribute('aria-valuenow', n);
  $('track').firstElementChild.style.width = part * 100 + '%';
  const box = $('facts');
  while (box.childElementCount > facts.length) box.lastChild.remove();
  facts.forEach(([k, v], i) => {
    let d = box.children[i];
    if (!d) { d = document.createElement('div'); d.append(document.createElement('dt'), document.createElement('dd')); box.append(d); }
    put(d.children[0], k); put(d.children[1], v);
  });
}

const why = {
  missing: '그사이 아이폰에서 사라졌습니다', changed: '옮기는 동안 파일이 바뀌었습니다', read: '아이폰이 파일을 내주지 않았습니다',
  toobig: 'FAT32 드라이브에는 4GB가 넘는 파일을 넣을 수 없습니다', mismatch: '두 번 받았지만 원본과 달랐습니다',
};
const stuck = {
  full: '외장하드가 가득 찼습니다. 자리를 비우거나 다른 외장하드를 골라 이어서 옮겨 주세요.',
  denied: '외장하드에 쓸 수 없습니다. 쓰기 금지가 걸려 있는지, 백신이 막고 있는지 확인해 주세요.',
  disk: '외장하드에 쓰다가 문제가 생겼습니다. 케이블을 다시 꽂고 한 번 더 해 보세요.',
  toobig: '이 드라이브에는 이렇게 큰 파일을 넣을 수 없습니다.',
};
const kept = {
  denied: "아이폰이 지우기를 허락하지 않았습니다. 잠금을 풀고, 아이폰의 설정 > 맨 위 이름 > iCloud > 사진이 꺼져 있는지 확인한 뒤 다시 눌러 주세요.",
  nophone: '케이블을 다시 꽂고 아이폰 잠금을 푼 뒤 다시 눌러 주세요.',
  empty: '아이폰이 잠겨 있어 사진이 보이지 않습니다. 잠금을 풀고 다시 눌러 주세요.',
  many: '아이폰이나 아이패드가 둘 이상 연결되어 있습니다. 지울 것 하나만 남기고 빼 주세요.',
  phone: '아이폰과 연결이 끊겼습니다. 케이블을 다시 꽂고 다시 눌러 주세요.',
};

let ended = null;
function ending() {
  const r = S.result, key = JSON.stringify(r) + movedV + itemsV + S.phase;
  if (ended === key) return;
  ended = key; stripped = -1; $('strip').replaceChildren();
  const more = [], acts = [];
  let title, text = '', bad = false;
  if (r.kind === 'move') {
    if (r.items && r.speed > 5e6 && r.bytes > 200e6) remember('pace', r.speed);
    title = r.problem ? '옮기다가 멈췄습니다' : r.stopped ? '멈췄습니다' : r.items ? `${num(r.items)}개를 외장하드로 옮겼습니다` : r.already ? '이미 모두 외장하드에 있습니다' : '옮기지 못했습니다';
    if (r.problem) { text = stuck[r.problem] || stuck.disk; bad = true; }
    if (r.items) {
      const m = Math.round(r.seconds / 60), took = r.seconds < 60 ? `${Math.max(1, Math.round(r.seconds))}초` : m < 60 ? `${m}분` : `${Math.floor(m / 60)}시간 ${m % 60}분`;
      const sum = `${r.problem || r.stopped ? `그때까지 ${num(r.items)}개, ${josa(size(r.bytes), '을', '를')} 옮겼습니다.` : `${josa(size(r.bytes), '을', '를')} 옮기는 데`} ${took} 걸렸고 초당 ${size(r.speed)}였습니다.`;
      const check = r.byPhone ? '모든 파일을 외장하드에서 다시 읽어, 아이폰이 계산한 원본의 값과 같은 것을 확인했습니다.' : '모든 파일을 외장하드에서 다시 읽어, 받은 내용과 같은 것을 확인했습니다.';
      if (text) more.push(sum); else text = sum;
      more.push(check);
    }
    if (r.unseen) more.push(`편집한 사진 ${num(r.unseen)}개는 아이폰이 편집본을 보여 주지 않아 원본만 옮겼습니다.`);
    if (r.already && r.items) more.push(`${num(r.already)}개는 이미 외장하드에 있어 건너뛰었습니다.`);
    const ids = lastMove.filter(i => moved(i));
    if (S.phase === 'ready' && ids.length) acts.push(['아이폰에서 지우기', 'main stop', () => askErase(ids)]);
    acts.push(['폴더 열기', ids.length && S.phase === 'ready' ? '' : 'main', () => post('open')]);
    acts.push([r.problem || r.stopped ? '목록으로' : '지우지 않고 닫기', '', () => { ended = null; tab = 'todo'; post('dismiss'); }]);
    if (!ids.length || S.phase !== 'ready') acts[acts.length - 1][0] = '목록으로';
  } else {
    title = r.items ? `${num(r.items)}개를 아이폰에서 지웠습니다` : r.stopped ? '지우지 않고 멈췄습니다' : '지우지 못했습니다';
    if (r.items) text = `${size(r.bytes)}를 비웠습니다.`;
    if (r.problem) { const t = kept[r.problem] || kept.phone; if (text) more.push(t); else text = t; bad = !r.items; }
    if (r.unmatched) more.push(`${num(r.unmatched)}개는 Windows에 보이는 아이폰 목록에서 같은 사진인지 확인하지 못해 남겨 두었습니다. 아이폰의 설정 > 앱 > 사진에서 'Mac 또는 PC로 전송'을 '원본 유지'로 바꾸고 케이블을 다시 꽂은 뒤 해 보세요.`);
    if (r.uncopied) more.push(`${num(r.uncopied)}개는 편집한 모습까지 복사하지 못해 남겨 두었습니다. 아이폰의 사진 앱에서 확인하고 지워 주세요.`);
    if (r.edited) more.push(`편집한 사진 ${num(r.edited)}개는 아이폰이 케이블로는 지우지 못하게 합니다. 사진 앱에서 직접 지워 주세요. 옮긴 것에 그대로 표시해 두었습니다.`);
    if (r.refused > r.edited) more.push(`${num(r.refused - r.edited)}개는 아직 아이폰에 남아 있습니다. 케이블을 다시 꽂고 한 번 더 해 보세요.`);
    acts.push(['목록으로', 'main', () => { ended = null; post('dismiss'); }]);
  }
  put($('endTitle'), title); put($('endText'), text);
  $('endMore').textContent = more.join(' ');
  $('endActs').replaceChildren(...acts.map(([label, cls, f]) => { const b = document.createElement('button'); b.textContent = label; b.className = cls; b.onclick = f; return b; }));
  const f = r.failures || [];
  show($('endFails'), f.length > 0);
  if (f.length) {
    $('endFails').firstElementChild.textContent = `옮기지 못한 것 ${num(r.failed)}개`;
    $('endFails').lastElementChild.replaceChildren(...f.map(x => { const li = document.createElement('li'), s = document.createElement('span'); s.textContent = why[x.reason] || x.reason; li.append(x.name, s); return li; }));
  }
}

// ---------------------------------------------------------------- 누르기

$('kinds').onclick = e => { const k = e.target.dataset.kind; if (!k || k === kind) return; kind = k; $('grid').scrollTop = 0; tally(); layout(); draw(); };
$('quick').onclick = e => { const n = e.target.dataset.span; if (n === undefined) return; period(+n ? Math.max(0, thisMonth() - n + 1) : 0, months.length - 1); draw(); };
$('from').onchange = e => { const a = +e.target.value; period(a, Math.max(a, to)); };
$('to').onchange = e => { const b = +e.target.value; period(Math.min(from, b), b); };
$('grid').addEventListener('scroll', paint, { passive: true });
new ResizeObserver(() => { if (!$('work').hidden) { layout(); chart($('bars'), $('years'), true); } }).observe($('grid'));

function menu(button, box, fill) {
  button.onclick = e => {
    e.stopPropagation();
    const open = box.hidden;
    closeMenus();
    if (open) { fill(); box.hidden = false; button.setAttribute('aria-expanded', 'true'); }
  };
  box.onclick = e => e.stopPropagation();
}
function closeMenus() {
  for (const [b, m] of [['driveButton', 'driveMenu'], ['gear', 'settings']]) { $(m).hidden = true; $(b).setAttribute('aria-expanded', 'false'); }
}
document.addEventListener('click', closeMenus);
document.addEventListener('keydown', e => { if (e.key === 'Escape') closeMenus(); });
document.addEventListener('contextmenu', e => e.preventDefault());

menu($('driveButton'), $('driveMenu'), () => {
  const list = S.drives.filter(d => !d.system).map(d => {
    const b = document.createElement('button');
    b.innerHTML = '<span></span><span></span>';
    b.children[0].textContent = `${d.label || (d.external ? '외장하드' : '디스크')} (${d.root.replace(/\\$/, '')})`;
    const s = document.createElement('small'); s.textContent = d.camera ? '카메라 메모리 카드로 보입니다' : d.external ? 'USB로 연결됨' : 'PC 안의 디스크'; b.children[0].append(s);
    b.children[1].textContent = size(d.free) + ' 남음';
    b.setAttribute('role', 'menuitemradio');
    b.setAttribute('aria-checked', S.drive && S.drive.root === d.root);
    b.onclick = () => { closeMenus(); act(() => post('drive', { root: d.root })); };
    return b;
  });
  const pick = document.createElement('button');
  pick.textContent = '폴더 직접 고르기';
  pick.onclick = () => { closeMenus(); act(() => post('folder')); };
  $('driveMenu').replaceChildren(...list, ...(list.length ? [document.createElement('hr')] : []), pick);
});
menu($('gear'), $('settings'), () => {
  $('setDate').checked = !S.settings.keepNames;
  $('setHidden').checked = S.settings.hidden;
  const n = S.library ? S.library.hidden : 0;
  $('hiddenNote').textContent = S.library ? n ? `지금 ${num(n)}개가 숨겨져 있습니다` : '숨긴 사진이 없습니다' : '';
  $('version').textContent = `무브박스 ${S.version}`;
});
$('setDate').onchange = e => act(() => post('settings', { keepNames: !e.target.checked }));
$('setHidden').onchange = e => act(async () => { await post('settings', { hidden: e.target.checked }); tally(); layout(); draw(); });
$('reread').onclick = () => { closeMenus(); act(() => post('refresh')); };

(async function loop() {
  for (;;) {
    try { await tick(); } catch { /* 창이 닫히는 중 */ }
    await new Promise(r => setTimeout(r, S && (S.phase === 'moving' || S.phase === 'erasing') ? 250 : 500));
  }
})();
