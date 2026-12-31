'use strict';
// 드라이브의 모든 파일. 종류로 나누고 줄을 세워 보고, 고른 것을 아이폰으로 보낸다. 파일을 바꾸거나 지우지는 않는다.

let filesOpen = false;
const F = {
  kind: '', where: '', sort: 'date', up: false, find: '', tree: false, dir: '', look: 'grid',
  v: 0, page: null, pages: new Map(), asked: new Map(), // 200개씩 받아 둔 토막들
  live: new Map(), cols: 1, tile: 120, picked: new Map(), all: false, except: new Map(), anchor: -1, at: 0,
};
const PART = 200, LINE = 46, FOLDER = 46;

function wanted(from, most) {
  const q = { kind: F.kind, where: F.where, sort: F.sort, find: F.find, dir: F.tree ? F.dir : '', from, most };
  if (F.up) q.up = 1;
  if (F.tree) q.tree = 1;
  return new URLSearchParams(q);
}

// ask 는 토막 하나를 받는다. 그사이 조건이 바뀌었으면 버린다.
function askPart(n) {
  if (F.pages.has(n)) return Promise.resolve();
  if (!F.asked.has(n)) {
    const turn = F.turn;
    F.asked.set(n, fetch('/api/files?' + wanted(n * PART, PART)).then(async r => {
      if (!r.ok) throw new Error(await r.text());
      const p = await r.json();
      if (turn !== F.turn) return;
      if (n > 0 && p.v !== F.v) return void look(true); // 보는 사이에 드라이브가 바뀌었다
      F.pages.set(n, p.items);
      if (!n) { F.page = p; F.v = p.v; }
      paintFiles();
    }).catch(() => {}).finally(() => { if (turn === F.turn) F.asked.delete(n); }));
  }
  return F.asked.get(n);
}

F.turn = 0;
// look 은 처음부터 다시 본다. keep 이면 보던 자리와 고른 것을 그대로 둔다.
async function look(keep) {
  F.turn++;
  F.asked = new Map();
  const old = F.pages;
  F.pages = new Map();
  if (!keep) { $('fGrid').scrollTop = 0; unpick(); }
  await askPart(0);
  if (keep) for (const [n] of old) if (n && !F.pages.has(n) && Math.abs(n - Math.floor(F.first / PART)) < 3) askPart(n);
  measure();
}
F.first = 0;

function unpick() { F.picked = new Map(); F.all = false; F.except = new Map(); F.anchor = -1; }
const itemAt = i => { const p = F.pages.get(Math.floor(i / PART)); return p && p[i % PART]; };
const has = p => F.all ? !F.except.has(p) : F.picked.has(p);
function pickFile(x, on) { const m = F.all ? F.except : F.picked; on !== F.all ? m.set(x.p, x.n) : m.delete(x.p); }
function pickedNow() {
  const sum = m => [...m.values()].reduce((a, b) => a + b, 0);
  return F.all ? { n: F.page.total - F.except.size, bytes: F.page.own - sum(F.except) } : { n: F.picked.size, bytes: sum(F.picked) };
}

// ---------------------------------------------------------------- 자리 잡기. 보이는 것만 그린다

function measure() {
  if (!F.page) return;
  const box = $('fGrid'), width = box.clientWidth - 46;
  if (width < 50) return;
  F.cols = F.look === 'list' ? 1 : Math.max(3, Math.round((width + GAP) / (132 + GAP)));
  F.tile = (width - GAP * (F.cols - 1)) / F.cols;
  F.step = F.look === 'list' ? LINE : F.tile + GAP;
  F.top = F.page.folders.length * FOLDER + (F.page.folders.length ? 10 : 0);
  $('fSheet').style.height = F.top + Math.ceil(F.page.total / F.cols) * F.step + 16 + 'px';
  wipe();
  paintFiles();
}

function wipe() { for (const n of F.live.values()) n.remove(); F.live.clear(); }

