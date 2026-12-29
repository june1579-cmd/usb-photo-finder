package apple_test

import (
	"bytes"
	"crypto/sha1"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"movebox/internal/apple"
	"movebox/internal/fakephone"
)

func start(t *testing.T, files map[string][]byte) *fakephone.Phone {
	t.Helper()
	root := t.TempDir()
	for name, data := range files {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p, err := fakephone.Start(root, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	t.Setenv("USBMUXD_SOCKET_ADDRESS", p.Address())
	return p
}

func open(t *testing.T) *apple.Phone {
	t.Helper()
	found, err := apple.Devices()
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}
	p, err := apple.Open(found[0])
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTalk(t *testing.T) {
	data := bytes.Repeat([]byte("송정 바다"), 400000)
	fake := start(t, map[string][]byte{"DCIM/100APPLE/IMG_0001.MOV": data, "DCIM/100APPLE/IMG_0002.HEIC": []byte("x")})
	for _, shuffle := range []bool{false, true} {
		fake.Set(func(p *fakephone.Phone) { p.Shuffle = shuffle })
		p := open(t)
		if p.Name != "바다의 iPhone" || p.Model != "iPhone14,2" || p.Version != "27.1" {
			t.Fatal(p.Name, p.Model, p.Version)
		}
		a, err := p.Files(5 * time.Second)
		if err != nil {
			t.Fatal(err)
		}
		names, err := a.Names("/DCIM/100APPLE")
		if err != nil || len(names) != 2 {
			t.Fatal(names, err)
		}
		if _, err = a.Names("/DCIM/없음"); !apple.IsMissing(err) {
			t.Fatal(err)
		}
		st, err := a.Stat("/DCIM/100APPLE/IMG_0001.MOV")
		if err != nil || st.Size != int64(len(data)) || st.Dir || st.MTime.IsZero() {
			t.Fatal(st, err)
		}
		n := 0
		paths := []string{}
		for i := 0; i < 500; i++ {
			paths = append(paths, "/DCIM/100APPLE/"+names[i%2])
		}
		if err = a.StatMany(paths, func(i int, info apple.Info, err error) {
			if err != nil || (i%2 == 0) != (info.Size == int64(len(data))) {
				t.Error(i, info, err)
			}
			n++
		}); err != nil || n != 500 {
			t.Fatal(n, err)
		}
		var got bytes.Buffer
		if err = a.ReadFile("/DCIM/100APPLE/IMG_0001.MOV", 1<<30, &got, nil); err != nil || !bytes.Equal(got.Bytes(), data) {
			t.Fatal(got.Len(), err)
		}
		f, err := a.Open("/DCIM/100APPLE/IMG_0001.MOV")
		if err != nil {
			t.Fatal(err)
		}
		part := make([]byte, 1<<21)
		if n, err := f.ReadAt(part, 1234567); n != len(part) || err != nil || !bytes.Equal(part, data[1234567:1234567+len(part)]) {
			t.Fatal(n, err)
		}
		if n, err := f.ReadAt(part, int64(len(data)-9)); n != 9 || err != io.EOF || !bytes.Equal(part[:9], data[len(data)-9:]) {
			t.Fatal(n, err)
		}
		f.Close()
		fake.Set(func(p *fakephone.Phone) { p.NoReadAt = true }) // 자리를 대고 읽을 줄 모르는 오래된 iOS
		got.Reset()
		if err = a.ReadFile("/DCIM/100APPLE/IMG_0001.MOV", 1<<30, &got, nil); err != nil || !bytes.Equal(got.Bytes(), data) {
			t.Fatal(got.Len(), err)
		}
		fake.Set(func(p *fakephone.Phone) { p.NoReadAt = false })
		sum, err := a.Hash("/DCIM/100APPLE/IMG_0001.MOV")
		want := sha1.Sum(data)
		if err != nil || !bytes.Equal(sum, want[:]) {
			t.Fatalf("%x %v", sum, err)
		}
		total, free, err := a.Space()
		if err != nil || total != 256<<30 || free != 9<<30 {
			t.Fatal(total, free, err)
		}
		a.Close()
		if _, err = a.Names("/DCIM"); apple.CodeOf(err) != apple.Unplugged {
			t.Fatal(err)
		}
	}
}

func TestTrouble(t *testing.T) {
	fake := start(t, map[string][]byte{"DCIM/100APPLE/IMG_0001.MOV": make([]byte, 1000)})
	d, _ := apple.Devices()
	fake.Set(func(p *fakephone.Phone) { p.Trusted = false })
	if _, err := apple.Open(d[0]); apple.CodeOf(err) != apple.NotPaired {
		t.Fatal(err)
	}
	fake.Set(func(p *fakephone.Phone) { p.Trusted, p.IsLocked = true, true })
	p := open(t)
	a, err := p.Files(time.Second) // 잠겨 있어도 신뢰할 때 받은 봉투로 열린다
	if err != nil {
		t.Fatal(err)
	}
	fake.Set(func(p *fakephone.Phone) { p.Latency = 3 * time.Second }) // 대답이 없는 아이폰
	began := time.Now()
	if _, err = a.Names("/DCIM"); apple.CodeOf(err) != apple.Unplugged || time.Since(began) > 2*time.Second {
		t.Fatal(err, time.Since(began))
	}
	fake.Unplug()
	if d, err := apple.Devices(); err != nil || len(d) != 0 {
		t.Fatal(d, err)
	}
	if _, err = p.Files(time.Second); apple.CodeOf(err) != apple.Unplugged {
		t.Fatal(err)
	}
	fake.Close()
	if _, err := apple.Devices(); apple.CodeOf(err) != apple.NoService || apple.ServiceRunning() {
		t.Fatal(err)
	}
}
