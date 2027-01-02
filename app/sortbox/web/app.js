'use strict';
// 상태를 읽어 위쪽 띠와 탭을 그리고, 주소(#…)에 맞는 화면을 부른다.
const TABS = [['all', '분류'], ['sort', '정렬'], ['keep', '보관'], ['cut', '제거']];
const go = to => { const from = App.at; if ('#' + to === location.hash) return App.draw(true); history.pushState({ from }, '', '#' + to); App.draw(); };

const App = {
  s: null, at: '', kind: 'all', tops: {}, rev: {}, view: null, lost: 0,

  async start() {
    for (let i = 0; i < 300; i++) {                      // 사진이 많으면 기록을 읽는 데 잠깐 걸린다
      this.s = await get('state');
      document.documentElement.dataset.theme = this.s.theme;
      if (this.s.ready) break;
      await new Promise(r => setTimeout(r, 120));
    }
    addEventListener('popstate', () => this.draw());
    addEventListener('focus', () => post('fresh').then(r => r.n && this.poll()).catch(() => {}));
    if (!location.hash || location.hash === '#') history.replaceState({}, '', this.s.roots.length ? '#all' : '#setup');
    await this.draw();
    this.loop();
  },
  async loop() {
    for (;;) {
      const s = this.s, fast = s?.job?.state === 'run' || s?.search?.run;
      await new Promise(r => { this.wake = r; setTimeout(r, fast ? 350 : document.hidden ? 4000 : s?.scan?.phase ? 700 : 1500); });
      await this.poll();
    }
  },
  async poll() {
    let s;
    try { s = await get('state'); this.lost = 0; } catch { if (++this.lost === 3) toast('프로그램과 연결이 끊겼습니다. sort를 닫았다가 다시 열어 주세요'); return; }
    const old = this.s; this.s = s;
    this.head(); this.tabs(); Job.draw(s.job);
    if (s.version !== old?.version) location.reload();
    const parts = this.view?.parts || [], moved = parts.some(p => s.rev[p] !== this.rev[p]);
    // 보고 있는 동안 새로 알아낸 것이 있으면 조용히 다시 그린다. 고르거나 창을 열어 둔 때에는 기다린다
    if (moved && !$('#box').open && $('#view').hidden && !(s.job?.state === 'run') && (Date.now() - this.drawn > (this.blank ? 300 : working() ? 9000 : 700)) && !(this.view.dirty?.())) this.draw(true);
    if (parts.length) this.chart();
  },
  marks(m) { this.s.marks = m; if (this.view === Views.cut) Views.cut.bar(); },

  async draw(keep) {
    const h = location.hash.slice(1) || 'all', i = h.indexOf('/'), name = i < 0 ? h : h.slice(0, i), arg = i < 0 ? '' : h.slice(i + 1);
    if (name === 'review') return Review.open(arg);
    Review.close(); Viewer.close(true);
    const el = main(), v = Views[name] || Views.all, y = el.scrollTop;
    if (this.at) this.tops[this.at] = y;
    if (!keep) { this.view?.end?.(); el.replaceChildren(); } else this.view?.end?.();
    this.view = v; this.at = h; this.drawn = Date.now();
    this.rev = { ...this.s.rev };
    document.body.dataset.view = name;
    const setup = v === Views.setup;
    $('#head').hidden = $('#top').hidden = setup;
    if (!setup) { this.head(); this.tabs(); this.chart(true); }
    const n = this.no = (this.no || 0) + 1;
    this.blank = !this.s.tabs.all;
    try { await v.show(el, arg); } catch (e) { if (n === this.no) { el.innerHTML = `<div class="empty"><h1>화면을 열지 못했습니다</h1><p class="dim">${esc(e.message)}</p></div>`; } }
    if (n !== this.no) return;
    if (v !== Views.list) el.scrollTop = keep ? y : 0;
    if (!keep && !$('#box').open) el.focus({ preventScroll: true });
    this.slim();
  },
  slim() { const y = main().scrollTop, b = document.body; if (y > 90) b.classList.add('slim'); else if (y < 8) b.classList.remove('slim'); },

  head() {
    const s = this.s, l = s.look, h = $('#head');
    const roots = s.roots.slice(0, 2).map(r => {
      const pct = v => Math.max(0, Math.min(100, v / (r.total || 1) * 100)), other = Math.max(0, r.used - r.placed - r.out);
      return `<section class="root${r.on ? '' : ' off'}"><button data-do="root" data-id="${r.id}"><span>${esc(r.title)}${r.rel ? '' : ''}</span><i class="caret"></i></button><p>${r.on ? `사진 ${n0(r.photos)}장 · 영상 ${n0(r.videos)}개 · ${r.rel ? r.letter + ' ' : ''}${sz(r.free)} 남음` : '연결되어 있지 않습니다'}</p><div class="tank" role="img" aria-label="정리된 것 ${Math.round(pct(r.placed))}퍼센트, 손볼 것 ${Math.round(pct(r.out))}퍼센트"><i class="a" style="width:${pct(r.placed)}%"></i><i class="b" style="width:${pct(r.out)}%"></i><i class="c" style="width:${pct(other)}%"></i></div></section>`;
    }).join('');
    const P = { walk: ['파일을 찾는 중', s.scan.done ? `${n0(s.scan.done)}개 찾음` : ''], head: ['찍은 날짜를 읽는 중', `${n0(s.scan.done)} / ${n0(s.scan.total)}`], pair: ['묶음을 맞추는 중', ''], same: ['똑같은 파일을 찾는 중', `${Math.round(s.scan.done / Math.max(1, s.scan.total) * 100)}%`] }[s.scan.phase];
    const busy = l.total && l.done < l.total, pc = P ? (s.scan.total ? s.scan.done / s.scan.total * 100 : 4) : busy ? l.done / l.total * 100 : 100;
    const work = P ? [P[0], P[1], '끝나면 얼굴과 장면을 살펴봅니다'] : busy ? ['얼굴·장면 분석', `${Math.floor(pc)}%`, l.paused ? '멈춰 두었습니다' : s.trouble ? esc(s.trouble) : l.eta ? `${span(l.eta)}쯤 남음 · 꺼도 이어서 합니다` : '꺼도 이어서 합니다'] : ['얼굴·장면 분석', l.total ? '마침' : '', l.total ? `${n0(l.total)}개를 모두 살펴봤습니다` : s.roots.length ? '훑고 나서 시작합니다' : '정리할 곳을 넣어 주세요'];
    const html = `${roots}${s.roots.length > 2 ? `<button class="soft" data-do="rootAll" style="background:none;color:#fff;border-color:var(--deep-line)">외 ${s.roots.length - 2}곳</button>` : ''}<section class="root work"><p><span>${work[0]}</span><span>${work[1]}</span></p><p>${work[2]}</p><div class="tank"><i class="w" style="width:${pc}%"></i></div></section><div class="heads"><button class="soft" data-do="addRoot">폴더 추가</button><button class="gear" data-do="settings" aria-label="설정"><svg width="24" height="24" viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/></svg></button></div>`;
    if (html !== this.hOld) { h.innerHTML = this.hOld = html; }
  },
  tab() { const n = this.at.split('/')[0]; return Views[n]?.tab || (Views[n] && n !== 'setup' ? n : 'all'); },
  tabs() {
    const t = this.s.tabs, on = this.tab();
    const T = { all: [n0(t.all), '모두 모아 보기'], sort: [n0(t.sort), '제자리 밖'], keep: t.keep.ready ? [n0(t.keep.n), t.keep.n ? `백업 빠짐 · ${sz(t.keep.size)}` : '모두 백업됨'] : ['-', t.keep.on ? '비교 전' : '백업한 곳 고르기'], cut: [n0(t.cut.n), t.cut.n ? `지울 후보 · ${sz(t.cut.size)}` : '지울 후보 없음'] };
    const html = TABS.map(([k, n]) => `<button data-go="${k}" data-tab="${k}"${k === on ? ' aria-current="page"' : ''}><span>${n}</span><strong>${T[k][0]}</strong><em>${T[k][1]}</em></button>`).join('');
    if (html !== this.tOld) $('#tabs').innerHTML = this.tOld = html;
  },
  async chart(now) {
    const tab = this.tab(), key = tab + JSON.stringify(this.s.rev);
    if (key === this.cOld || (!now && Date.now() - (this.cAt || 0) < 2500)) return;
    this.cOld = key; this.cAt = Date.now();
    const d = await get('chart', { tab }).catch(() => null), el = $('#chart'); if (!d) return;
    if (!d.bars.length) { el.innerHTML = ''; return; }
    const top = Math.max(...d.bars.map(b => b[0])), n = d.bars.length, y0 = Math.floor(d.from / 12), y1 = Math.floor((d.from + n - 1) / 12), step = Math.max(1, Math.ceil((y1 - y0 + 1) * 46 / (el.clientWidth || 500)));
    const note = { all: '달마다 찍은 양 · 막대를 누르면 그때로 갑니다', sort: '주황은 아직 제자리 밖에 있는 것', keep: '주황은 백업에 없는 것', cut: '주황은 지울 후보' }[tab];
    const at = y => Math.max(0, y * 12 - d.from) / n * 100;
    let ys = ''; for (let y = y0; y <= y1; y += step) if (at(y) < 96 && (y > y0 || y1 === y0 || at(y + step) > 100 * 44 / (el.clientWidth || 500))) ys += `<span style="left:${at(y)}%">${y}</span>`;
    el.dataset.of = tab;
    el.innerHTML = `<p>${note}</p><div class="bars">${d.bars.map(([a, m], i) => { const k = d.from + i, t = `${Math.floor(k / 12)}년 ${k % 12 + 1}월 ${n0(a)}개`; return `<button data-month="${Math.floor(k / 12)}-${k % 12 + 1}" title="${t}" aria-label="${t}"${a ? '' : ' disabled'}><i class="m" style="height:${m / top * 100}%"></i><i class="n" style="height:${a ? Math.max(1.5, (a - m) / top * 100) : 0}%"></i></button>`; }).join('')}</div><div class="years">${ys}</div>`;
    this.here();
  },
  // 사진 목록에서 지금 보고 있는 달을 막대에 표시한다
  here(t = this.hereT) {
    this.hereT = t;
    const d = t && new Date(t * 1000), k = d ? `${d.getUTCFullYear()}-${d.getUTCMonth() + 1}` : '';
    if (k !== this.hereK) { $('#chart .now')?.classList.remove('now'); this.hereK = k; }
    if (d && $('#when')) $('#when').textContent = `${d.getUTCFullYear()}년 ${d.getUTCMonth() + 1}월`;
    if (k) $(`#chart [data-month="${k}"]`)?.classList.add('now');
  },
  async find(file) { $('#box').close(''); const r = await tryDo(b => call('search', b, true))(file); if (r) { location.hash === '#search' ? this.draw() : go('search'); } },
};
main().addEventListener('scroll', () => App.slim(), { passive: true });

