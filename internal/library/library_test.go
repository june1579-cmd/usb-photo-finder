package library_test

import (
	"testing"
	"time"

	"movebox/internal/apple"
	"movebox/internal/fakephone"
	"movebox/internal/library"
)

const kst = 9 * 3600

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.FixedZone("KST", kst))
	if err != nil {
		panic(err)
	}
	return t
}

func shots() []fakephone.Shot {
	return []fakephone.Shot{
		{Dir: "100APPLE", Name: "IMG_0001.HEIC", Size: 3000, Taken: at("2025-07-31 23:50:00"), Zone: kst, Live: 2000},
		{Dir: "100APPLE", Name: "IMG_0002.MOV", Size: 90000, Taken: at("2025-08-01 00:10:00"), Zone: kst, Video: true, Seconds: 12.5},
		{Dir: "100APPLE", Name: "IMG_0003.HEIC", Size: 4000, Taken: at("2025-08-02 09:00:00"), Zone: kst, Edited: 1500},
		{Dir: "100APPLE", Name: "IMG_0004.PNG", Size: 800, Taken: at("2025-08-03 09:00:00"), Zone: kst, Screen: true},
		{Dir: "100APPLE", Name: "IMG_0005.HEIC", Size: 700, Taken: at("2025-08-04 09:00:00"), Zone: kst, Trashed: true, Live: 500},
		{Dir: "100APPLE", Name: "IMG_0006.HEIC", Size: 600, Taken: at("2025-08-05 09:00:00"), Zone: kst, Hidden: true},
		// 나트랑(+7)에서 11월 30일 밤에 찍은 사진. 한국 시각으로는 12월 1일이지만 찍은 곳의 날짜로 정리한다
		{Dir: "101APPLE", Name: "IMG_1001.HEIC", Size: 500, Taken: at("2025-12-01 01:30:00"), Zone: 7 * 3600},
		{Dir: "101APPLE", Name: "IMG_1002.HEIC", Size: 500, Taken: at("2025-12-02 01:30:00"), Zone: kst, NoFile: true},
		{Dir: "101APPLE", Name: "IMG_1003.JPG", Size: 400, Taken: at("2025-12-03 08:00:00"), Zone: kst, NoRow: true},
		{Where: "PhotoData/CPLAssets/group12", Name: "0A1B2C3D-AAAA.HEIC", Origin: "IMG_7777.HEIC", Size: 900, Taken: at("2024-01-05 12:00:00"), Zone: kst, Live: 300},
	}
}

func read(t *testing.T, list bool, set func(*fakephone.Phone)) *library.Library {
	t.Helper()
	root := t.TempDir()
	if err := fakephone.Build(root, shots(), list); err != nil {
		t.Fatal(err)
	}
	fake, err := fakephone.Start(root, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fake.Close)
	if set != nil {
		fake.Set(set)
	}
	t.Setenv("USBMUXD_SOCKET_ADDRESS", fake.Address())
	d, _ := apple.Devices()
	p, err := apple.Open(d[0])
	if err != nil {
		t.Fatal(err)
	}
	a, err := p.Files(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	lib, err := library.Read(a, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

func TestWithList(t *testing.T) {
	lib := read(t, true, nil)
	if !lib.ByList || lib.ListErr != nil || lib.Trashed != 1 || lib.CloudOnly != 1 {
		t.Fatalf("%+v", lib)
	}
	want := []struct {
		name, wall          string
		size                int64
		files               int
		video, live, edited bool
	}{
		{"IMG_7777.HEIC", "2024-01-05 12:00", 1200, 2, false, true, false},
		{"IMG_0001.HEIC", "2025-07-31 23:50", 5000, 2, false, true, false},
		{"IMG_0002.MOV", "2025-08-01 00:10", 90000, 1, true, false, false},
		{"IMG_0003.HEIC", "2025-08-02 09:00", 5500, 2, false, false, true},
		{"IMG_0004.PNG", "2025-08-03 09:00", 800, 1, false, false, false},
		{"IMG_0006.HEIC", "2025-08-05 09:00", 600, 1, false, false, false},
		{"IMG_1001.HEIC", "2025-11-30 23:30", 500, 1, false, false, false},
		{"IMG_1003.JPG", "", 400, 1, false, false, false},
	}
	if len(lib.Items) != len(want) {
		for _, it := range lib.Items {
			t.Log(it.Key, it.Name, it.Wall, len(it.Files))
		}
		t.Fatal(len(lib.Items))
	}
	for i, w := range want {
		it := lib.Items[i]
		if it.Name != w.name || (w.wall != "" && it.Wall.Format("2006-01-02 15:04") != w.wall) || it.Size != w.size || len(it.Files) != w.files ||
			it.Video != w.video || it.Live != w.live || it.Edited != w.edited || it.Hidden != (w.name == "IMG_0006.HEIC") || it.Shot != (w.name == "IMG_0004.PNG") {
			t.Errorf("%d %+v", i, it)
		}
	}
	if lib.Items[2].Length != 12500*time.Millisecond || lib.Items[7].Listed {
		t.Error(lib.Items[2].Length)
	}
}

func TestWithoutList(t *testing.T) {
	for name, lib := range map[string]*library.Library{
		"목록 없음":  read(t, false, nil),
		"접근 막힘":  read(t, true, func(p *fakephone.Phone) { p.NoData = true }),
		"순서 뒤섞임": read(t, false, func(p *fakephone.Phone) { p.Shuffle = true }),
	} {
		if lib.ByList || lib.ListErr == nil || lib.Trashed != 0 || len(lib.Items) != 8 {
			t.Errorf("%s: %+v %v", name, len(lib.Items), lib.ListErr)
			continue
		}
		for _, it := range lib.Items { // 편집했는데 결과를 볼 수 없는 사진만 표시한다
			if it.Unseen != (name == "접근 막힘" && it.Name == "IMG_0003.HEIC") {
				t.Errorf("%s: %s 편집 표시 %v", name, it.Name, it.Unseen)
			}
		}
		if it := lib.Items[0]; it.Name != "IMG_0001.HEIC" || !it.Live || !it.Taken.Equal(at("2025-07-31 23:50:00")) {
			t.Errorf("%s: %+v", name, it)
		}
	}
}
