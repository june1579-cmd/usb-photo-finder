package android

import (
	"path"
	"sort"
	"strings"
	"time"

	"movebox/internal/library"
	"movebox/internal/phone"
	"movebox/internal/wpd"
)

// 저장 공간 맨 위에서 들어가지 않는 폴더. 소리와 앱의 자료만 있다
var skipTop = map[string]bool{"music": true, "ringtones": true, "notifications": true, "alarms": true, "podcasts": true, "audiobooks": true, "documents": true, "recordings": true, "lost.dir": true}

// 어디에 있든 들어가지 않는 폴더
var skipAny = map[string]bool{"cache": true, "thumbnails": true, "thumbnail": true, "thumbs": true, "trash": true}

const deepest = 8

type folder struct {
	id, path, top string
	level         int
}

// enter 는 이 폴더를 들여다볼지 정한다.
func enter(parent folder, name string) bool {
	low := strings.ToLower(name)
	switch {
	case strings.HasPrefix(name, "."), skipAny[low], parent.level >= deepest: // 점으로 시작하는 것은 숨긴 폴더와 휴지통이다
		return false
	case parent.level == 0:
		return !skipTop[low]
	case parent.level == 1 && parent.top == "android": // 앱의 자료. 메신저가 사진을 두는 media 만 본다
		return low == "media"
	}
	return true
}

// Read 는 휴대폰의 사진과 동영상을 모두 찾는다. 갤러리에 보이지 않게 표시한 폴더(.nomedia)는 뺀다.
func (p *Phone) Read(progress library.Progress) (*library.Library, error) {
	if progress == nil {
		progress = func(string, int64, int64) {}
	}
	progress("folders", 0, 0)
	type file struct {
		dir string
		o   wpd.Object
	}
	var files []file
	known := map[string]entry{}
	var queue []folder
	var closed error // 저장 공간의 맨 위를 하나도 볼 수 없을 때의 까닭
	opened := false
	for _, st := range p.stores {
		queue = append(queue, folder{id: st.ID, path: "/" + st.at})
	}
	for len(queue) > 0 {
		f := queue[0]
		queue = queue[1:]
		var list []wpd.Object
		err := p.line.call("폴더 읽기", 0, func(s *wpd.Session) (err error) { list, err = s.List(f.id); return })
		if phone.CodeOf(err) != "" {
			return nil, err
		}
		if err != nil { // 볼 수 없는 폴더 하나 때문에 그만두지 않는다
			if f.level == 0 {
				closed = err
			}
			continue
		}
		opened = true
		quiet := false
		for _, o := range list {
			quiet = quiet || strings.EqualFold(o.Name, ".nomedia")
		}
		if quiet {
			continue
		}
		var inside []folder
		for _, o := range list {
			switch {
			case o.Name == "" || strings.ContainsAny(o.Name, "/\\"):
			case o.Dir:
				if enter(f, o.Name) {
					top := f.top
					if f.level == 0 {
						top = strings.ToLower(o.Name)
					}
					inside = append(inside, folder{o.ID, f.path + "/" + o.Name, top, f.level + 1})
				}
			case library.IsMedia(o.Name) && !strings.HasPrefix(o.Name, "."): // .trashed-…, .pending-… 은 휴지통에 있거나 쓰는 중인 것
				files = append(files, file{f.path, o})
				known[f.path+"/"+o.Name] = entry{o.ID, f.id, o.Size}
			}
		}
		queue = append(inside, queue...)
		progress("files", int64(len(files)), 0)
	}
	if !opened {
		return nil, phone.Fail(phone.NotPaired, closed, "폴더를 볼 수 없음")
	}
	p.mu.Lock()
	p.files = known
	p.mu.Unlock()

	now := wall(time.Now())
	lib := &library.Library{}
	pairs := map[string]*library.Item{} // 같은 이름의 사진과 RAW 는 한 칸으로 본다
	sort.SliceStable(files, func(i, j int) bool { return !library.IsRaw(files[i].o.Name) && library.IsRaw(files[j].o.Name) })
	for _, f := range files {
		name, at := f.o.Name, f.dir+"/"+f.o.Name
		if f.o.Size == 0 { // 아직 쓰는 중이거나 깨진 파일
			continue
		}
		stem := strings.ToLower(strings.TrimSuffix(at, path.Ext(at)))
		one := library.File{Path: at, Size: f.o.Size, MTime: instant(f.o.Created)}
		if library.IsRaw(name) {
			if it := pairs[stem]; it != nil {
				one.Role = library.Raw
				it.Files, it.Size = append(it.Files, one), it.Size+one.Size
				continue
			}
		}
		it := &library.Item{Key: at[1:], Name: name, Video: library.IsVideo(name), Files: []library.File{one}, Size: one.Size, Wall: when(name, f.o.Created, now)}
		it.Taken = instant(it.Wall)
		dir := strings.ToLower(path.Base(f.dir))
		it.Shot = !it.Video && (strings.Contains(dir, "screenshot") || strings.HasPrefix(strings.ToLower(name), "screenshot"))
		if !it.Video {
			pairs[stem] = it
		}
		lib.Items = append(lib.Items, it)
	}
	sort.SliceStable(lib.Items, func(i, j int) bool {
		a, b := lib.Items[i], lib.Items[j]
		if !a.Wall.Equal(b.Wall) {
			return a.Wall.Before(b.Wall)
		}
		return a.Key < b.Key
	})
	return lib, nil
}

// Again 은 다시 꽂은 뒤, 사진들의 새 번호를 찾아 둔다. 다시 꽂으면 안드로이드가 파일 번호를 새로 매긴다.
func (p *Phone) Again() error {
	_, err := p.Read(nil)
	return err
}