Object.assign(Do, {
  root: b => { const r = App.s.roots.find(r => r.id === +b.dataset.id); menu(b, [['탐색기에서 열기', tryDo(() => post('rootOpen', { id: r.id }))], ['다시 훑기', tryDo(async () => { await post('roots', { again: 1 }); toast('다시 훑고 있습니다'); App.poll(); })], null, ['목록에서 빼기', tryDo(async () => { if (await ask({ title: `목록에서 ${esc(r.title)} 빼기`, ok: '빼기', body: '<p>파일은 그대로 있고, 이 프로그램에서만 보이지 않게 됩니다. 다시 넣으면 살펴본 것까지 되살아납니다.</p>' })) { await post('roots', { drop: r.id }); await App.poll(); App.s.roots.length ? App.draw() : go('setup'); } })]]); },
  rootAll: b => menu(b, App.s.roots.slice(2).map(r => [`${esc(r.title)} · ${r.on ? `사진 ${n0(r.photos)}장, 영상 ${n0(r.videos)}개` : '연결 안 됨'}`, () => Do.root({ dataset: { id: r.id }, getBoundingClientRect: () => b.getBoundingClientRect() })])),
  async addRoot() {
    const { places } = await get('places');
    const r = await ask({ title: '정리할 곳 추가', ok: '넣기', more: '<button class="quiet" value="pick">다른 폴더 고르기</button>', body: `<div class="pickers">${places.map(p => `<label><input type="checkbox" name="p" value="${esc(p.path)}"${p.on ? ' checked disabled' : ''}><span><b>${esc(p.title)}</b><small>${p.on ? '이미 들어 있습니다' : p.backup ? '백업한 곳입니다' : esc(p.note)}</small></span></label>`).join('')}</div>`, on: box => box.addEventListener('submit', () => { box.add = $$('[name=p]:checked:not(:disabled)', box).map(x => x.value); }) });
    if (!r) return;
    if (r.value === 'pick') await Do.addPick();
    else if ($('#box').add?.length) { await post('roots', { add: $('#box').add }); toast('넣었습니다. 훑고 있습니다'); }
    App.poll();
  },
  async settings() {
    const s = App.s, f = await post('set', {});
    ask({
      title: '설정', ok: '', cancel: '닫기', body: `<div class="set"><b>색상</b><div class="swatches">${THEMES.map(([k, n]) => `<button type="button" data-theme-pick="${k}" aria-pressed="${s.theme === k}"><i data-swatch="${k}"></i>${n}</button>`).join('')}</div></div>
        <div class="set"><b>얼굴·장면 분석</b><div style="display:flex;flex-wrap:wrap;gap:4px 18px"><label class="tick"><input type="checkbox" id="pause"${s.look.paused ? ' checked' : ''}>잠시 멈춰 두기</label><label class="tick"><input type="checkbox" id="faces"${f.faces ? ' checked' : ''}>얼굴 찾기</label></div></div>
        <div class="set"><b>컷박스</b><span class="dim">${s.cutbox ? '연결되어 있습니다' : '찾지 못했습니다. 바탕 화면의 program 폴더에 있어야 합니다'}</span></div>
        <div class="set"><b>프로그램</b><span class="dim" style="display:flex;align-items:center;gap:10px"><img src="/web/icon.svg" alt="" width="30" height="30">sort ${s.version}</span></div><p class="dim small">알아낸 날짜, 얼굴, 장면은 이 PC에만 저장합니다. 사진 파일에는 아무것도 적지 않고, 인터넷으로 보내지 않습니다.</p>`,
      on: box => { $$('[data-theme-pick]', box).forEach(b => b.onclick = () => { const k = b.dataset.themePick; document.documentElement.dataset.theme = s.theme = k; $$('[data-theme-pick]', box).forEach(x => x.setAttribute('aria-pressed', x === b)); post('set', { theme: k }); }); $('#pause', box).onchange = e => post('set', { pause: e.target.checked }).then(() => App.poll()); $('#faces', box).onchange = e => post('set', { faces: e.target.checked }); },
    });
  },
});

