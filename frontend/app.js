'use strict';
// 화면. 프로그램의 상태(/api/state)를 되풀이해 읽어 그리고, 고른 것을 돌려보낸다.

const $ = id => document.getElementById(id);
const num = n => L.num(n);
const some = n => L.count(n);

function size(n) {
  const unit = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 999.5 && i < 4) { n /= 1000; i++; }
  return (i < 2 || n >= 100 ? Math.round(n) : n.toFixed(1)) + unit[i];
}

function span(sec) {
  const m = Math.round(sec / 60);
  return m < 60 ? L.span(0, Math.max(1, m)) : L.span(Math.floor(m / 60), m % 60);
}
const brief = sec => sec < 50;

function put(node, text) { if (node.textContent !== text) node.textContent = text; }
function show(node, on) { if (node.hidden === on) node.hidden = !on; }

// 지금 다루는 휴대폰과 넣을 곳을 부르는 말
const kindNow = () => (S && S.phone ? S.phone.kind : '');
const phoneWord = () => L.phone[kindNow()];
function place(d = S.drive) {
  if (!d) return L.noDrive;
  return d.root.startsWith('\\\\') ? L.share : L.drive(d.root.replace(/\\$/, ''));
}

const VIDEO = 1, LIVE = 2, EDITED = 4, HIDDEN = 8, OWN = 32, MARKED = 64; // OWN: 사진 앱에서 직접 지워야 하는 것, MARKED: 사진 앱이 '편집됨'으로 보는 것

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
  nameMonths();
}

function nameMonths() {
  for (const id of ['from', 'to']) $(id).replaceChildren(...months.map((x, i) => new Option(L.month(x.y, x.m), i)));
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

const fixed = i => tab === 'done' && !!(I[i][1] & OWN); // 아이폰이 케이블로는 지우지 않는 것은 고를 수 없다
const isOn = i => !fixed(i) && flip.has(i) !== (tab === 'todo');
function turnOn(i, on) { on === (tab === 'todo') ? flip.delete(i) : flip.add(i); }

function chosen() {
  const ids = [];
  let bytes = 0, big = 0;
  for (const i of seen) if (isOn(i)) { ids.push(i); bytes += I[i][3]; if (I[i][3] >= 4 * 2 ** 30 - 1) big++; }
  return { ids, bytes, big };
}

// ---------------------------------------------------------------- 사진 줄 세우기. 보이는 줄만 그려 수만 장이어도 가볍다

const GAP = 5, HEAD = 58;
const names = new Intl.Collator('ko', { numeric: true });
const FLAT = { big: (a, b) => I[b][3] - I[a][3] || b - a, small: (a, b) => I[a][3] - I[b][3] || b - a, name: (a, b) => names.compare(I[a][0], I[b][0]) || b - a };
let order = 'new';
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
  if (order === 'old') groups.reverse().forEach(ids => ids.reverse()); // 아래에서 거꾸로 돈다
  const flat = FLAT[order]; // 날짜가 아닌 순서는 달로 나누지 않고 한 줄로 세운다
  const heaps = flat ? [groups.flat().sort(flat)] : groups;
  for (let g = heaps.length - 1; g >= 0; g--) {
    const ids = heaps[g];
    if (!ids.length) continue;
    rows.push({ y, h: HEAD, head: flat ? -1 : month[ids[0]], ids });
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
  h.textContent = row.head < 0 ? L.orders[order] : L.month(x.y, x.m);
  s.textContent = L.countSize(some(row.ids.length), size(row.ids.reduce((t, i) => t + I[i][3], 0)));
  const all = () => row.ids.every(i => fixed(i) || isOn(i));
  b.hidden = row.ids.every(fixed);
  b.textContent = row.head < 0 ? all() ? L.clearAll : L.selectAll : all() ? L.clearMonth : L.selectMonth;
  b.onclick = () => { const on = !all(); for (const i of row.ids) turnOn(i, on); repaint(); };
  n.append(h, s, b);
  return n;
}

const pad = n => String(n).padStart(2, '0');
function when(sec) {
  const d = new Date(sec * 1000);
  return L.when(d.getUTCFullYear(), d.getUTCMonth() + 1, d.getUTCDate(), `${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}`);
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
    const mark = flags & VIDEO ? len ? `${Math.floor(len / 60)}:${pad(len % 60)}` : L.video : flags & LIVE ? L.live : flags & EDITED ? L.edited : '';
    if (mark) { const s = document.createElement('small'); s.textContent = mark; b.append(s); }
    n.append(b);
    if (fixed(i)) {
      const s = document.createElement('em');
      s.textContent = L.byHand; b.append(s);
      b.className = 'pic own'; b.setAttribute('role', 'button'); b.removeAttribute('aria-checked');
      b.setAttribute('aria-label', `${b.getAttribute('aria-label')}, ${L.byHand}`);
      b.onclick = showHow;
      continue;
    }
    b.onclick = e => {
      const on = !isOn(i);
      if (e.shiftKey && anchor >= 0) {
        const p = seen.indexOf(anchor), q = seen.indexOf(i);
        if (p >= 0) for (const k of seen.slice(Math.min(p, q), Math.max(p, q) + 1)) turnOn(k, on);
        repaint();
      } else {
        turnOn(i, on);
        b.setAttribute('aria-checked', on);
        const head = [...live].find(([r]) => rows[r].head === (FLAT[order] ? -1 : month[i]));
        if (head) { const h = heading(rows[head[0]]); head[1].replaceWith(h); live.set(head[0], h); }
        foot();
      }
      anchor = i;
    };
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
    const s = document.createElement('span'); s.textContent = L.year(x.y); s.style.left = left + 'px'; return [s];
  }));
}

