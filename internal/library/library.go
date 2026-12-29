// Package library 는 아이폰에 있는 사진과 동영상의 목록을 만든다.
//
// 파일 폴더(DCIM)만 보면 찍은 날짜가 틀리거나(폰을 바꾸며 옮겨 온 사진), 이미 지운 사진이 섞이고, 편집본이 빠진다.
// 그래서 사진 앱의 목록(Photos.sqlite)을 함께 읽어 찍은 시각, 지운 사진, 숨긴 사진을 가린다. 읽지 못하면 파일 시각으로 대신한다.
package library

import (
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"movebox/internal/apple"
)

// Role 은 한 장을 이루는 파일들의 몫이다.
type Role uint8

const (
	Original    Role = iota // 원본
	LiveVideo               // 라이브 포토의 짧은 동영상
	Raw                     // 함께 찍힌 RAW
	Edited                  // 사진 앱에서 편집한 결과
	EditedVideo             // 편집한 라이브 포토의 동영상
)

// File 은 휴대폰 안의 파일 하나다.
type File struct {
	Path  string
	Size  int64
	MTime time.Time
	BTime time.Time // 이 아이폰에 만들어진 때
	Role  Role
}

// Item 은 사진 앱에서 한 칸으로 보이는 사진이나 동영상 하나다.
type Item struct {
	Key     string // 폴더와 이름(확장자 없이)
	Name    string // 화면에 보일 파일 이름
	Video   bool
	Live    bool
	Edited  bool
	Hidden  bool
	Shot    bool          // 스크린샷
	Taken   time.Time     // 찍은 순간
	Wall    time.Time     // 찍은 곳의 시계로 본 시각(UTC 로 적어 둔다). 폴더와 파일 이름에 쓴다
	Length  time.Duration // 동영상 길이
	Files   []File
	Size    int64
	Listed  bool      // 사진 앱의 목록에서 확인함
	Alias   string    // 다른 데서 받은 사진의 원래 이름. Windows 에는 이 이름을 닮은 다른 이름으로 보이기도 한다
	Added   time.Time // 이 아이폰에 들어온 때
	Unseen  bool      // 편집한 사진인데 아이폰이 편집한 결과를 보여 주지 않음. 원본만 옮길 수 있다
	Marked  bool      // 아이폰의 사진 앱이 '편집됨'으로 여김
	UUID    string    // 사진 앱의 고유 번호. 아이폰이 케이블로 보내는 파일의 꼬리표에도 적혀 있다
	Tried   Parts     // 케이블로 이미 지웠다고 아이폰이 적어 둔 부분. 모든 부분이 지워져야 사진이 사라진다
	ThumbAt string
}

// Parts 는 사진 한 장을 이루는 부분들 가운데 케이블로 지운 것의 표시다(사진 앱 목록의 ZPTPTRASHEDSTATE).
type Parts int64

const (
	PartOriginal   Parts = 1
	PartNotes      Parts = 2 // 편집 기록
	PartImage      Parts = 4 // 편집한 모습(사진)
	PartVideo      Parts = 8 // 편집한 모습(동영상)
	PartFirstNotes Parts = 0x40
	PartLive       Parts = 0x1000
)

// Cover 는 편집한 동영상에 편집한 첫 장면 그림이 딸려 있는지다.
// 아이폰(iOS 26)은 케이블로 지울 때 이 그림까지 지워지기를 기다리면서 그림은 PC 에 보여 주지 않는다. 그래서 이런 동영상은 케이블로 지울 수 없다.
func (it *Item) Cover() bool {
	for _, f := range it.Files {
		if it.Video && f.Role == Edited && !IsVideo(f.Path) {
			return true
		}
	}
	return false
}

// Library 는 아이폰 하나의 사진 목록이다. 찍은 순서대로 늘어놓는다.
type Library struct {
	Items     []*Item
	Trashed   int   // '최근 삭제된 항목'에 있어 뺀 것
	CloudOnly int   // 원본이 iCloud 에만 있어 케이블로 옮길 수 없는 것
	ByList    bool  // 사진 앱의 목록을 읽었는지
	ListErr   error // 읽지 못했다면 그 까닭
}

// Progress 는 읽는 동안 화면에 보일 단계다.
type Progress func(stage string, done, total int64)

const photoData = "/PhotoData"

var videoExt = map[string]bool{".mov": true, ".mp4": true, ".m4v": true, ".3gp": true, ".avi": true, ".mpg": true, ".mpeg": true, ".mkv": true, ".mts": true, ".webm": true, ".3g2": true, ".wmv": true}
var rawExt = map[string]bool{".dng": true, ".arw": true, ".cr2": true, ".cr3": true, ".nef": true, ".raf": true, ".orf": true, ".rw2": true, ".raw": true}
var skipExt = map[string]bool{".aae": true, ".thm": true, ".plist": true, ".sqlite": true, ".xmp": true} // 편집 지시문. 편집한 결과는 따로 가져온다