// ---------------------------------------------------------------- 크게 보기
const Viewer = {
  // kind 는 제거에서 열었을 때 그 종류. 묶음에서 열면 남길 것도 고를 수 있다
  async open(d, i, list, kind) { Object.assign(this, { d, i, list, kind }); $('#view').hidden = false; await this.draw(); },
  close(quiet) { const v = $('#view'); if (v.hidden || Review.on) return; v.hidden = true; v.replaceChildren(); if (!quiet && this.list?.grid) { this.list.grid.go(this.i, true); this.list.grid.redo(); } },
  async draw() {
    const id = this.d.ids[this.i], n = this.n = (this.n || 0) + 1, x = await get('info', { id, kind: this.kind || null }).catch(e => (toast(e.message), null));
    if (!x || n !== this.n) return;
    this.x = x;
    const media = x.video ? (x.play ? `<video src="/v/${id}" controls autoplay loop poster="/t/${id}"></video>` : `<img src="/t/${id}" alt="" data-n="${esc(x.name)}">`) : `<img src="/p/${id}" alt="${esc(x.name)}" data-n="이 사진은 열 수 없습니다">`;
    const all = this.d.ids.length;
    $('#view').innerHTML = `<header><button class="soft" data-do="vEnd">닫기</button><h1>${esc(x.name)}</h1>${all > 1 ? `<span class="fade">${n0(this.i + 1)} / ${n0(all)}</span>` : ''}<span class="end"><button class="soft" data-do="vLike">비슷한 사진 찾기</button><button class="soft" data-do="vShow">탐색기에서 보기</button><button class="soft" data-do="vOpen">연결된 프로그램으로 열기</button>${x.video && App.s.cutbox ? '<button class="soft" data-do="vCut">컷박스로 열기</button>' : ''}${x.paired ? `<button class="soft" data-do="vKeep" aria-pressed="${x.keep}">${x.keep ? '남길 것 풀기' : '남길 것으로 고르기'}</button>` : ''}<button class="soft" data-do="vMark" aria-pressed="${x.del}">${x.del ? '지울 것 표시 풀기' : '지울 것으로 표시'}</button></span></header>
      <div class="stage"><div class="big">${this.i ? '<button class="nav" style="left:0" data-do="vPrev" aria-label="앞"><svg viewBox="0 0 24 24"><path d="M15 4l-8 8 8 8"/></svg></button>' : ''}${media}${this.i < all - 1 ? '<button class="nav" style="right:0" data-do="vNext" aria-label="뒤"><svg viewBox="0 0 24 24"><path d="M9 4l8 8-8 8"/></svg></button>' : ''}</div>
      <aside class="side"><div>${x.del ? '<span class="chip wash">지울 것으로 표시함</span>' : x.keep ? '<span class="chip go">남길 것</span>' : ''}<p style="font-size:17px;font-weight:600">${x.date}</p><p class="fade small">${x.doubt ? ro(x.how) + ' 짐작한 날짜' : x.how} <button class="link" style="color:#7fd6cb" data-do="vWhen">고치기</button></p></div>
        ${x.faces.length ? `<div class="who">${x.faces.map(f => `<button data-do="vFace" data-key="${f.key}" data-face="${f.id}" data-name="${esc(f.name)}"><img src="/f/${f.id}" alt="">${esc(f.name || '이름 붙이기')}</button>`).join('')}</div>` : ''}
        <dl>${[['장소', x.place], ['상황', x.cats.join(', ')], ['기기', x.camera], ['크기', [x.dim, x.size].filter(Boolean).join(' · ')], ['길이', x.len], ['함께', x.with.join(', ')], ['폴더', x.path.slice(0, x.path.lastIndexOf('\\')) || x.path], ['문제', x.err && '이 파일은 열 수 없었습니다']].filter(r => r[1]).map(r => `<dt>${r[0]}</dt><dd>${esc(r[1])}</dd>`).join('')}</dl></aside></div>`;
    const v = $('#view video');
    if (v) v.onerror = () => { v.replaceWith(Object.assign(new Image(), { src: `/t/${id}` })); toast('여기서는 재생할 수 없는 영상입니다. 연결된 프로그램으로 열어 주세요'); };
    if (this.d.ids[this.i + 1] && !this.d.d[this.i + 1]) new Image().src = '/p/' + this.d.ids[this.i + 1];
  },
  info() { return this.draw(); },
  step(k) { const i = this.i + k; if (i >= 0 && i < this.d.ids.length) { this.i = i; this.draw(); } },
};
Object.assign(Do, {
  vEnd: () => Viewer.close(), vPrev: () => Viewer.step(-1), vNext: () => Viewer.step(1),
  vShow: () => post('reveal', { ids: [Viewer.x.id] }), vOpen: () => post('open', { id: Viewer.x.id }), vCut: () => post('cutbox', { ids: [Viewer.x.id] }),
  vLike: async () => { const r = await post('search', { id: Viewer.x.id }); if (r) { Viewer.close(true); $('#view').hidden = true; location.hash === '#search' ? App.draw() : go('search'); } },
  vMark: inTurn(async () => {
    const x = Viewer.x, on = !x.del;
    if (Viewer.kind) await cutSend(x.paired ? { set: [[x.id, on ? 'del' : '']] } : { ids: [x.id], on });       // 뒤에 있는 목록도 함께 바뀐다
    else { App.marks((await post('mark', { ids: [x.id], on })).marks); if (Viewer.d.m) Viewer.d.m[Viewer.i] = on ? 1 : 0; }
    await Viewer.draw();
  }),
  vKeep: inTurn(async () => { await cutSend({ set: [[Viewer.x.id, Viewer.x.keep ? '' : 'keep']] }); await Viewer.draw(); }),
  vWhen: async () => { if (await setDate([Viewer.x.id], Viewer.x.t)) Viewer.draw(); },
  vFace: b => { b.dataset.one = 1; return Do.name(b); },
});

