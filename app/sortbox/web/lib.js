'use strict';
// 어디서나 쓰는 작은 도구들
const Do = {};                             // data-do 로 부르는 일들
const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const n0 = n => Number(n || 0).toLocaleString('ko-KR');
const sz = n => { for (const u of ['B', 'KB', 'MB', 'GB', 'TB']) { if (n < 1000 || u === 'TB') return (u === 'B' || u === 'KB' || u === 'MB' || n >= 100 ? Math.round(n) : n.toFixed(1)) + u; n /= 1024; } };
const span = s => s >= 3600 ? `${Math.floor(s / 3600)}시간 ${Math.floor(s % 3600 / 60)}분` : s >= 60 ? `${Math.floor(s / 60)}분` : `${Math.max(1, Math.round(s))}초`;
const clock = s => s >= 3600 ? `${Math.floor(s / 3600)}:${String(Math.floor(s % 3600 / 60)).padStart(2, '0')}:${String(Math.floor(s % 60)).padStart(2, '0')}` : `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, '0')}`;
const day = t => { const d = new Date(t * 1000); return `${d.getMonth() + 1}월 ${d.getDate()}일 ${d.getHours() < 12 ? '오전' : '오후'} ${d.getHours() % 12 || 12}시${d.getMinutes() ? ` ${d.getMinutes()}분` : ''}`; };
const ro = w => { const c = String(w).trim().slice(-1).charCodeAt(0) - 0xAC00; return w + (c >= 0 && c < 11172 ? ([0, 8].includes(c % 28) ? '로' : '으로') : '(으)로'); };
const TICK = '<svg viewBox="0 0 18 18" aria-hidden="true"><path d="M4.4 9.4l3 3 6-6.4"/></svg>';
const LENS = '<svg width="18" height="18" viewBox="0 0 18 18" aria-hidden="true"><circle cx="8" cy="8" r="5.5"/><path d="M12.5 12.5L16 16"/></svg>';
const THEMES = [['sea', '바다'], ['night', '밤하늘'], ['forest', '숲'], ['plum', '자두'], ['mono', '흑백']];

async function call(path, body, raw) {
  const o = body === undefined ? {} : { method: 'POST', headers: { 'X-SortBox': '1', 'Content-Type': raw ? 'application/octet-stream' : 'application/json' }, body: raw ? body : JSON.stringify(body) };
  let r;
  try { r = await fetch('/api/' + path, o); } catch { throw new Error('프로그램과 연결이 끊겼습니다. sort를 닫았다가 다시 열어 주세요.'); }
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || `요청이 되지 않았습니다 (${r.status})`);
  return j;
}
const get = (path, q) => call(path + (q ? '?' + new URLSearchParams(Object.entries(q).filter(([, v]) => v !== undefined && v !== null)) : ''));
const post = (path, body = {}) => call(path, body);

let toastAt;
function toast(text) { const t = $('#toast'); t.textContent = text; t.classList.add('on'); clearTimeout(toastAt); toastAt = setTimeout(() => t.classList.remove('on'), Math.max(3800, text.length * 95)); }
const tryDo = f => async (...a) => { try { return await f(...a); } catch (e) { toast(e.message); } };

// 창 하나를 띄우고 고른 단추의 값을 돌려준다. body 안의 name 이 붙은 칸은 값으로 모은다.
function ask({ title, body = '', ok = '확인', cancel = '취소', more = '', wide, on }) {
  const box = $('#box');
  box.innerHTML = `<form method="dialog">${ok ? '<button value="ok" hidden></button>' : ''}<h2>${title}</h2><div class="body">${body}</div><div class="btns">${more}${cancel ? `<button class="quiet" value="">${cancel}</button>` : ''}${ok ? `<button class="main" value="ok">${ok}</button>` : ''}</div></form>`;
  box.style.width = wide ? `min(${wide}px, calc(100vw - 48px))` : '';
  box.showModal();
  ($('[autofocus]', box) || $('.btns .main', box) || $('.btns button:last-child', box))?.focus();
  on?.(box);
  return new Promise(done => {
    box.onclose = () => { const f = Object.fromEntries(new FormData($('form', box))); done(box.returnValue ? { value: box.returnValue, ...f } : null); box.returnValue = ''; };
    box.onclick = e => { if (e.target === box) box.close(''); };
  });
}

function menu(at, items) {
  const m = $('#menu'), r = at.getBoundingClientRect();
  m.innerHTML = items.map((x, i) => x ? `<button data-i="${i}">${x[0]}</button>` : '<hr>').join('');
  m.hidden = false;
  m.style.left = Math.min(r.left, innerWidth - m.offsetWidth - 12) + 'px';
  m.style.top = (r.bottom + m.offsetHeight + 12 > innerHeight ? Math.max(12, r.top - m.offsetHeight - 6) : r.bottom + 4) + 'px';
  m.onclick = e => { const b = e.target.closest('button'); if (b) { m.hidden = true; items[b.dataset.i][1](); } };
}
document.addEventListener('pointerdown', e => { if (!e.target.closest('#menu')) $('#menu').hidden = true; });