function paintFiles() {
  if (!F.page || $('files').hidden) return;
  const box = $('fGrid'), top = box.scrollTop - 400, end = box.scrollTop + box.clientHeight + 600, keep = new Set();
  F.page.folders.forEach((f, i) => {
    const y = i * FOLDER;
    if (y + FOLDER > top && y < end) { const k = 'd' + i; keep.add(k); if (!F.live.has(k)) lay(k, folderRow(f, y)); }
  });
  const rows = Math.ceil(F.page.total / F.cols), from = Math.max(0, Math.floor((top - F.top) / F.step)), to = Math.min(rows, Math.ceil((end - F.top) / F.step));
  F.first = from * F.cols;
  for (let r = from; r < to; r++) {
    const first = r * F.cols, last = Math.min(F.page.total, first + F.cols);
    let ready = true;
    for (let i = first; i < last; i++) if (!itemAt(i)) { ready = false; askPart(Math.floor(i / PART)); }
    if (!ready) continue;
    keep.add(r);
    if (!F.live.has(r)) lay(r, F.look === 'list' ? fileLine(first) : fileRow(first, last));
  }
  for (const [k, n] of F.live) if (!keep.has(k)) { for (const img of n.querySelectorAll('img')) img.src = ''; n.remove(); F.live.delete(k); }
  const x = itemAt(Math.max(0, Math.ceil((box.scrollTop - F.top) / F.step)) * F.cols);
  const moving = x && box.scrollTop > 60 && F.page.total > 60;
  show($('fWhen'), !!moving);
  if (moving) put($('fWhen'), F.sort === 'date' ? dayOf(x.t, true) : F.sort === 'size' ? size(x.n) : F.sort === 'kind' ? L.fKinds[x.k] : nameOf(x.p).slice(0, 2));
}
function lay(k, n) { F.live.set(k, n); $('fSheet').append(n); }