// ---------------------------------------------------------------- 한 장씩 고르기
// 왼쪽은 남길 것, 오른쪽은 묶음의 나머지가 한 장씩 나온다. 오른쪽도 남기면 남길 것이 몇 장이든 된다
const Review = {
  on: false,
  async open(kind) {
    this.kind = kind; this.on = true; this.buf = {};
    const i = this.was === kind && this.i < this.total ? this.i : 0; this.was = kind;
    $('#view').hidden = false;
    await this.turn(i);
  },
  close() { if (this.on) { this.on = false; $('#view').hidden = true; $('#view').replaceChildren(); } },
  async load(i) { const a = Math.floor(i / 20) * 20; if (!this.buf[a]) { const d = await get('cut', { kind: this.kind, from: a, n: 20 }); this.total = d.total; this.buf[a] = d.groups; } return this.buf[a][i - a]; },
  async turn(i, last) {
    const g = await this.load(i); this.i = i; this.g = g;
    if (g) { const v = g.items; this.base = v.find(x => x.keep) || v.find(x => !x.del) || v[0]; this.rest = v.filter(x => x !== this.base); this.k = last ? this.rest.length - 1 : 0; }
    this.draw();
  },
  draw() {
    const g = this.g, v = $('#view');
    if (!g) { v.innerHTML = `<header><h1>${esc(CUT[this.kind][0])}</h1></header><div class="stage"><div class="big"><div style="text-align:center"><p style="font-size:21px;font-weight:700">${this.total ? '끝까지 다 보셨습니다' : '볼 것이 없습니다'}</p><p class="fade" style="margin:6px 0 20px">지울 것으로 표시한 것 ${n0(App.s.marks.n)}개 · ${sz(App.s.marks.size)}</p><button class="soft" data-do="rEnd">목록으로 돌아가기</button></div></div></div>`; return; }
    const a = this.base, c = this.rest[this.k], open = this.rest.filter(x => !x.keep && !x.del).length;
    const fig = (x, left) => { const s = x.del ? 'poor' : x.keep || left ? 'good' : ''; return `<figure class="${s}"><span class="shot"><img src="${x.video ? '/t/' : '/p/'}${x.id}" alt="" data-n="${esc(x.name)}"></span><figcaption style="display:flex;align-items:center;gap:10px;font-size:16px"><span class="chip">${s === 'poor' ? '지울 것' : s ? '남길 것' : '고르는 중'}</span>${x.best ? '<span class="chip best">추천</span>' : ''}<b>${esc(x.name)}</b></figcaption><dl><dt>크기</dt><dd>${[x.dim, x.size].filter(Boolean).join(' · ')}</dd>${x.sharp !== undefined ? `<dt>선명도</dt><dd>${x.sharp}${x.line ? ' · ' + x.line : ''}</dd>` : `<dt>기록</dt><dd>${esc((x.line || '').split(' · ').pop())}</dd>`}<dt>폴더</dt><dd>${x.drive}\\${esc(x.dir)}</dd></dl></figure>`; };
    v.innerHTML = `<header><h1>${esc(CUT[this.kind][0])}</h1><span class="fade">${g.title}${g.note ? ' · ' + g.note : ''}</span><span class="end"><span class="fade"><b style="color:#fff">${n0(this.i + 1)}</b> / ${n0(this.total)}</span><span class="steps" role="img" aria-label="${this.total}개 중 ${this.i + 1}번째"><i style="width:${(this.i + 1) / this.total * 100}%"></i></span><button class="soft" data-do="rEnd">목록으로</button></span></header>
      ${g.items.length > 2 ? `<div class="strip" role="group" aria-label="이 묶음의 사진">${g.items.map(x => `<button data-do="rGo" data-id="${x.id}" class="${x.del ? 'del' : x.keep || x === a ? 'keep' : ''}${x === a || x === c ? ' now' : ''}" aria-label="${x.del ? '지울 것' : x.keep || x === a ? '남길 것' : '아직 안 정함'} ${esc(x.name)}">${pic(x.id, x.name)}</button>`).join('')}</div>` : ''}
      <div class="pair">${fig(a, true)}${fig(c)}</div>
      <footer><button class="keyb go" data-do="rDel"><kbd>←</kbd>${c.del ? '지울 것, 다음' : '지울 것으로 표시'}</button><button class="keyb" data-do="rKeep"><kbd>→</kbd>${c.keep ? '남길 것, 다음' : '둘 다 남기기'}</button><button class="keyb" data-do="rSwap"><kbd>↑</kbd>남길 것 바꾸기</button>${open > 1 || (open && c.keep) ? `<button class="keyb" data-do="rRest"><kbd>Enter</kbd>나머지 ${unit(this.kind, open)}${this.kind === 'burst' ? '은' : '는'} 지울 것으로</button>` : ''}${this.i || this.k ? '<button class="keyb" data-do="rBack"><kbd>↓</kbd>앞으로 돌아가기</button>' : ''}</footer>`;
    $('.strip .now:not(.keep), .strip .now', v)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  },
  async send(a) { const r = await post('mark', { kind: this.kind, ...a }); App.s.marks = r.marks; for (const [i, s] of r.states || []) { const y = this.g.items.find(z => z.id === i); if (y) { y.del = s === 'del'; y.keep = s === 'keep'; } } },
  // 오른쪽을 정하면 왼쪽은 남길 것이 된다. 왼쪽을 이미 지울 것으로 정해 둔 때에는 그대로 둔다
  async decide(s) { if (!this.g) return; const a = this.base, c = this.rest[this.k]; await this.send({ set: [...(a.keep || (a.del && s === 'del') ? [] : [[a.id, 'keep']]), [c.id, s]] }); await this.next(); },
  async next() { if (this.k < this.rest.length - 1) { this.k++; this.draw(); } else await this.turn(this.i + 1); },
};
Object.assign(Do, {
  rEnd: () => { Review.close(); App.at = ''; history.pushState({}, '', '#cut/' + Review.was); App.draw(); },
  rDel: () => Review.decide('del'),
  rKeep: () => Review.decide('keep'),
  rBack: async () => { if (Review.g && Review.k > 0) { Review.k--; Review.draw(); } else if (Review.i) await Review.turn(Review.i - 1, true); },
  async rSwap() { const R = Review; if (!R.g) return; const a = R.base, c = R.rest[R.k]; await R.send({ set: [[c.id, 'keep'], [a.id, '']] }); R.base = c; R.rest[R.k] = a; R.draw(); },
  async rRest() { const R = Review; if (!R.g) return; const left = R.rest.filter(x => !x.keep && !x.del); if (left.length) await R.send({ set: [...(R.base.del ? [] : [[R.base.id, 'keep']]), ...left.map(x => [x.id, 'del'])] }); await R.turn(R.i + 1); },
  rGo: b => { const k = Review.rest.findIndex(x => x.id === +b.dataset.id); if (k >= 0) { Review.k = k; Review.draw(); } },
});

