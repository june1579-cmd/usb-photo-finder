'use strict';
// 화면마다 한 덩어리. show(el, 주소의 뒷부분) 이 그리고, 필요하면 end() 가 정리한다.
const Views = {};
const main = () => $('#main');
const tools = h => { const t = $('#tools'); t.hidden = !h; t.innerHTML = h || ''; };
const foot = h => { const f = $('#foot'); f.hidden = !h; f.innerHTML = h || ''; };
const kindSeg = () => `<div class="seg" role="group" aria-label="종류">${[['all', '모두'], ['photo', '사진'], ['video', '영상']].map(([k, t]) => `<button data-do="kind" data-v="${k}" aria-pressed="${App.kind === k}">${t}</button>`).join('')}</div>`;
const findBox = (q = '') => `<label class="find">${LENS}<input type="search" id="q" placeholder="이름, 장소, 분류, 2025년 8월" aria-label="찾기" value="${esc(q)}"></label>`;
const working = () => { const l = App.s.look; return l.total && l.done < l.total; };

// ---------------------------------------------------------------- 처음 열었을 때
Views.setup = {
  async show(el) {
    tools(''); foot('');
    const { places } = await get('places');
    const row = p => `<label><input type="checkbox" name="p" value="${esc(p.path)}"${p.on || p.external && !p.backup && !places.some(x => x.external && x !== p) ? ' checked' : ''}><span><b>${esc(p.title)}</b><small>${esc(p.note)}</small></span>${p.used !== undefined ? `<span class="gauge" aria-hidden="true"><i style="width:${p.used}%"></i></span>` : ''}</label>`;
    const d = places.filter(p => p.drive), f = places.filter(p => !p.drive);
    el.innerHTML = `<div class="welcome"><div class="hello"><img src="/web/icon.svg" alt="sort"><div><h1>정리할 곳을 골라 주세요</h1><p class="dim">파일은 있는 자리에서 그대로 읽습니다. 가져오거나 복사하지 않고, 지우지도 않습니다.</p></div></div>
      <div class="pickers">${d.length ? d.map(row).join('') : '<p class="warn">연결된 외장하드가 보이지 않습니다. 꽂으면 여기에 나타납니다.</p>'}${d.length > 1 ? '<p class="small dim">백업해 둔 외장하드는 빼 두셨다가, 보관에서 백업한 곳으로 골라 주세요.</p>' : ''}</div>
      ${f.length ? `<div><h2>PC 안 폴더</h2><div class="pickers" style="margin-top:10px">${f.map(row).join('')}</div></div>` : ''}
      <div style="display:flex;gap:10px;flex-wrap:wrap"><button class="main" data-do="begin">시작하기</button><button class="quiet" data-do="addPick">다른 폴더 고르기</button></div></div>`;
    this.t = setInterval(async () => { const now = await get('places').catch(() => null); if (now && JSON.stringify(now.places.map(p => p.path)) !== JSON.stringify(places.map(p => p.path))) { clearInterval(this.t); this.show(el); } }, 4000);
  },
  end() { clearInterval(this.t); },
};
Object.assign(Do, {
  begin: async () => { const add = $$('[name=p]:checked').map(x => x.value); if (!add.length) return toast('정리할 곳을 하나 이상 골라 주세요'); await post('roots', { add }); go('all'); },
  addPick: async () => { const r = await post('roots', { pick: 1 }); if (r.n) { toast('폴더를 넣었습니다'); if (App.at === 'setup') go('all'); else App.poll(); } },
});

// ---------------------------------------------------------------- 분류
const SRC = { camera: '내가 찍은 것', got: '받은 사진', shot: '화면 캡처', saved: '저장한 그림' };
Views.all = {
  parts: ['base', 'cats', 'people'],
  async show(el) {
    const d = this.d = await get('home', { kind: App.kind });
    tools(kindSeg() + findBox() + '<button class="soft" data-do="photo">사진 한 장으로 찾기</button><span class="end"></span><button class="soft ink" data-go="list/all">시간순으로 보기</button><button class="soft" data-do="catEdit">분류 목록 고치기</button>');
    foot('');
    const l = App.s.look, busy = working(), left = busy ? `<p class="warn">얼굴과 장면을 살펴보는 중입니다. ${n0(l.done)}개를 마쳤고 ${n0(l.total - l.done)}개 남았습니다. 끝나는 대로 아래가 채워집니다.</p>` : '';
    const pl = d.places.slice(0, 4), top = Math.max(pl[0]?.n || 0, d.noplace, 1), all = d.src.reduce((a, s) => a + s[1], 0) || 1;
    const cnt = [[2, '단체 사진'], [1, '한 사람'], [0, '사람 없음']].filter(([k]) => d.counts[k]).map(([k, t]) => `<button class="link" data-go="list/count:${k}">${t} ${n0(d.counts[k])}</button>`).join('');
    el.innerHTML = `<div class="pad"><h1>${App.s.tabs.all ? '누구를, 무엇을, 어디서 찍었는지 나눠 두었습니다' : App.s.scan.phase ? '사진을 찾고 있습니다' : '사진과 영상이 보이지 않습니다'}</h1>${left}
      ${d.people.length ? `<section class="sec"><div class="cap"><h2>인물</h2><span class="dim small">${n0(d.peopleN)}명 · 이름을 붙이면 새 사진에도 적용됩니다</span>${cnt}${d.people.length > 8 ? '<button class="link" data-go="people">모두 보기</button>' : ''}</div><ul class="faces one">${d.people.slice(0, 8).map(faceCard).join('')}</ul></section>` : cnt ? `<section class="sec"><div class="cap"><h2>인물</h2>${cnt}</div></section>` : ''}
      ${d.cats.length ? `<section class="sec"><div class="cap"><h2>상황</h2><span class="dim small">${d.cats.length}가지</span></div><div class="tiles">${d.cats.map(c => `<button data-go="list/cat:${esc(encodeURIComponent(c.name))}">${pic(c.cover)}<span class="chip">${esc(c.name)} ${n0(c.n)}</span></button>`).join('')}</div></section>` : ''}
      <div class="two"><section class="sec"><div class="cap"><h2>장소</h2><span class="dim small">${n0(d.places.length)}곳</span>${d.places.length > 4 ? '<button class="link" data-do="places">모두 보기</button>' : ''}</div><ul class="rows">${pl.map(p => placeRow(p, top)).join('')}${d.noplace ? `<li class="none"><button data-go="list/place:-"><span>위치 정보 없음</span><i style="width:${d.noplace / top * 100}%"></i><b>${n0(d.noplace)}</b></button></li>` : ''}</ul></section>
      <section class="sec"><div class="cap"><h2>찍은 것과 받은 것</h2><span class="dim small">카메라 기록과 파일 이름으로 나눕니다</span></div><div class="split" role="img" aria-label="내가 찍은 것 ${Math.round(d.src[0][1] / all * 100)}퍼센트">${d.src.map((s, i) => s[1] ? `<span class="s${i}" style="flex:${s[1]} 1 0"></span>` : '').join('')}</div>
        <ul class="srcs">${d.src.map((s, i) => `<li><button data-go="list/src:${s[0]}"><span class="sw s${i}"></span><span>${SRC[s[0]]}</span><b>${n0(s[1])}</b></button></li>`).join('')}</ul>
        ${d.cams.length > 1 ? `<div><button class="link" data-do="cams">기기별로 보기 ${d.cams.length}대</button></div>` : ''}</section></div>
      ${d.err || d.cloud ? `<p class="small dim">${d.err ? `읽지 못한 파일이 ${n0(d.err)}개 있습니다. <button class="link" data-go="list/err">보기</button> ` : ''}${d.cloud ? `원드라이브에만 있고 PC에는 없는 파일 ${n0(d.cloud)}개는 건드리지 않았습니다.` : ''}</p>` : ''}</div>`;
  },
};
const faceCard = p => `<li><button class="pic" data-go="list/who:${p.key}" aria-label="${esc(p.name || '이름 없는 사람')} 사진 보기"><img src="/f/${p.face}" alt="" draggable="false"></button>${p.name ? `<span class="name">${esc(p.name)}</span>` : `<button class="name link" data-do="name" data-key="${p.key}" data-face="${p.face}">이름 붙이기</button>`}<small>${n0(p.n)}장</small></li>`;
const placeRow = (p, top) => `<li><button data-go="list/place:${esc(encodeURIComponent(p.name))}"><span>${esc(p.name)}</span><i style="width:${p.n / top * 100}%"></i><b>${n0(p.n)}</b></button></li>`;

