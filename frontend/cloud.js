'use strict';
// 아이폰 앱의 서버 화면.

let cloudOpen = false, code = null, codeAt = 0, pairing = -1;

const cloudDo = (what, more = {}) => fetch('/api/cloud', { method: 'POST', body: JSON.stringify({ do: what, ...more }) }).then(async r => { if (!r.ok) throw new Error(await r.text()); await tick(); });
const flip2 = (node, on) => node.setAttribute('aria-checked', on);

function ago(sec) {
  const s = Date.now() / 1000 - sec;
  if (s < 90) return L.clNow;
  return L.clAgo(s < 3600 ? L.clMinute(Math.round(s / 60)) : s < 86400 ? L.clHour(Math.round(s / 3600)) : L.clDay(Math.round(s / 86400)));
}

function day(sec) {
  const d = new Date(sec * 1000), two = n => String(n).padStart(2, '0');
  return L.when(d.getFullYear(), d.getMonth() + 1, d.getDate(), `${two(d.getHours())}:${two(d.getMinutes())}`);
}

async function showCode() {
  const r = await fetch('/api/cloud/qr');
  if (!r.ok) return;
  code = await r.json(); codeAt = Date.now(); pairing = S.cloud.pairing;
  $('clQR').setAttribute('viewBox', `-1 -1 ${code.size + 2} ${code.size + 2}`);
  $('clQR').firstElementChild.setAttribute('d', code.path);
  draw();
}
function hideCode() { code = null; draw(); }

function cloud() {
  const c = S.cloud, lost = c.on && !c.drive;
  const [title, lead] = lost ? [L.clLost[0], L.clLost[1](c.label)] : c.on ? L.clOn : L.clOff;
  put($('clTitle'), title); put($('clLead'), lead);
  put($('clPower'), c.on ? L.clStop : L.clStart);
  $('clPower').classList.toggle('quiet', c.on);
  $('clPower').disabled = !c.on && !c.drive;

  const wall = c.on && !c.wall && !c.problem;
  show($('clWarn'), wall || !!c.problem);
  put($('clWarnText'), c.problem ? L.clPort : L.clWall);
  show($('clWarnDo'), !c.problem); put($('clWarnDo'), L.clWallDo);

  put($('clDrive'), c.drive ? driveName(c.drive) : c.label || L.clNoDrive);
  put($('clDriveNote'), c.drive ? L.free(size(c.drive.free)) + (c.on && (c.ready || c.waiting) ? '. ' + L.clCount(c.ready, c.waiting) : '') : '');
  show($('clOpen'), !!c.drive && c.on);

  for (const id of ['clPhonesRow', 'clOutRow', 'clAutoRow', 'clAwakeRow']) show($(id), c.on);
  show($('clSendRow'), c.on && c.phones.length > 0);
  phones(c.phones);
  signed(c.sign); login(c.sign);

  const o = c.outside, step = !c.wantOut ? 'off' : o.step === 'off' ? 'starting' : o.step;
  const [state, note] = { off: L.clOutOff, starting: L.clOutWait, login: L.clOutLogin, allow: L.clOutAllow, ready: [L.clOutReady[0], L.clOutReady[1](o.address)], failed: L.clOutFail }[step];
  put($('clOutState'), state); put($('clOutNote'), note);
  flip2($('clOutOn'), c.wantOut);
  show($('clOutDo'), step === 'login' || step === 'allow');
  put($('clOutDo'), step === 'allow' ? L.clOutAllowDo : L.clOutLoginDo);

  const b = c.backup, on = b.state === 'waiting' || b.state === 'running';
  const last = b.last ? L.clLast(day(b.last), size(b.size)) : '';
  let [head, more] = [last || L.clNever, L.clBackupIdle];
  if (b.state === 'waiting') [head, more] = L.clAsk;
  if (b.state === 'running') [head, more] = [L.clRun(Math.floor(b.done * 100) + '%'), L.clRunNote(b.files, size(b.bytes))];
  if (b.state === 'failed') { [head, more] = L.clFail[b.problem] || L.clFail.phone; if (last) more += ' ' + last; }
  put($('clBackupState'), head); put($('clBackupNote'), more);
  show($('clBackupTrack'), on);
  $('clBackupTrack').firstElementChild.style.width = b.done * 100 + '%';
  put($('clBackupDo'), on ? L.clBackupStop : L.clBackupDo);
  $('clBackupDo').disabled = !on && !c.drive;
  show($('clRestore'), !on && !!b.last && !!c.drive);
  flip2($('clAutoOn'), c.auto);
  flip2($('clAwakeOn'), c.awake);

  if (code && (pairing !== c.pairing || !c.on)) code = null; // 아이폰이 찍어 연결됐다
  if (code && Date.now() - codeAt > 9 * 60e3) { codeAt = Date.now(); showCode(); }
  show($('clCode'), !!code); show($('clCodeClose'), !!code);
  const [top, steps, foot] = code ? L.clJoin : L.clAbout;
  const behind = !!code && c.behind;
  put($('clSideTitle'), top); put($('clSideNote'), behind ? L.clBehind : foot); $('clSideNote').classList.toggle('bad', behind);
  if ($('clSteps').dataset.of !== top) {
    $('clSteps').dataset.of = top;
    $('clSteps').className = code ? '' : 'plain-list';
    $('clSteps').replaceChildren(...steps.map(s => { const li = document.createElement('li'); li.textContent = s; return li; }));
  }
}

