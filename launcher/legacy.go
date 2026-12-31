package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// 이 프로그램은 2026년 12월 31일까지 '소트박스'(SortBox.exe, program\sortbox)였다.
// 새 이름으로 처음 열 때 예전 기록과 실행 파일을 이어받고, 예전 폴더에 우리가 넣었던 것만 치운다.

// oldMark 는 예전 SortBox.exe 안에 들어 있는 글. 이름만 같은 다른 파일을 건드리지 않으려고 내용으로 확인한다.
const oldMark = "sortbox-7c0d52ae"

var partName = regexp.MustCompile(`^rt-[0-9a-f]{10}\.\d{3}$`)

func holds(path, text string) bool {
	b, err := os.ReadFile(path)
	return err == nil && bytes.Contains(b, []byte(text))
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// ourRuntime 은 우리가 푼 실행 파일 폴더이면 그 이름표를 돌려준다.
func ourRuntime(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "id.txt"))
	if id := strings.TrimSpace(string(b)); err == nil && strings.HasPrefix(id, "rt-") {
		return id
	}
	return ""
}

// oldHome 은 나란히 있는 예전 폴더. 없거나 우리 것이 아니면 빈 글이다.
func oldHome(home string) string {
	old := filepath.Join(filepath.Dir(home), "sortbox")
	if holds(filepath.Join(old, "SortBox.exe"), oldMark) {
		return old
	}
	return ""
}

// moveData 는 기록이 든 폴더(이름, 분류, 분석한 것, 되돌리기 기록)를 새 이름으로 바꾸고 쓸 곳을 돌려준다.
// 바꾸지 못하면 예전 자리를 그대로 쓴다. 어느 쪽이든 기록은 사라지지 않는다.
func moveData(base string, tries int) string {
	now, old := filepath.Join(base, "sort"), filepath.Join(base, "SortBox")
	has := func(d string) bool { return exists(filepath.Join(d, "sortbox.sqlite")) }
	if has(now) || !has(old) {
		return now
	}
	for i := 0; ; i++ { // 방금 닫은 예전 창이 파일을 놓을 때까지 잠깐 걸린다
		_ = os.Remove(now) // 비어 있을 때만 지워진다
		if os.Rename(old, now) == nil {
			return now
		}
		if i >= tries {
			return old
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// adopt 는 예전 폴더에 풀어 둔 실행 파일을 가져와, 다시 푸는 시간과 자리를 아낀다.
func adopt(home string, tries int) {
	old, run := oldHome(home), filepath.Join(home, "runtime")
	if old == "" || exists(run) || strings.EqualFold(old, home) || ourRuntime(filepath.Join(old, "runtime")) != strings.TrimSpace(runtimeID) {
		return
	}
	for i := 0; os.Rename(filepath.Join(old, "runtime"), run) != nil && i < tries; i++ {
		time.Sleep(250 * time.Millisecond)
	}
}

// tidy 는 새 프로그램이 제대로 열린 뒤에 예전 폴더를 치운다. 다른 파일이 하나라도 있으면 그 파일과 폴더는 남는다.
func tidy(home string) {
	old := oldHome(home)
	if old == "" {
		return
	}
	if !strings.EqualFold(old, home) {
		if run := filepath.Join(old, "runtime"); ourRuntime(run) != "" && os.RemoveAll(run) != nil {
			return // 아직 쓰는 중이다. 다음에 열 때 다시 한다
		}
		names, _ := os.ReadDir(filepath.Join(old, "parts"))
		for _, n := range names {
			if partName.MatchString(n.Name()) {
				_ = os.Remove(filepath.Join(old, "parts", n.Name()))
			}
		}
		_ = os.Remove(filepath.Join(old, "parts"))
		for name, first := range map[string]string{"사용법.txt": "소트박스 사용법", "라이선스.txt": "소트박스에 함께 쓴"} {
			if p := filepath.Join(old, name); holds(p, first) {
				_ = os.Remove(p)
			}
		}
	}
	_ = os.Remove(filepath.Join(old, "SortBox.exe"))
	_ = os.Remove(old) // 비어 있을 때만 지워진다
}