// 그림이 아직 없거나 열리지 않으면 이름을 대신 보인다
document.addEventListener('error', e => {
  const im = e.target;
  if (im.tagName !== 'IMG' || !im.parentElement) return;
  const p = document.createElement('span');
  p.className = 'nopic'; p.style.cssText = 'width:100%;height:100%'; p.textContent = im.dataset.n || '';
  im.replaceWith(p);
}, true);
const pic = (id, name = '', cls = '') => `<img src="/t/${id}" alt="" data-n="${esc(name)}" loading="lazy" decoding="async" draggable="false"${cls ? ` class="${cls}"` : ''}>`;

// ---------------------------------------------------------------- 수만 장도 가볍게 넘기는 사진 목록
class Grid {
  constructor(el, data, { open, change, seen, top = 0 } = {}) {
    Object.assign(this, { el, data, open, change, seen, on: new Set(), last: -1, live: new Map() });
    el.innerHTML = '<div class="sheet"></div>';
    this.sheet = el.firstChild;
    this.scroll = () => this.draw();
    el.addEventListener('scroll', this.scroll, { passive: true });
    this.watch = new ResizeObserver(() => this.lay());
    this.watch.observe(el);
    this.sheet.onclick = e => this.click(e);
    this.lay();
    if (top) el.scrollTop = top;
  }
  end() { this.el.removeEventListener('scroll', this.scroll); this.watch.disconnect(); }
  // 사진이 적은 날은 한 줄에 여러 날을 나란히 놓는다
  lay() {
    const w = this.sheet.clientWidth, gap = 4;
    if (!w || w === this.w) return;
    const keep = this.w ? this.at() : null;
    this.w = w;
    const cols = this.cols = Math.max(3, Math.floor((w + gap) / (156 + gap))), s = this.s = (w - gap * (cols - 1)) / cols;
    this.rows = []; let y = 16, line = null, year = '';
    const hs = this.data.heads.length ? this.data.heads : [[0, '', this.data.ids.length]], n = this.data.ids.length;
    const shut = () => { if (line) { y += s + gap + 20; line = null; } };
    hs.forEach((h, k) => {
      const a = h[0], z = k + 1 < hs.length ? hs[k + 1][0] : n, m = z - a;
      if (h[3] && h[3] !== year) { shut(); year = h[3]; this.rows.push({ y, h: 48, year }); y += 48; }
      if (line && line.c + m <= cols) {
        line.top.heads.push([k, line.c, m]); line.row.parts.push([a, z, line.c]); line.row.z = z; line.c += m;
        return;
      }
      shut();
      let top = null;
      if (h[1]) { this.rows.push(top = { y, h: 42, heads: [[k, 0, Math.min(m, cols)]] }); y += 42; }
      if (m < cols && top) { const row = { y, h: s, a, z, parts: [[a, z, 0]] }; this.rows.push(row); line = { top, row, c: m }; return; }
      for (let i = a; i < z; i += cols) { this.rows.push({ y, h: s, a: i, z: Math.min(z, i + cols), parts: [[i, Math.min(z, i + cols), 0]] }); y += s + gap; }
      y += 20;
    });
    shut();
    this.sheet.style.height = y + 10 + 'px';
    this.sheet.replaceChildren(); this.live.clear();
    if (keep !== null) this.go(keep);
    this.draw();
  }
  at() { const t = this.el.scrollTop, r = this.rows?.find(r => r.a !== undefined && r.y + r.h > t); return r ? r.a : 0; }
  go(i, lazy) {
    const r = this.rows.find(r => r.a !== undefined && i < r.z), t = this.el.scrollTop;
    if (r && !(lazy && r.y >= t && r.y + r.h <= t + this.el.clientHeight)) this.el.scrollTop = Math.max(0, r.y - 60);
  }
  draw() {
    if (!this.rows) return;
    const t = this.el.scrollTop - 500, b = this.el.scrollTop + this.el.clientHeight + 700;
    let lo = 0, hi = this.rows.length;
    while (lo < hi) { const m = lo + hi >> 1; this.rows[m].y + this.rows[m].h < t ? lo = m + 1 : hi = m; }
    const want = new Set();
    for (let k = lo; k < this.rows.length && this.rows[k].y < b; k++) {
      want.add(k);
      if (!this.live.has(k)) { const e = this.make(this.rows[k]); this.live.set(k, e); this.sheet.append(e); }
    }
    for (const [k, e] of this.live) if (!want.has(k)) { e.remove(); this.live.delete(k); }
    this.seen?.(this.at());
  }
  make(r) {
    const e = document.createElement('div'), step = this.s + 4;
    e.className = r.year ? 'row year' : r.heads ? 'row day' : 'row';
    e.style.cssText = `top:${r.y}px;height:${r.h}px`;
    if (r.year) e.innerHTML = `<h2>${r.year}년</h2>`;
    else if (r.heads) e.innerHTML = r.heads.map(([k, c, m]) => { const h = this.data.heads[k]; return `<div style="left:${c * step}px;${r.heads.length === 1 ? 'right:0' : `width:${m * step - 12}px`}"><b title="${esc(h[1])}">${esc(h[1])}</b>${m > 1 || r.heads.length === 1 ? `<span class="dim small">${n0(h[2])}개</span>` : ''}${this.data.heads.length > 1 && (m > 1 || r.heads.length === 1) ? `<button class="link" data-head="${k}">모두 고르기</button>` : ''}</div>`; }).join('');
    else e.innerHTML = r.parts.map(([a, z, c]) => { let h = ''; for (let i = a; i < z; i++) h += this.cell(i, c + i - a); return h; }).join('');
    return e;
  }
  cell(i, c) {
    const { ids, d, m } = this.data, id = ids[i];
    return `<button class="cell${this.on.has(id) ? ' on' : ''}" data-i="${i}" style="left:${c * (this.s + 4)}px;width:${this.s}px;height:${this.s}px" aria-label="${i + 1}번째">${pic(id)}${m[i] ? '<span class="chip del">지울 것</span>' : ''}${d[i] ? `<span class="chip len">${clock(d[i])}</span>` : ''}<span class="dot">${TICK}</span></button>`;
  }
  click(e) {
    const h = e.target.closest('[data-head]');
    if (h) {
      const k = +h.dataset.head, a = this.data.heads[k][0], z = k + 1 < this.data.heads.length ? this.data.heads[k + 1][0] : this.data.ids.length;
      const part = this.data.ids.slice(a, z), all = part.every(i => this.on.has(i));
      part.forEach(i => all ? this.on.delete(i) : this.on.add(i));
      return this.mark();
    }
    const c = e.target.closest('.cell');
    if (!c) return;
    const i = +c.dataset.i, id = this.data.ids[i];
    if (e.target.closest('.dot') || e.ctrlKey || e.metaKey || e.shiftKey || this.on.size) {
      if (e.shiftKey && this.last >= 0) { const [a, z] = [Math.min(i, this.last), Math.max(i, this.last)]; for (let k = a; k <= z; k++) this.on.add(this.data.ids[k]); }
      else this.on.has(id) ? this.on.delete(id) : this.on.add(id);
      this.last = i;
      return this.mark();
    }
    this.open?.(i);
  }
  mark() {
    this.sheet.classList.toggle('picking', this.on.size > 0);
    $$('.cell', this.sheet).forEach(c => c.classList.toggle('on', this.on.has(this.data.ids[c.dataset.i])));
    this.change?.([...this.on]);
  }
  flag(ids, on) { const pos = this.pos ||= new Map(this.data.ids.map((x, i) => [x, i])); ids.forEach(i => this.data.m[pos.get(i)] = on ? 1 : 0); this.clear(); this.redo(); }
  clear() { this.on.clear(); this.last = -1; this.mark(); }
  redo() { this.sheet.replaceChildren(); this.live.clear(); this.draw(); }
}

