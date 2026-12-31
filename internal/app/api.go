package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"strconv"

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
	flagOwn    // 아이폰이 케이블로는 지우지 않는 것. 사진 앱에서 직접 지워야 한다
	flagMarked // 사진 앱의 '편집됨' 필터에 나오는 것
)

type request struct {
	IDs       []int   `json:"ids"`
	Root      string  `json:"root"`
	ID        string  `json:"id"`
	KeepNames *bool   `json:"keepNames"`
	Hidden    *bool   `json:"hidden"`
	Lang      *string `json:"lang"`
	Theme     *string `json:"theme"`
}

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
	post("drives", func(request) error { a.lookDrives(); return nil })
	post("drive", func(in request) error { return a.useDrive(in.Root) })
	post("folder", func(request) error { return a.chooseFolder() })
	post("phone", func(in request) error { return a.usePhone(in.ID) })
	post("open", func(request) error {
		a.mu.Lock()
		root := a.root()
		a.mu.Unlock()
		return openFolder(root)
	})
	post("settings", a.change)
	mux.HandleFunc("GET /api/files", a.files)
	mux.HandleFunc("GET /api/files/pic", a.filePicture)
	mux.HandleFunc("POST /api/files", func(w http.ResponseWriter, r *http.Request) {
		var in filesAsk
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := a.filesDo(in); err != nil {
			if !errors.Is(err, errNoApp) {
				a.log.Printf("파일 %s: %v", in.Do, err)
			}
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		reply(w, []byte(`{"ok":true}`), nil)
	})
	mux.HandleFunc("GET /api/cloud/qr", a.qrCode)
	mux.HandleFunc("POST /api/cloud", func(w http.ResponseWriter, r *http.Request) {
		var in cloudAsk
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := a.cloudDo(in); err != nil {
			a.log.Printf("앱 서버 %s: %v", in.Do, err)
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		reply(w, []byte(`{"ok":true}`), nil)
	})
	post("install", func(request) error { // 설치되어 있으면 열고, 없으면 Store 를 연다
		if a.openApple() {
			return nil
		}
		return openStore()
	})
	return mux
}

// change 는 설정을 바꾸고 기억한다.
func (a *App) change(in request) error {
	a.mu.Lock()
	s := &a.st.Settings
	was := *s
	if in.KeepNames != nil {
		s.KeepNames = *in.KeepNames
	}
	if in.Hidden != nil {
		s.Hidden = *in.Hidden
	}
	if in.Lang != nil && (*in.Lang == "ko" || *in.Lang == "en") {
		s.Lang = *in.Lang
	}
	if in.Theme != nil {
		s.Theme = Themes[themed(*in.Theme)].Name
	}
	err := s.save(a.home)
	lang, theme := was.Lang != s.Lang, was.Theme != s.Theme
	a.mu.Unlock()
	if theme && a.desk != nil {
		a.desk.Paint(a.Color())
	}
	if lang {
		if a.desk != nil {
			a.desk.Title("")
		}
		go a.settle() // 아직 쓰지 않은 폴더의 이름이 바뀐다
	}
	return err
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
	lib, h, v := a.lib, a.phone, 0
	if a.st.Library != nil {
		v = a.st.Library.V
	}
	own := h != nil && lib != nil && h.Refuses(lib.Items)
	a.mu.Unlock()
	rows := [][5]any{}
	if lib != nil {
		for _, it := range lib.Items {
			f := 0
			for flag, on := range map[int]bool{flagVideo: it.Video, flagLive: it.Live, flagEdited: it.Edited, flagHidden: it.Hidden, flagShot: it.Shot,
				flagOwn: own && it.Cover(), flagMarked: it.Marked || it.Edited} {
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

// thumb 은 작은 사진이다. 휴대폰이 주지 않으면 이미 옮긴 파일로 만든다.
func (a *App) thumb(w http.ResponseWriter, r *http.Request) {
	i, _ := strconv.Atoi(r.PathValue("i"))
	v, _ := strconv.Atoi(r.PathValue("v"))
	a.mu.Lock()
	var it *library.Item
	if a.lib != nil && a.st.Library != nil && a.st.Library.V == v && i >= 0 && i < len(a.lib.Items) {
		it = a.lib.Items[i]
	}
	h, ledger, busy := a.phone, a.ledger, a.st.Phase == PhaseMoving
	a.mu.Unlock()
	if it == nil || h == nil {
		http.NotFound(w, r)
		return
	}
	body, kind, err := h.Picture(it, busy)
	if err != nil && ledger != nil {
		if at := ledger.Where(it.Files[0]); at != "" {
			if b, k, e := a.fromCopy(at); e == nil {
				body, kind, err = b, k, nil
			}
		}
	}
	if err != nil {
		if busy || !h.Alive() { // 나중에는 보일 수 있다
			http.Error(w, "지금은 볼 수 없음", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Cache-Control", "max-age=600")
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "max-age=86400")
	_, _ = w.Write(body)
}

// fromCopy 는 드라이브에 옮겨 둔 파일로 작은 사진을 만든다.
func (a *App) fromCopy(at string) ([]byte, string, error) {
	a.making <- struct{}{}
	defer func() { <-a.making }()
	f, err := os.Open(at)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	b, kind, err := preview.Small(path.Base(at), f, st.Size(), false)
	if err == nil {
		a.pics.file.Add(1)
	}
	return b, kind, err
}