// ---------------------------------------------------------------- 앱 사용 기간

const words = (x, more) => typeof x === 'function' ? x(more) : x;

// signed 는 앱을 언제까지 열 수 있는지와, 알아서 연장하는 일의 지금 모습이다.
function signed(g) {
  show($('clSignRow'), g.can);
  if (!g.can) return;
  const over = g.has && g.until * 1000 < Date.now(), until = g.has ? (over ? L.clSignOver : L.clSignUntil)(day(g.until)) : '';
  let head, note, label = '', what = null;
  if (g.busy) {
    [head, note] = words(L.clSignBusy[g.busy], Math.floor(g.done * 100) + '%');
  } else if (!g.on) {
    [head, note] = g.has ? [until, L.clSignIdle] : g.known ? L.clSignNone : L.clSignUnknown;
    [label, what] = [L.clSignTurnOn, openLogin];
  } else if (g.problem) {
    [head, note] = words(L.clSignFail[g.problem] || L.clSignFail.other, g.code);
    if (g.has) note += ' ' + (over ? L.clSignOverToo : L.clSignUntilToo)(day(g.until));
    if (['login', 'team', 'locked', 'computer'].includes(g.problem)) [label, what] = [L.clSignAgain, openLogin];
    else if (g.problem === 'certs') [label, what] = [L.clSignCerts, () => question(...L.clSignCertsAsk, L.clSignCerts, () => cloudDo('renew', { on: true }))];
    else [label, what] = [L.clSignRetry, () => act(() => cloudDo('renew'))];
  } else {
    [head, note] = g.has ? [until, g.fresh ? L.clSignFresh : L.clSignAuto] : g.known ? L.clSignPut : L.clSignUnknown;
    label = !g.has ? L.clSignPutDo : g.fresh && g.wired ? L.clSignFreshDo : L.clSignNow;
    what = () => act(() => cloudDo('renew'));
  }
  put($('clSignState'), head); put($('clSignNote'), note);
  show($('clSignTrack'), g.busy === 'installing'); $('clSignTrack').firstElementChild.style.width = g.done * 100 + '%';
  show($('clSignDo'), !!what); put($('clSignDo'), label); $('clSignDo').onclick = what;
  show($('clSignOff'), g.on && !g.busy);
}

// 로그인하는 창. 암호는 보내고 나면 여기서도 지운다.
// in: 보내고 기다리는 중. seen: 프로그램이 로그인하기 시작한 것을 보았다. code: 확인 번호를 묻는 데까지 왔다. shown, told: 화면에 낸 물음과 대답한 물음의 차례.
let flow = { in: false, seen: false, code: false, shown: 0, told: 0 };
function openLogin() {
  flow = { in: false, seen: false, code: false, shown: 0, told: 0 };
  if (S.cloud.sign.login) { S.cloud.sign.login = null; cloudDo('signstop').catch(() => {}); }
  $('clPass').value = $('clDigits').value = '';
  $('clLogin').showModal();
  login(S.cloud.sign);
  $($('clEmail').value ? 'clPass' : 'clEmail').focus();
}