// 넓이로 크기를 견주는 칸 나누기
function treemap(items, W, H) {
  const sum = items.reduce((a, x) => a + x.size, 0) || 1, out = [];
  let left = items.map(x => ({ x, a: Math.max(x.size / sum, .012) }));
  const t = left.reduce((a, x) => a + x.a, 0);
  left.forEach(l => l.a = l.a / t * W * H);
  let x = 0, y = 0, w = W, h = H;
  while (left.length) {
    const side = Math.min(w, h);
    let row = [], worst = Infinity, s = 0;
    while (left.length) {
      const c = [...row, left[0]], cs = s + left[0].a, k = Math.max(...c.map(r => Math.max(side * side * r.a / (cs * cs), cs * cs / (side * side * r.a))));
      if (row.length && k > worst) break;
      row = c; s = cs; worst = k; left.shift();
    }
    const thick = s / side; let at = 0;
    for (const r of row) {
      const len = r.a / thick;
      out.push({ ...r.x, l: (w >= h ? x : x + at) / W * 100, t: (w >= h ? y + at : y) / H * 100, w: (w >= h ? thick : len) / W * 100, h: (w >= h ? len : thick) / H * 100 });
      at += len;
    }
    if (w >= h) { x += thick; w -= thick; } else { y += thick; h -= thick; }
  }
  return out;
}