const nameOf = p => p.slice(p.lastIndexOf('/') + 1), dirOf = p => p.slice(0, Math.max(0, p.lastIndexOf('/')));
const extOf = p => { const n = nameOf(p), i = n.lastIndexOf('.'); return i > 0 ? n.slice(i + 1).toUpperCase().slice(0, 5) : ''; };
function dayOf(sec, short) {
  const d = new Date(sec * 1000);
  return short ? L.month(d.getFullYear(), d.getMonth() + 1) : `${d.getFullYear()}. ${pad(d.getMonth() + 1)}. ${pad(d.getDate())}. ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function el(tag, cls, text) { const n = document.createElement(tag); if (cls) n.className = cls; if (text !== undefined) n.textContent = text; return n; }

function folderRow(f, y) {
  const n = el('button', 'row f-folder');
  n.style.cssText = `top:${y}px;height:${FOLDER}px`;
  n.innerHTML = '<svg viewBox="0 0 24 24"><path d="M3 6.5h6l2 2.5h10v9.5H3z"/></svg>';
  n.append(el('b', '', nameOf(f.p)), el('span', '', L.countSize(some(f.c), size(f.n))));
  n.onclick = () => { F.dir = f.p; look(); draw(); };
  return n;
}

function face(x) { // 작은 사진. 만들 수 없는 것은 확장자를 보인다
  const none = () => { const t = el('span', 'no f-no'); t.append(el('i', '', extOf(x.p) || '?')); return t; };
  if (x.k !== 'photo' && x.k !== 'video') return none();
  const img = el('img');
  img.alt = ''; img.decoding = 'async'; img.loading = 'lazy'; img.draggable = false;
  img.onerror = () => { if (img.src.includes('/api/files/pic')) img.replaceWith(none()); };
  img.src = '/api/files/pic?' + new URLSearchParams({ p: x.p, v: x.t + '-' + x.n });
  return img;
}

function hold(b, i, x) { // 한 번 누르면 고르고, 두 번 누르면 연다
  b.setAttribute('role', 'checkbox');
  b.setAttribute('aria-checked', has(x.p));
  b.setAttribute('aria-label', `${nameOf(x.p)}, ${dayOf(x.t)}, ${size(x.n)}`);
  b.title = `${x.p}\n${dayOf(x.t)}\n${size(x.n)}`;
  b.onclick = async e => {
    const on = !has(x.p);
    if (e.shiftKey && F.anchor >= 0 && F.anchor !== i) {
      const a = Math.min(i, F.anchor), z = Math.max(i, F.anchor), turn = F.turn;
      const need = [];
      for (let n = Math.floor(a / PART); n <= Math.floor(z / PART); n++) need.push(askPart(n));
      await Promise.all(need);
      if (turn !== F.turn) return;
      for (let k = a; k <= z; k++) { const y = itemAt(k); if (y) pickFile(y, on); }
      wipe(); paintFiles();
    } else { pickFile(x, on); b.setAttribute('aria-checked', on); }
    F.anchor = i;
    filesFoot();
  };
  b.ondblclick = () => act(() => fileDo('open', { paths: [x.p] }));
}

function fileRow(first, last) {
  const n = el('div', 'row pics');
  n.style.cssText = `top:${F.top + first / F.cols * F.step}px;height:${F.tile}px;grid-template-columns:repeat(${F.cols},${F.tile}px)`;
  for (let i = first; i < last; i++) {
    const x = itemAt(i), b = el('button', 'pic f-pic');
    b.append(face(x));
    if (x.k === 'video') b.append(el('small', 'f-kind', extOf(x.p)));
    b.append(el('small', 'f-name', nameOf(x.p))); // 작은 사진이 있으면 숨긴다
    hold(b, i, x);
    n.append(b);
  }
  return n;
}

function fileLine(i) {
  const x = itemAt(i), n = el('button', 'row f-line');
  n.style.cssText = `top:${F.top + i * F.step}px;height:${LINE}px`;
  const pic = el('span', 'f-face');
  pic.append(face(x));
  n.append(el('i', 'f-tick'), pic, el('b', '', nameOf(x.p)), el('span', 'f-dir', dirOf(x.p)), el('span', '', L.fKinds[x.k]), el('span', '', dayOf(x.t)), el('span', 'f-size', size(x.n)));
  hold(n, i, x);
  return n;
}

// ---------------------------------------------------------------- 그리기

async function fileDo(what, more = {}) {
  const r = await fetch('/api/files', { method: 'POST', body: JSON.stringify({ do: what, ...more }) });
  if (!r.ok) {
    const why = (await r.text()).trim();
    if (why === 'nophone') { question(L.fNoPhone[0], L.fNoPhone[1], L.fNoPhone[2], () => { filesOpen = false; cloudOpen = true; draw(); }, true); return false; }
    throw new Error(why);
  }
  await tick();
  return true;
}

function files() {
  const d = S.drive, p = F.page;
  const key = document.documentElement.lang + JSON.stringify([p && p.counts, F.kind]);
  if ($('fKinds').dataset.key !== key) {
    $('fKinds').dataset.key = key;
    const all = p ? Object.values(p.counts).reduce((a, b) => a + b, 0) : 0;
    $('fKinds').replaceChildren(...['', 'photo', 'video', 'doc', 'audio', 'etc'].map(k => {
      const b = el('button', '', k ? L.fKinds[k] : L.all), n = k ? p && p.counts[k] || 0 : all;
      b.append(el('em', '', num(n)));
      b.setAttribute('aria-pressed', F.kind === k);
      b.disabled = !n && F.kind !== k;
      b.onclick = () => { if (F.kind !== k) { F.kind = k; look(); draw(); } };
      return b;
    }));
  }
  $('fWhere').value = F.where; $('fSort').value = F.sort; $('fTree').checked = F.tree;
  put($('fUp'), L.fUps[F.sort][F.up ? 1 : 0]);
  for (const b of $('fLook').children) b.setAttribute('aria-pressed', b.dataset.look === F.look);
  put($('fSum'), !d ? '' : p && p.busy ? L.fBusy(some(p.seen)) : p ? L.countSize(some(p.folders.reduce((n, f) => n + f.c, p.total)), size(p.bytes)) : '');
  show($('fPath'), F.tree);
  const crumbs = F.tree ? document.documentElement.lang + '|' + (d ? d.root : '') + '|' + F.dir : '';
  if (F.tree && $('fPath').dataset.key !== crumbs) {
    $('fPath').dataset.key = crumbs;
    const parts = F.dir ? F.dir.split('/') : [];
    $('fPath').replaceChildren(...[d ? driveName(d) : '', ...parts].map((name, i) => {
      const b = el('button', '', name);
      b.disabled = i === parts.length;
      b.onclick = () => { F.dir = parts.slice(0, i).join('/'); look(); draw(); };
      return b;
    }));
  }
  const empty = !d || p && !p.total && !p.folders.length && !p.busy;
  show($('fEmpty'), empty);
  if (empty) { const t = !d || p.gone ? L.fGone : F.find || F.kind || F.where ? L.blankFilter : L.fNone; $('fEmpty').innerHTML = '<h2></h2><p></p>'; put($('fEmpty').children[0], t[0]); put($('fEmpty').children[1], t[1]); }
  filesFoot();
}

// sending 은 아이폰으로 보내는 모습을 띠로 보인다. 파일 화면과 아이폰 앱 화면이 함께 쓴다.
function sending() {
  const s = S.cloud.sending, on = !!s && (filesOpen || cloudOpen);
  show($('sendBar'), on);
  if (!on) return;
  const left = s.all - s.done - s.failed, to = s.to || L.phone.iphone;
  put($('sendText'), left ? s.going ? L.sGoing(to, num(s.done), some(s.all)) : L.sWait(to, some(left)) : L.sDone(to, some(s.done)));
  const why = s.why.map(w => L.sWhy[w] || L.sWhy.bad)[0];
  put($('sendNote'), s.failed ? L.sFailed(some(s.failed), s.names.slice(0, 3).join(', ')) + ' ' + why : left ? s.going ? L.of(size(s.got), size(s.bytes)) : L.sOpen : L.sKept);
  $('sendNote').className = s.failed ? 'bad' : '';
  $('sendTrack').firstElementChild.style.width = (s.bytes ? Math.min(1, s.got / s.bytes) * 100 : 0) + '%';
  put($('sendStop'), left ? L.sStop : L.sClose);
}
$('sendStop').onclick = () => act(() => cloudDo('unsend'));

// 연결한 아이폰이 여럿이면 받을 것을 고른다
let toPhones = '';
function sendTo() { const l = S.cloud.phones; return l.length > 1 ? $('fTo').value : l.length ? l[0].device : ''; }
function receivers() {
  const l = S.cloud.phones, key = JSON.stringify(l.map(p => [p.device, p.name]));
  show($('fTo'), l.length > 1);
  if (key === toPhones) return;
  toPhones = key;
  const was = $('fTo').value, last = l.reduce((a, b) => !a || b.seen > a.seen ? b : a, null);
  $('fTo').replaceChildren(...l.map(p => { const o = document.createElement('option'); o.value = p.device; o.textContent = p.name || L.clNameless; return o; }));
  $('fTo').value = l.some(p => p.device === was) ? was : last ? last.device : '';
}

function filesFoot() {
  receivers();
  const go = $('go'), also = $('also'), c = pickedNow(), one = !F.all && F.picked.size === 1 ? [...F.picked.keys()][0] : '';
  show(also, true);
  put(also, one ? L.fShow : L.fPick);
  also.onclick = () => act(() => one ? fileDo('show', { paths: [one] }) : fileDo('pick', { to: sendTo() }));
  go.textContent = L.fSend; go.className = 'main'; go.disabled = !c.n;
  go.onclick = () => act(async () => {
    const ok = await fileDo('send', F.all ? { to: sendTo(), all: { kind: F.kind, where: F.where, find: F.find, dir: F.tree ? F.dir : '', tree: F.tree, sort: F.sort, up: F.up }, except: [...F.except.keys()] } : { to: sendTo(), paths: [...F.picked.keys()] });
    if (!ok) return;
    unpick(); wipe(); paintFiles(); draw();
  });
  if (sent) say('', L.cannot, '', true);
  else if (c.n) say(L.countSize(some(c.n), size(c.bytes)), L.fReady);
  else say('', F.page && F.page.total ? L.fHint : '');
  put($('fAll'), c.n ? L.clearAll : L.selectAll);
  show($('fAll'), !!F.page && F.page.total > 0);
}

function openFiles(on) {
  filesOpen = on; if (on) cloudOpen = false;
  draw();
  if (on) { look(true); }
}
$('filesButton').onclick = () => openFiles(!filesOpen);
$('fAll').onclick = () => { const n = pickedNow().n; unpick(); if (!n) F.all = true; wipe(); paintFiles(); filesFoot(); };
$('fWhere').onchange = e => { F.where = e.target.value; look(); draw(); };
$('fSort').onchange = e => { F.sort = e.target.value; F.up = F.sort === 'name' || F.sort === 'kind'; look(); draw(); };
$('fUp').onclick = () => { F.up = !F.up; look(); draw(); };
$('fTree').onchange = e => { F.tree = e.target.checked; F.dir = ''; look(); draw(); };
$('fLook').onclick = e => { const k = e.target.dataset.look; if (!k || k === F.look) return; F.look = k; remember('files-look', k); measure(); draw(); };
$('fFind').oninput = e => { clearTimeout(F.typing); F.typing = setTimeout(() => { const t = e.target.value.trim(); if (t !== F.find) { F.find = t; look(); draw(); } }, 250); };
$('fGrid').addEventListener('scroll', paintFiles, { passive: true });
new ResizeObserver(() => { if (!$('files').hidden) measure(); }).observe($('fGrid'));
if (['grid', 'list'].includes(remember('files-look'))) F.look = remember('files-look');

// 보고 있는 동안 드라이브가 바뀌면 따라간다
let shelfDrive = '';
setInterval(async () => {
  if (!filesOpen || !S || $('files').hidden) return;
  const d = S.drive ? S.drive.serial + S.drive.root : '';
  if (d !== shelfDrive) { shelfDrive = d; F.dir = ''; F.page = null; await look(); draw(); return; }
  const fast = F.page && (F.page.busy || F.page.gone);
  if (!fast && Date.now() - F.at < 4000) return;
  F.at = Date.now();
  const turn = F.turn, r = await fetch('/api/files?' + wanted(0, 1)).catch(() => null);
  if (!r || !r.ok || turn !== F.turn) return;
  const p = await r.json();
  if (p.v !== F.v || p.gone !== (F.page && F.page.gone)) { await look(true); draw(); } else if (F.page && (F.page.busy !== p.busy || F.page.seen !== p.seen)) { F.page.busy = p.busy; F.page.seen = p.seen; draw(); }
}, 900);