Views.people = {
  parts: ['people'], tab: 'all',
  async show(el) {
    const d = await get('home', { kind: App.kind }), a = d.people.filter(p => p.name), b = d.people.filter(p => !p.name);
    tools('<button class="soft ink" data-go="all">분류로 돌아가기</button><h1>인물</h1>'); foot('');
    el.innerHTML = `<div class="pad">${a.length ? `<section class="sec"><div class="cap"><h2>이름 붙인 사람</h2><span class="dim small">${a.length}명</span></div><ul class="faces">${a.map(faceCard).join('')}</ul></section>` : ''}
      ${b.length ? `<section class="sec"><div class="cap"><h2>이름 없는 사람</h2><span class="dim small">이미 있는 이름을 적으면 그 사람과 합칩니다</span></div><ul class="faces">${b.map(faceCard).join('')}</ul></section>` : ''}</div>`;
  },
};
Object.assign(Do, {
  kind: b => { App.kind = b.dataset.v; App.draw(); },
  places: () => { const d = Views.all.d, top = d.places[0].n; ask({ title: '장소', ok: '', cancel: '닫기', wide: 640, body: `<ul class="rows">${d.places.map(p => placeRow(p, top)).join('')}</ul>` }); },
  cams: () => ask({ title: '찍은 기기', ok: '', cancel: '닫기', body: `<ul class="rows">${Views.all.d.cams.map(([c, n]) => `<li><button data-go="list/cam:${esc(encodeURIComponent(c))}"><span>${esc(c)}</span><i style="width:${n / Views.all.d.cams[0][1] * 100}%"></i><b>${n0(n)}</b></button></li>`).join('')}</ul>` }),
  async name(b) {
    const names = (await get('home')).people.filter(p => p.name).map(p => p.name), old = b.dataset.name || '';
    const r = await ask({ title: old ? '이름 고치기' : '이 사람의 이름', ok: '저장', body: `<div style="display:flex;gap:16px;align-items:center"><img src="/f/${b.dataset.face}" alt="" style="width:92px;height:92px;border-radius:50%;object-fit:cover"><input type="text" name="name" list="names" value="${esc(old)}" maxlength="40" placeholder="이름" autocomplete="off" autofocus><datalist id="names">${names.map(n => `<option value="${esc(n)}">`).join('')}</datalist></div><p class="dim small">이미 있는 이름을 적으면 두 묶음을 합칩니다.</p>` });
    if (!r?.name?.trim()) return;
    const k = await post('person', { do: 'name', key: b.dataset.key, name: r.name, face: b.dataset.one ? +b.dataset.face : undefined });
    toast(`${ro(r.name.trim())} 저장했습니다`);
    if (b.dataset.one) return Viewer.info();
    App.at.startsWith('list/who') && k.key ? go('list/who:' + k.key) : App.draw();
  },
});

// ---------------------------------------------------------------- 사진 목록
Views.list = {
  tab: 'all',
  async show(el, arg) {
    const [view, month] = arg.split('@'), i = view.indexOf(':'), q = view.startsWith('find:') ? decodeURIComponent(view.slice(5)) : '';
    this.view = view.startsWith('find:') ? 'find' : i < 0 ? view : view.slice(0, i) + ':' + decodeURIComponent(view.slice(i + 1));
    const d = this.d = await get('list', { view: this.view, q, kind: App.kind });
    const who = this.view.startsWith('who:') ? this.view.slice(4) : '', cat = this.view.startsWith('cat:') ? this.view.slice(4) : '';
    let acts = '';
    if (who) { const p = (await get('home')).people.find(p => p.key === who); this.who = p; if (p) acts = `<button class="soft" data-do="name" data-key="${p.key}" data-face="${p.face}" data-name="${esc(p.name)}">${p.name ? '이름 고치기' : '이름 붙이기'}</button><button class="soft ink" data-do="whoMore" data-key="${p.key}">더 보기</button>`; }
    if (this.view === 'err') acts = '<button class="soft" data-do="retry">다시 읽어 보기</button>';
    tools(`<button class="soft ink" data-go="${this.view === 'all' || this.view === 'find' || !history.state?.from ? 'all' : esc(history.state.from)}">돌아가기</button><h1>${esc(d.title)}</h1><span class="dim">${n0(d.n)}개 · ${sz(d.size)}${d.sub ? ' · ' + d.sub : ''}</span>${this.view === 'all' ? '<b id="when"></b>' : ''}<span class="end"></span>${this.view === 'find' ? findBox(q) : ''}${acts}${kindSeg()}`);
    this.bar([]);
    this.grid?.end();
    if (!d.n) { el.innerHTML = `<div class="empty"><h1>${q ? '맞는 사진이 없습니다' : '여기에는 사진이 없습니다'}</h1><p class="dim">${working() ? '아직 살펴보는 중이라 끝나면 더 나올 수 있습니다.' : q ? '낱말을 줄이거나 다르게 적어 보세요.' : ''}</p></div>`; return; }
    this.grid = new Grid(el, d, { open: i => Viewer.open(d, i, this), change: ids => this.bar(ids), seen: i => App.here(d.t[i]), top: App.tops[App.at] || 0 });
    if (month) { const [y, m] = month.split('-').map(Number), end = Date.UTC(y, m, 1) / 1000, k = d.t.findIndex(t => t < end); this.grid.go(k < 0 ? d.n - 1 : k); }
  },
  bar(ids) {
    const v = this.view;
    foot(ids.length ? `<p><b>${n0(ids.length)}개 골랐습니다</b><button class="link" data-do="unpick">풀기</button></p>
      ${v.startsWith('who:') ? '<button class="quiet" data-do="notme">이 사람 아님</button>' : ''}${v.startsWith('cat:') ? '<button class="quiet" data-do="catOut">이 분류에서 빼기</button>' : ''}
      <button class="quiet" data-do="pickMore">더 보기</button><button class="quiet" data-do="show">탐색기에서 보기</button><button class="main" data-do="markPick">지울 것으로 표시</button>` : '');
  },
  end() { this.grid?.end(); this.grid = null; App.here(0); },
};
const picked = () => [...(Views.list.grid?.on || [])];
Object.assign(Do, {
  unpick: () => Views.list.grid.clear(),
  show: async () => { const r = await post('reveal', { ids: picked() }); if (!r.n) toast('파일이 보이지 않습니다'); },
  async markPick() { const ids = picked(), r = await post('mark', { ids, on: true }); Views.list.grid.flag(ids, true); toast(`${n0(ids.length)}개를 지울 것으로 표시했습니다. 제거에서 한꺼번에 볼 수 있습니다`); App.marks(r.marks); },
  async notme() { await post('person', { do: 'not', key: Views.list.view.slice(4), ids: picked() }); toast('이 사람에서 뺐습니다'); App.draw(); },
  async catOut() { await post('cats', { fix: Views.list.view.slice(4), ids: picked(), yes: false }); toast('이 분류에서 뺐습니다'); App.draw(); },
  pickMore: b => menu(b, [
    ['지울 것 표시 풀기', tryDo(async () => { const ids = picked(); App.marks((await post('mark', { ids, on: false })).marks); Views.list.grid.flag(ids, false); })],
    ['다른 폴더로 복사', tryDo(() => post('copyout', { ids: picked() }).then(() => App.poll()))],
    ['찍은 날짜 정하기', tryDo(() => setDate(picked()))],
    ['분류에 넣기', tryDo(async () => {
      const { cats } = await get('cats');
      const r = await ask({ title: '어느 분류에 넣을까요', ok: '넣기', body: `<input type="text" name="cat" list="cl" placeholder="분류 이름" autofocus><datalist id="cl">${cats.map(c => `<option value="${esc(c.name)}">`).join('')}</datalist><p class="dim small">없는 이름을 적으면 새 분류를 만들고, 고른 사진과 비슷한 사진도 함께 모읍니다.</p>` });
      if (r?.cat?.trim()) { const have = cats.some(c => c.name === r.cat.trim()); await post('cats', have ? { fix: r.cat.trim(), ids: picked(), yes: true } : { make: r.cat, ids: picked() }); toast(`${r.cat.trim()}에 넣었습니다`); Views.list.grid.clear(); }
    })],
  ]),
  whoMore: b => { const p = Views.list.who; menu(b, [p.name ? ['이름 지우기', tryDo(async () => { await post('person', { do: 'forget', key: p.key }); go('people'); })] : ['모르는 사람이라 숨기기', tryDo(async () => { await post('person', { do: 'hide', key: p.key }); go('people'); })]]); },
  async retry() { await post('set', { retry: 1 }); toast('다시 읽어 보겠습니다'); go('all'); },
});
async function setDate(ids, t) {
  const v = new Date((t || Date.now() / 1000 + 32400) * 1000).toISOString();
  const r = await ask({ title: ids.length > 1 ? `${n0(ids.length)}개의 찍은 날짜` : '찍은 날짜', ok: '저장', body: `<div style="display:flex;gap:10px"><input type="date" name="d" value="${v.slice(0, 10)}" max="${new Date().getFullYear() + 1}-01-01"><input type="text" name="h" value="${v.slice(11, 16)}" pattern="[0-2]?\\d:[0-5]\\d" style="width:90px" aria-label="시각"></div><p class="dim small">사진 파일은 바꾸지 않습니다. 정리할 폴더를 정할 때 이 날짜를 씁니다.</p>` });
  if (!r?.d) return false;
  await post('when', { ids, t: Date.parse(`${r.d}T${(r.h || '12:00').padStart(5, '0')}:00Z`) / 1000 });
  toast('날짜를 저장했습니다');
  return true;
}

