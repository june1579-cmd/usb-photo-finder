'use strict';
// 화면의 말. 한국어와 영어를 나란히 둔다. 고른 언어와 색상은 화면이 뜨기 전에 입혀 깜박이지 않게 한다.

// 받침에 맞는 토씨
function josa(word, withFinal, without) {
  const c = word.charCodeAt(word.length - 1);
  if (c >= 0xAC00 && c <= 0xD7A3) return word + ((c - 0xAC00) % 28 ? withFinal : without);
  return word + (/[013678LMNRlmnr]$/.test(word) ? withFinal : without); // MB, GB 는 '바이트'라 받침이 없다
}

const KO = {
  // p: 휴대폰(아이폰, 갤럭시, 휴대폰), to: 넣을 곳(D: 드라이브, 네트워크 폴더)
  phone: { iphone: '아이폰', galaxy: '갤럭시', android: '휴대폰', '': '휴대폰' },
  drive: root => `${root} 드라이브`, share: '네트워크 폴더', noPhone: '휴대폰', noDrive: '저장할 곳',
  num: n => n.toLocaleString('ko-KR'),
  count: n => `${KO.num(n)}개`, total: n => `${KO.num(n)}개`,
  span: (h, m) => h ? `약 ${h}시간${m ? ` ${m}분` : ''}` : m ? `약 ${m}분` : '1분',
  took: (h, m, s) => h ? `${h}시간 ${m}분` : m ? `${m}분` : `${s}초`,
  month: (y, m) => `${y}년 ${m}월`, year: y => `${y}년`,
  when: (y, m, d, t) => `${y}년 ${m}월 ${d}일 ${t}`,
  countSize: (n, s) => `${n}, ${s}`,

  free: s => `${s} 남음`, waiting: '연결을 기다립니다', pickPlace: '저장할 곳을 골라 주세요',
  into: (s, f) => `${s} 남음, '${f}' 폴더`, perSecond: s => `초당 ${s}`,
  tankPhone: (all, used, todo) => `${all} 중 ${used} 사용, 그중 옮길 것 ${todo}`, tankDrive: (all, used) => `${all} 중 ${used} 사용`,

  todo: '옮길 것', done: '옮긴 것', allMoved: '모두 옮겼습니다', noneYet: '아직 없습니다', onPhone: (s, p) => `${p}에 ${s}`,
  tabs: '무엇을 볼지', chart: '달마다 차지하는 용량. 끌어서 기간을 고릅니다.', dragTip: '막대를 끌어 기간을 고를 수 있습니다',
  kinds: '종류', all: '모두', photos: '사진', videos: '동영상', from: '부터', to: '까지', fromLabel: '시작 달', toLabel: '끝 달',
  period: '기간', thisMonth: '이번 달', months3: '최근 3개월', year1: '최근 1년', whole: '전체 기간',
  selectMonth: '이 달 모두 선택', clearMonth: '이 달 모두 해제', selectAll: '모두 선택', clearAll: '모두 해제', grid: '사진 고르기',
  live: '라이브', edited: '편집함', video: '동영상',

  settings: '설정', language: '언어', color: '색상', themes: { sea: '바다', night: '밤하늘', forest: '숲', plum: '자두', mono: '흑백' },
  dates: '파일 이름 앞에 찍은 날짜 붙이기', datesNote: '20261229_113000_IMG_0001.HEIC. 이름에 날짜가 있으면 그대로 둡니다.',
  hidden: '숨긴 사진도 옮기기', hiddenSome: n => `지금 ${n}가 숨겨져 있습니다`, hiddenNone: '숨긴 사진이 없습니다',
  reread: '사진 목록 다시 읽기', version: v => `무브박스 ${v}`, cancel: '취소',

  system: 'Windows가 깔린 드라이브. 내 사진 폴더에 넣습니다', inside: 'PC 안의 디스크', usb: 'USB로 연결한 외장하드', stick: 'USB 메모리나 메모리 카드', network: '네트워크 드라이브', camera: '카메라 메모리 카드로 보입니다',
  noName: { system: 'Windows', inside: '디스크', usb: '외장하드', stick: 'USB 메모리', network: '네트워크', camera: '메모리 카드' },
  pickFolder: '폴더 직접 고르기', driveMenu: '저장할 곳 고르기', phoneMenu: '휴대폰 고르기',

  appleStarting: ["'Apple 기기' 앱을 여는 중입니다", '이 앱이 열려 있어야 아이폰과 케이블로 통할 수 있습니다. 열린 창은 그대로 두세요.'],
  apple: ["이 PC에 'Apple 기기' 앱이 필요합니다", 'Apple이 만든 무료 앱입니다. 처음 한 번만 설치하고 열어 주세요. 열리면 여기서 저절로 이어집니다.', '이미 설치했다면 시작 메뉴에서 한 번 열어 주세요. 아이튠즈가 있으면 그것도 됩니다.'], appleGet: 'Microsoft Store에서 받기',
  trust: ["아이폰에서 '신뢰'를 눌러 주세요", "'이 컴퓨터를 신뢰하겠습니까?'가 나오면 '신뢰'를 누르고 암호를 입력해 주세요.", '창이 보이지 않으면 잠금을 풀고 케이블을 뺐다가 다시 꽂아 주세요.'],
  allow: p => [`${p}에서 '허용'을 눌러 주세요`, "'휴대전화 데이터에 접근 허용' 창이 나오면 '허용'을 눌러 주세요. 화면이 잠겨 있으면 먼저 풀어 주세요.", "창이 보이지 않으면 케이블을 다시 꽂거나, 화면 위를 쓸어내려 USB 알림에서 '파일 전송'을 골라 주세요."],
  locked: p => [`${p} 잠금을 풀어 주세요`, '잠금을 풀면 바로 사진 목록을 읽습니다.', ''],
  connect: ['휴대폰을 케이블로 연결해 주세요', '아이폰도 갤럭시도 충전할 때 쓰는 케이블이면 됩니다. 연결하면 바로 사진 목록을 읽습니다.', "꽂았는데도 그대로면 화면 잠금을 풀고 케이블을 다시 꽂아 주세요. 갤럭시는 '허용'을, 아이폰은 '신뢰'를 눌러야 보입니다."],
  connectApple: "아이폰은 이 PC에 'Apple 기기' 앱이 열려 있어야 보입니다.", appleOpen: "'Apple 기기' 열기",
  readingTitle: '사진 목록을 읽는 중입니다', stages: { folders: '폴더를 여는 중입니다.', files: '사진과 동영상을 찾는 중입니다.', photos: '찍은 날짜와 편집한 사진을 확인하는 중입니다.', '': '휴대폰과 이야기하는 중입니다.' }, soFar: n => ` 지금까지 ${n}`,
  choose: ['어디에 옮길까요?', '외장하드나 USB 메모리를 꽂으면 저절로 골라집니다. PC 안의 드라이브를 골라도 됩니다.'],
  checking: ['옮길 곳을 살펴보는 중입니다', '이미 옮긴 사진을 가려내고 있습니다.'],

  blankDone: ['아직 옮긴 것이 없습니다', p => `옮긴 사진은 여기에 모입니다. 여기서 골라 ${p}에서 지울 수 있습니다.`], blankFilter: ['이 조건에 맞는 것이 없습니다', '기간을 넓히거나 종류를 바꿔 보세요.'],
  blankAll: to => [`모두 ${to}에 있습니다`, p => `${p}의 자리를 비우려면 위의 옮긴 것을 눌러 골라 지울 수 있습니다.`], blankNone: p => [`${p}에 사진이 없습니다`, '사진을 찍은 뒤 다시 연결해 주세요.'],

  stopNote: '멈춰도 지금까지 옮긴 것은 그대로 남고, 다음에 이어서 옮깁니다.', eraseNote: p => `지우는 동안 ${p} 케이블을 빼지 마세요.`, stop: '멈추기',
  move: to => `${to}로 옮기기`, chooseSome: '옮길 것을 골라 주세요.', lack: s => `${s} 모자랍니다`, lackNote: to => `${to}의 남은 공간보다 많이 골랐습니다. 기간을 줄이거나 사진만 골라 보세요.`,
  fat: n => `FAT32 드라이브라서 4GB가 넘는 동영상 ${n}는 옮기지 못합니다.`, estimate: (t, short) => short ? '옮기는 데 1분도 걸리지 않습니다.' : `옮기는 데 ${t} 걸립니다.`,
  erase: p => `${p}에서 지우기`, eraseReady: to => `${to}에 검사를 마친 복사본이 있습니다.`, eraseChoose: (p, to) => `${p}에서 지울 것을 골라 주세요. ${to}의 복사본은 그대로 있습니다.`,
  cannot: '지금은 할 수 없습니다. 휴대폰과 저장할 드라이브가 연결되어 있는지 확인해 주세요.',

  ask: (p, n) => `${p}에서 ${n}를 지울까요?`, eraseYes: '지우기',
  askText: (s, to, k) => `${josa(s, '이', '가')} 비워집니다. ${to}의 복사본은 원본과 같은지 검사를 마쳤습니다.\n\n${k === 'iphone' ? "PC에서 지운 사진은 '최근 삭제된 항목'에 남지 않아 아이폰에서 되살릴 수 없습니다." : `PC에서 지운 사진은 갤러리 휴지통에 남지 않아 ${KO.phone[k]}에서 되살릴 수 없습니다.`} 지운 뒤에는 ${to}에 있는 것이 하나뿐인 사본이 됩니다.`,

  waits: p => ({
    phone: [`${p} 연결이 끊겼습니다`, '케이블을 다시 꽂으면 이어서 옮깁니다.'], locked: [`${josa(p, '이', '가')} 잠겨 있습니다`, '잠금을 풀면 이어서 옮깁니다.'],
    trust: ["아이폰에서 '신뢰'를 눌러 주세요", '누르면 이어서 옮깁니다.'], allow: [`${p}에서 '허용'을 눌러 주세요`, '누르면 이어서 옮깁니다.'],
  }), waitDrive: to => [`${to} 연결이 끊겼습니다`, '다시 연결되면 이어서 옮깁니다.'],
  stopping: '멈추는 중입니다. 받은 파일의 검사를 마치고 끝냅니다', verifying: to => `${to}에 제대로 들어갔는지 검사하는 중`, moving: to => `${to}로 옮기는 중`,
  factDone: '옮긴 것', factSize: '용량', factLeft: '남은 시간', factFound: '살펴본 파일', factErased: '지운 것', leftShort: '1분 안에', of: (a, b) => `${a} / ${b}`,
  erasing: p => `${p}에서 지우는 중`, finding: p => `지울 사진을 ${p}에서 찾는 중`, progress: '진행률',

  why: { missing: '그사이 휴대폰에서 사라졌습니다', changed: '옮기는 동안 파일이 바뀌었습니다', read: '휴대폰이 파일을 내주지 않았습니다', toobig: 'FAT32 드라이브에는 4GB가 넘는 파일을 넣을 수 없습니다', mismatch: '두 번 받았지만 원본과 달랐습니다' },
  stuck: to => ({
    full: `${josa(to, '이', '가')} 가득 찼습니다. 자리를 비우거나 다른 드라이브를 골라 이어서 옮겨 주세요.`, denied: `${to}에 쓸 수 없습니다. 쓰기 금지가 걸려 있는지, 백신이 막고 있는지 확인하거나 다른 폴더를 골라 주세요.`,
    disk: `${to}에 쓰다가 문제가 생겼습니다. 다시 연결하고 한 번 더 해 보세요.`, toobig: '이 드라이브에는 이렇게 큰 파일을 넣을 수 없습니다.',
  }),
  kept: (p, k) => ({
    denied: k === 'iphone' ? '아이폰이 지우기를 허락하지 않았습니다. 잠금을 풀고, 아이폰의 설정 > 맨 위 이름 > iCloud > 사진이 꺼져 있는지 확인한 뒤 다시 눌러 주세요.' : `${josa(p, '이', '가')} 지우기를 허락하지 않았습니다. 케이블을 다시 꽂아 '허용'을 누른 뒤 다시 해 보세요. SD 카드라면 쓰기 금지가 걸려 있는지도 확인해 주세요.`,
    nophone: `케이블을 다시 꽂고 ${p} 잠금을 푼 뒤 다시 눌러 주세요.`, empty: '아이폰이 잠겨 있어 사진이 보이지 않습니다. 잠금을 풀고 다시 눌러 주세요.',
    many: '아이폰이나 아이패드가 둘 이상 연결되어 있습니다. 지울 것 하나만 남기고 빼 주세요.', phone: `${josa(p, '과', '와')} 연결이 끊겼습니다. 케이블을 다시 꽂고 다시 눌러 주세요.`,
  }),

  endProblem: '옮기다가 멈췄습니다', endStopped: '멈췄습니다', endMoved: (n, to) => `${n}를 ${to}로 옮겼습니다`, endAlready: to => `이미 모두 ${to}에 있습니다`, endNothing: '옮기지 못했습니다',
  sum: (s, t, v) => `${josa(s, '을', '를')} 옮기는 데 ${t} 걸렸고 초당 ${v}였습니다.`, sumUntil: (n, s, t, v) => `그때까지 ${n}, ${josa(s, '을', '를')} 옮겼습니다. ${t} 걸렸고 초당 ${v}였습니다.`,
  byPhone: '모든 파일을 드라이브에서 다시 읽어, 아이폰이 계산한 원본의 값과 같은 것을 확인했습니다.', byStream: '모든 파일을 드라이브에서 다시 읽어, 휴대폰에서 받은 내용과 같은 것을 확인했습니다.',
  unseen: n => `편집한 사진 ${n}는 아이폰이 편집본을 보여 주지 않아 원본만 옮겼습니다.`, skipped: n => `${n}는 이미 있어 건너뛰었습니다.`,
  openFolder: '폴더 열기', toList: '목록으로', keepThem: '지우지 않고 닫기', failedList: n => `옮기지 못한 것 ${n}`,
  erased: (n, p) => `${n}를 ${p}에서 지웠습니다`, eraseStopped: '지우지 않고 멈췄습니다', eraseFailed: '지우지 못했습니다', emptied: s => `${josa(s, '을', '를')} 비웠습니다.`,
  left: { // 지우지 못한 까닭
    halfway: n => `${n}는 지난번에 지우다 만 것입니다. 케이블을 뺐다가 다시 꽂고 한 번 더 지워 주세요.`,
    unlisted: n => `${n}는 아이폰이 PC에 보여 주지 않아 지우지 못했습니다. 아래 날짜를 보고 아이폰의 사진 앱에서 지워 주세요.`,
    uncopied: n => `${n}는 편집한 모습까지 복사하지 못해 남겨 두었습니다. 아이폰의 사진 앱에서 확인하고 지워 주세요.`,
    unsure: n => `${n}는 Windows에 보이는 것 가운데 어느 것인지 확실하지 않아 남겨 두었습니다. 아이폰의 설정 > 사진에서 'Mac 또는 PC로 전송'을 '원본 유지'로 바꾸고 케이블을 다시 꽂으면 지워지기도 합니다. 그래도 남으면 사진 앱에서 지워 주세요.`,
    nocopy: n => `${n}는 그사이 바뀌었거나 복사본을 다시 확인하지 못해 남겨 두었습니다. 사진 목록을 다시 읽고 해 보세요.`,
    refused: (n, p) => `${n}는 아직 ${p}에 남아 있습니다. 케이블을 다시 꽂고 한 번 더 해 보세요.`,
  },
  leftList: n => `지우지 못한 것 ${n}`,
  leftWhy: { halfway: '지우다 만 것', unlisted: 'PC에 보여 주지 않음', uncopied: '편집한 모습을 복사하지 못함', unsure: '어느 것인지 확실하지 않음', nocopy: '복사본을 확인하지 못함', covered: '편집한 동영상', refused: '아직 남아 있음' },

  own: n => `편집한 동영상 ${n}는 아이폰의 사진 앱에서 직접 지워야 합니다.`, how: '지우는 방법', byHand: '사진 앱에서 지우기', ok: '닫기',
  askOwn: n => `편집한 동영상 ${n}는 빠집니다. 아이폰이 케이블로는 지우지 않아 사진 앱에서 직접 지워야 합니다.`,
  howTitle: n => `편집한 동영상 ${n}는 아이폰의 사진 앱에서 지워 주세요`,
  howText: '자르거나 고친 동영상은 PC에서 지우라고 해도 아이폰이 지우지 않습니다. 사진 앱에서는 한꺼번에 지울 수 있습니다.',
  howSteps: ['사진 앱의 보관함에서 정렬 및 필터 버튼을 누르고 필터를 엽니다.', "'비디오'와 '편집됨'을 둘 다 고릅니다.", "'선택'을 누르고 끌어서 모두 고른 뒤 휴지통을 누릅니다.", "'최근 삭제된 항목'에서도 지우면 바로 자리가 비워집니다.", '케이블을 다시 꽂으면 여기 목록도 새로 바뀝니다.'],
  howSafe: (n, to) => `이렇게 고르면 동영상 ${n}가 나옵니다. 모두 ${to}에 옮겨 두었으니 지워도 됩니다.`,
  howWait: n => `이렇게 고르면 아직 옮기지 않은 동영상 ${n}도 함께 나옵니다. 먼저 옮긴 뒤에 지워 주세요.`,

  cloudTab: '아이폰 앱',
  clOff: ['이 PC를 나만의 iCloud로 쓰기', '켜 두면 아이폰의 무브박스 앱이 사진과 파일, 연락처와 캘린더를 고른 드라이브에 보관하고, 언제든 아이폰에서 다시 꺼내 봅니다.'],
  clOn: ['아이폰 앱이 연결할 수 있습니다', '창을 닫아도 시계 옆에 남아 계속 켜져 있습니다. PC가 절전이거나 꺼져 있으면 연결할 수 없습니다.'],
  clLost: ['드라이브를 연결해 주세요', d => `보관하던 ${d} 드라이브가 보이지 않습니다. 꽂으면 저절로 이어집니다.`],
  clStart: '켜기', clStop: '끄기', clKeep: '보관할 곳', clChange: '바꾸기', clOpen: '폴더 열기', clNoDrive: '드라이브를 골라 주세요',
  clCount: (n, w) => w ? `앱에서 볼 수 있는 사진 ${KO.num(n)}장. ${KO.num(w)}장을 더 올리는 중입니다.` : `앱에서 볼 수 있는 사진 ${KO.num(n)}장`,
  clPhones: '연결한 아이폰', clNone: '아직 없습니다', clAdd: '아이폰 추가', clForget: '연결 끊기', clNow: '지금 연결됨', clAgo: t => `${t} 전에 연결`, clMinute: n => `${n}분`, clHour: n => `${n}시간`, clDay: n => `${n}일`,
  clAwayMark: ', 밖에서', clCableMark: ', 케이블로', clNameless: '아이폰', clForgetAsk: [n => `${n}의 연결을 끊을까요?`, '이 아이폰의 앱에서 이 PC를 열 수 없게 됩니다. 보관한 사진과 파일은 그대로 있습니다. 다시 쓰려면 QR 코드를 새로 찍으면 됩니다.'],
  clOut: '밖에서 사용', clOutOff: ['꺼져 있습니다', '집이나 매장 밖에서도 아이폰으로 이 PC를 엽니다. Tailscale 무료 계정으로 한 번 로그인하면 됩니다.'], clOutWait: ['준비하는 중입니다', '잠시만 기다려 주세요.'],
  clOutLogin: ['로그인이 필요합니다', '브라우저에서 Tailscale에 로그인하고 Connect를 누르면 저절로 이어집니다.'], clOutAllow: ['한 가지만 더 허용해 주세요', '브라우저에서 Enable을 누르면 https 주소가 생깁니다.'], clOutLoginDo: '로그인 화면 열기', clOutAllowDo: '허용 화면 열기',
  clOutReady: ['밖에서도 열 수 있습니다', a => `${a}. 열쇠가 있는 내 아이폰만 들어올 수 있습니다.`], clOutFail: ['연결하지 못했습니다', '인터넷 연결을 확인해 주세요. 30초 뒤에 다시 해 봅니다.'],
  clBackup: '아이폰 전체 백업', clNever: '아직 백업하지 않았습니다', clBackupIdle: '설정, 앱 자료, 메시지까지 통째로 보관합니다. 케이블로 꽂거나 아이폰 앱에서 시작하세요.', clLast: (d, s) => `마지막 백업 ${d}, ${s}`,
  clBackupDo: '지금 백업', clBackupStop: '멈추기', clAsk: ['아이폰에 암호를 입력해 주세요', '아이폰 화면에 암호를 묻는 창이 나옵니다. 입력하면 백업이 시작됩니다.'], clRun: p => `백업하는 중 ${p}`, clRunNote: (n, s) => `파일 ${KO.num(n)}개, ${s}. 아이폰을 써도 괜찮습니다.`,
  clFail: { cable: ['아이폰을 찾지 못했습니다', '케이블로 꽂고 잠금을 풀어 주세요. 한 번 꽂은 뒤에는 같은 Wi-Fi에서도 됩니다.'], trust: ["아이폰에서 '신뢰'를 눌러 주세요", '케이블을 다시 꽂으면 묻는 창이 나옵니다.'], locked: ['암호를 받지 못했습니다', '잠금을 풀고 다시 시작한 뒤, 아이폰이 물으면 암호를 입력해 주세요.'], full: ['드라이브에 자리가 모자랍니다', '자리를 비우거나 보관할 곳을 바꿔 주세요.'],
    drive: ['드라이브가 빠졌습니다', '다시 꽂고 시작하면 이어서 합니다.'], lost: ['아이폰과 연결이 끊겼습니다', '다시 시작하면 받은 것은 두고 나머지만 받습니다.'], busy: ['사진을 옮기는 중입니다', '다 옮긴 뒤에 시작해 주세요.'], apple: ["'Apple 기기' 앱을 열어 주세요", '아이폰과 통하려면 이 앱이 열려 있어야 합니다.'], phone: ['아이폰이 백업을 멈췄습니다', '아이폰을 다시 켠 뒤 한 번 더 해 보세요.'] },
  clRestore: '복원하기', clRestoreTitle: '아이폰에 되돌려 넣기', clRestoreText: "복원은 Apple의 'Apple 기기' 앱이 합니다. 아래를 누르면 그 앱의 목록에 이 백업이 나타나고 앱이 열립니다.",
  clRestoreSteps: ['아이폰을 케이블로 꽂습니다.', "아이폰의 설정, 내 이름, '나의 찾기'에서 '나의 iPhone 찾기'를 끕니다.", "'Apple 기기' 앱에서 내 아이폰을 고르고 '백업 복원'을 누릅니다.", '날짜를 확인하고 복원합니다. 지금 아이폰에 있는 내용은 백업한 때의 내용으로 바뀝니다.'], clRestoreGo: "'Apple 기기' 앱에서 열기",
  clAuto: 'Windows와 함께 시작', clAutoNote: 'PC를 켜면 창 없이 저절로 켜집니다.',
  clAwake: 'PC 절전 막기', clAwakeNote: '켜 두는 동안 PC가 저절로 절전에 들어가지 않습니다. 모니터는 꺼져도 됩니다.',
  clWall: 'Windows가 아이폰의 연결을 막고 있을 수 있습니다.', clWallDo: '허용하기', clPort: '앱 서버를 열지 못했습니다. 무브박스를 끝냈다가 다시 열어 주세요.',
  clJoin: ['아이폰에서 이 코드를 찍으세요', ["아이폰에 무브박스 앱을 설치합니다. 방법은 '아이폰 앱 설치.txt'에 있습니다.", "앱에서 '내 PC'를 누르고 이 코드를 찍습니다.", "아이폰이 '로컬 네트워크' 허용을 물으면 '허용'을 누릅니다."], '이 코드는 아이폰 한 대가 10분 안에 한 번만 쓸 수 있습니다. 다른 사람에게 보이지 마세요.'], clBehind: "방금 찍은 아이폰의 앱이 옛 판이라 연결하지 않았습니다. '아이폰 앱 설치.txt'대로 MoveBox.ipa를 다시 넣은 뒤 찍어 주세요.", clQR: '아이폰 앱에서 찍을 QR 코드', clClose: '코드 닫기',
  clAbout: ['아이폰에서 할 수 있는 일', ['사진과 동영상을 저절로 보관하고, 날짜와 앨범으로 다시 봅니다.', '보관을 확인한 사진을 아이폰에서 지워 자리를 비웁니다.', '파일을 넣고 꺼내고, 링크로 나눕니다.', '연락처, 캘린더, 미리 알림을 보관하고 되살립니다.'], '사진은 케이블로 옮길 때와 같은 폴더에 보통 파일로 들어갑니다.'],
  clPickTitle: '어느 드라이브에 보관할까요?', clPickText: '이미 보관한 파일은 원래 드라이브에 그대로 남습니다.',
  orders: { big: '큰 것부터', small: '작은 것부터', name: '이름순' }, oNew: '새것부터', oOld: '오래된 것부터', oBig: '큰 것부터', oSmall: '작은 것부터', oName: '이름순',
  filesTab: '모든 파일', fKinds: { photo: '사진', video: '동영상', doc: '문서', audio: '음악', etc: '그 밖' },
  fWhereLabel: '어디에 있는 것', fWhereAll: '드라이브 전체', fWhereMoved: '휴대폰에서 옮긴 것', fWhereRest: '그 밖의 파일',
  fFind: '이름으로 찾기', fSortLabel: '정렬', fDate: '날짜', fName: '이름', fSize: '크기', fKind: '종류',
  fUps: { date: ['새것부터', '오래된 것부터'], name: ['거꾸로', '가나다순'], size: ['큰 것부터', '작은 것부터'], kind: ['거꾸로', '종류순'] },
  fLookLabel: '보는 모양', fGridLook: '바둑판', fListLook: '목록', fTree: '폴더별로', fGridLabel: '드라이브의 파일',
  fBusy: n => `드라이브를 살피는 중, 지금까지 ${n}`, fNone: ['파일이 없습니다', '이 드라이브는 비어 있습니다.'], fGone: ['드라이브를 연결해 주세요', '드라이브를 꽂으면 여기에 모든 파일이 나옵니다.'],
  fHint: '누르면 고르고, 두 번 누르면 엽니다.', fReady: '아이폰으로 보내도 여기 있는 것은 그대로 있습니다.', fTo: '받을 아이폰', fSend: '아이폰으로 보내기', fPick: 'PC에서 고르기', fShow: '폴더에서 보기',
  fNoPhone: ['아이폰 앱을 먼저 연결해 주세요', "아이폰에 무브박스 앱을 설치하고 '아이폰 앱' 화면의 QR 코드를 찍으면, 고른 파일을 바로 보낼 수 있습니다.", '아이폰 앱 화면으로'],
  sGoing: (to, n, all) => `${to}으로 보내는 중, ${all} 중 ${n}`, sWait: (to, n) => `${to}에 보낼 것 ${n}가 기다립니다`, sDone: (to, n) => `${to}에 ${n}를 보냈습니다`,
  sOpen: '아이폰에서 무브박스를 열면 받습니다.', sKept: "사진과 동영상은 사진 앱에, 사진 앱이 받지 않는 형식과 그 밖의 파일은 '파일' 앱의 무브박스 폴더에 있습니다.", sFailed: (n, names) => `넣지 못한 것 ${n}(${names}).`, sStop: '그만 보내기', sClose: '닫기',
  sWhy: { gone: 'PC에서 파일을 찾지 못했습니다.', full: '아이폰에 자리가 모자랍니다.', bad: '아이폰에 넣지 못했습니다. 다시 보내 보세요.', denied: '아이폰의 설정에서 무브박스의 사진 접근을 허용해 주세요.' },
  clSend: '폰으로 보내기', clSendNote: 'PC에 있는 사진, 동영상, 파일을 골라 아이폰에 넣습니다.', clSendDrive: '드라이브에서 고르기', clSendPick: 'PC에서 고르기',
};