var photoExt = map[string]bool{".jpg": true, ".jpeg": true, ".heic": true, ".heif": true, ".hif": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true, ".avif": true, ".tif": true, ".tiff": true, ".jxl": true}

// IsVideo 는 이름으로 동영상인지 본다.
func IsVideo(name string) bool { return videoExt[strings.ToLower(path.Ext(name))] }

// IsRaw 는 이름으로 RAW 인지 본다.
func IsRaw(name string) bool { return rawExt[strings.ToLower(path.Ext(name))] }

// IsMedia 는 이름으로 사진이나 동영상인지 본다.
func IsMedia(name string) bool {
	return photoExt[strings.ToLower(path.Ext(name))] || IsVideo(name) || IsRaw(name)
}

type dirFile struct {
	dir, name string
	info      apple.Info
}

// Read 는 아이폰의 사진 목록을 읽는다. temp 는 사진 앱의 목록을 잠시 내려받을 자리로, 다 읽으면 지운다.
// 파일 목록, 사진 앱의 목록, 편집한 결과를 창구 셋으로 한꺼번에 읽는다. 사진이 수천 장이면 차례로 읽을 때보다 훨씬 빠르다.
func Read(open func() (*apple.AFC, error), temp string, progress Progress, log func(string, ...any)) (*Library, error) {
	if progress == nil {
		progress = func(string, int64, int64) {}
	}
	if log == nil {
		log = func(string, ...any) {}
	}
	progress("folders", 0, 0)
	began := time.Now()
	a, err := open()
	if err != nil {
		return nil, err
	}
	defer a.Close()
	folders, err := a.Names("/DCIM")
	if err != nil {
		if apple.IsMissing(err) { // 사진을 한 장도 찍지 않은 폰
			folders = nil
		} else {
			return nil, err
		}
	}
	var dirs []string
	for _, f := range folders {
		if !strings.HasPrefix(f, ".") {
			dirs = append(dirs, "/DCIM/"+f)
		}
	}

	meter := &meter{report: progress, part: map[string]float64{}}
	var took [3]time.Duration
	var wg sync.WaitGroup
	aside := func(i int, f func(*apple.AFC)) { // 창구를 더 열지 못하면 앞선 것이 끝난 뒤 같은 창구로 한다
		wg.Add(1)
		go func() {
			defer wg.Done()
			at := time.Now()
			w, err := open()
			if err != nil {
				w = nil
			}
			if f(w); w != nil {
				w.Close()
			}
			took[i] = time.Since(at)
		}()
	}
	var rows map[string]map[string]row
	var listErr, editErr error
	edits := map[string][]File{}
	listed, edited := false, false
	aside(1, func(w *apple.AFC) {
		if w != nil {
			rows, listErr = readList(w, temp, meter.set)
			listed = true
		}
	})
	aside(2, func(w *apple.AFC) {
		if w != nil {
			edits, editErr = readEdits(w, dirs, meter.set)
			edited = true
		}
	})
	notes := map[string]bool{} // 편집 기록(.AAE)이 있는 사진
	files, err := listFiles(a, dirs, notes, meter.set)
	took[0] = time.Since(began)
	wg.Wait()
	if err != nil {
		return nil, err
	}
	if !listed {
		rows, listErr = readList(a, temp, meter.set)
	}
	if !edited {
		edits, editErr = readEdits(a, dirs, meter.set)
	}
	if editErr != nil {
		return nil, editErr
	}
	if apple.CodeOf(listErr) == apple.Unplugged {
		return nil, listErr
	}
	log("목록 읽기: 파일 %d개 %.1f초 · 사진 앱의 목록 %.1f초 · 편집한 결과 %d개 %.1f초", len(files), took[0].Seconds(), took[1].Seconds(), len(edits), took[2].Seconds())

	lib := &Library{ByList: listErr == nil, ListErr: listErr}
	if lib.ByList { // iCloud 에서 내려받은 원본은 DCIM 밖에 있기도 하다
		extra := map[string]bool{}
		for dir := range rows {
			if strings.HasPrefix(dir, photoData+"/CPLAssets/") {
				extra[dir] = true
			}
		}
		if len(extra) > 0 {
			var more []string
			for d := range extra {
				more = append(more, d)
			}
			sort.Strings(more)
			found, err := listFiles(a, more, nil, nil)
			if err != nil {
				return nil, err
			}
			for _, f := range found {
				if _, ok := rows[f.dir][strings.ToLower(f.name)]; ok || hasSibling(rows[f.dir], f.name) {
					files = append(files, f)
				}
			}
		}
	}
	lib.build(files, rows, edits)
	if _, err := a.Names(photoData); err != nil && a.Err() == nil { // 편집한 결과가 있는 폴더를 볼 수 없다
		for _, it := range lib.Items {
			f := strings.ToLower(it.Files[0].Path)
			it.Unseen = !it.Edited && notes[strings.TrimSuffix(f, path.Ext(f))]
		}
	}
	return lib, nil
}