// ---------------------------------------------------------------- 정렬
Views.sort = {
  parts: ['base', 'sort'],
  async show(el, arg) {
    const what = arg || 'files', d = this.d = await get('sort');
    const seg = (k, t) => `<button data-do="by" data-v="${k}" aria-pressed="${d.by === k}">${t}</button>`;
    tools(`<div class="seg" role="group" aria-label="폴더 만드는 기준">${seg('month', '연-월 폴더')}${seg('event', '이벤트 폴더')}${seg('person', '인물 폴더')}</div><span class="dim">정리할 곳</span><b>${esc(d.base)}</b><button class="soft" data-do="base">바꾸기</button><span class="end"></span><label class="tick"><input type="checkbox" data-do="copyOnly"${d.copy ? ' checked' : ''}>옮기지 않고 복사만 하기</label>`);
    const off = d.dirs.filter(x => !x.on), named = off.filter(x => x.named);
    const head = d.out ? `${n0(d.out)}개가 ${d.by === 'month' ? '날짜 폴더' : d.by === 'event' ? '이벤트 폴더' : '인물 폴더'} 밖에 있습니다` : d.by === 'person' && !App.s.rev.people ? '얼굴을 먼저 살펴봐야 합니다' : '모두 제자리에 있습니다';
    const tabs = d.out ? `<div class="seg" role="group" aria-label="보기">${[['files', `옮길 파일 ${n0(d.move)}`], ['dirs', `폴더 고르기 ${d.dirs.length - off.length}/${d.dirs.length}`], ['doubt', `날짜 확인 ${n0(d.doubt)}`]].map(([k, t]) => `<button data-go="sort/${k}" aria-pressed="${k === what}">${t}</button>`).join('')}</div>` : '';
    const body = !d.out ? `<p class="dim">${d.by === 'person' ? '이름을 붙인 사람의 사진만 폴더로 나눕니다.' : '새 사진이 들어오면 여기에 나타납니다.'}</p>` : await this[what](d);
    el.innerHTML = `<div class="pad"><div class="cols"><section class="sec" style="gap:16px"><div class="lead"><div><h1>${head}</h1><p>지금 보시는 것은 미리보기입니다. 옮기기를 누르기 전까지 파일은 그대로 있습니다.</p></div></div>${tabs}
      ${what === 'files' && named.length ? `<p class="warn">이름을 지어 두신 폴더 ${named.length}곳은 그대로 둡니다: ${named.slice(0, 3).map(x => esc(x.path)).join(', ')}${named.length > 3 ? ' 등' : ''}. <button class="link" data-go="sort/dirs">폴더 고르기</button></p>` : ''}${body}</section>
      <aside class="panel"><h2>정리하면 이렇게 됩니다</h2>${this.months(d)}</aside></div></div>`;
    foot(`<p>${d.move ? `<b>${n0(d.move)}개</b>${n0(d.goals)}개 폴더로 ${d.copy ? '복사합니다. 원본은 그대로 둡니다.' : d.far ? `옮깁니다. ${d.farLetters.join(', ')}에 있는 ${n0(d.far)}개는 다른 드라이브라 복사만 합니다.` : '옮깁니다. 옮긴 뒤에도 한 번에 되돌릴 수 있습니다.'}` : '<span class="dim">옮길 파일이 없습니다.</span>'}</p>
      ${d.last ? '<button class="quiet" data-do="undo" data-kind="sort">마지막 정리 되돌리기</button>' : ''}<button class="main" data-do="sortRun"${d.move && d.baseOn ? '' : ' disabled'}>${d.copy ? '복사하기' : '옮기기'}</button>`);
  },
  files(d) {
    if (!d.total) return `<p class="dim">${d.doubt ? '날짜를 아는 파일은 모두 제자리에 있습니다.' : '골라 두신 폴더에는 옮길 파일이 없습니다.'}</p>`;
    return `<table><thead><tr><th style="width:40%">파일</th><th style="width:26%">지금 있는 곳</th><th style="width:16%">옮길 폴더</th><th style="width:18%">날짜를 찾은 곳</th></tr></thead><tbody id="more" data-path="sort">${d.rows.map(this.row).join('')}</tbody></table>${d.total > d.rows.length ? '<button class="soft ink" data-do="more" style="align-self:flex-start">더 보기</button>' : ''}`;
  },
  row: r => `<tr><td><div class="file"><button class="pic" data-do="one" data-id="${r.id}" aria-label="크게 보기">${pic(r.id, r.name.split('.').pop())}</button><span><b>${esc(r.name)}</b>${r.note ? `<small>${r.note}</small>` : ''}</span></div></td><td class="dim small">${esc(r.from)}</td><td class="goal">${esc(r.goal)}</td><td class="small">${r.how}</td></tr>`,
  dirs(d) {
    return `<p class="dim small">체크한 폴더의 파일만 옮깁니다. '제주 여행'처럼 이름을 지어 두신 폴더는 처음에 빼 두었습니다.</p><table><thead><tr><th style="width:44px"></th><th>폴더</th><th style="width:150px"></th><th class="num" style="width:90px">파일</th></tr></thead><tbody>${d.dirs.map(x => `<tr><td><input type="checkbox" data-do="dir" data-key="${esc(x.key)}"${x.on ? ' checked' : ''} aria-label="${esc(x.path)}"></td><td><b>${esc(x.path)}</b></td><td>${x.named ? '<span class="chip wash">이름 지은 폴더</span>' : ''}</td><td class="num"><b>${n0(x.n)}</b></td></tr>`).join('')}</tbody></table>`;
  },
  async doubt() {
    const d = await get('doubt'), g = d.rows;
    if (!d.total) return '<p class="dim">날짜를 확인할 파일이 없습니다.</p>';
    return `<div class="lead"><div><p style="margin:0">찍은 날짜를 알 수 없는 파일입니다. 정하기 전까지 옮기지 않습니다. 파일은 바꾸지 않고 이 프로그램에만 적어 둡니다.</p></div><button class="soft" data-do="acceptAll">제안대로 ${n0(d.total)}개 모두 받기</button></div>
      <table><thead><tr><th style="width:42%">파일</th><th style="width:30%">제안하는 날짜</th><th style="width:28%"></th></tr></thead><tbody id="more" data-path="doubt">${g.map(this.doubtRow).join('')}</tbody></table>${d.total > g.length ? '<button class="soft ink" data-do="more" style="align-self:flex-start">더 보기</button>' : ''}`;
  },
  doubtRow: r => `<tr><td><div class="file"><button class="pic" data-do="one" data-id="${r.id}" aria-label="크게 보기">${pic(r.id, r.name.split('.').pop())}</button><span><b>${esc(r.name)}</b><small>${esc(r.from)}</small></span></div></td><td><b>${r.guess}</b><small class="dim" style="display:block">${r.by}${r.why.includes('시계') ? ' · ' + r.why : ''}</small></td><td><div style="display:flex;flex-wrap:wrap;gap:8px;justify-content:flex-end"><button class="soft" data-do="accept" data-id="${r.id}">이 날짜로</button><button class="soft ink" data-do="when" data-id="${r.id}" data-t="${r.t}">직접 정하기</button></div></td></tr>`,
  months(d) {
    if (!d.months.length) return '<p class="dim small">옮길 파일이 없습니다.</p>';
    const m = d.months.slice(0, 9), rest = d.months.slice(9), top = Math.max(...m.map(x => x[1] + x[2]));
    return `<p class="dim small">연한 색은 이미 있는 파일, 주황은 새로 들어갈 파일입니다.</p><ul class="months${d.by === 'month' ? '' : ' wide'}">${m.map(([k, a, b]) => `<li><b title="${esc(k)}">${esc(k)}</b><span><i style="width:${a / top * 100}%"></i><i style="width:${b / top * 100}%"></i></span><b class="num">+${n0(b)}</b></li>`).join('')}</ul>
      ${rest.length ? `<p style="display:flex;justify-content:space-between"><span>다른 폴더 ${rest.length}개</span><b>+${n0(rest.reduce((a, x) => a + x[2], 0))}</b></p>` : ''}${d.doubt ? `<p class="warn"><b>날짜 모름 ${n0(d.doubt)}개</b><br>옮기지 않고 그대로 둡니다. 날짜를 정해 주시면 함께 옮깁니다. <button class="link" data-go="sort/doubt">날짜 확인</button></p>` : ''}`;
  },
};
Object.assign(Do, {
  by: async b => { await post('sort', { by: b.dataset.v }); App.draw(); },
  base: async () => { await post('sort', { base: 'pick' }); App.draw(); },
  copyOnly: async b => { await post('sort', { copy: b.checked }); App.draw(); },
  dir: async b => { await post('sort', { dirs: { [b.dataset.key]: b.checked } }); App.draw(true); },
  async more(b) { const t = $('#more'), d = await get(t.dataset.path, { from: t.rows.length }); t.insertAdjacentHTML('beforeend', d.rows.map(t.dataset.path === 'sort' ? Views.sort.row : Views.sort.doubtRow).join('')); if (t.rows.length >= d.total) b.remove(); },
  accept: async b => { await post('when', { accept: 'some', ids: [+b.dataset.id] }); App.draw(true); },
  async acceptAll() { const r = await ask({ title: '제안한 날짜를 모두 받을까요', ok: '모두 받기', body: '<p>앞뒤 사진, 폴더 이름, 수정한 날짜로 짐작한 날짜입니다. 파일은 바뀌지 않고, 나중에 사진을 크게 보며 고칠 수 있습니다.</p>' }); if (r) { const n = await post('when', { accept: 'all' }); toast(`${n0(n.n)}개의 날짜를 정했습니다`); go('sort'); } },
  when: async b => { if (await setDate([+b.dataset.id], +b.dataset.t)) App.draw(true); },
  one: b => Viewer.open({ ids: [+b.dataset.id], d: [0], m: [0], n: 1 }, 0),
  async sortRun() {
    const d = Views.sort.d, on = d.dirs.filter(x => x.on);
    const r = await ask({ title: `${n0(d.move)}개를 ${d.copy ? '복사할까요' : '옮길까요'}`, ok: d.copy ? '복사하기' : '옮기기', body: `<p><b>${esc(d.base)}</b> 안의 폴더 ${n0(d.goals)}개로 ${d.copy ? '복사합니다.' : '옮깁니다.'} 같은 이름이 있어도 덮어쓰지 않습니다.${d.far && !d.copy ? ` ${d.farLetters.join(', ')}에 있는 ${n0(d.far)}개는 다른 드라이브라 복사만 하고 원본은 그대로 둡니다.` : ''}</p><div><b class="small">파일을 가져올 폴더</b><ul class="small dim" style="max-height:180px;overflow:auto">${on.slice(0, 40).map(x => `<li>${esc(x.path)} · ${n0(x.n)}개</li>`).join('')}${on.length > 40 ? `<li>그 밖에 ${on.length - 40}곳</li>` : ''}</ul></div>` });
    if (r) { await post('sort/run'); App.poll(); }
  },
  async undo(b) { const r = await ask({ title: b.dataset.kind === 'sort' ? '마지막 정리를 되돌릴까요' : '모으기 전으로 되돌릴까요', ok: '되돌리기', body: '<p>옮긴 파일을 원래 폴더로 다시 옮깁니다. 복사한 파일은 그대로 둡니다.</p>' }); if (r) { await post('undo', { kind: b.dataset.kind }); App.poll(); } },
});