const EN = {
  phone: { iphone: 'iPhone', galaxy: 'Galaxy', android: 'phone', '': 'phone' },
  drive: root => `drive ${root}`, share: 'the network folder', noPhone: 'Phone', noDrive: 'Destination',
  num: n => n.toLocaleString('en-US'),
  count: n => n === 1 ? '1 item' : `${EN.num(n)} items`, total: n => EN.num(n),
  span: (h, m) => h ? `about ${h} hr${m ? ` ${m} min` : ''}` : m ? `about ${m} min` : '1 min',
  took: (h, m, s) => h ? `${h} hr ${m} min` : m ? `${m} min` : `${s} sec`,
  month: (y, m) => `${EN.names[m - 1]} ${y}`, names: ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'], year: y => `${y}`,
  when: (y, m, d, t) => `${EN.names[m - 1]} ${d}, ${y}, ${t}`,
  countSize: (n, s) => `${n}, ${s}`,

  free: s => `${s} free`, waiting: 'Waiting for a phone', pickPlace: 'Choose where to save',
  into: (s, f) => `${s} free, saves to "${f}"`, perSecond: s => `${s}/s`,
  tankPhone: (all, used, todo) => `${used} of ${all} used, ${todo} of it still to move`, tankDrive: (all, used) => `${used} of ${all} used`,

  todo: 'To move', done: 'Moved', allMoved: 'All moved', noneYet: 'Nothing yet', onPhone: (s, p) => `${s} on ${p}`,
  tabs: 'What to show', chart: 'Space used each month. Drag to choose a period.', dragTip: 'Drag across the bars to choose a period',
  kinds: 'Type', all: 'All', photos: 'Photos', videos: 'Videos', from: 'to', to: '', fromLabel: 'First month', toLabel: 'Last month',
  period: 'Period', thisMonth: 'This month', months3: 'Last 3 months', year1: 'Last year', whole: 'All time',
  selectMonth: 'Select this month', clearMonth: 'Clear this month', selectAll: 'Select all', clearAll: 'Clear all', grid: 'Choose photos',
  live: 'Live', edited: 'Edited', video: 'Video',

  settings: 'Settings', language: 'Language', color: 'Color', themes: { sea: 'Sea', night: 'Night', forest: 'Forest', plum: 'Plum', mono: 'Mono' },
  dates: 'Start file names with the date taken', datesNote: '20261229_113000_IMG_0001.HEIC. Names that already have the date stay as they are.',
  hidden: 'Move hidden photos too', hiddenSome: n => `${n} hidden right now`, hiddenNone: 'There are no hidden photos',
  reread: 'Read the photo list again', version: v => `MoveBox ${v}`, cancel: 'Cancel',

  system: 'The drive Windows is on. Saves to your Pictures folder', inside: 'Disk inside this PC', usb: 'USB hard drive', stick: 'USB stick or memory card', network: 'Network drive', camera: 'Looks like a camera card',
  noName: { system: 'Windows', inside: 'Disk', usb: 'External drive', stick: 'USB stick', network: 'Network', camera: 'Memory card' },
  pickFolder: 'Choose a folder', driveMenu: 'Choose where to save', phoneMenu: 'Choose a phone',

  appleStarting: ['Opening the Apple Devices app', 'It has to be open so this PC can talk to your iPhone over the cable. Leave its window open.'],
  apple: ['This PC needs the Apple Devices app', 'It is a free app made by Apple. Install it once and open it. MoveBox continues by itself as soon as it is open.', 'Already installed? Open it once from the Start menu. iTunes works too.'], appleGet: 'Get it from Microsoft Store',
  trust: ['Tap Trust on your iPhone', 'When "Trust This Computer?" appears, tap Trust and enter your passcode.', 'Nothing on the screen? Unlock the iPhone, then unplug the cable and plug it in again.'],
  allow: p => [`Tap Allow on your ${p}`, 'When "Allow access to phone data?" appears, tap Allow. If the screen is locked, unlock it first.', 'Nothing on the screen? Plug the cable in again, or swipe down from the top and choose File transfer in the USB notification.'],
  locked: p => [`Unlock your ${p}`, 'MoveBox reads the photo list as soon as it is unlocked.', ''],
  connect: ['Connect your phone with a cable', 'The cable you charge with is enough, for iPhone and Galaxy alike. MoveBox reads the photo list right away.', 'Still waiting? Unlock the phone and plug the cable in again. A Galaxy asks you to tap Allow, an iPhone asks you to tap Trust.'],
  connectApple: 'To see an iPhone, the Apple Devices app has to be open on this PC.', appleOpen: 'Open Apple Devices',
  readingTitle: 'Reading the photo list', stages: { folders: 'Opening folders.', files: 'Finding photos and videos.', photos: 'Checking dates and edited photos.', '': 'Talking to the phone.' }, soFar: n => ` ${n} so far`,
  choose: ['Where should they go?', 'Plug in a hard drive or USB stick and it is chosen for you. You can also pick a drive inside this PC.'],
  checking: ['Looking at the destination', 'Finding the photos that are already there.'],

  blankDone: ['Nothing moved yet', p => `Photos you have moved are collected here. You can then delete them from your ${p}.`], blankFilter: ['Nothing matches', 'Try a longer period or another type.'],
  blankAll: to => [`Everything is on ${to}`, p => `To free up space on your ${p}, open Moved above and choose what to delete.`], blankNone: p => [`There are no photos on this ${p}`, 'Take some photos, then connect it again.'],

  stopNote: 'If you stop, everything moved so far stays, and you can continue next time.', eraseNote: p => `Keep the ${p} plugged in while photos are being deleted.`, stop: 'Stop',
  move: to => `Move to ${to}`, chooseSome: 'Choose what to move.', lack: s => `${s} short`, lackNote: to => `You chose more than ${to} has room for. Try a shorter period, or photos only.`,
  fat: n => `This is a FAT32 drive, so ${n} over 4GB cannot be moved.`, estimate: (t, short) => short ? 'Takes less than a minute.' : `Takes ${t}.`,
  erase: p => `Delete from ${p}`, eraseReady: to => `Verified copies are on ${to}.`, eraseChoose: (p, to) => `Choose what to delete from your ${p}. The copies on ${to} stay.`,
  cannot: 'That is not possible right now. Check that the phone and the drive are both connected.',

  ask: (p, n) => `Delete ${n} from your ${p}?`, eraseYes: 'Delete',
  askText: (s, to, k) => `This frees up ${s}. The copies on ${to} have been checked against the originals.\n\n${k === 'iphone' ? 'Photos deleted from a PC do not go to Recently Deleted, so they cannot be recovered on the iPhone.' : `Photos deleted from a PC do not go to the Gallery trash, so they cannot be recovered on the ${EN.phone[k]}.`} Afterwards, the copy on ${to} is the only one.`,

  waits: p => ({
    phone: [`The ${p} was disconnected`, 'Plug the cable in again to continue.'], locked: [`The ${p} is locked`, 'Unlock it to continue.'],
    trust: ['Tap Trust on your iPhone', 'Moving continues right after.'], allow: [`Tap Allow on your ${p}`, 'Moving continues right after.'],
  }), waitDrive: to => [`${EN.cap(to)} was disconnected`, 'Connect it again to continue.'],
  stopping: 'Stopping. Checking the files already received', verifying: to => `Checking the files on ${to}`, moving: to => `Moving to ${to}`,
  factDone: 'Moved', factSize: 'Size', factLeft: 'Time left', factFound: 'Files checked', factErased: 'Deleted', leftShort: 'under a minute', of: (a, b) => `${a} / ${b}`,
  erasing: p => `Deleting from your ${p}`, finding: p => `Finding the photos on your ${p}`, progress: 'Progress',

  why: { missing: 'No longer on the phone', changed: 'The file changed while it was being moved', read: 'The phone did not hand over the file', toobig: 'A FAT32 drive cannot hold files over 4GB', mismatch: 'Received twice, but it did not match the original' },
  stuck: to => ({
    full: `${EN.cap(to)} is full. Free up space or choose another drive, then continue.`, denied: `${EN.cap(to)} cannot be written to. Check for write protection or antivirus software, or choose another folder.`,
    disk: `Something went wrong while writing to ${to}. Connect it again and try once more.`, toobig: 'This drive cannot hold a file this large.',
  }),
  kept: (p, k) => ({
    denied: k === 'iphone' ? 'The iPhone did not allow deleting. Unlock it, check that Settings > your name > iCloud > Photos is off, then try again.' : `The ${p} did not allow deleting. Plug the cable in again, tap Allow, then try once more. For an SD card, also check its write protection.`,
    nophone: `Plug the cable in again, unlock the ${p}, then try once more.`, empty: 'The iPhone is locked, so its photos are not visible. Unlock it and try again.',
    many: 'More than one iPhone or iPad is connected. Leave only the one to delete from.', phone: `The ${p} was disconnected. Plug the cable in again, then try once more.`,
  }),

  endProblem: 'Moving stopped', endStopped: 'Stopped', endMoved: (n, to) => `Moved ${n} to ${to}`, endAlready: to => `Everything is already on ${to}`, endNothing: 'Nothing could be moved',
  sum: (s, t, v) => `${s} in ${t}, at ${v}/s.`, sumUntil: (n, s, t, v) => `Moved ${n} (${s}) until then, in ${t} at ${v}/s.`,
  byPhone: 'Every file was read back from the drive and matches the checksum the iPhone calculated from its original.', byStream: 'Every file was read back from the drive and matches what the phone sent.',
  unseen: n => `For ${n}, the iPhone did not show the edited version, so only the original was moved.`, skipped: n => `${n} already there, skipped.`,
  openFolder: 'Open folder', toList: 'Back to the list', keepThem: 'Close without deleting', failedList: n => `Not moved: ${n}`,
  erased: (n, p) => `Deleted ${n} from your ${p}`, eraseStopped: 'Stopped before deleting', eraseFailed: 'Nothing was deleted', emptied: s => `Freed up ${s}.`,
  left: {
    halfway: n => `${n} partly deleted last time. Unplug the cable, plug it in again, then delete once more.`,
    unlisted: n => `${n} not deleted, because the iPhone does not show them to a PC. Find them by the dates below and delete them in the Photos app.`,
    uncopied: n => `${n} kept, because an edited version could not be copied. Check and delete in the Photos app on the iPhone.`,
    unsure: n => `${n} kept, because it was not certain which one it is in the list Windows sees. Setting Settings > Photos > Transfer to Mac or PC to Keep Originals and plugging the cable in again can help. Otherwise delete it in the Photos app.`,
    nocopy: n => `${n} kept, because it changed in the meantime or its copy could not be confirmed. Read the photo list again, then retry.`,
    refused: (n, p) => `${n} still on the ${p}. Plug the cable in again and try once more.`,
  },
  leftList: n => `Not deleted: ${n}`,
  leftWhy: { halfway: 'Partly deleted', unlisted: 'Not shown to a PC', uncopied: 'Edited version not copied', unsure: 'Not certain which one', nocopy: 'Copy not confirmed', covered: 'Edited video', refused: 'Still there' },

  own: n => `Edited videos (${n}) have to be deleted in the Photos app on the iPhone.`, how: 'How to delete them', byHand: 'Delete in Photos', ok: 'Close',
  askOwn: n => `Edited videos (${n}) are left out. The iPhone does not delete them over a cable, so they have to be deleted in the Photos app.`,
  howTitle: n => `Delete edited videos in the Photos app (${n})`,
  howText: 'The iPhone does not delete trimmed or edited videos when a PC asks it to. In the Photos app you can delete them all at once.',
  howSteps: ['In the Photos app, open Library, tap the Sort and Filter button, then Filter.', 'Turn on both Videos and Edited.', 'Tap Select, drag across all of them, then tap the trash can.', 'Delete them from Recently Deleted too, to free up the space right away.', 'Plug the cable in again and this list is updated.'],
  howSafe: (n, to) => `This shows ${n}. All of them are already on ${to}, so they are safe to delete.`,
  howWait: n => `This also shows videos you have not moved yet (${n}). Move them first, then delete.`,
  cloudTab: 'iPhone app',
  clOff: ['Use this PC as your own iCloud', 'When this is on, the MoveBox app on your iPhone keeps photos, files, contacts and calendars on the drive you choose, and you can open them again any time.'],
  clOn: ['Your iPhone app can connect', 'MoveBox stays next to the clock after you close this window. It can’t be reached while the PC is asleep or off.'],
  clLost: ['Connect your drive', d => `The drive that was in use (${d}) is not here. Plug it in and MoveBox continues by itself.`],
  clStart: 'Turn on', clStop: 'Turn off', clKeep: 'Keep on', clChange: 'Change', clOpen: 'Open folder', clNoDrive: 'Choose a drive',
  clCount: (n, w) => w ? `${EN.num(n)} photos visible in the app. Adding ${EN.num(w)} more.` : `${EN.num(n)} photos visible in the app`,
  clPhones: 'Connected iPhones', clNone: 'None yet', clAdd: 'Add an iPhone', clForget: 'Disconnect', clNow: 'Connected now', clAgo: t => `Connected ${t} ago`, clMinute: n => `${n} min`, clHour: n => `${n} h`, clDay: n => `${n} d`,
  clAwayMark: ', from outside', clCableMark: ', by cable', clNameless: 'iPhone', clForgetAsk: [n => `Disconnect ${n}?`, 'The app on this iPhone will no longer be able to open this PC. Everything already kept stays where it is. Scan a new QR code to connect again.'],
  clOut: 'Use away from home', clOutOff: ['Off', 'Open this PC from your iPhone anywhere. Sign in once with a free Tailscale account.'], clOutWait: ['Getting ready', 'This takes a moment.'],
  clOutLogin: ['Please sign in', 'Sign in to Tailscale in the browser and choose Connect. MoveBox continues by itself.'], clOutAllow: ['One more thing to allow', 'Choose Enable in the browser to get an https address.'], clOutLoginDo: 'Open sign-in page', clOutAllowDo: 'Open that page',
  clOutReady: ['You can connect from anywhere', a => `${a}. Only your own iPhones have a key.`], clOutFail: ['Could not connect', 'Check the internet connection. MoveBox tries again in 30 seconds.'],
  clBackup: 'Full iPhone backup', clNever: 'No backup yet', clBackupIdle: 'Keeps everything, including settings, app data and messages. Plug in the cable, or start it from the iPhone app.', clLast: (d, s) => `Last backup ${d}, ${s}`,
  clBackupDo: 'Back up now', clBackupStop: 'Stop', clAsk: ['Enter your passcode on the iPhone', 'The iPhone asks for its passcode. The backup starts once you enter it.'], clRun: p => `Backing up ${p}`, clRunNote: (n, s) => `${EN.num(n)} files, ${s}. You can keep using the iPhone.`,
  clFail: { cable: ['iPhone not found', 'Plug it in with a cable and unlock it. After the first time, the same Wi-Fi is enough.'], trust: ['Choose Trust on the iPhone', 'Plug the cable in again and the question appears.'], locked: ['The passcode was not entered', 'Unlock the iPhone, start again, and enter the passcode when it asks.'], full: ['Not enough space on the drive', 'Free some space or choose another drive.'],
    drive: ['The drive was disconnected', 'Plug it in and start again to continue.'], lost: ['The iPhone was disconnected', 'Start again to receive only what is left.'], busy: ['Photos are being moved', 'Start the backup when that is finished.'], apple: ['Please open the Apple Devices app', 'It has to be open to talk to the iPhone.'], phone: ['The iPhone stopped the backup', 'Restart the iPhone and try once more.'] },
  clRestore: 'Restore', clRestoreTitle: 'Put it back on an iPhone', clRestoreText: 'Apple’s own Apple Devices app does the restoring. The button below adds this backup to its list and opens the app.',
  clRestoreSteps: ['Plug the iPhone in with a cable.', 'On the iPhone, open Settings, your name, Find My, and turn off Find My iPhone.', 'In Apple Devices, choose your iPhone, then Restore Backup.', 'Check the date and restore. What is on the iPhone now is replaced by what was there at the time of the backup.'], clRestoreGo: 'Open in Apple Devices',
  clAuto: 'Start with Windows', clAutoNote: 'Turns on by itself, without a window, when the PC starts.',
  clAwake: 'Keep the PC awake', clAwakeNote: 'The PC does not go to sleep by itself while this is on. The monitor may still turn off.',
  clWall: 'Windows may be blocking your iPhone.', clWallDo: 'Allow', clPort: 'The server could not start. Quit MoveBox and open it again.',
  clJoin: ['Scan this code with your iPhone', ["Install the MoveBox app on your iPhone. See 'iPhone app setup.txt'.", 'In the app, choose My PC and scan this code.', 'If the iPhone asks about the local network, tap Allow.'], 'One iPhone can use this code once, within 10 minutes. Do not show it to anyone else.'], clBehind: "The app on that iPhone is an older version, so it was not connected. Install MoveBox.ipa again as described in 'iPhone app setup.txt', then scan.", clQR: 'QR code for the iPhone app', clClose: 'Close code',
  clAbout: ['What your iPhone can do', ['Keep photos and videos automatically, and browse them by date and album.', 'Free up space by deleting photos that are safely kept.', 'Put files in, take them out, and share them with a link.', 'Keep and bring back contacts, calendars and reminders.'], 'Photos go into the same folder as when you use the cable, as ordinary files.'],
  clPickTitle: 'Which drive should keep everything?', clPickText: 'What is already kept stays on its original drive.',
  cap: s => s[0].toUpperCase() + s.slice(1),
  orders: { big: 'Largest first', small: 'Smallest first', name: 'By name' }, oNew: 'Newest first', oOld: 'Oldest first', oBig: 'Largest first', oSmall: 'Smallest first', oName: 'By name',
  filesTab: 'All files', fKinds: { photo: 'Photos', video: 'Videos', doc: 'Documents', audio: 'Music', etc: 'Other' },
  fWhereLabel: 'Where', fWhereAll: 'Whole drive', fWhereMoved: 'Moved from phones', fWhereRest: 'Everything else',
  fFind: 'Find by name', fSortLabel: 'Sort', fDate: 'Date', fName: 'Name', fSize: 'Size', fKind: 'Kind',
  fUps: { date: ['Newest first', 'Oldest first'], name: ['Z to A', 'A to Z'], size: ['Largest first', 'Smallest first'], kind: ['Reversed', 'By kind'] },
  fLookLabel: 'View', fGridLook: 'Grid', fListLook: 'List', fTree: 'By folder', fGridLabel: 'Files on the drive',
  fBusy: n => `Looking through the drive, ${n} so far`, fNone: ['No files', 'This drive is empty.'], fGone: ['Connect the drive', 'Every file on it will appear here.'],
  fHint: 'Click to select, double-click to open.', fReady: 'Sending to the iPhone keeps the files here as they are.', fTo: 'Receiving iPhone', fSend: 'Send to iPhone', fPick: 'Choose from this PC', fShow: 'Show in folder',
  fNoPhone: ['Connect the iPhone app first', 'Install MoveBox on your iPhone and scan the QR code on the iPhone app screen. Then you can send files right away.', 'Go to iPhone app'],
  sGoing: (to, n, all) => `Sending to ${to}, ${n} of ${all}`, sWait: (to, n) => `${n} waiting for ${to}`, sDone: (to, n) => `Sent ${n} to ${to}`,
  sOpen: 'They are received when you open MoveBox on the iPhone.', sKept: 'Photos and videos are in Photos. Other files, and formats Photos does not accept, are in the MoveBox folder of the Files app.', sFailed: (n, names) => `${n} could not be added (${names}).`, sStop: 'Stop sending', sClose: 'Close',
  sWhy: { gone: 'The files were not found on the PC.', full: 'The iPhone does not have enough space.', bad: 'They could not be added to the iPhone. Please send them again.', denied: 'Allow MoveBox to access Photos in the iPhone settings.' },
  clSend: 'Send to iPhone', clSendNote: 'Choose photos, videos or files on this PC and put them on your iPhone.', clSendDrive: 'Choose on the drive', clSendPick: 'Choose on this PC',
};

const TEXT = { ko: KO, en: EN };
let L = KO;

function remember(key, value) {
  try { if (value === undefined) return localStorage.getItem(key); localStorage.setItem(key, value); } catch { /* 없어도 된다 */ }
  return null;
}

// dress 는 언어와 색상을 화면에 입힌다.
function dress(lang, theme) {
  const root = document.documentElement;
  if (TEXT[lang] && root.lang !== lang) { root.lang = lang; remember('lang', lang); }
  L = TEXT[root.lang] || KO;
  if (theme && root.dataset.theme !== theme) { root.dataset.theme = theme; remember('theme', theme); }
}
dress(remember('lang') || (navigator.language.startsWith('ko') ? 'ko' : 'en'), remember('theme') || 'sea');
