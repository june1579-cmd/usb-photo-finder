package mover

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"movebox/internal/drive"
	"movebox/internal/library"
)

// 옮긴 기록은 드라이브 안에 둔다. 다른 PC 에 꽂아도 이미 옮긴 것을 알아본다.
const ledgerDir, ledgerName = ".movebox", "moved.jsonl"

// record 는 검사까지 마친 파일 하나의 기록이다.
type record struct {
	Phone string    `json:"phone"` // 아이폰 고유 번호를 되돌릴 수 없게 줄인 값
	From  string    `json:"from"`  // 아이폰 안의 자리
	Size  int64     `json:"size"`
	SHA1  string    `json:"sha1"`
	To    string    `json:"to"`    // 드라이브 안의 자리
	Check string    `json:"check"` // phone: 아이폰이 계산한 값과 같음, stream: 받으면서 계산한 값과 같음
	At    time.Time `json:"at"`
}

type fileKey struct {
	from string
	size int64
}

// Ledger 는 드라이브 한 폴더의 옮긴 기록이다.
type Ledger struct {
	root  string
	phone string
	mu    sync.Mutex
	done  map[fileKey]record
	dirs  map[string]map[string]int64 // 드라이브의 폴더 → 파일 이름(소문자) → 크기
	f     *os.File
}

// PhoneTag 는 기록에 남길 아이폰 표시다.
func PhoneTag(udid string) string {
	h := sha256.Sum256([]byte("movebox:" + udid))
	return hex.EncodeToString(h[:4])
}

// OpenLedger 는 root 폴더의 기록을 읽는다. 폴더가 아직 없어도 된다.
func OpenLedger(root, udid string) *Ledger {
	l := &Ledger{root: root, phone: PhoneTag(udid), done: map[fileKey]record{}, dirs: map[string]map[string]int64{}}
	f, err := os.Open(filepath.Join(root, ledgerDir, ledgerName))
	if err != nil {
		return l
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		var rec record
		if len(line) > 2 && json.Unmarshal(line, &rec) == nil && rec.Phone == l.phone { // 적다가 끊긴 줄은 건너뛴다
			l.done[fileKey{rec.From, rec.Size}] = rec
		}
		if err != nil {
			return l
		}
	}
}

// Close 는 기록 파일을 닫는다.
func (l *Ledger) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		_ = l.f.Sync()
		l.f.Close()
		l.f = nil
	}
}

func (l *Ledger) add(from string, size int64, sum []byte, to, check string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		dir := filepath.Join(l.root, ledgerDir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		drive.Hide(dir)
		f, err := os.OpenFile(filepath.Join(dir, ledgerName), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		if st, err := f.Stat(); err == nil && st.Size() > 0 { // 지난번에 적다가 끊겼으면 새 줄에서 시작한다
			last := make([]byte, 1)
			if _, err = f.ReadAt(last, st.Size()-1); err == nil && last[0] != '\n' {
				_, _ = f.WriteString("\n")
			}
		}
		l.f = f
	}
	rec := record{Phone: l.phone, From: from, Size: size, SHA1: hex.EncodeToString(sum), To: filepath.ToSlash(to), Check: check, At: time.Now().Truncate(time.Second)}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if _, err = l.f.Write(append(line, '\n')); err != nil {
		return err
	}
	l.done[fileKey{from, size}] = rec
	l.note(rec.To, size)
	return nil
}

// sync 는 지금까지의 기록을 디스크에 내려 적는다.
func (l *Ledger) sync() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		_ = l.f.Sync()
	}
}

// folder 는 드라이브의 폴더 하나를 읽어 둔다. l.mu 를 쥔 채 부른다.
func (l *Ledger) folder(rel string) map[string]int64 {
	if m, ok := l.dirs[rel]; ok {
		return m
	}
	m := map[string]int64{}
	entries, _ := os.ReadDir(filepath.Join(l.root, filepath.FromSlash(rel)))
	for _, e := range entries {
		if st, err := e.Info(); err == nil && !e.IsDir() {
			m[strings.ToLower(e.Name())] = st.Size()
		}
	}
	l.dirs[rel] = m
	return m
}

func (l *Ledger) note(rel string, size int64) {
	dir, name := slashSplit(rel)
	l.folder(dir)[strings.ToLower(name)] = size
}

func slashSplit(rel string) (dir, name string) {
	rel = filepath.ToSlash(rel)
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i], rel[i+1:]
	}
	return "", rel
}

// refresh 는 폴더를 다시 읽게 한다. 사용자가 그사이 드라이브를 정리했을 수 있다.
func (l *Ledger) refresh() {
	l.mu.Lock()
	l.dirs = map[string]map[string]int64{}
	l.mu.Unlock()
}

func (l *Ledger) find(f library.File) (record, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec, ok := l.done[fileKey{f.Path, f.Size}]
	if !ok {
		return rec, false
	}
	dir, name := slashSplit(rec.To)
	size, there := l.folder(dir)[strings.ToLower(name)]
	return rec, there && size == rec.Size // 기록만 있고 파일이 없으면 옮기지 않은 것으로 본다
}

// Where 는 이 파일의 복사본이 있는 자리다. 없으면 빈 글이다.
func (l *Ledger) Where(f library.File) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if rec, ok := l.done[fileKey{f.Path, f.Size}]; ok {
		return filepath.Join(l.root, filepath.FromSlash(rec.To))
	}
	return ""
}

// Moved 는 이 사진의 모든 파일이 드라이브에 검사까지 마친 채 있는지 본다.
func (l *Ledger) Moved(it *library.Item) bool {
	for _, f := range it.Files {
		if _, ok := l.find(f); !ok {
			return false
		}
	}
	return len(it.Files) > 0
}

// Safe 는 지우기 바로 전에 드라이브의 파일을 하나하나 다시 확인한다.
func (l *Ledger) Safe(it *library.Item) bool {
	for _, f := range it.Files {
		l.mu.Lock()
		rec, ok := l.done[fileKey{f.Path, f.Size}]
		l.mu.Unlock()
		if !ok {
			return false
		}
		st, err := os.Stat(filepath.Join(l.root, filepath.FromSlash(rec.To)))
		if err != nil || st.Size() != rec.Size {
			return false
		}
	}
	return len(it.Files) > 0
}

// Stem 은 옮긴 파일의 이름에서 확장자와 '_편집본' 을 떼어 낸다. 사진 한 장에서 나온 파일들은 이 줄기가 같다.
func Stem(name string) (stem string, edited bool) {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	stem = trimEdited(base)
	return stem, stem != base
}