// ---------------------------------------------------------------- 보관
Views.keep = {
  parts: ['base', 'keep'], use: 'kind',
  async show(el) {
    const d = this.d = await get('keep', { use: this.use }), roots = App.s.roots;
    tools(`<span class="dim">원본</span><select id="from" aria-label="원본">${roots.length > 1 ? `<option value="">정리하는 곳 모두</option>` : ''}${roots.map(r => `<option value="${r.id}"${d.from === r.id ? ' selected' : ''}>${esc(r.title)}</option>`).join('')}</select><svg width="54" height="14" viewBox="0 0 54 14" fill="none" stroke="var(--phone)" stroke-width="3" aria-hidden="true"><path d="M0 7h42" stroke-dasharray="7 6"/><path d="M41 2l7 5-7 5"/></svg><span class="dim">백업</span><button class="soft ink" data-do="backup">${d.to ? esc(d.to.path) : '고르기'} <span class="caret"></span></button>${d.to ? `<button class="soft" data-do="compare"${d.to.on ? '' : ' disabled'}>${d.ready ? '다시 비교' : '비교하기'}</button>` : ''}<span class="end dim small">${d.at ? '마지막 비교 ' + day(d.at) : ''}</span>`);
    const top = d.rows[0]?.size || 1, sum = d.usage.reduce((a, x) => a + x.size, 0);
    const left = !d.to ? `<div><h1>백업해 두신 곳을 골라 주세요</h1><p class="dim">두 곳을 내용으로 견주어, 백업에 빠진 파일을 알려 드립니다.</p></div><div><button class="main" data-do="backup">백업한 곳 고르기</button></div>`
      : !d.ready ? `<div><h1>${d.to.on ? '아직 비교하지 않았습니다' : '백업 드라이브가 연결되어 있지 않습니다'}</h1><p class="dim">${d.to.on ? '이름이나 폴더가 달라도 내용이 같으면 백업된 것으로 봅니다.' : esc(d.to.path) + '이 있는 드라이브를 꽂아 주세요.'}</p></div>${d.to.on ? '<div><button class="main" data-do="compare">비교하기</button></div>' : ''}`
      : `<div><h1>${d.n ? `${n0(d.n)}개는 백업이 없습니다` : `${n0(d.all)}개 모두 백업되어 있습니다`}</h1><p class="dim">이름이나 폴더가 달라도 내용이 같으면 백업된 것으로 봅니다.</p></div>${d.n ? `<table><thead><tr><th style="width:36%">빠진 파일이 있는 폴더</th><th style="width:15%">종류</th><th class="num" style="width:14%">개수</th><th style="width:35%;padding-left:20px">용량</th></tr></thead><tbody>${d.rows.slice(0, 200).map(r => `<tr><td style="height:52px"><b>${esc(r.name)}</b> <span class="dim small">${r.drive}</span></td><td class="dim">${r.kind}</td><td class="num"><b>${n0(r.n)}개</b></td><td style="padding-left:20px"><div class="bar"><i style="width:${Math.max(1.5, r.size / top * 100)}%"></i><span>${sz(r.size)}</span></div></td></tr>`).join('')}</tbody></table>` : ''}`;
    el.innerHTML = `<div class="pad"><div class="cols keep"><section class="sec" style="gap:18px">${left}</section><aside class="sec"><div class="lead"><div style="flex:1 1 200px"><h2>무엇이 자리를 차지하나</h2><p class="small" style="margin:2px 0 0">사진과 영상 ${sz(sum)}</p></div><div class="seg" role="group" aria-label="나누는 기준">${[['kind', '종류'], ['year', '연도'], ['dir', '폴더']].map(([k, t]) => `<button data-do="use" data-v="${k}" aria-pressed="${this.use === k}">${t}</button>`).join('')}</div></div><div class="map" id="map"></div>${d.big ? `<p style="display:flex;align-items:center;justify-content:space-between;gap:12px" class="small"><span>1GB 넘는 영상 ${n0(d.big)}개를 따로 볼 수 있습니다.</span><button class="soft" data-go="cut/big">큰 동영상 보기</button></p>` : ''}</aside></div></div>`;
    this.map(d.usage);
    foot(d.ready ? `<p>${d.n ? `<b>${n0(d.n)}개 · ${sz(d.size)}</b>${esc(d.to.path.slice(0, 2))}로 복사한 뒤 원본과 하나씩 대조합니다. ${sz(d.to.free)} 남아 있습니다.` : '<span class="dim">빠진 파일이 없습니다.</span>'}</p>${d.n ? `<button class="quiet" data-do="csv" data-what="keep">목록 저장</button><button class="main" data-do="keepRun"${d.to.on ? '' : ' disabled'}>복사하고 대조하기</button>` : ''}` : '');
  },
  map(use) {
    const m = $('#map'); if (!m || !use.length) return;
    let u = use.slice(0, 9); const rest = use.slice(9);
    if (rest.length) u.push({ name: `그 밖 ${rest.length}가지`, n: rest.reduce((a, x) => a + x.n, 0), size: rest.reduce((a, x) => a + x.size, 0), video: false, low: true });
    const W = m.clientWidth, H = m.clientHeight;
    m.innerHTML = treemap(u, W, H).map((x, i) => { const w = x.w / 100 * W, h = x.h / 100 * H, c = x.low ? 3 : x.video ? (i ? 1 : 0) : i > 5 ? 3 : 2; return `<button class="m${c}"${x.low ? '' : ` data-go="list/use:${esc(encodeURIComponent(this.use + ':' + x.name))}"`} title="${esc(x.name)} · ${n0(x.n)}개 · ${sz(x.size)}" style="left:${x.l}%;top:${x.t}%;width:calc(${x.w}% - 3px);height:calc(${x.h}% - 3px)">${w > 64 && h > 34 ? `<b style="font-size:${w > 170 && h > 90 ? 19 : 15}px;white-space:${w > 110 ? 'nowrap' : 'normal'}">${esc(x.name)}</b>${h > 56 ? `<span>${sz(x.size)}</span>` : ''}` : ''}</button>`; }).join('');
  },
};
Object.assign(Do, {
  use: b => { Views.keep.use = b.dataset.v; App.draw(true); },
  async backup() {
    const d = Views.keep.d;
    const r = await ask({ title: '백업해 두신 곳', ok: '고르기', more: '<button class="quiet" value="pick">다른 폴더 고르기</button>', body: `<div class="pickers">${d.drives.map((v, i) => `<label><input type="radio" name="to" value="${esc(v.root)}"${i ? '' : ' checked'} style="width:18px;height:18px"><span><b>${esc(v.title)}</b><small>${sz(v.free)} 남음${v.kind === 'stick' ? ' · 지우면 휴지통에 들어가지 않는 곳' : ''}</small></span></label>`).join('') || '<p class="warn">고를 수 있는 다른 드라이브가 보이지 않습니다. 백업한 외장하드를 꽂거나 폴더를 직접 골라 주세요.</p>'}</div><p class="dim small">드라이브 전체를 견줍니다. 백업이 한 폴더에만 있으면 그 폴더를 골라 주세요.</p>` });
    if (!r) return;
    const to = r.value === 'pick' ? 'pick' : r.to;
    if (!to) return;
    const k = await post('keep', { to });
    if (k.to && k.to.on && !k.ready) await post('compare');
    App.poll(); App.draw();
  },
  compare: async () => { await post('compare'); App.poll(); },
  keepRun: async () => { await post('keep/run'); App.poll(); },
  csv: async b => { const r = await post('csv', { what: b.dataset.what }); toast(`바탕 화면에 저장했습니다: ${r.path.split(/[\\/]/).pop()}`); },
});