// ---------------------------------------------------------------- 파일을 옮기는 동안
const Job = {
  draw(j) {
    const el = $('#job');
    if (!j) { el.hidden = true; el.replaceChildren(); this.old = ''; return; }
    const key = JSON.stringify([j.state, j.done, j.bytes >> 22, j.note, j.now]); if (key === this.old) return; this.old = key;
    el.hidden = false;
    const run = j.state === 'run', pc = j.allBytes ? j.bytes / j.allBytes * 100 : j.total ? j.done / j.total * 100 : 0, r = j.result, bad = j.skipped.reduce((a, x) => a + x[1], 0);
    let text = '', more = '';
    if (run) text = [j.total ? `${n0(j.done)} / ${n0(j.total)}개` : j.done ? `${n0(j.done)}개` : '', j.allBytes ? `${sz(j.bytes)} / ${sz(j.allBytes)}` : '', j.speed ? `1초에 ${sz(j.speed)}` : '', j.eta ? `${span(j.eta)}쯤 남음` : ''].filter(Boolean).join(' · ');
    else {
      const T = { sort: () => [r.moved && `${n0(r.moved)}개를 옮겼습니다.`, r.copied && `${n0(r.copied)}개를 복사했습니다.`].filter(Boolean).join(' ') || '옮긴 파일이 없습니다.', undo: () => `${n0(r.back)}개를 원래 자리로 되돌렸습니다.`, compare: () => r.missing ? `백업에 없는 파일이 ${n0(r.missing)}개입니다.` : '모두 백업되어 있습니다.', keep: () => `${n0(r.copied)}개를 복사하고 원본과 대조했습니다.${r.left ? ` ${n0(r.left)}개가 남았습니다.` : ''}`, gather: () => r.n ? `${n0(r.n)}개를 모았습니다. 확인하신 뒤 직접 지우시면 됩니다.` : '모을 파일이 없습니다.', copyout: () => `${n0(r.copied)}개를 복사했습니다.` };
      text = j.state === 'fail' ? j.note : (j.state === 'stopped' ? '그만두었습니다. ' : '') + (Object.keys(r).length ? T[j.kind]() : '');
      if (bad) more = `<ul>${j.skipped.map(x => `<li>${esc(x[0])}: ${n0(x[1])}개는 그대로 두었습니다</li>`).join('')}</ul>`;
      if (j.kind === 'gather' && r.spots) more += r.spots.map((s, i) => `<p class="warn" style="margin-top:12px"><b>${esc(s.path)}</b><br>${n0(s.n)}개${s.bin ? '. 지우면 휴지통에 들어갑니다.' : '. 이 드라이브는 휴지통이 없어 지우면 바로 사라집니다.'}</p>`).join('');
    }
    const head = run ? j.title : j.state === 'fail' ? '끝내지 못했습니다' : j.state === 'stopped' ? '그만두었습니다' : { sort: '정리했습니다', undo: '되돌렸습니다', compare: '비교했습니다', keep: '복사했습니다', gather: '한 폴더로 모았습니다', copyout: '복사했습니다' }[j.kind];
    el.innerHTML = `<div role="dialog" aria-label="${head}"><h2>${head}</h2>${run ? `<div class="gauge"><i style="width:${pc}%"></i></div>` : ''}<p${run ? ' class="dim"' : ' style="margin-top:8px"'}>${text}</p>${run ? `<p class="dim small" style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${esc(j.note || j.now) || '&nbsp;'}</p>` : more}<div class="btns">${run ? '<button class="quiet" data-do="jobStop">그만두기</button>' : `${j.kind === 'gather' && r.spots?.length ? `<button class="quiet" data-do="jobEnd">닫기</button><button class="main" data-do="jobSpot">탐색기에서 열기</button>` : '<button class="main" data-do="jobEnd">확인</button>'}`}</div></div>`;
  },
};
Object.assign(Do, {
  jobStop: async () => { await post('job', { stop: 1 }); toast('하던 파일까지만 마치고 멈춥니다'); },
  jobEnd: async () => { await post('job'); Job.draw(null); await App.poll(); App.draw(true); },
  jobSpot: async () => { for (const s of App.s.job.result.spots) await post('spot', s); await Do.jobEnd(); },
});

