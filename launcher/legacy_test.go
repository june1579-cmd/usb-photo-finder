package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func tree(root string) string {
	var out []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			r, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(r))
		}
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, " ")
}

func oldProgram(t *testing.T, base string) string {
	old, id := filepath.Join(base, "sortbox"), strings.TrimSpace(runtimeID)
	put(t, filepath.Join(old, "SortBox.exe"), "MZ … "+oldMark+" …")
	put(t, filepath.Join(old, "사용법.txt"), "소트박스 사용법\n")
	put(t, filepath.Join(old, "라이선스.txt"), "소트박스에 함께 쓴 공개 소프트웨어와 자료\n")
	put(t, filepath.Join(old, "runtime", "id.txt"), id)
	put(t, filepath.Join(old, "runtime", "pythonw.exe"), "py")
	return old
}

func TestAdoptAndTidy(t *testing.T) {
	base := t.TempDir()
	home, old := filepath.Join(base, "sort"), oldProgram(t, base)
	put(t, filepath.Join(home, "sort.exe"), "MZ")
	pack(t, home, strings.TrimSpace(runtimeID), 9_000)
	put(t, filepath.Join(home, "parts", "사진.jpg"), "사용자가 넣어 둔 것")
	adopt(home, 0)
	if err := prepare(home, func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	if got := tree(home); got != "parts/사진.jpg runtime/id.txt runtime/pythonw.exe sort.exe" { // 이어받았으므로 조각은 풀지 않고 치운다
		t.Fatal(got)
	}
	tidy(home)
	if exists(old) {
		t.Fatal("예전 폴더가 남음", tree(old))
	}
	tidy(home) // 두 번 불러도 괜찮다
}

func TestTidyKeepsOthers(t *testing.T) {
	base := t.TempDir()
	home, old := filepath.Join(base, "sort"), oldProgram(t, base)
	put(t, filepath.Join(home, "runtime", "id.txt"), strings.TrimSpace(runtimeID)) // 이미 풀어 둔 것이 있으면 예전 것은 버린다
	put(t, filepath.Join(old, "가족 사진", "a.jpg"), "사진")
	put(t, filepath.Join(old, "parts", "내 파일.txt"), "메모")
	put(t, filepath.Join(old, "parts", "rt-0123456789.001"), "조각")
	put(t, filepath.Join(old, "사용법.txt"), "내가 고쳐 쓴 글")
	adopt(home, 0)
	tidy(home)
	if got := tree(old); got != "parts/내 파일.txt 가족 사진/a.jpg 사용법.txt" {
		t.Fatal(got)
	}
}

func TestTidyOnlyOurs(t *testing.T) {
	base := t.TempDir()
	home, old := filepath.Join(base, "sort"), oldProgram(t, base)
	put(t, filepath.Join(old, "SortBox.exe"), "MZ 이름만 같은 다른 프로그램")
	before := tree(base)
	adopt(home, 0)
	tidy(home)
	if tree(base) != before {
		t.Fatal(tree(base))
	}
}

func TestTidySameFolder(t *testing.T) { // 새 sort.exe 를 예전 폴더에 넣고 열었을 때
	base := t.TempDir()
	old := oldProgram(t, base)
	put(t, filepath.Join(old, "sort.exe"), "MZ")
	adopt(old, 0)
	tidy(old)
	if got := tree(old); got != "runtime/id.txt runtime/pythonw.exe sort.exe 라이선스.txt 사용법.txt" {
		t.Fatal(got)
	}
}

func TestMoveData(t *testing.T) {
	base := t.TempDir()
	if got := moveData(base, 0); got != filepath.Join(base, "sort") || exists(got) {
		t.Fatal("처음 쓰는 PC", got)
	}
	put(t, filepath.Join(base, "SortBox", "sortbox.sqlite"), "기록")
	put(t, filepath.Join(base, "SortBox", "기록", "정리.csv"), "표")
	_ = os.Mkdir(filepath.Join(base, "sort"), 0o755) // 빈 폴더가 먼저 있어도 된다
	got := moveData(base, 0)
	if got != filepath.Join(base, "sort") || tree(base) != "sort/sortbox.sqlite sort/기록/정리.csv" {
		t.Fatal(got, tree(base))
	}
	put(t, filepath.Join(base, "SortBox", "sortbox.sqlite"), "나중에 예전 것을 또 열었을 때 생긴 빈 기록")
	if got = moveData(base, 0); got != filepath.Join(base, "sort") {
		t.Fatal(got)
	}
	if b, _ := os.ReadFile(filepath.Join(got, "sortbox.sqlite")); string(b) != "기록" {
		t.Fatal("새 기록을 덮어씀")
	}
	base = t.TempDir()
	put(t, filepath.Join(base, "SortBox", "sortbox.sqlite"), "기록")
	put(t, filepath.Join(base, "sort", "남의 것.txt"), "이름이 같은 다른 폴더") // 옮길 수 없으면 예전 자리를 쓴다
	if got = moveData(base, 1); got != filepath.Join(base, "SortBox") || !exists(filepath.Join(got, "sortbox.sqlite")) {
		t.Fatal(got, tree(base))
	}
}