// ---------------------------------------------------------------- 제거
const CUT = {
  exact: ['내용이 완전히 같은 파일', '날짜 폴더에 있는 쪽을 남기고 나머지를 미리 지울 것으로 표시해 두었습니다. 더 남기고 싶은 것을 누르면 몇 개든 남길 것이 됩니다.'],
  near: ['크기만 다른 같은 사진', '크기가 크고 촬영 정보가 많은 쪽을 미리 남길 것으로 골라 두었습니다. 더 남기고 싶은 사진을 누르면 몇 장이든 남길 것이 됩니다.'],
  burst: ['연속 촬영', '30초 안에 찍은 거의 같은 사진을 묶고, 가장 선명한 사진을 미리 남길 것으로 골라 두었습니다. 더 남기고 싶은 사진을 누르면 몇 장이든 남길 것이 됩니다.'],
  dark: ['흐리거나 어두운 사진', '점수가 낮은 것부터 보여 드립니다. 일부러 흐리게 찍은 사진이나 밤 사진도 있을 수 있으니, 지울 것만 눌러서 표시해 주세요.'],
  big: ['1GB 넘는 영상', '지우기 아까운 영상은 컷박스로 보내 필요한 부분만 남기거나 용량을 줄일 수 있습니다.'],
  old: ['오래된 화면 캡처와 문서', '계약서나 보증서처럼 남겨야 하는 것도 있을 수 있으니, 지울 것만 눌러서 표시해 주세요.'],
};
const paired = k => k === 'exact' || k === 'near' || k === 'burst', unit = (k, n) => n0(n) + (k === 'burst' ? '장' : '개');
Views.cut = {
  parts: ['base', 'exact', 'near', 'cats'], order: 'size', used: 0,
  dirty() { return Date.now() - this.used < 12000; },                  // 고르고 있는 동안에는 저절로 다시 그리지 않는다. 사진이 움직이면 엉뚱한 것을 누르게 된다
  async show(el, arg) {
    const kind = CUT[arg] ? arg : this.kind || 'exact', same = kind === this.kind && !!$('#list', el);
    const d = this.d = await get('cut', { kind, order: this.order, n: Math.max(30, same ? this.n : 0) });
    this.kind = kind;
    tools('');
    const two = paired(kind), me = d.kinds.find(k => k.key === kind), t = CUT[kind];
    const acts = !me.n ? '' : two ? `<button class="soft" data-go="review/${kind}">한 장씩 크게 보기</button><button class="soft ink" data-do="cutFree">표시 풀기</button>`
      : (kind === 'big' ? `<div class="seg" role="group" aria-label="순서">${[['size', '큰 순서'], ['long', '긴 순서'], ['date', '오래된 순서']].map(([k, n]) => `<button data-do="order" data-v="${k}" aria-pressed="${this.order === k}">${n}</button>`).join('')}</div>` : kind === 'old' ? `<select id="years" aria-label="얼마나 오래된 것">${[1, 2, 3, 5].map(y => `<option value="${y}"${d.years === y ? ' selected' : ''}>${y}년 넘은 것</option>`).join('')}</select>` : '') + '<button class="soft ink" data-do="cutMore">모두 표시하거나 풀기</button>';
    const wait = !me.n && (working() || App.s.scan.phase) && kind !== 'big';
    el.innerHTML = `<div class="cut"><nav class="kinds" aria-label="지울 후보 종류">${d.kinds.map(k => `<button data-go="cut/${k.key}"${k.key === kind ? ' aria-current="true"' : ''}><span><b>${k.name}</b><small>${sz(k.size)}${k.pre && k.n ? ' · 미리 표시됨' : ''}</small></span><strong>${n0(k.n)}</strong></button>`).join('')}</nav>
      <section style="min-width:0"><div class="lead" style="margin-bottom:18px"><div><h1>${t[0]} ${n0(me.n)}개</h1><p>${me.n ? t[1] : wait ? '아직 살펴보는 중입니다. 찾는 대로 여기에 나타납니다.' : '찾은 것이 없습니다.'}</p></div><div class="acts">${acts}</div></div>
      <div id="list">${two ? '' : kind === 'big' && me.n ? '<table><thead><tr><th style="width:46%">영상</th><th style="width:26%">용량</th><th class="num" style="width:28%">할 일</th></tr></thead><tbody id="rows"></tbody></table>' : me.n ? '<div class="cards" id="rows"></div>' : ''}</div><div id="edge" style="height:1px"></div></section></div>`;
    this.n = 0; this.add(d);
    this.eye = new IntersectionObserver(async e => { if (e[0].isIntersecting && !this.wait && this.n < this.d.total) { this.wait = true; try { this.add(await get('cut', { kind, order: this.order, from: this.n })); } finally { this.wait = false; } } }, { root: main(), rootMargin: '900px' });
    this.eye.observe($('#edge'));
    this.bar();
  },
  add(d) {
    const g = d.groups || d.rows, list = $('#list');
    this.n += g.length;
    if (d.groups) { const k = list.children.length; list.insertAdjacentHTML('beforeend', g.map(x => this.group(x)).join('')); [...list.children].slice(k).forEach(nextStep); }
    else $('#rows')?.insertAdjacentHTML('beforeend', g.map(x => this.kind === 'big' ? this.video(x) : this.single(x)).join(''));
  },
  group(g) {
    return `<div class="group" data-g="${g.key}"><div><h3>${g.title}</h3><span class="dim small">${g.note}</span><span class="act"></span></div><div class="cards${this.kind === 'burst' ? ' little' : ''}">${g.items.map(x => this.choice(x)).join('')}</div></div>`;
  },
  // 묶음 안의 사진: 누르면 남길 것이 되고, 아래 단추로 지울 것으로도 정한다
  choice(x) {
    const name = `<button data-do="see" data-id="${x.id}" data-k="${+x.video}"><b>${x.title || esc(x.name)}</b></button>`;
    const txt = x.sharp !== undefined ? `${name}<span class="sharp">선명도 ${x.sharp}<span><i class="${x.sharp < 60 ? 'low' : ''}" style="width:${x.sharp}%"></i></span></span>${x.line}` : `${name}${x.line}<br>${x.drive !== 'D:' || this.kind === 'exact' ? x.drive + '\\' : ''}${esc(x.dir)}`;
    return `<div class="card ${x.keep ? 'keep' : x.del ? 'del' : ''}" data-id="${x.id}" data-was="${x.pre ? 'del' : ''}"><button class="shot" data-do="pick" aria-pressed="${x.keep}" aria-label="남길 것으로 고르기: ${esc(x.name)}">${pic(x.id, x.name, x.line?.includes('화면 캡처') ? 'whole' : '')}${x.best ? '<span class="chip">추천</span>' : ''}</button><span class="pick" role="group" aria-label="${esc(x.name)}"><button data-do="pick" data-v="keep" aria-pressed="${x.keep}">남길 것</button><button data-do="pick" data-v="del" aria-pressed="${x.del}">지울 것</button></span><span class="txt">${txt}</span></div>`;
  },
  // 묶음이 없는 사진: 누르면 지울 것으로 표시하거나 푼다
  single(x) {
    return `<div class="card ${x.del ? 'del' : ''}" data-id="${x.id}"><button class="shot" data-do="mark" data-id="${x.id}" aria-pressed="${x.del}">${pic(x.id, x.name)}<span class="chip">${x.del ? '지울 것' : '후보'}</span><span class="dot">${TICK}</span></button><span class="txt"><button data-do="see" data-id="${x.id}" data-k="0"><b>${esc(x.name)}</b></button>${[x.tag, x.date, x.size].filter(Boolean).join(' · ')}<br>${x.drive !== 'D:' ? x.drive + '\\' : ''}${esc(x.dir)}</span></div>`;
  },
  video(x) {
    return `<tr class="card-row" data-id="${x.id}"><td><div class="file"><button class="pic wide" data-do="see" data-id="${x.id}" data-k="1" aria-label="보기">${pic(x.id, x.name)}${x.len ? `<span class="chip">${x.len}</span>` : ''}</button><span><b>${esc(x.name)}</b><small>${[x.date, x.place].filter(Boolean).join(' · ')}</small><small>${x.drive}\\${esc(x.dir)}</small></span></div></td><td style="padding-right:20px"><div class="bar"><i style="width:${x.part}%"></i><b>${x.size}</b></div></td><td><div style="display:flex;flex-wrap:wrap;gap:8px;justify-content:flex-end"><button class="soft" data-do="cutbox" data-id="${x.id}">컷박스로 열기</button><button class="soft ink" data-do="mark" data-id="${x.id}" aria-pressed="${x.del}">${x.del ? '표시 풀기' : '지울 것으로'}</button></div></td></tr>`;
  },
  // 정한 것을 이미 그려 둔 화면에 옮긴다. states 는 [[번호, 'keep' | 'del' | ''], …]
  paint(states) {
    const at = new Map($$('#list [data-id].card, #list tr[data-id]').map(c => [+c.dataset.id, c])), gs = new Set();
    for (const [i, s] of states) {
      const c = at.get(+i), on = s === 'del'; if (!c) continue;
      if (c.tagName === 'TR') { const b = $('[data-do=mark]', c); b.setAttribute('aria-pressed', on); b.textContent = on ? '표시 풀기' : '지울 것으로'; continue; }
      c.classList.toggle('keep', s === 'keep'); c.classList.toggle('del', on);
      const g = c.closest('.group'), shot = $('.shot', c);
      shot.setAttribute('aria-pressed', g ? s === 'keep' : on);
      if (g) { $$('.pick button', c).forEach(b => b.setAttribute('aria-pressed', b.dataset.v === s)); gs.add(g); } else $('.chip', shot).textContent = on ? '지울 것' : '후보';
    }
    gs.forEach(nextStep);
  },
  async sync() { const d = await get('cut', { kind: this.kind, order: this.order, n: Math.max(30, this.n) }); this.paint((d.groups ? d.groups.flatMap(g => g.items) : d.rows).map(x => [x.id, x.keep ? 'keep' : x.del ? 'del' : ''])); },
  bar() {
    const m = App.s.marks, rest = paired(this.kind) && this.d?.total;          // 목록을 어디까지 내렸든 늘 누를 수 있게 아래에 둔다
    foot(`<p style="flex-basis:250px"><b>지울 것 ${n0(m.n)}개 · ${sz(m.size)}</b>지우는 일은 탐색기에서 직접 하시면 됩니다.${m.nobin ? ` <span class="chip wash">휴지통에 들어가지 않는 파일 ${n0(m.nobin)}개</span>` : ''}</p>${rest ? '<button class="quiet todo" data-do="restAll">남길 것 이외 모두 지울 것으로 표시</button>' : ''}${this.d?.last ? '<button class="quiet" data-do="undo" data-kind="gather">모으기 되돌리기</button>' : ''}${m.n ? '<button class="quiet" data-do="csv" data-what="cut">목록 저장</button><button class="quiet" data-do="gather">한 폴더로 모으기</button>' : ''}<button class="main" data-do="folders"${m.n ? '' : ' disabled'}>탐색기에서 열기</button>`);
  },
  end() { this.eye?.disconnect(); },
};
// 묶음마다 다음에 할 일 하나: 고르기, 나머지 표시하기, 표시 풀기
function nextStep(g) {
  const all = $$('.card', g).length, keep = $$('.card.keep', g).length, del = $$('.card.del', g).length, left = all - keep - del, k = Views.cut.kind;
  $('.act', g).innerHTML = keep && left ? `<button class="soft" data-do="rest">나머지 ${unit(k, left)}${k === 'burst' ? '은' : '는'} 지울 것으로</button>` : del && !left ? '<button class="soft ink" data-do="unrest">지울 것 표시 풀기</button>' : keep ? '' : `<span class="dim small">남길 ${k === 'burst' ? '사진' : '것'}을 누르세요</span>`;
}
// 누른 차례대로 하나씩 보낸다. 빨리 눌러도 화면과 기록이 어긋나지 않는다
const inTurn = f => { let last = Promise.resolve(); return (...a) => { const run = () => f(...a); return last = last.then(run, run); }; };
const cutSend = async a => { const V = Views.cut; V.used = Date.now(); const r = await post('mark', { kind: V.kind, ...a }); App.marks(r.marks); if (App.view === V) { if (r.states) V.paint(r.states); else await V.sync(); } if (r.swapped) toast('하나는 남아야 해서 다른 것을 남길 것으로 바꿨습니다'); return r; };
Object.assign(Do, {
  order: b => { Views.cut.order = b.dataset.v; App.draw(true); },
  mark: inTurn(async b => { await cutSend({ ids: [+b.dataset.id], on: b.getAttribute('aria-pressed') !== 'true' }); }),
  pick: inTurn(async b => {
    const c = b.closest('.card'), now = c.classList.contains('keep') ? 'keep' : c.classList.contains('del') ? 'del' : '', want = b.dataset.v || 'keep';
    const to = now !== want ? want : want === 'keep' ? c.dataset.was : '';                     // 남길 것을 다시 누르면 누르기 전으로 돌아간다
    if (to === 'keep') c.dataset.was = now;
    await cutSend({ set: [[+c.dataset.id, to]] });
  }),
  rest: inTurn(async b => { await cutSend({ rest: 1, group: +b.closest('.group').dataset.g }); }),
  unrest: inTurn(async b => { await cutSend({ clear: 'del', group: +b.closest('.group').dataset.g }); }),
  restAll: inTurn(async () => {
    const k = Views.cut.kind, it = k === 'exact' ? '것' : '사진', to = k === 'burst' ? '을' : '를', d = await post('mark', { kind: k, rest: 1, dry: 1 });
    let mine = false;
    if (d.auto[1]) {                                                          // 직접 보지 않은 묶음까지 표시하게 되면 몇 묶음인지 먼저 보여 준다
      const r = await ask({
        title: '남길 것 이외 모두 지울 것으로 표시', ok: `모두 표시 · ${unit(k, d.n)}`, cancel: '닫기', more: d.mine[1] ? `<button class="quiet" value="mine">직접 고른 묶음만 · ${unit(k, d.mine[1])}</button>` : '',
        body: (d.mine[1] ? `<table><tbody><tr><td><b>남길 것을 직접 고른 묶음</b></td><td class="num" style="width:112px">${n0(d.mine[0])}묶음</td><td class="num" style="width:112px">${unit(k, d.mine[1])}</td></tr><tr><td><b>추천한 ${it}만 골라져 있는 묶음</b></td><td class="num" style="width:112px">${n0(d.auto[0])}묶음</td><td class="num" style="width:112px">${unit(k, d.auto[1])}</td></tr></tbody></table>` : `<p>추천한 ${it}만 골라져 있는 <b>${n0(d.auto[0])}묶음</b>에서 나머지 <b>${unit(k, d.auto[1])}</b>${to} 표시합니다.</p>`)
          + (d.far ? `<p class="warn">그중 ${n0(d.far)}개는 남길 것과 다른 드라이브에 있어 백업일 수 있습니다.</p>` : '') + '<p class="dim">표시만 하고 지우지 않습니다. [표시 풀기]로 되돌릴 수 있습니다.</p>',
      });
      if (!r) return;
      mine = r.value === 'mine';
    }
    const r = await cutSend({ rest: 1, mine });
    toast(r.n ? `${n0(r.used)}묶음에서 ${unit(k, r.n)}${to} 지울 것으로 표시했습니다${mine ? `. 추천한 ${it}만 골라져 있는 ${n0(d.auto[0])}묶음은 그대로입니다` : ''}${r.left ? `. 남길 것이 없는 ${n0(r.left)}묶음은 그대로입니다` : ''}` : r.left === Views.cut.d.total ? '먼저 남길 사진을 눌러 주세요. 한 묶음에서 몇 장이든 고를 수 있습니다' : `남길 것 이외는 이미 모두 표시되어 있습니다${r.left ? `. 남길 것이 없는 ${n0(r.left)}묶음은 그대로입니다` : ''}`);
  }),
  cutFree: b => menu(b, [['지울 것 표시만 모두 풀기', tryDo(async () => { const r = await cutSend({ clear: 'del' }); toast(r.n ? `${n0(r.n)}개의 표시를 풀었습니다. 남길 것은 그대로입니다` : '풀 표시가 없습니다'); })], ['처음 상태로 되돌리기', tryDo(async () => { await cutSend({ clear: 'all' }); toast('고르기 전으로 되돌렸습니다'); })]]),
  cutMore: b => { const all = on => tryDo(async () => { App.marks((await post('mark', { every: 1, on, kind: Views.cut.kind })).marks); await Views.cut.sync(); }); menu(b, [['모두 지울 것으로 표시', all(true)], ['표시 모두 풀기', all(false)]]); },
  see: b => { const v = $$('#list [data-do=see]'), ids = v.map(x => +x.dataset.id); Viewer.open({ ids, d: v.map(x => +x.dataset.k), m: ids.map(() => 0), n: ids.length }, v.indexOf(b), null, Views.cut.kind); },
  cutbox: async b => { await post('cutbox', { ids: [+b.dataset.id] }); toast('컷박스를 열었습니다'); },
  async folders() {
    const r = await get('folders'), f = r.folders;
    if (!r.n) return toast('탐색기에서 열 파일이 없습니다');
    if (f.length === 1) { await post('reveal', { ids: f[0].ids, whole: true }); return toast('탐색기에서 골라 두었습니다. Delete 키를 누르면 지워집니다'); }
    ask({
      title: `${n0(f.length)}개 폴더에 나뉘어 있습니다`, ok: '', cancel: '닫기', wide: 720, more: '<button class="main" value="gather">한 폴더로 모으기</button>',
      body: `<p>한 폴더로 모으면 한 번에 지울 수 있습니다. 옮기기만 하고 지우지 않으며, 되돌릴 수 있습니다.</p><div style="max-height:46vh;overflow:auto"><table><tbody>${f.map((x, i) => `<tr><td><b>${esc(x.path)}</b>${x.bin ? '' : ' <span class="chip wash">휴지통에 들어가지 않음</span>'}</td><td class="num" style="width:150px">${n0(x.n)}개 · ${x.size}</td><td class="num" style="width:90px"><button type="button" class="soft" data-k="${i}">열기</button></td></tr>`).join('')}</tbody></table></div>${r.risky ? `<p class="warn">남길 파일이 보이지 않아 뺀 것이 ${n0(r.risky)}개 있습니다.</p>` : ''}`,
      on: box => $$('[data-k]', box).forEach(b => b.onclick = tryDo(async () => { await post('reveal', { ids: f[b.dataset.k].ids, whole: true }); b.textContent = '열었음'; })),
    }).then(tryDo(async x => { if (x?.value === 'gather') { await post('gather'); App.poll(); } }));
  },
  async gather() { const m = App.s.marks, r = await ask({ title: `지울 것 ${n0(m.n)}개를 한 폴더로 모을까요`, ok: '모으기', body: `<p>드라이브마다 <b>지울 것 모음 (sort)</b> 폴더를 만들어 옮깁니다. 지우지 않고 옮기기만 하며, 되돌릴 수 있습니다.</p><p class="dim">다 모으면 탐색기를 열어 드립니다. 확인하신 뒤 직접 지우시면 됩니다.</p>` }); if (r) { await post('gather'); App.poll(); } },
});

