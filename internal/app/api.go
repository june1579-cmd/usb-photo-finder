package app

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"movebox/internal/apple"
	"movebox/internal/drive"
	"movebox/internal/library"
	"movebox/internal/preview"
)

// 화면에 넘기는 사진 하나의 표시
const (
	flagVideo = 1 << iota
	flagLive
	flagEdited
	flagHidden
	flagShot
)

// Handler 는 화면이 쓰는 창구다. 프로그램 창 안에서만 닿으며, 네트워크에는 열지 않는다.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, _ *http.Request) {
		a.mu.Lock()
		body, err := json.Marshal(a.st)
		a.mu.Unlock()
		reply(w, body, err)
	})
	mux.HandleFunc("GET /api/items", a.items)
	mux.HandleFunc("GET /api/moved", func(w http.ResponseWriter, _ *http.Request) {
		a.mu.Lock()
		marks := make([]byte, len(a.moved))
		for i, m := range a.moved {
			marks[i] = '0'
			if m {
				marks[i] = '1'
			}
		}
		v := a.st.MovedV
		a.mu.Unlock()
		body, err := json.Marshal(map[string]any{"v": v, "marks": string(marks)})
		reply(w, body, err)
	})
	mux.HandleFunc("GET /thumb/{v}/{i}", a.thumb)
	post := func(where string, f func(in request) error) {
		mux.HandleFunc("POST /api/"+where, func(w http.ResponseWriter, r *http.Request) {
			var in request
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&in); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := f(in); err != nil {
				a.log.Printf("%s: %v", where, err)
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			reply(w, []byte(`{"ok":true}`), nil)
		})
	}
	post("move", func(in request) error { return a.Move(in.IDs) })
	post("erase", func(in request) error { return a.Erase(in.IDs) })
	post("stop", func(request) error { a.Stop(); return nil })
	post("dismiss", func(request) error { a.set(func(s *state) { s.Result = nil }); return nil })
	post("refresh", func(request) error {
		a.mu.Lock()
		a.reread = true
		a.mu.Unlock()
		a.lookDrives()
		return nil
	})
	post("drive", func(in request) error { return a.useDrive(in.Root) })
	post("folder", func(request) error { return a.chooseFolder() })
	post("open", func(request) error {
		a.mu.Lock()
		root := a.root()
		a.mu.Unlock()
		return openFolder(root)
	})
	post("settings", func(in request) error {
		a.mu.Lock()
		if in.KeepNames != nil {
			a.st.Settings.KeepNames = *in.KeepNames
		}
		if in.Hidden != nil {
			a.st.Settings.Hidden = *in.Hidden
		}
		s := a.st.Settings
		a.mu.Unlock()
		return s.save(a.home)
	})
	post("install", func(request) error { return openStore() })
	return mux
}

type request struct {
	IDs       []int  `json:"ids"`
	Root      string `json:"root"`
	KeepNames *bool  `json:"keepNames"`
	Hidden    *bool  `json:"hidden"`
}

