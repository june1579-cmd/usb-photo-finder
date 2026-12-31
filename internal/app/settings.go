package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"movebox/internal/phone"
)

// Settings 는 다음에 열 때도 기억할 것들이다.
type Settings struct {
	Serial    string            `json:"serial"`           // 지난번에 쓴 드라이브
	Folder    string            `json:"folder,omitempty"` // 옛 판에서 고른 폴더
	Folders   map[string]string `json:"folders"`          // 드라이브와 휴대폰 종류 → 그 드라이브 안의 폴더
	Places    []string          `json:"places"`           // 드라이브 문자 없이 직접 고른 네트워크 폴더(\\서버\공유\)
	KeepNames bool              `json:"keepNames"`        // 파일 이름 앞에 날짜를 붙이지 않음
	Hidden    bool              `json:"hidden"`           // 숨긴 사진도 옮김
	Lang      string            `json:"lang"`             // ko, en
	Theme     string            `json:"theme"`            // 색상
	Cloud     CloudSettings     `json:"cloud"`            // 아이폰 앱의 서버
	Sign      SignSettings      `json:"sign"`             // 아이폰 앱의 사용 허가
}

// Themes 는 고를 수 있는 색상과, 창이 열리는 동안 보일 바탕색이다. 색 하나하나는 frontend/themes.css 에 있다.
var Themes = []struct {
	Name    string
	R, G, B uint8
}{{"sea", 7, 59, 64}, {"night", 24, 30, 84}, {"forest", 24, 61, 38}, {"plum", 74, 22, 62}, {"mono", 34, 34, 34}}

func themed(name string) int {
	return max(0, slices.IndexFunc(Themes, func(t struct {
		Name    string
		R, G, B uint8
	}) bool {
		return t.Name == name
	}))
}

// home 은 설정과 기록을 둘 폴더다. 프로그램 폴더에 두어 폴더째 옮기면 따라가게 하고, 쓸 수 없으면 사용자 폴더에 둔다.
func home(dir string) string {
	probe := filepath.Join(dir, ".write-test")
	if f, err := os.Create(probe); err == nil {
		f.Close()
		os.Remove(probe)
		return dir
	}
	if base, err := os.UserCacheDir(); err == nil {
		dir = filepath.Join(base, "MoveBox")
		_ = os.MkdirAll(dir, 0o755)
	}
	return dir
}

func loadSettings(dir string) Settings {
	s := Settings{}
	if data, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	if s.Folders == nil {
		s.Folders = map[string]string{}
	}
	if s.Folder != "" && s.Serial != "" && s.Folder != folders[phone.IPhone][0] { // 옛 판에서 직접 고른 폴더
		s.Folders[s.Serial+"|"+string(phone.IPhone)] = s.Folder
	}
	s.Folder = ""
	if s.Lang != "ko" && s.Lang != "en" {
		s.Lang = systemLang()
	}
	s.Theme = Themes[themed(s.Theme)].Name
	return s
}

func (s Settings) save(dir string) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	temp := filepath.Join(dir, "settings.json.new")
	if err = os.WriteFile(temp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(temp, filepath.Join(dir, "settings.json"))
}

// Log 는 문제가 생겼을 때 까닭을 찾기 위한 기록이다. 사진 내용은 적지 않는다.
type Log struct {
	mu   sync.Mutex
	name string
}

func openLog(dir string) *Log {
	l := &Log{name: filepath.Join(dir, "movebox_log.txt")}
	if st, err := os.Stat(l.name); err == nil && st.Size() > 2<<20 {
		_ = os.Rename(l.name, filepath.Join(dir, "movebox_log_old.txt"))
	}
	return l
}

// Printf 는 한 줄을 적는다.
func (l *Log) Printf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "[%s] %s\r\n", time.Now().Format(time.DateTime), fmt.Sprintf(format, args...))
}

func size(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v, i := float64(n), 0
	for v >= 1000 && i < len(units)-1 {
		v, i = v/1000, i+1
	}
	if i == 0 {
		return fmt.Sprintf("%d%s", n, units[0])
	}
	return fmt.Sprintf("%.1f%s", v, units[i])
}

// crashes 는 프로그램이 갑자기 꺼지면 그 까닭이 남게 해 두고, 지난번에 남은 것이 있으면 기록으로 옮긴다.
func (l *Log) crashes() {
	dir, err := os.UserCacheDir()
	if err != nil {
		return
	}
	dir = filepath.Join(dir, "MoveBox")
	_ = os.MkdirAll(dir, 0o755)
	name := filepath.Join(dir, "crash.txt")
	if b, _ := os.ReadFile(name); len(b) > 0 {
		l.Printf("지난번에 갑자기 꺼졌습니다\n%s", b[:min(len(b), 8000)])
	}
	if f, err := os.Create(name); err == nil {
		_ = debug.SetCrashOutput(f, debug.CrashOptions{})
		f.Close()
	}
}