// ---------------------------------------------------------------- 사진 한 장으로 찾기
Views.search = {
  tab: 'all',
  async show(el) {
    tools(`<button class="soft ink" data-go="all">돌아가기</button><h1>사진 한 장으로 찾기</h1><span class="end"></span><button class="soft" data-do="photo">다른 사진으로 찾기</button>`); foot('');
    el.innerHTML = '<div class="pad" id="found"></div>'; this.old = '';
    this.t = setInterval(() => this.tick(), 500); this.tick();
  },
  async tick() {
    const s = await get('search').catch(() => null), el = $('#found'); if (!s || !el) return;
    const k = [s.same.length, s.like.length, s.done, s.run, s.error].join(); if (k === this.old) return; this.old = k;
    if (!s.run) clearInterval(this.t);
    this.s = s;
    const cards = (v, from) => v.length ? `<div class="cards little">${v.map((x, i) => `<div class="card"><button class="shot" data-do="hit" data-i="${from + i}">${pic(x.id, x.name)}${x.label || x.at ? `<span class="chip">${[x.label, x.at].filter(Boolean).join(' · ')}</span>` : ''}</button><span class="txt"><b>${esc(x.name)}</b>${x.date}<br>${x.drive}\\${esc(x.dir)}</span></div>`).join('')}</div>` : '';
    el.innerHTML = `${s.error ? '<p class="warn">찾는 중에 문제가 생겼습니다. 다른 사진으로 다시 해 주세요.</p>' : ''}<section class="sec"><div class="cap"><h2>같은 사진 ${n0(s.same.length)}개</h2><span class="dim small">${s.run ? `원본과 맞대어 확인하는 중 ${s.done}/${s.total || '…'}` : '축소본, 화면 캡처, 잘라 낸 것까지 봅니다'}</span></div>${cards(s.same, 0) || `<p class="dim">${s.run ? '찾고 있습니다.' : '같은 사진은 없습니다.'}</p>`}</section>${s.like.length ? `<section class="sec"><div class="cap"><h2>비슷한 사진 ${n0(s.like.length)}개</h2></div>${cards(s.like, s.same.length)}</section>` : ''}${s.left ? `<p class="warn">아직 살펴보지 않은 ${n0(s.left)}개는 빠져 있습니다. 분석이 끝난 뒤 다시 찾으면 더 나올 수 있습니다.</p>` : ''}`;
  },
  end() { clearInterval(this.t); },
};
Object.assign(Do, {
  hit: b => { const v = [...Views.search.s.same, ...Views.search.s.like], ids = v.map(x => x.id); Viewer.open({ ids, d: v.map(x => +x.video), m: ids.map(() => 0), n: ids.length }, +b.dataset.i); },
  photo: () => ask({
    title: '사진 한 장으로 찾기', ok: '', cancel: '닫기', body: '<div class="drop" id="drop"><p><b>사진을 여기로 끌어다 놓으세요</b></p><p class="dim small" style="margin:6px 0 14px">화면을 캡처한 뒤 Ctrl+V를 눌러도 됩니다</p><button type="button" class="soft" id="pickFile">파일 고르기</button><input type="file" id="file" accept="image/*,.heic,.heif" hidden></div><p class="dim small">축소본, 화면 캡처, 잘라 낸 사진, 영상 속 장면까지 찾습니다.</p>',
    on: box => { const f = $('#file', box), d = $('#drop', box); $('#pickFile', box).onclick = () => f.click(); f.onchange = () => f.files[0] && App.find(f.files[0]); d.ondragover = e => { e.preventDefault(); d.classList.add('over'); }; d.ondragleave = () => d.classList.remove('over'); d.ondrop = e => { e.preventDefault(); e.dataTransfer.files[0] && App.find(e.dataTransfer.files[0]); }; },
  }),
  async catEdit() {
    const draw = async d => {
      d ||= await get('cats');
      const r = await ask({
        title: '분류 목록', ok: '더하기', cancel: '닫기', wide: 680, more: '<button class="quiet" value="reset">처음 목록으로</button>',
        body: `<div style="max-height:38vh;overflow:auto"><table><tbody>${d.cats.map(c => `<tr><td><b>${esc(c.name)}</b><small class="dim" style="display:block">${c.examples ? `예시 사진 ${c.examples}장` : ''}${c.examples && c.prompts.length ? ' · ' : ''}${c.prompts.length ? `설명 ${c.prompts.length}개` : ''}</small></td><td class="num" style="width:90px">${n0(c.n)}</td><td class="num" style="width:170px"><button class="soft ink" value="ren:${esc(c.name)}">이름</button> <button class="soft ink" value="drop:${esc(c.name)}">빼기</button></td></tr>`).join('')}</tbody></table></div>
          <label class="set"><span>담는 기준</span><span style="display:flex;align-items:center;gap:12px"><span class="small dim">넓게</span><input type="range" name="loose" min="-15" max="15" value="${d.loose}" style="flex:1"><span class="small dim">꼭 맞는 것만</span></span></label>
          <div style="display:grid;grid-template-columns:180px 1fr;gap:10px"><input type="text" name="make" placeholder="새 분류 이름" autofocus><input type="text" name="prompt" placeholder="영어 설명: a photo of a wetsuit"></div><p class="dim small">사진 목록에서 몇 장을 고른 뒤 '분류에 넣기'로 새 이름을 적으면, 그 사진과 비슷한 것을 모으는 분류를 만들 수도 있습니다.</p>` });
      if (!r) return App.draw();
      let n;
      if (+r.loose !== d.loose) n = await post('cats', { loose: +r.loose });
      if (r.value === 'reset') n = await post('cats', { reset: 1 });
      else if (r.value.startsWith('drop:')) n = await post('cats', { drop: r.value.slice(5) });
      else if (r.value.startsWith('ren:')) { const x = await ask({ title: '분류 이름', ok: '저장', body: `<input type="text" name="to" value="${esc(r.value.slice(4))}" autofocus>` }); if (x?.to) n = await post('cats', { rename: r.value.slice(4), to: x.to }); }
      else if (r.make?.trim()) { if (!r.prompt?.trim()) { toast('영어 설명을 함께 적어 주세요'); } else n = await post('cats', { make: r.make, prompt: r.prompt }); }
      else return App.draw();
      return draw(n);
    };
    await draw();
  },
});
