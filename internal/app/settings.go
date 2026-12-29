package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Settings 는 다음에 열 때도 기억할 것들이다.
type Settings struct {
	Serial    string `json:"serial"`    // 지난번에 쓴 외장하드
	Folder    string `json:"folder"`    // 그 드라이브 안의 폴더
	KeepNames bool   `json:"keepNames"` // 파일 이름 앞에 날짜를 붙이지 않음
	Hidden    bool   `json:"hidden"`    // 숨긴 사진도 옮김
}

const defaultFolder = "아이폰 사진"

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
	s := Settings{Folder: defaultFolder}
	if data, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	if s.Folder == "" {
		s.Folder = defaultFolder
	}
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