function login(g) {
  const box = $('clLogin'), l = g.login, step = l ? l.step : '';
  if (step && !box.open && !document.querySelector('dialog[open]')) { flow = { in: true, seen: true, code: false, shown: 0, told: 0 }; box.showModal(); } // 창을 다시 열었는데 로그인하던 중이다
  if (!box.open) return;
  if (step && !l.mine) flow.seen = true;
  if (flow.in && flow.seen && !l) { flow.in = false; box.close(); return; } // 마쳤거나 그만두었다
  const bad = l && l.problem ? words(L.clLoginFail[l.problem] || L.clLoginFail.other, l.code) : '';
  if (bad && flow.in) { flow = { in: false, seen: false, code: false, shown: 0, told: 0 }; }
  const ask = step === 'code' && l.asked !== flow.told, wait = flow.in && !ask, fresh = ask && l.asked !== flow.shown;
  if (ask) flow.code = true;
  put($('clLoginTitle'), flow.code ? L.clCodeTitle : L.clLoginTitle);
  put($('clLoginText'), !flow.code ? L.clLoginText : ask ? (l.choose ? L.clCodeChoose : l.sms ? L.clCodeSms : L.clCodeText) : '');
  for (const id of ['clEmailRow', 'clPassRow', 'clLoginFine']) show($(id), !flow.code);
  show($('clDigitsRow'), flow.code && !(ask && l.choose));
  for (const id of ['clEmail', 'clPass', 'clDigits', 'clLoginGo']) $(id).disabled = wait;
  const wrong = ask && l.wrong ? L.clCodeWrong : wait ? '' : bad;
  put($('clLoginBad'), wrong); show($('clLoginBad'), !!wrong);
  put($('clLoginGo'), wait ? L.clLoginWait : flow.code ? L.clCodeGo : L.clLoginGo);
  show($('clLoginGo'), !(ask && l.choose)); show($('clWays'), ask);
  if (!fresh) return;
  flow.shown = l.asked; // 새로 물었다
  const ways = [...(l.numbers || []).map(n => [L.clCodeBySms(n.text), { sms: n.id }]), ...(l.sms || l.choose ? [[L.clCodeByDevice, { devices: true }]] : []), ...(l.choose ? [] : [[L.clCodeAgain, { again: true }]])];
  $('clWays').replaceChildren(...ways.map(([text, reply]) => {
    const b = document.createElement('button');
    b.type = 'button'; b.textContent = text; b.onclick = () => tell('signcode', { reply });
    return b;
  }));
  $('clDigits').value = ''; $('clDigits').focus();
}

function tell(what, more) {
  flow.in = true; flow.told = flow.shown;
  S.cloud.sign.login = { step: 'wait', mine: true };
  login(S.cloud.sign);
  act(() => cloudDo(what, more));
}
$('clForm').onsubmit = e => {
  e.preventDefault();
  if ($('clLoginGo').disabled) return;
  if (flow.code) {
    const digits = $('clDigits').value.replace(/\D/g, '');
    if (digits.length === 6) tell('signcode', { reply: { code: digits } });
    return;
  }
  const email = $('clEmail').value.trim(), pass = $('clPass').value;
  if (!email || !pass) { $(email ? 'clPass' : 'clEmail').focus(); return; }
  $('clPass').value = '';
  tell('signin', { email, pass });
};
$('clDigits').oninput = () => { if ($('clDigits').value.replace(/\D/g, '').length === 6) $('clForm').requestSubmit(); };
$('clLogin').oncancel = $('clLoginNo').onclick = () => { $('clPass').value = ''; $('clLogin').close(); S.cloud.sign.login = null; cloudDo('signstop').catch(() => {}); };
$('clSignOff').onclick = () => { const g = S.cloud.sign; question(L.clSignOffAsk[0], L.clSignOffAsk[1](g.has ? day(g.until) : ''), L.clSignOff, () => cloudDo('signout')); };