// ---------------------------------------------------------------- 누르기와 자판
document.addEventListener('click', e => {
  const g = e.target.closest('[data-go]');
  if (g) { if ($('#box').open) $('#box').close(''); return go(g.dataset.go); }
  const m = e.target.closest('[data-month]');
  if (m) return go('list/all@' + m.dataset.month);
  const b = e.target.closest('[data-do]');
  if (b && b.tagName !== 'INPUT') { b.blur?.(); tryDo(Do[b.dataset.do])(b); }
});
document.addEventListener('change', e => {
  const t = e.target;
  if (t.dataset.do) return tryDo(Do[t.dataset.do])(t);
  if (t.id === 'from') tryDo(async () => { await post('keep', { from: +t.value || null }); App.draw(true); })();
  if (t.id === 'years') tryDo(async () => { await post('set', { old_years: +t.value }); App.draw(true); })();
});
document.addEventListener('keydown', e => {
  if (e.target.id === 'q' && e.key === 'Enter' && !e.isComposing) return e.target.value.trim() && go('list/find:' + encodeURIComponent(e.target.value.trim()));
  if (/^(INPUT|SELECT|TEXTAREA)$/.test(e.target.tagName) || $('#box').open || !$('#job').hidden) return;
  const k = e.key;
  if (Review.on) { if (k === 'Enter' && e.target.closest?.('button')) return; const f = { ArrowLeft: 'rDel', ArrowRight: 'rKeep', ArrowUp: 'rSwap', ArrowDown: 'rBack', Enter: 'rRest', Escape: 'rEnd' }[k]; if (f) { e.preventDefault(); if (!Review.busy) { Review.busy = true; tryDo(Do[f])().finally(() => Review.busy = false); } } return; }
  if (!$('#view').hidden) { const f = { ArrowLeft: 'vPrev', ArrowRight: 'vNext', Escape: 'vEnd' }[k]; if (f) { e.preventDefault(); Do[f](); } return; }
  if (k === 'Escape' && Views.list.grid?.on.size) return Views.list.grid.clear();
  if ((e.ctrlKey || e.metaKey) && k === 'a' && App.view === Views.list && Views.list.grid) { e.preventDefault(); const g = Views.list.grid; g.data.ids.forEach(i => g.on.add(i)); g.mark(); }
});
document.addEventListener('paste', e => { const f = [...(e.clipboardData?.files || [])].find(f => f.type.startsWith('image/')); if (f && !/^(INPUT|TEXTAREA)$/.test(e.target.tagName)) App.find(f); });
document.addEventListener('dragover', e => e.preventDefault());
document.addEventListener('drop', e => { e.preventDefault(); const f = e.dataTransfer?.files?.[0]; if (f && !e.target.closest('#drop')) App.find(f); });
Views.list.dirty = () => true;
App.start().catch(e => { main().innerHTML = `<div class="empty"><h1>sort를 열지 못했습니다</h1><p class="dim">${esc(e.message)}</p></div>`; });