function tip(i) {
  const x = months[i];
  put($('tip'), x ? `${L.month(x.y, x.m)}  ${L.countSize(some(bars[i].n), size(tab === 'done' ? bars[i].b : bars[i].a))}` : from || to < months.length - 1 ? '' : months.length > 1 ? L.dragTip : '');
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

const views = ['guide', 'work', 'going', 'ending', 'cloud', 'files'];
function view(name) { for (const v of views) show($(v), v === name); }

function draw() {
  if (!S) return;
  dress(wish.lang || S.settings.lang, wish.theme || S.settings.theme); speak();
  route();
  const busy = S.phase === 'moving' || S.phase === 'erasing';
  const apart = cloudOpen && !busy; // 아이폰 앱의 서버 화면
  const drive = filesOpen && !busy; // 드라이브의 모든 파일
  $('filesButton').setAttribute('aria-pressed', drive);
  sending(); show($('also'), false); show($('fTo'), false);
  $('cloudButton').setAttribute('aria-pressed', apart);
  $('cloudButton').classList.toggle('on', S.cloud.on);
  $('cloudButton').classList.toggle('bad', S.cloud.sign.on && !!S.cloud.sign.problem);
  if (apart) { view('cloud'); cloud(); show($('bar'), false); return; }
  if (drive) { const was = $('files').hidden; view('files'); show($('bar'), true); files(); if (was) measure(); return; }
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
  put($('phoneName'), p ? p.name : L.noPhone);
  put($('phoneNote'), p ? [p.model, p.total ? L.free(size(p.free)) : ''].filter(Boolean).join(', ') : L.waiting);
  $('phoneButton').disabled = busy || (S.phones || []).length < 2;
  if (p && p.total) {
    const todo = total.todo[1], done = total.done[1], used = p.total - p.free;
    bar($('phoneTank'), [['other', Math.max(0, used - todo - done)], ['done', done], ['todo', todo]], p.total, L.tankPhone(size(p.total), size(used), size(todo)));
  } else bar($('phoneTank'), [], 1, '');
  put($('driveName'), d ? driveName(d) : L.noDrive);
  const plan = S.phase === 'moving' ? Math.max(0, S.move.total - S.move.bytes) : S.phase === 'ready' && !S.result && tab === 'todo' && !$('work').hidden ? chosen().bytes : 0;
  put($('driveNote'), !d ? L.pickPlace : S.phone && S.folder ? L.into(size(d.free), S.folder.split(/[\\/]/).pop()) : L.free(size(d.free)));
  $('driveNote').title = d && S.folder ? d.root + S.folder : '';
  if (d) {
    const got = S.phase === 'moving' ? S.move.bytes : 0;
    bar($('driveTank'), [['other', d.total - d.free], ['done', got], ['plan', Math.min(plan, d.free - got)]], d.total, L.tankDrive(size(d.total), size(d.total - d.free)));
  } else bar($('driveTank'), [], 1, '');
  $('driveButton').disabled = busy;
  $('gear').disabled = busy;
  const flow = S.phase === 'moving' && !S.move.wait && !S.move.checking && !S.move.stopping;
  document.body.dataset.link = p && d ? 'on' : 'off';
  document.body.dataset.flow = flow ? 'on' : 'off';
  put($('speed'), flow && S.move.speed > 1e5 ? L.perSecond(size(S.move.speed)) : '');
}

const kindOf = d => d.camera ? 'camera' : d.network ? 'network' : d.system ? 'system' : d.stick ? 'stick' : d.external ? 'usb' : 'inside';
const driveName = d => d.root.startsWith('\\\\') ? d.label || d.root : `${d.label || L.noName[kindOf(d)]} (${d.root.replace(/\\$/, '')})`;

// driveRows 는 고를 수 있는 드라이브들이다. 메뉴와 첫 화면에서 같이 쓴다.
function driveRows() {
  return (S.drives || []).map(d => {
    const b = document.createElement('button'), left = document.createElement('span'), name = document.createElement('b'), note = document.createElement('small'), right = document.createElement('span');
    name.textContent = driveName(d); note.textContent = L[kindOf(d)]; right.textContent = L.free(size(d.free));
    left.append(name, note); b.append(left, right);
    b.dataset.root = d.root;
    b.setAttribute('role', 'menuitemradio');
    b.setAttribute('aria-checked', !!S.drive && S.drive.root === d.root);
    b.onclick = () => { closeMenus(); act(() => post('drive', { root: d.root })); };
    return b;
  });
}

let offered = '';
function guide() {
  let says, button = '', action = null, progress = -1, step, choices = false;
  if (S.phase === 'apple') {
    step = 'apple';
    if (S.starting) says = L.appleStarting;
    else { says = L.apple; button = L.appleGet; action = () => post('install'); }
  } else if (S.phase === 'trust') { step = 'phone'; says = L.trust; }
  else if (S.phase === 'allow') { step = 'phone'; says = L.allow(L.phone[waitingKind()]); }
  else if (S.phase === 'locked') { step = 'phone'; says = L.locked(L.phone[waitingKind()]); }
  else if (S.phase === 'reading') {
    step = 'reading';
    const r = S.reading || {};
    says = [L.readingTitle, (L.stages[r.stage] || L.stages['']) + (r.done && !r.total ? L.soFar(some(r.done)) : '')];
    progress = r.total ? r.done / r.total : 0;
  } else if (S.phase === 'phone' || !S.library) {
    step = 'phone'; says = L.connect;
    if (S.noApple) { says = [says[0], says[1], L.connectApple]; button = L.appleOpen; action = () => post('install'); }
  } else if (!S.drive) { step = 'drive'; says = L.choose; choices = true; button = L.pickFolder; action = () => post('folder'); }
  else { step = 'reading'; says = L.checking; }
  put($('guideTitle'), says[0]); put($('guideText'), says[1]); put($('guideFine'), says[2] || ''); put($('guideButton'), button);
  $('guideButton').className = choices ? 'main quiet' : 'main';
  show($('guideButton'), !!button); $('guideButton').onclick = () => act(action);
  show($('guideTrack'), progress >= 0); $('guideTrack').firstElementChild.style.width = progress * 100 + '%';
  show($('guideDrives'), choices);
  const list = choices ? JSON.stringify(S.drives) + document.documentElement.lang : '';
  if (list !== offered) { offered = list; $('guideDrives').replaceChildren(...choices ? driveRows() : []); }
  const part = (name, on, want) => { const e = document.querySelector('.' + name); e.classList.toggle('on', on); e.classList.toggle('want', want); };
  const phoneOk = step === 'reading' || step === 'drive';
  part('g-phone', phoneOk, step === 'phone'); part('g-wire1', phoneOk, step === 'phone');
  part('g-pc', step !== 'apple', step === 'apple');
  part('g-wire2', !!S.drive, step === 'drive'); part('g-drive', !!S.drive, step === 'drive');
}
const waitingKind = () => { const p = (S.phones || []).find(p => S.phase === 'allow' ? p.kind !== 'iphone' : true); return p ? p.kind : ''; };

function work() {
  for (const t of ['todo', 'done']) {
    const b = $(t === 'todo' ? 'tabTodo' : 'tabDone');
    b.setAttribute('aria-selected', tab === t);
    put(b.children[1], L.total(total[t][0]));
    put(b.children[2], !total[t][0] ? t === 'todo' ? L.allMoved : L.noneYet : t === 'todo' ? size(total[t][1]) : L.onPhone(size(total[t][1]), phoneWord()));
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
  const p = phoneWord(), t = total[tab][0] ? L.blankFilter : tab === 'done' ? L.blankDone : total.done[0] ? L.blankAll(place()) : L.blankNone(p);
  $('empty').innerHTML = '<h2></h2><p></p>';
  put($('empty').children[0], t[0]); put($('empty').children[1], typeof t[1] === 'function' ? t[1](p) : t[1]);
}

// say 는 아래 띠의 말을 바꾼다. 안에 든 단추를 누르는 동안 새로 만들지 않도록 달라졌을 때만 바꾼다.
let said = '';
function say(strong, rest, more = '', bad = false) {
  const text = $('barText'), key = [strong, rest, more, bad].join('\n');
  if (said === key) return;
  said = key;
  text.className = bad ? 'bad' : '';
  text.replaceChildren();
  if (strong) { const b = document.createElement('b'); b.textContent = strong; text.append(b); }
  text.append(rest);
  if (more) { const b = document.createElement('button'); b.textContent = L.how; b.onclick = showHow; text.append(rest ? ' ' + more : more, b); }
}

function foot() {
  const go = $('go'), p = phoneWord();
  if (S.phase === 'moving') {
    say('', S.move.stopping ? '' : L.stopNote);
    go.textContent = L.stop; go.className = 'main quiet'; go.disabled = S.move.stopping; go.onclick = () => post('stop');
    return;
  }
  if (S.phase === 'erasing') {
    say('', L.eraseNote(p));
    go.textContent = L.stop; go.className = 'main quiet'; go.disabled = false; go.onclick = () => post('stop');
    return;
  }
  if ($('work').hidden) return;
  const c = chosen(), n = c.ids.length, d = S.drive, to = place();
  put($('toggleAll'), n ? L.clearAll : L.selectAll);
  $('toggleAll').onclick = () => { for (const i of seen) turnOn(i, !n); repaint(); };
  if (sent) { say('', L.cannot, '', true); return; }
  if (tab === 'todo') {
    go.textContent = L.move(to); go.className = 'main';
    const lack = c.bytes * 1.002 + 50e6 - d.free;
    go.disabled = !n || lack > 0;
    if (!n) say('', seen.length ? L.chooseSome : '');
    else if (lack > 0) say(L.lack(size(lack)), L.lackNote(to), '', true);
    else {
      const sec = c.bytes / pace(), fat = /^FAT/i.test(d.fs) && c.big;
      say(L.countSize(some(n), size(c.bytes)), fat ? L.fat(some(c.big)) : L.estimate(span(sec), brief(sec)));
    }
    go.onclick = () => { lastMove = c.ids; act(() => post('move', { ids: c.ids })); };
  } else {
    const own = seen.filter(fixed).length;
    go.textContent = L.erase(p); go.className = 'main stop'; go.disabled = !n;
    say(n ? L.countSize(some(n), size(c.bytes)) : '', n ? L.eraseReady(to) : seen.length > own ? L.eraseChoose(p, to) : '', own ? L.own(some(own)) : '');
    go.onclick = () => askErase(c.ids);
  }
}

async function act(f) {
  sent = '';
  try { await f(); } catch (e) { sent = String(e); foot(); setTimeout(() => { sent = ''; foot(); }, 6000); }
}

// 예상 시간은 지난번에 잰 속도로 셈한다. 처음에는 USB 2 케이블의 보통 속도로 본다.
function pace() { const v = +remember('pace-' + kindNow()); return v > 5e6 ? v : 30e6; }

function askErase(picked) {
  const ids = picked.filter(i => !(I[i][1] & OWN)), own = picked.length - ids.length;
  if (!ids.length) { showHow(); return; }
  const bytes = ids.reduce((t, i) => t + I[i][3], 0);
  $('askTitle').textContent = L.ask(phoneWord(), some(ids.length));
  $('askText').textContent = L.askText(size(bytes), place(), kindNow()) + (own ? '\n\n' + L.askOwn(some(own)) : '');
  $('askYes').textContent = L.eraseYes; $('askYes').classList.add('stop');
  $('askYes').onclick = () => { $('ask').close(); act(() => post('erase', { ids })); };
  $('askNo').onclick = () => $('ask').close();
  $('ask').showModal();
  $('askNo').focus();
}

// ownLeft 는 옮긴 것 가운데 사진 앱에서 직접 지워야 하는 것의 수다.
const ownLeft = () => I.reduce((n, r, i) => n + (r[1] & OWN && moved(i) ? 1 : 0), 0);

// showHow 는 편집한 동영상을 사진 앱에서 한꺼번에 지우는 방법을 보여 준다. 그렇게 고르면 나올 것 가운데 아직 옮기지 않은 것이 있으면 말린다.
function showHow() {
  let safe = 0, wait = 0;
  I.forEach((r, i) => { if (r[1] & VIDEO && r[1] & MARKED && !(r[1] & HIDDEN)) moved(i) ? safe++ : wait++; });
  $('howTitle').textContent = L.howTitle(some(ownLeft()));
  $('howSteps').replaceChildren(...L.howSteps.map(t => { const li = document.createElement('li'); li.textContent = t; return li; }));
  $('howSafe').textContent = wait ? L.howWait(some(wait)) : safe && !S.library.cloudOnly ? L.howSafe(some(safe), place()) : '';
  $('howSafe').className = wait ? 'bad' : '';
  $('how').showModal();
  $('howOk').focus();
}
$('howOk').onclick = () => $('how').close();

let stripped = -1;
function going() {
  const facts = [], p = phoneWord(), to = place();
  let part = 0, title, name = '';
  if (S.phase === 'moving') {
    const m = S.move;
    part = m.total ? m.bytes / m.total : 0;
    const w = m.wait === 'drive' ? L.waitDrive(to) : L.waits(p)[m.wait];
    title = m.stopping ? L.stopping : w ? w[0] : m.checking ? L.verifying(to) : L.moving(to);
    name = w && !m.stopping ? w[1] : m.name;
    facts.push([L.factDone, L.of(num(m.done), some(m.items))], [L.factSize, L.of(size(m.bytes), size(m.total))]);
    if (!w && !m.checking && !m.stopping && m.speed > 1e5) facts.push([L.factLeft, brief(m.left) ? L.leftShort : span(m.left)]);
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
    title = e.done ? L.erasing(p) : L.finding(p);
    facts.push(e.done ? [L.factErased, L.of(num(e.done), some(e.total))] : [L.factFound, some(e.found)]);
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

let ended = null;
function ending() {
  const r = S.result, key = JSON.stringify(r) + movedV + itemsV + S.phase + document.documentElement.lang;
  if (ended === key) return;
  ended = key; stripped = -1; $('strip').replaceChildren();
  const more = [], acts = [], p = phoneWord(), k = kindNow(), to = place();
  let title, text = '';
  if (r.kind === 'move') {
    if (r.items && r.speed > 5e6 && r.bytes > 200e6) remember('pace-' + k, r.speed);
    title = r.problem ? L.endProblem : r.stopped ? L.endStopped : r.items ? L.endMoved(some(r.items), to) : r.already ? L.endAlready(to) : L.endNothing;
    if (r.problem) text = L.stuck(to)[r.problem] || L.stuck(to).disk;
    if (r.items) {
      const m = Math.round(r.seconds / 60), took = r.seconds < 60 ? L.took(0, 0, Math.max(1, Math.round(r.seconds))) : m < 60 ? L.took(0, m, 0) : L.took(Math.floor(m / 60), m % 60, 0);
      const sum = r.problem || r.stopped ? L.sumUntil(some(r.items), size(r.bytes), took, size(r.speed)) : L.sum(size(r.bytes), took, size(r.speed));
      if (text) more.push(sum); else text = sum;
      more.push(r.byPhone ? L.byPhone : L.byStream);
    }
    if (r.unseen) more.push(L.unseen(some(r.unseen)));
    if (r.already && r.items) more.push(L.skipped(some(r.already)));
    const ids = lastMove.filter(i => moved(i)), ready = ids.length && S.phase === 'ready';
    if (ready) acts.push([L.erase(p), 'main stop', () => askErase(ids)]);
    acts.push([L.openFolder, ready ? '' : 'main', () => post('open')]);
    acts.push([!ready || r.problem || r.stopped ? L.toList : L.keepThem, '', () => { ended = null; tab = 'todo'; post('dismiss'); }]);
  } else {
    title = r.items ? L.erased(some(r.items), p) : r.stopped ? L.eraseStopped : L.eraseFailed;
    if (r.items) text = L.emptied(size(r.bytes));
    if (r.problem) { const t = L.kept(p, k)[r.problem] || L.kept(p, k).phone; if (text) more.push(t); else text = t; }
    for (const why in L.left) if (r.why[why]) more.push(L.left[why](some(r.why[why]), p));
    const own = S.phase === 'ready' && !r.problem ? ownLeft() : 0;
    if (own) { more.push(L.own(some(own))); acts.push([L.how, 'main', showHow]); }
    acts.push([L.toList, own ? '' : 'main', () => { ended = null; post('dismiss'); }]);
  }
  put($('endTitle'), title); put($('endText'), text);
  $('endMore').textContent = more.join(' ');
  $('endActs').replaceChildren(...acts.map(([label, cls, f]) => { const b = document.createElement('button'); b.textContent = label; b.className = cls; b.onclick = f; return b; }));
  // 남은 것의 이름과 까닭. 휴대폰에서 찾을 수 있게 찍은 때를 함께 적는다
  const kept = r.kept || [], f = r.failures || [], line = (...words) => { const li = document.createElement('li'); li.append(words[0], ...words.slice(1).map(w => { const s = document.createElement('span'); s.textContent = w; return s; })); return li; };
  show($('endFails'), f.length + kept.length > 0);
  if (kept.length) {
    $('endFails').firstElementChild.textContent = L.leftList(some(Object.values(r.why).reduce((a, b) => a + b, 0)));
    $('endFails').lastElementChild.replaceChildren(...kept.map(x => line(when(x.at), x.name, L.leftWhy[x.why] || x.why)));
    $('endFails').open = kept.length <= 20;
  } else if (f.length) {
    $('endFails').firstElementChild.textContent = L.failedList(some(r.failed));
    $('endFails').lastElementChild.replaceChildren(...f.map(x => line(x.name, L.why[x.reason] || x.reason)));
    $('endFails').open = false;
  }
}

// ---------------------------------------------------------------- 언어와 색상

// speak 는 늘 보이는 말을 고른 언어로 바꾼다.
let spoken = '';
function speak() {
  const lang = document.documentElement.lang;
  if (spoken === lang) return;
  spoken = lang;
  document.title = L === KO ? '무브박스' : 'MoveBox';
  for (const e of document.querySelectorAll('[data-t]')) put(e, L[e.dataset.t]);
  for (const e of document.querySelectorAll('[data-a]')) e.setAttribute('aria-label', L[e.dataset.a]);
  for (const e of document.querySelectorAll('[data-p]')) e.placeholder = L[e.dataset.p];
  $('themes').replaceChildren(...Object.keys(L.themes).map(name => {
    const b = document.createElement('button'), chip = document.createElement('i');
    chip.dataset.swatch = name;
    b.dataset.theme_ = name;
    b.setAttribute('role', 'radio');
    b.append(chip, L.themes[name]);
    b.onclick = () => change({ theme: name });
    return b;
  }));
  mark();
  nameMonths(); ended = null;
  if (S) { layout(); }
}

// mark 는 고른 언어와 색상을 표시한다.
function mark() {
  const root = document.documentElement;
  for (const b of $('langs').children) { b.setAttribute('aria-checked', b.dataset.lang === root.lang); b.setAttribute('aria-pressed', b.dataset.lang === root.lang); }
  for (const b of $('themes').children) b.setAttribute('aria-checked', b.dataset.theme_ === root.dataset.theme);
}

$('langs').onclick = e => {
  const lang = e.target.dataset.lang;
  if (!lang) return;
  change({ lang });
};

// change 는 고른 것을 바로 입히고 프로그램에 알린다. 알리는 동안 온 옛 상태에 되돌아가지 않게 한다.
let wish = {};
function change(to) {
  const mine = wish = { ...wish, ...to };
  dress(wish.lang || S.settings.lang, wish.theme); speak(); mark(); fillSettings(); draw();
  act(async () => { try { await post('settings', to); } finally { if (wish === mine) wish = {}; } });
}

// ---------------------------------------------------------------- 누르기

$('kinds').onclick = e => { const k = e.target.dataset.kind; if (!k || k === kind) return; kind = k; $('grid').scrollTop = 0; tally(); layout(); draw(); };
$('quick').onclick = e => { const n = e.target.dataset.span; if (n === undefined) return; period(+n ? Math.max(0, thisMonth() - n + 1) : 0, months.length - 1); draw(); };
$('order').onchange = e => { order = e.target.value; $('grid').scrollTop = 0; layout(); draw(); };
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
const menus = [['phoneButton', 'phoneMenu'], ['driveButton', 'driveMenu'], ['gear', 'settings']];
function closeMenus() {
  for (const [b, m] of menus) { $(m).hidden = true; $(b).setAttribute('aria-expanded', 'false'); }
}
document.addEventListener('click', closeMenus);
document.addEventListener('keydown', e => { if (e.key === 'Escape') closeMenus(); });
document.addEventListener('contextmenu', e => e.preventDefault());

function fillDrives() {
  const pick = document.createElement('button');
  pick.textContent = L.pickFolder;
  pick.onclick = () => { closeMenus(); act(() => post('folder')); };
  const list = driveRows();
  $('driveMenu').replaceChildren(...list, ...(list.length ? [document.createElement('hr')] : []), pick);
}
menu($('driveButton'), $('driveMenu'), () => {
  fillDrives();
  post('drives').then(() => { if (!$('driveMenu').hidden) fillDrives(); }).catch(() => {}); // 남은 공간을 새로 읽는다
});
menu($('phoneButton'), $('phoneMenu'), () => {
  $('phoneMenu').replaceChildren(...(S.phones || []).map(p => {
    const b = document.createElement('button'), left = document.createElement('span'), name = document.createElement('b');
    name.textContent = p.name || L.phone[p.kind]; left.append(name); b.append(left);
    if (p.name) { const s = document.createElement('small'); s.textContent = L.phone[p.kind]; left.append(s); }
    b.setAttribute('role', 'menuitemradio');
    b.setAttribute('aria-checked', p.on);
    b.onclick = () => { closeMenus(); act(() => post('phone', { id: p.id })); };
    return b;
  }));
});
function fillSettings() {
  $('setDate').checked = !S.settings.keepNames;
  $('setHidden').checked = S.settings.hidden;
  const n = S.library ? S.library.hidden : 0;
  show($('hiddenLine'), kindNow() === 'iphone' || !S.phone); // 갤럭시는 숨긴 사진을 케이블로 보여 주지 않는다
  put($('hiddenNote'), S.library ? n ? L.hiddenSome(some(n)) : L.hiddenNone : '');
  put($('version'), L.version(S.version));
}
menu($('gear'), $('settings'), () => { fillSettings(); mark(); });
$('setDate').onchange = e => act(() => post('settings', { keepNames: !e.target.checked }));
$('setHidden').onchange = e => act(async () => { await post('settings', { hidden: e.target.checked }); tally(); layout(); draw(); });
$('reread').onclick = () => { closeMenus(); act(() => post('refresh')); };

(async function loop() {
  await 0; // cloud.js 와 files.js 가 마저 실린 뒤에 시작한다
  while (document.readyState === 'loading') await new Promise(r => setTimeout(r, 5));
  speak();
  for (;;) {
    try { await tick(); } catch { /* 창이 닫히는 중 */ }
    await new Promise(r => setTimeout(r, S && (S.phase === 'moving' || S.phase === 'erasing') ? 250 : 500));
  }
})();
