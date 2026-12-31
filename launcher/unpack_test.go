package main

import (
	"archive/zip"
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pack(t *testing.T, home, id string, size int) map[string][]byte {
	files := map[string][]byte{"id.txt": []byte(id), "DLLs/하나.dll": make([]byte, 300_000), "site-packages/a/b.py": []byte("x = 1\n")}
	rand.New(rand.NewSource(1)).Read(files["DLLs/하나.dll"])
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, d := range files {
		w, _ := z.Create(n)
		_, _ = w.Write(d)
	}
	_ = z.Close()
	_ = os.MkdirAll(filepath.Join(home, "parts"), 0o755)
	for i, d := 0, b.Bytes(); len(d) > 0; i++ {
		n := min(size, len(d))
		if err := os.WriteFile(filepath.Join(home, "parts", id+"."+string(rune('0'+i/100))+string(rune('0'+i/10%10))+string(rune('0'+i%10))), d[:n], 0o644); err != nil {
			t.Fatal(err)
		}
		d = d[n:]
	}
	return files
}

func TestPrepare(t *testing.T) {
	id := strings.TrimSpace(runtimeID)
	home := t.TempDir()
	if err := prepare(home, func(int64, int64) {}); err == nil || !strings.Contains(err.Error(), "모자랍니다") {
		t.Fatal("조각이 없는데", err)
	}
	files := pack(t, home, id, 7_001)
	_ = os.MkdirAll(filepath.Join(home, "runtime"), 0o755) // 예전 판이 있던 자리
	_ = os.WriteFile(filepath.Join(home, "runtime", "id.txt"), []byte("예전"), 0o644)
	var last, total int64
	if err := prepare(home, func(a, b int64) { last, total = a, b }); err != nil {
		t.Fatal(err)
	}
	for n, d := range files {
		got, err := os.ReadFile(filepath.Join(home, "runtime", filepath.FromSlash(n)))
		if err != nil || !bytes.Equal(got, d) {
			t.Fatal(n, err)
		}
	}
	if last != total || total == 0 {
		t.Fatal("진행", last, total)
	}
	for _, n := range []string{"parts", "runtime.old", "runtime.new"} {
		if _, err := os.Stat(filepath.Join(home, n)); err == nil {
			t.Fatal("남아 있음", n)
		}
	}
	if err := prepare(home, nil); err != nil { // 다음부터는 아무것도 하지 않는다
		t.Fatal(err)
	}
}

func TestBroken(t *testing.T) {
	id := strings.TrimSpace(runtimeID)
	home := t.TempDir()
	pack(t, home, id, 50_000)
	names, _ := filepath.Glob(filepath.Join(home, "parts", "*"))
	_ = os.Remove(names[len(names)-1]) // 마지막 조각이 없음
	if err := prepare(home, func(int64, int64) {}); err == nil || !strings.Contains(err.Error(), "모자랍니다") {
		t.Fatal(err)
	}
	pack(t, home, id, 50_000)
	b, _ := os.ReadFile(names[2])
	b[100] ^= 0xFF // 한 글자가 깨짐
	_ = os.WriteFile(names[2], b, 0o644)
	if err := prepare(home, func(int64, int64) {}); err == nil {
		t.Fatal("깨진 조각을 풀었다")
	}
	if _, err := os.Stat(filepath.Join(home, "runtime")); err == nil {
		t.Fatal("깨진 것이 runtime 에 들어갔다")
	}
}

func TestPutApp(t *testing.T) {
	run := t.TempDir()
	a, err := putApp(run)
	if err != nil {
		t.Fatal(err)
	}
	b, err := putApp(run)
	if err != nil || a != b {
		t.Fatal(a, b, err)
	}
	if _, err := os.Stat(filepath.Join(a, "sortbox", "web", "index.html")); err != nil {
		t.Fatal(err)
	}
}
