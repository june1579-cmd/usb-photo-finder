package app

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"movebox/internal/drive"
	"movebox/internal/phone"
	"movebox/internal/shelf"
)

// 고른 드라이브에 있는 모든 파일을 보고, 고른 것을 아이폰으로 보낸다. 파일은 읽기만 한다.

// shelfOf 는 드라이브의 목록이다. 화면과 아이폰 앱이 같은 드라이브를 보면 하나를 함께 쓴다.
func (a *App) shelfOf(d drive.Drive, s Settings) *shelf.Shelf {
	root := d.Root
	if d.System { // Windows 가 깔린 드라이브에서는 사용자의 사진 폴더 안만 본다
		if own := drive.Own(d.Root); own != "" {
			root = filepath.Join(d.Root, own)
		}
	}
	moved := []string{}
	for _, kind := range []phone.Kind{phone.IPhone, phone.Galaxy, phone.Android} {
		if rel, ok := drive.Under(root, filepath.Join(d.Root, folderOf(d, kind, s))); ok {
			moved = append(moved, rel)
		}
	}
	a.shelving.Lock()
	defer a.shelving.Unlock()
	key := d.Serial + "|" + root + "|" + strings.Join(moved, "|")
	if x := a.shelves[key]; x != nil {
		return x
	}
	hide := []string{}
	for _, base := range baseNames { // 아이폰 전체 백업은 뜻 없는 이름의 파일 수십만 개다
		for _, name := range parts["backups"] {
			hide = append(hide, filepath.Join(base, name))
		}
	}
	if len(a.shelves) > 3 { // 뺀 드라이브의 것을 오래 쥐고 있지 않는다
		for k, x := range a.shelves {
			x.Close()
			delete(a.shelves, k)
		}
	}
	if a.shelves == nil {
		a.shelves = map[string]*shelf.Shelf{}
	}
	x := shelf.Open(root, moved, hide)
	a.shelves[key] = x
	return x
}

func (a *App) pictures() *shelf.Pictures {
	a.shelving.Lock()
	defer a.shelving.Unlock()
	if a.tiles == nil {
		a.tiles = shelf.NewPictures(filepath.Join(a.cloudHome(), "tiles"))
	}
	return a.tiles
}

// shown 은 화면에서 고른 드라이브의 목록이다.
func (a *App) shown() (*shelf.Shelf, error) {
	a.mu.Lock()
	d, s := a.st.Drive, a.st.Settings
	if d != nil {
		copied := *d
		d = &copied
	}
	s.Folders = maps.Clone(s.Folders)
	a.mu.Unlock()
	if d == nil {
		return nil, errors.New("드라이브가 없음")
	}
	return a.shelfOf(*d, s), nil
}

func (a *App) files(w http.ResponseWriter, r *http.Request) {
	x, err := a.shown()
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	v := r.URL.Query()
	n := func(k string) int { i, _ := strconv.Atoi(v.Get(k)); return i }
	body, err := json.Marshal(x.Ask(shelf.Query{Kind: v.Get("kind"), Where: v.Get("where"), Dir: v.Get("dir"), Tree: v.Get("tree") == "1", Find: v.Get("find"), Sort: v.Get("sort"), Up: v.Get("up") == "1", From: n("from"), Most: n("most")}))
	reply(w, body, err)
}

func (a *App) filePicture(w http.ResponseWriter, r *http.Request) {
	x, err := a.shown()
	if err == nil {
		full, ok := x.Find(r.URL.Query().Get("p"))
		if ok {
			var b []byte
			if b, err = a.pictures().Get(full); err == nil {
				w.Header().Set("Content-Type", "image/jpeg")
				w.Header().Set("Cache-Control", "max-age=86400")
				_, _ = w.Write(b)
				return
			}
		}
	}
	http.NotFound(w, r)
}

type filesAsk struct {
	Do    string       `json:"do"`
	Paths []string     `json:"paths"`
	All   *shelf.Query `json:"all"`    // 하나씩 고르는 대신, 이 조건에 맞는 것 모두
	But   []string     `json:"except"` // 그 가운데 뺄 것
	To    string       `json:"to"`     // 받을 아이폰
}

func (a *App) filesDo(in filesAsk) error {
	x, err := a.shown()
	if err != nil {
		return err
	}
	var full []string
	if in.All != nil {
		but := map[string]bool{}
		for _, p := range in.But {
			but[p] = true
		}
		q := *in.All
		q.From, q.Most = 0, 2000
		for {
			p := x.Ask(q)
			for _, i := range p.Items {
				if at, ok := x.Find(i.Path); ok && !but[i.Path] {
					full = append(full, at)
				}
			}
			if q.From += len(p.Items); len(p.Items) == 0 || q.From >= p.Total {
				break
			}
		}
	}
	for _, p := range in.Paths {
		at, ok := x.Find(p)
		if !ok {
			return errors.New("그 파일이 없음")
		}
		full = append(full, at)
	}
	switch in.Do {
	case "open":
		if len(full) != 1 {
			return errBusy
		}
		if shelf.KindOf(full[0]) == shelf.Etc { // 프로그램일 수도 있는 것은 열지 않고 어디 있는지만 보여 준다
			return showFile(full[0])
		}
		return openFile(full[0])
	case "show":
		if len(full) != 1 {
			return errBusy
		}
		return showFile(full[0])
	case "pick": // 드라이브 밖의 것도 보낼 수 있게 Windows 의 고르기 창을 띄운다
		if a.desk == nil {
			return errBusy
		}
		if full = a.desk.PickFiles(a.Say("send"), x.Root); len(full) == 0 {
			return nil
		}
	case "send":
	default:
		return errors.New("모르는 일")
	}
	return a.send(in.To, full)
}

var errNoApp = errors.New("nophone") // 화면이 이 말을 보고 아이폰을 먼저 연결하라고 알린다

// send 는 고른 것을 아이폰으로 보낼 줄에 세운다.
func (a *App) send(to string, full []string) error {
	a.mu.Lock()
	s := a.cloud
	a.mu.Unlock()
	if s == nil {
		return errNoApp
	}
	keys := s.Keys()
	if to == "" && len(keys) > 0 {
		last := keys[0]
		for _, k := range keys { // 가장 최근에 연결한 아이폰
			if k.Seen > last.Seen {
				last = k
			}
		}
		to = last.Device
	}
	known := false
	for _, k := range keys {
		known = known || k.Device == to
	}
	if !known {
		return errNoApp
	}
	if len(full) == 0 {
		return errors.New("보낼 것이 없음")
	}
	if _, err := s.Send(to, full); err != nil {
		return err
	}
	a.cloudLook()
	return nil
}

// holdApp 은 PC 가 같은 폴더에 옮기는 동안 아이폰 앱이 기다리게 한다. 끝나면 앱이 남은 것만 이어서 보낸다.
func (a *App) holdApp() {
	a.mu.Lock()
	s, d := a.cloud, a.serving
	on := a.busy && a.st.Phase == PhaseMoving && d != nil && a.root() != "" && a.root() == filepath.Join(d.Root, folderOf(*d, phone.IPhone, a.st.Settings))
	a.mu.Unlock()
	if s != nil {
		s.Hold(on)
	}
}

// touchShelves 는 옮기거나 지운 뒤 목록을 새로 보게 한다.
func (a *App) touchShelves() {
	a.shelving.Lock()
	defer a.shelving.Unlock()
	for _, x := range a.shelves {
		x.Touch()
	}
}