func reply(w http.ResponseWriter, body []byte, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// items 는 목록 전체를 짧은 줄로 넘긴다: [이름, 표시, 찍은 시각(초), 크기, 길이(초)]
func (a *App) items(w http.ResponseWriter, _ *http.Request) {
	a.mu.Lock()
	lib, v := a.lib, 0
	if a.st.Library != nil {
		v = a.st.Library.V
	}
	a.mu.Unlock()
	rows := [][5]any{}
	if lib != nil {
		for _, it := range lib.Items {
			f := 0
			for flag, on := range map[int]bool{flagVideo: it.Video, flagLive: it.Live, flagEdited: it.Edited, flagHidden: it.Hidden, flagShot: it.Shot} {
				if on {
					f |= flag
				}
			}
			rows = append(rows, [5]any{it.Name, f, it.Wall.Unix(), it.Size, int(it.Length.Seconds() + 0.5)})
		}
	}
	body, err := json.Marshal(map[string]any{"v": v, "items": rows})
	reply(w, body, err)
}

func (a *App) useDrive(root string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy {
		return errBusy
	}
	for i := range a.st.Drives {
		if d := a.st.Drives[i]; d.Root == root {
			a.st.Drive = &d
			a.st.Settings.Serial = d.Serial
			a.moved, a.st.Counted = nil, false
			a.log.Printf("외장하드 고름: %s", describe(&d))
			go a.recount()
			return a.st.Settings.save(a.home)
		}
	}
	return errors.New("그 드라이브가 없음")
}

// chooseFolder 는 폴더 고르기 창을 띄운다.
func (a *App) chooseFolder() error {
	a.mu.Lock()
	start, busy := a.root(), a.busy
	if a.st.Drive != nil {
		start = a.st.Drive.Root
	}
	a.mu.Unlock()
	if busy || a.desk == nil {
		return errBusy
	}
	picked := a.desk.PickFolder("사진을 넣을 폴더", start)
	if picked == "" {
		return nil
	}
	picked = filepath.Clean(picked)
	for _, d := range drive.List() {
		if !strings.HasPrefix(strings.ToLower(picked)+string(filepath.Separator), strings.ToLower(d.Root)) {
			continue
		}
		rel, err := filepath.Rel(d.Root, picked)
		if err != nil {
			return err
		}
		if rel == "." { // 드라이브 맨 위를 고르면 그 안에 사진 폴더를 만든다
			rel = defaultFolder
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		c := d
		a.st.Drive = &c
		a.st.Settings.Serial, a.st.Settings.Folder = d.Serial, rel
		a.moved, a.st.Counted = nil, false
		a.log.Printf("폴더 고름: %s", a.root())
		go a.recount()
		return a.st.Settings.save(a.home)
	}
	return errors.New("그 폴더에는 넣을 수 없음")
}

// ---------------------------------------------------------------- 작은 사진

func (a *App) thumb(w http.ResponseWriter, r *http.Request) {
	i, _ := strconv.Atoi(r.PathValue("i"))
	v, _ := strconv.Atoi(r.PathValue("v"))
	a.mu.Lock()
	var it *library.Item
	if a.lib != nil && a.st.Library != nil && a.st.Library.V == v && i >= 0 && i < len(a.lib.Items) {
		it = a.lib.Items[i]
	}
	files, phone, busy := a.thumbs, a.phone, a.st.Phase == PhaseMoving
	a.mu.Unlock()
	if it == nil {
		http.NotFound(w, r)
		return
	}
	if files == nil || files.Err() != nil { // 오래 쉬어 끊겼으면 다시 연다
		a.thumbLock.Lock()
		a.mu.Lock()
		files = a.thumbs
		a.mu.Unlock()
		if (files == nil || files.Err() != nil) && phone != nil && time.Since(a.thumbTry) > 3*time.Second {
			a.thumbTry = time.Now()
			if f, err := phone.Files(20 * time.Second); err == nil {
				files = f
				a.mu.Lock()
				if a.phone == phone {
					a.thumbs = f
				}
				a.mu.Unlock()
			}
		}
		a.thumbLock.Unlock()
		if files == nil || files.Err() != nil {
			http.Error(w, "연결 없음", http.StatusServiceUnavailable)
			return
		}
	}
	body, kind := a.smallPicture(files, it, busy)
	if body == nil {
		w.Header().Set("Cache-Control", "max-age=600")
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "max-age=86400")
	_, _ = w.Write(body)
}

var shown = map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif", ".webp": "image/webp"}

// smallPicture 는 사진 앱이 만들어 둔 작은 사진을 가져온다. 없으면 사진 속에 든 것을 쓴다.
func (a *App) smallPicture(files *apple.AFC, it *library.Item, busy bool) ([]byte, string) {
	names, err := files.Names(it.ThumbAt)
	if err == nil {
		sort.Slice(names, func(i, j int) bool { return rank(names[i]) < rank(names[j]) })
		for _, n := range names {
			if !strings.EqualFold(path.Ext(n), ".jpg") {
				continue
			}
			var b bytes.Buffer
			if files.ReadFile(it.ThumbAt+"/"+n, 4<<20, &b, nil) == nil && b.Len() > 100 {
				a.fromPhone.Add(1)
				return b.Bytes(), "image/jpeg"
			}
		}
	}
	a.noThumb.Do(func() { a.log.Printf("사진 앱의 작은 사진이 없음: %s (%v)", it.ThumbAt, err) })
	f := it.Files[0]
	ext := strings.ToLower(path.Ext(f.Path))
	if ext == ".jpg" || ext == ".jpeg" {
		var b bytes.Buffer
		if files.ReadHead(f.Path, 128<<10, &b) == nil {
			if t := embedded(b.Bytes()); t != nil {
				return t, "image/jpeg"
			}
		}
	}
	if kind := shown[ext]; kind != "" && f.Size < 6<<20 && !busy {
		var b bytes.Buffer
		if files.ReadFile(f.Path, 6<<20, &b, nil) == nil {
			return b.Bytes(), kind
		}
	}
	if busy && it.Video { // 옮기는 동안에는 동영상을 푸는 데 힘을 쓰지 않는다
		return nil, ""
	}
	a.making <- struct{}{} // 한꺼번에 둘까지만 만들어 PC 가 버벅이지 않게 한다
	defer func() { <-a.making }()
	src, err := files.Open(f.Path)
	if err == nil {
		defer src.Close()
		var b []byte
		if b, err = preview.Make(f.Path, src, f.Size); err == nil {
			a.fromFile.Add(1)
			return b, "image/jpeg"
		}
	}
	if a.without.Add(1) <= 5 {
		a.log.Printf("작은 사진을 만들지 못함: %s (%v)", f.Path, err)
	}
	return nil, ""
}

// rank 는 화면에 쓰기 좋은 크기부터 고른다. 5005 는 짧은 쪽이 256점 안팎이다.
func rank(name string) string {
	for i, want := range []string{"5005", "5003", "5002"} {
		if strings.HasPrefix(name, want) {
			return strconv.Itoa(i)
		}
	}
	return "9" + name
}

// embedded 는 JPEG 머리(EXIF)에 들어 있는 작은 사진을 꺼낸다.
func embedded(b []byte) []byte {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return nil
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if b[i+1] == 0xE1 && i+2+n <= len(b) && bytes.HasPrefix(b[i+4:], []byte("Exif\x00\x00")) {
			return fromTIFF(b[i+10 : i+2+n])
		}
		if b[i+1] == 0xDA {
			return nil
		}
		i += 2 + n
	}
	return nil
}

func fromTIFF(t []byte) []byte {
	if len(t) < 8 {
		return nil
	}
	var o binary.ByteOrder = binary.LittleEndian
	if t[0] == 'M' {
		o = binary.BigEndian
	}
	at := int(o.Uint32(t[4:]))
	for table := 0; table < 2; table++ { // 두 번째 표에 작은 사진이 있다
		if at <= 0 || at+2 > len(t) {
			return nil
		}
		n := int(o.Uint16(t[at:]))
		if at+2+n*12+4 > len(t) {
			return nil
		}
		if table == 1 {
			var off, size int
			for i := 0; i < n; i++ {
				e := t[at+2+i*12:]
				switch o.Uint16(e) {
				case 0x0201:
					off = int(o.Uint32(e[8:]))
				case 0x0202:
					size = int(o.Uint32(e[8:]))
				}
			}
			if off > 0 && size > 100 && off+size <= len(t) && t[off] == 0xFF && t[off+1] == 0xD8 {
				return t[off : off+size]
			}
			return nil
		}
		at = int(o.Uint32(t[at+2+n*12:]))
	}
	return nil
}