let shownPhones = '';
function phones(list) {
  const key = document.documentElement.lang + JSON.stringify(list.map(p => [p.id, p.name, ago(p.seen), p.way]));
  if (key === shownPhones) return;
  shownPhones = key;
  $('clPhones').replaceChildren(...(list.length ? list : [null]).map(p => {
    const li = document.createElement('li');
    if (!p) { li.textContent = L.clNone; return li; }
    const name = document.createElement('b'), when = document.createElement('small'), off = document.createElement('button');
    name.textContent = p.name || L.clNameless;
    when.textContent = ago(p.seen) + ({ out: L.clAwayMark, cable: L.clCableMark }[p.way] || '');
    off.textContent = L.clForget;
    off.onclick = () => question(L.clForgetAsk[0](name.textContent), L.clForgetAsk[1], L.clForget, () => cloudDo('forget', { id: p.id }));
    li.append(name, when, off);
    return li;
  }));
}

// question 은 되묻는다. calm 이면 되돌릴 수 없는 일이 아니라서 붉게 칠하지 않는다.
function question(title, text, yes, then, calm) {
  put($('askTitle'), title); put($('askText'), text); $('askText').className = ''; put($('askYes'), yes);
  $('askYes').classList.toggle('stop', !calm);
  $('askYes').onclick = () => { $('ask').close(); act(then); };
  $('askNo').onclick = () => $('ask').close();
  $('ask').showModal();
}

$('cloudButton').onclick = () => { cloudOpen = !cloudOpen; filesOpen = false; code = null; if (cloudOpen) cloudDo('look').catch(() => {}); draw(); };
$('clPower').onclick = () => act(async () => { const was = S.cloud.on; await cloudDo(was ? 'off' : 'on'); if (!was && !S.cloud.phones.length) await showCode(); });
$('clAdd').onclick = () => act(showCode);
$('clCodeClose').onclick = hideCode;
$('clWarnDo').onclick = () => act(() => cloudDo('wall'));
$('clSendDrive').onclick = () => openFiles(true);
$('clSendPick').onclick = () => act(() => fileDo('pick'));
$('clOpen').onclick = () => act(() => cloudDo('open'));
$('clOutOn').onclick = () => act(() => cloudDo('outside', { on: !S.cloud.wantOut }));
$('clOutDo').onclick = () => act(() => cloudDo('visit'));
$('clAutoOn').onclick = () => act(() => cloudDo('auto', { on: !S.cloud.auto }));
$('clAwakeOn').onclick = () => act(() => cloudDo('awake', { on: !S.cloud.awake }));
$('clBackupDo').onclick = () => act(() => cloudDo(['waiting', 'running'].includes(S.cloud.backup.state) ? 'stopbackup' : 'backup'));
$('clRestore').onclick = () => { $('clRestoreSteps').replaceChildren(...L.clRestoreSteps.map(s => { const li = document.createElement('li'); li.textContent = s; return li; })); $('clHow').showModal(); };
$('clHowNo').onclick = () => $('clHow').close();
$('clHowGo').onclick = () => { $('clHow').close(); act(() => cloudDo('restore')); };
$('clDrivesNo').onclick = () => $('clDrives').close();
$('clDrivePick').onclick = () => {
  $('clDriveList').replaceChildren(...S.drives.map(d => {
    const b = document.createElement('button'), left = document.createElement('span'), name = document.createElement('b'), note = document.createElement('small'), right = document.createElement('span');
    name.textContent = driveName(d); note.textContent = L[kindOf(d)]; right.textContent = L.free(size(d.free));
    left.append(name, note); b.append(left, right);
    b.setAttribute('aria-checked', !!S.cloud.drive && S.cloud.drive.root === d.root);
    b.onclick = () => { $('clDrives').close(); act(() => cloudDo('drive', { root: d.root })); };
    return b;
  }));
  $('clDrives').showModal();
};
setInterval(() => { if (cloudOpen) fetch('/api/cloud', { method: 'POST', body: '{"do":"look"}' }).catch(() => {}); }, 2000);