// meter 는 한꺼번에 하는 세 가지 일을 하나의 막대로 보여 준다.
type meter struct {
	mu     sync.Mutex
	report Progress
	part   map[string]float64
}

var share = map[string]float64{"files": .25, "list": .5, "edits": .25}

func (m *meter) set(stage string, done, total int64) {
	if total <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.part[stage] = max(m.part[stage], min(float64(done)/float64(total), 1))
	sum := 0.0
	for s, w := range share {
		sum += w * m.part[s]
	}
	m.report("photos", int64(sum*1000), 1000)
}

func hasSibling(rows map[string]row, name string) bool {
	base := strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
	for n := range rows {
		if strings.TrimSuffix(n, path.Ext(n)) == base {
			return true
		}
	}
	return false
}

func listFiles(a *apple.AFC, dirs []string, notes map[string]bool, progress Progress) ([]dirFile, error) {
	var files []dirFile
	var paths []string
	err := a.NamesMany(dirs, func(i int, names []string, err error) {
		for _, n := range names {
			if low := strings.ToLower(n); notes != nil && strings.HasSuffix(low, ".aae") {
				notes[strings.ToLower(dirs[i])+"/"+strings.TrimSuffix(low, ".aae")] = true
			}
			if strings.HasPrefix(n, ".") || skipExt[strings.ToLower(path.Ext(n))] {
				continue
			}
			files = append(files, dirFile{dir: dirs[i], name: n})
			paths = append(paths, dirs[i]+"/"+n)
		}
	})
	if err != nil {
		return nil, err
	}
	ok := files[:0]
	err = a.StatMany(paths, func(i int, info apple.Info, err error) {
		if err == nil && !info.Dir {
			f := files[i]
			f.info = info
			ok = append(ok, f)
		}
		if progress != nil && i%500 == 0 {
			progress("files", int64(i), int64(len(paths)))
		}
	})
	return ok, err
}

// readEdits 는 사진 앱에서 편집한 결과 파일을 찾는다. 원본 폴더와 이름(소문자) → 결과 파일들.
func readEdits(a *apple.AFC, dirs []string, progress Progress) (map[string][]File, error) {
	out := map[string][]File{}
	var folders, keys []string
	where := make([]string, len(dirs))
	for i, d := range dirs {
		where[i] = photoData + "/Mutations" + d
	}
	err := a.NamesMany(where, func(i int, names []string, err error) {
		for _, n := range names {
			if !strings.HasPrefix(n, ".") {
				folders = append(folders, where[i]+"/"+n+"/Adjustments")
				keys = append(keys, strings.ToLower(dirs[i]+"/"+n))
			}
		}
	})
	if err != nil {
		return nil, err
	}
	var paths, owner []string
	err = a.NamesMany(folders, func(i int, names []string, err error) {
		for _, n := range names {
			if strings.HasPrefix(strings.ToLower(n), "fullsizerender.") {
				paths = append(paths, folders[i]+"/"+n)
				owner = append(owner, keys[i])
			}
		}
		if i%200 == 0 {
			progress("edits", int64(i), int64(len(folders)))
		}
	})
	if err != nil {
		return nil, err
	}
	err = a.StatMany(paths, func(i int, info apple.Info, err error) {
		if err == nil && !info.Dir && info.Size > 0 {
			out[owner[i]] = append(out[owner[i]], File{Path: paths[i], Size: info.Size, MTime: info.MTime, BTime: info.BTime, Role: Edited})
		}
	})
	return out, err
}

