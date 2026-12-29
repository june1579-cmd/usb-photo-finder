package wpd_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"movebox/internal/wpd"
)

// 가짜 장치(tests/fake_wpd)를 Windows SDK 의 규격으로 만들어 끼우고, 함수 번호와 인자가 하나라도 틀리면 드러나게 한다.
func TestAgainstFake(t *testing.T) {
	name := os.Getenv("FAKE_WPD_DLL")
	if name == "" {
		t.Skip("FAKE_WPD_DLL 이 없음")
	}
	dll := windows.NewLazyDLL(name)
	root := t.TempDir()
	at := time.Date(2025, 8, 1, 10, 20, 30, 0, time.UTC)
	files := map[string]string{}
	for _, f := range []string{`202508__\IMG_0001.HEIC`, `202508__\IMG_0001.MOV`, `202508_a\IMG_0001.HEIC`, `202507__\IMG_0100.JPG`, `202401__\한글 이름 사진.PNG`} {
		p := filepath.Join(root, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(strings.Repeat(f, 50)), 0o644)
		os.Chtimes(p, at, at)
		files[filepath.ToSlash(strings.ReplaceAll(f, `\`, "/"))] = p
	}
	for i := 0; i < 30; i++ {
		p := filepath.Join(root, "202506__", "IMG_1"+string(rune('A'+i))+".HEIC")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	t.Setenv("FAKE_PHONE", root)
	os.Setenv("FAKE_FAULT", "")
	setFault := func(v string) {
		p, _ := windows.UTF16PtrFromString("FAKE_FAULT")
		q, _ := windows.UTF16PtrFromString(v)
		windows.SetEnvironmentVariable(p, q)
	}

	err := wpd.Do(func() error {
		if r, _, _ := dll.NewProc("install").Call(); int32(r) < 0 {
			t.Fatalf("끼우기 실패 %x", r)
		}
		ids, err := wpd.Phones()
		if err != nil || len(ids) != 1 || !strings.Contains(ids[0], "vid_05ac") {
			t.Fatal(ids, err)
		}
		setFault("denied")
		if _, err = wpd.Open(ids[0]); err != wpd.AccessDenied {
			t.Fatal(err)
		}
		setFault("")
		s, err := wpd.Open(ids[0])
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]wpd.Object{}
		walk := func(enter func(string) bool) {
			t.Helper()
			found = map[string]wpd.Object{}
			if err := s.Walk(context.Background(), enter, func(o wpd.Object) { found[o.Folder+"/"+o.Name] = o }); err != nil {
				t.Fatal(err)
			}
		}
		walk(nil)
		if len(found) != 35 {
			t.Fatal(len(found), found)
		}
		for f, p := range files {
			st, _ := os.Stat(p)
			o, ok := found[f]
			if !ok || o.Size != st.Size() || !o.Created.Equal(at) || !o.CanDelete || o.Tag != (wpd.Tag{}) {
				t.Errorf("%s %+v", f, o)
			}
		}
		if tag, err := s.Tag(found["202508__/IMG_0001.HEIC"].ID); err == nil || wpd.Lost(err) || tag != (wpd.Tag{}) { // 묻는 말에 답하지 못하는 장치
			t.Error(tag, err)
		}
		setFault("tags")
		walk(nil)
		for f, o := range found {
			if o.Tag != (wpd.Tag{Asset: "1B2C3D4E-1111-2222-3333-444455556666", File: "바다 & " + o.Name}) {
				t.Errorf("%s %+v", f, o.Tag)
			}
		}
		setFault("")
		walk(func(folder string) bool { return strings.HasPrefix(folder, "202508") })
		if len(found) != 3 {
			t.Fatal(found)
		}
		b, err := s.Thumb(found["202508__/IMG_0001.HEIC"].ID)
		if err != nil || len(b) < 100000 || b[0] != 0xFF {
			t.Fatal(len(b), err)
		}
		a, c := found["202508__/IMG_0001.HEIC"].ID, found["202508_a/IMG_0001.HEIC"].ID
		setFault("nodelete")
		errs, err := s.Delete([]string{a, c})
		if err != nil || len(errs) != 2 || errs[0] != wpd.AccessDenied {
			t.Fatal(errs, err)
		}
		setFault("")
		errs, err = s.Delete([]string{a, "없는 번호", c})
		if err != nil || len(errs) != 3 || errs[0] != nil || !errors.Is(errs[1], wpd.NotFound) || errs[2] != nil {
			t.Fatal(errs, err)
		}
		for f, gone := range map[string]bool{"202508__/IMG_0001.HEIC": true, "202508_a/IMG_0001.HEIC": true, "202508__/IMG_0001.MOV": false, "202507__/IMG_0100.JPG": false} {
			if _, err := os.Stat(files[f]); (err != nil) != gone {
				t.Error(f, err)
			}
		}
		setFault("fixed")
		walk(nil)
		for _, o := range found {
			if o.CanDelete {
				t.Error(o)
			}
		}
		setFault("empty")
		walk(nil)
		if len(found) != 0 {
			t.Error(found)
		}
		setFault("two")
		if ids, _ = wpd.Phones(); len(ids) != 2 {
			t.Error(ids)
		}
		setFault("")
		s.Close()
		if n, _, _ := dll.NewProc("live_objects").Call(); int32(n) != 0 {
			t.Errorf("놓아주지 않은 개체 %d개", int32(n))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestReal 은 진짜 Windows 의 휴대용 장치 기능을 불러 본다. 아이폰이 없어도 오류 없이 빈 목록이 와야 한다.
func TestReal(t *testing.T) {
	if os.Getenv("MOVEBOX_REAL_WPD") == "" {
		t.Skip()
	}
	if err := wpd.Do(func() error {
		ids, err := wpd.Phones()
		t.Log(ids, err)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