func (lib *Library) build(files []dirFile, rows map[string]map[string]row, edits map[string][]File) {
	type group struct{ images, raws, videos []dirFile }
	groups := map[string]*group{}
	var order []string
	seen := map[string]bool{}
	for _, f := range files {
		seen[strings.ToLower(f.dir+"/"+f.name)] = true
		ext := strings.ToLower(path.Ext(f.name))
		key := f.dir + "/" + strings.TrimSuffix(f.name, path.Ext(f.name))
		low := strings.ToLower(key)
		g := groups[low]
		if g == nil {
			g = &group{}
			groups[low] = g
			order = append(order, low)
		}
		switch {
		case videoExt[ext]:
			g.videos = append(g.videos, f)
		case rawExt[ext]:
			g.raws = append(g.raws, f)
		default:
			g.images = append(g.images, f)
		}
	}
	for _, low := range order {
		g := groups[low]
		var made []*Item
		if len(g.images) > 0 && len(g.videos) > 0 { // 이름이 같아도 목록에 따로 적혀 있으면 라이브 포토가 아니라 별개의 동영상이다
			paired := g.videos[:0:0]
			for _, v := range g.videos {
				if _, own := rows[v.dir][strings.ToLower(v.name)]; own {
					if it := lib.item(v, rows); it != nil {
						it.Video = true
						it.Key += path.Ext(v.name)
						lib.Items = append(lib.Items, it)
					}
				} else {
					paired = append(paired, v)
				}
			}
			g.videos = paired
		}
		if len(g.images) == 0 && len(g.raws) > 0 { // RAW 만 있으면 그것이 원본이다
			g.images, g.raws = g.raws[:1], g.raws[1:]
		}
		for i, f := range g.images {
			it := lib.item(f, rows)
			if it == nil {
				continue
			}
			if i == 0 {
				for _, r := range g.raws {
					it.add(r, Raw)
				}
				for _, v := range g.videos {
					it.Live = true
					it.add(v, LiveVideo)
				}
			}
			made = append(made, it)
		}
		if len(g.images) == 0 {
			for _, v := range g.videos {
				if it := lib.item(v, rows); it != nil {
					it.Video = true
					made = append(made, it)
				}
			}
		}
		for i, it := range made {
			if i == 0 {
				for _, e := range edits[low] {
					it.Edited = true
					if IsVideo(e.Path) && !it.Video {
						e.Role = EditedVideo
					}
					it.Files = append(it.Files, e)
					it.Size += e.Size
				}
			}
			if len(made) > 1 { // 확장자만 다른 별개의 사진
				it.Key += path.Ext(it.Files[0].Path)
			}
			lib.Items = append(lib.Items, it)
		}
	}
	for dir, names := range rows { // 목록에는 있는데 파일이 없는 것: 원본이 iCloud 에만 있다
		if strings.HasPrefix(dir, "/DCIM/") || strings.HasPrefix(dir, photoData+"/CPLAssets/") {
			for n, r := range names {
				if !r.trashed && !seen[strings.ToLower(dir)+"/"+n] {
					lib.CloudOnly++
				}
			}
		}
	}
	sort.SliceStable(lib.Items, func(i, j int) bool {
		a, b := lib.Items[i], lib.Items[j]
		if !a.Wall.Equal(b.Wall) {
			return a.Wall.Before(b.Wall)
		}
		return a.Key < b.Key
	})
}

func (it *Item) add(f dirFile, role Role) {
	it.Files = append(it.Files, File{Path: f.dir + "/" + f.name, Size: f.info.Size, MTime: f.info.MTime, BTime: f.info.BTime, Role: role})
	it.Size += f.info.Size
}

// item 은 대표 파일 하나로 한 칸을 만든다. 이미 지운 사진이면 nil.
func (lib *Library) item(f dirFile, rows map[string]map[string]row) *Item {
	it := &Item{Key: strings.TrimPrefix(f.dir+"/"+strings.TrimSuffix(f.name, path.Ext(f.name)), "/"), Name: f.name,
		ThumbAt: photoData + "/Thumbnails/V2" + f.dir + "/" + f.name}
	it.add(f, Original)
	if r, ok := rows[f.dir][strings.ToLower(f.name)]; ok {
		if r.trashed {
			lib.Trashed++
			return nil
		}
		it.Listed, it.Hidden, it.Shot, it.Length = true, r.hidden, r.screenshot, r.length
		it.Taken, it.Wall, it.Added, it.UUID, it.Tried, it.Marked = r.taken, r.wall, r.added, r.uuid, Parts(r.tried), r.adjusted
		if r.original != "" && !strings.EqualFold(r.original, f.name) {
			it.Alias = path.Base(strings.ReplaceAll(r.original, "\\", "/"))
		}
		if r.original != "" && !strings.HasPrefix(f.dir, "/DCIM/") { // DCIM 밖의 이름은 알아볼 수 없는 번호라 원래 이름을 쓴다
			it.Name = path.Base(strings.ReplaceAll(r.original, "\\", "/"))
		}
	}
	if it.Taken.IsZero() { // 옮겨 온 사진은 만든 시각이 늦으므로 둘 중 이른 쪽이 찍은 때에 가깝다
		it.Taken = f.info.BTime
		if it.Taken.IsZero() || (!f.info.MTime.IsZero() && f.info.MTime.Before(it.Taken)) {
			it.Taken = f.info.MTime
		}
	}
	if it.Wall.IsZero() {
		it.Wall = wallOf(it.Taken)
	}
	return it
}

// wallOf 는 이 PC 의 시간대로 본 시각을 UTC 로 적는다.
func wallOf(t time.Time) time.Time {
	l := t.Local()
	return time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), l.Minute(), l.Second(), 0, time.UTC)
}
