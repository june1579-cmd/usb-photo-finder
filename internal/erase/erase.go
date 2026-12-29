// Package erase 는 외장하드로 옮긴 사진을 아이폰에서 지운다.
//
// Windows 에 보이는 이름은 아이폰 안의 자리와 다르다(202512__\IMG_0001.HEIC). 그래서 이름이 같고, 크기나 찍은 시각까지 맞는 것만
// 같은 사진으로 본다. 조금이라도 헷갈리면 지우지 않고 남겨 둔다. 복사해 두지 않은 파일이 딸려 있는 사진도 남겨 둔다.
package erase

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"movebox/internal/apple"
	"movebox/internal/library"
	"movebox/internal/wpd"
)

// Reason 은 지우지 못한 까닭이다.
type Reason string

const (
	NotAllowed Reason = "denied"  // 아이폰이 허락하지 않음(iCloud 사진이 켜져 있거나 잠김)
	NoDevice   Reason = "nophone" // Windows 에 아이폰이 보이지 않음
	Hidden     Reason = "empty"   // 아이폰은 있는데 안이 비어 보임(잠김)
	Many       Reason = "many"    // 아이폰이 둘 이상
)

// Error 는 하나도 지우지 못하고 끝난 까닭이다.
type Error struct {
	Reason Reason
	Err    error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return string(e.Reason) + ": " + e.Err.Error()
	}
	return string(e.Reason)
}

// Result 는 지운 결과다.
type Result struct {
	Gone      []*library.Item // 아이폰에서 사라진 것을 확인함
	Unmatched int             // 같은 사진인지 확신할 수 없어 남겨 둔 것
	Uncopied  int             // 편집한 모습처럼 복사해 두지 않은 파일이 딸려 있어 남겨 둔 것
	Refused   int             // 지우라고 했지만 아직 남아 있는 것
}

// Progress 는 지우는 동안의 모습이다. 찾는 동안에는 found 만, 지우는 동안에는 done 과 total 이 늘어난다.
type Progress func(found, done, total int)

var monthFolder = regexp.MustCompile(`^(\d{4})(\d{2})(_|__|_[a-z]+)$`)

// base 는 확장자와 편집본 표시(IMG_E0001, IMG_O0001)를 뗀 이름이다.
func base(name string) string {
	b := strings.ToUpper(strings.TrimSuffix(name, path.Ext(name)))
	if len(b) > 5 && strings.HasPrefix(b, "IMG_") && (b[4] == 'E' || b[4] == 'O') && b[5] >= '0' && b[5] <= '9' {
		b = "IMG_" + b[5:]
	}
	return b
}

type group struct {
	objects []wpd.Object
	used    bool
}

// mixed 는 한 묶음에 같은 이름이 두 번 나오는지 본다. 서로 다른 사진이 섞인 것이라 손대지 않는다.
func (g *group) mixed() bool {
	seen := map[string]bool{}
	for _, o := range g.objects {
		n := strings.ToUpper(o.Name)
		if seen[n] {
			return true
		}
		seen[n] = true
	}
	return false
}

// matcher 는 아이폰 목록과 Windows 목록의 같은 사진을 잇는다.
type matcher struct {
	groups map[string][]*group        // 이름 → 폴더별 묶음
	twins  map[string][]*library.Item // 이름 → 아이폰에서 번호가 같은 사진들
}

// finding 은 짝을 찾은 결과다.
type finding int

const (
	sure     finding = iota // 같은 사진이 확실하다
	unsure                  // 같은 사진인지 확신할 수 없다
	uncopied                // 이 사진에 복사해 두지 않은 파일이 딸려 있다
)

func newMatcher(all []*library.Item, objects []wpd.Object) *matcher {
	m := &matcher{groups: map[string][]*group{}, twins: map[string][]*library.Item{}}
	for _, it := range all {
		b := base(it.Name)
		m.twins[b] = append(m.twins[b], it)
	}
	index := map[string]*group{}
	for _, o := range objects {
		b := base(o.Name)
		k := o.Folder + "\x00" + b
		g := index[k]
		if g == nil {
			g = &group{}
			index[k] = g
			m.groups[b] = append(m.groups[b], g)
		}
		g.objects = append(g.objects, o)
	}
	return m
}

func sameSize(it *library.Item, g *group) bool {
	for _, o := range g.objects {
		if o.Size == it.Files[0].Size && strings.EqualFold(path.Ext(o.Name), path.Ext(it.Files[0].Path)) {
			return true
		}
	}
	return false
}

// near 는 찍은 시각이 맞는지 본다. 아이폰과 Windows 가 다른 시간대로 말할 수 있어 15분의 배수만큼 어긋난 것은 받아들인다.
func near(it *library.Item, o wpd.Object) bool {
	if o.Created.IsZero() {
		return false
	}
	d := o.Created.Sub(it.Wall).Abs()
	rest := d % (15 * time.Minute)
	return d <= 26*time.Hour && (rest <= 2*time.Second || rest >= 15*time.Minute-2*time.Second)
}

func sameTime(it *library.Item, g *group) bool {
	return slices.ContainsFunc(g.objects, func(o wpd.Object) bool { return near(it, o) })
}

// find 는 Windows 에 보이는 것 가운데 이 사진의 파일들을 찾는다.
func (m *matcher) find(it *library.Item) ([]wpd.Object, finding) {
	if it.Unseen {
		return nil, uncopied
	}
	b := base(it.Name)
	var fit, open []*group
	for _, g := range m.groups[b] {
		if g.used || g.mixed() {
			continue
		}
		open = append(open, g)
		if sameSize(it, g) {
			fit = append(fit, g)
		}
	}
	if len(fit) != 1 { // 크기가 같은 것이 없거나(전송하며 형식을 바꾸는 설정) 여럿이면 시각까지 본다
		from := fit
		if len(fit) == 0 {
			from = open
		}
		fit = nil
		for _, g := range from {
			if sameTime(it, g) {
				fit = append(fit, g)
			}
		}
		if len(fit) != 1 {
			return nil, unsure
		}
		if len(from) != 1 && len(m.twins[b]) > 1 && !sameSize(it, fit[0]) { // 같은 이름이 여럿인데 크기로 확인되지 않음
			return nil, unsure
		}
	}
	mine, how := own(it, fit[0], m.twins[b])
	if how == sure && len(m.twins[b]) == 1 {
		fit[0].used = true
	}
	return mine, how
}

// own 은 묶음에서 이 사진의 파일만 골라낸다. 묶음에는 번호가 같은 다른 사진이 섞여 있을 수 있다.
// twins 는 아이폰에서 번호가 같은 사진들이다(이 사진도 들어 있다).
func own(it *library.Item, g *group, twins []*library.Item) (mine []wpd.Object, how finding) {
	original, alone := false, len(twins) == 1
	for _, o := range g.objects {
		ext := strings.ToLower(path.Ext(o.Name))
		role, exact := library.Original, false
		for _, f := range it.Files {
			if o.Size == f.Size && strings.EqualFold(o.Name, path.Base(f.Path)) {
				role, exact = f.Role, true
				break
			}
		}
		switch {
		case exact:
			original = original || role == library.Original
			mine = append(mine, o)
		case ext == ".aae": // 편집 기록. 원본을 지우면 아이폰이 치우므로, 남의 것일 수 있으면 건드리지 않는다
			if alone {
				mine = append(mine, o)
			}
		case base(o.Name) != strings.ToUpper(strings.TrimSuffix(o.Name, path.Ext(o.Name))): // IMG_E0001: 편집한 모습
			want := library.Edited
			if library.IsVideo(o.Name) && !it.Video {
				want = library.EditedVideo
			}
			if !has(it, want) {
				if slices.ContainsFunc(twins, func(o *library.Item) bool { return o != it && has(o, want) }) {
					continue // 번호가 같은 다른 사진의 것
				}
				return nil, uncopied
			}
			if alone {
				mine = append(mine, o)
			}
		case !near(it, o): // 번호만 같은 다른 사진
			if alone {
				return nil, unsure
			}
		case library.IsVideo(o.Name) == it.Video && (ext == ".jpg" || ext == ".jpeg" || it.Video || strings.EqualFold(o.Name, path.Base(it.Files[0].Path))):
			original = true // '자동' 설정: 형식을 바꿔 보내 크기가 다르다
			mine = append(mine, o)
		case library.IsVideo(o.Name) && has(it, library.LiveVideo):
			mine = append(mine, o)
		default:
			return nil, uncopied
		}
	}
	if !original {
		return nil, unsure
	}
	return mine, sure
}

// describe 는 짝을 짓지 못한 까닭을 기록에서 알아볼 수 있게 한다.
func (m *matcher) describe(it *library.Item) string {
	var out []string
	for _, g := range m.groups[base(it.Name)] {
		for _, o := range g.objects {
			out = append(out, fmt.Sprintf("%s/%s %d %s", o.Folder, o.Name, o.Size, o.Created.Format(time.DateTime)))
		}
	}
	if len(out) == 0 {
		return "보이지 않음"
	}
	return strings.Join(out[:min(len(out), 8)], ", ")
}

func has(it *library.Item, role library.Role) bool {
	return slices.ContainsFunc(it.Files, func(f library.File) bool { return f.Role == role })
}

// Run 은 items 를 아이폰에서 지운다. all 은 아이폰의 전체 목록(같은 이름을 가려내는 데 쓴다).
// safe 는 지우기 바로 전에 외장하드의 복사본을 다시 확인한다.
func Run(ctx context.Context, phone *apple.Phone, all, items []*library.Item, safe func(*library.Item) bool, progress Progress, log func(string, ...any)) (Result, error) {
	var result Result
	var asked []*library.Item
	err := wpd.Do(func() error {
		ids, err := wpd.Phones()
		if err != nil {
			return &Error{NoDevice, err}
		}
		if len(ids) == 0 {
			return &Error{Reason: NoDevice}
		}
		if len(ids) > 1 {
			return &Error{Reason: Many}
		}
		s, err := wpd.Open(ids[0])
		if err != nil {
			if err == wpd.AccessDenied {
				return &Error{NotAllowed, err}
			}
			return &Error{NoDevice, err}
		}
		defer s.Close()

		months := map[string]bool{} // 지울 사진이 있는 달의 폴더만 뒤진다
		for _, it := range items {
			for _, d := range []int{-1, 0, 1} { // 시간대가 달라 앞뒤 달에 들어 있을 수 있다
				months[it.Wall.AddDate(0, 0, d).Format("200601")] = true
			}
		}
		var objects []wpd.Object
		locked := 0
		err = s.Walk(ctx, func(folder string) bool {
			f := monthFolder.FindStringSubmatch(folder)
			return f == nil || months[f[1]+f[2]]
		}, func(o wpd.Object) {
			objects = append(objects, o)
			if !o.CanDelete {
				locked++
			}
			if len(objects)%50 == 0 {
				progress(len(objects), 0, 0)
			}
		})
		log("Windows 에 보이는 파일 %d개, 지울 수 없다고 표시된 것 %d개 (%v)", len(objects), locked, err)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(objects) == 0 {
			return &Error{Hidden, err}
		}
		if locked == len(objects) {
			return &Error{Reason: NotAllowed}
		}

		m := newMatcher(all, objects)
		type job struct {
			it  *library.Item
			ids []string
		}
		var jobs []job
		for _, it := range items {
			found, how := m.find(it)
			if how != sure {
				why, n := "같은 사진을 확신할 수 없어", &result.Unmatched
				if how == uncopied {
					why, n = "복사해 두지 않은 파일이 딸려 있어", &result.Uncopied
				}
				if *n++; *n <= 20 {
					log("%s 남겨 둠: %s %d %s · Windows 에서는 %s", why, it.Key, it.Files[0].Size, it.Wall.Format(time.DateTime), m.describe(it))
				}
				continue
			}
			j := job{it: it}
			first := -1
			for _, o := range found { // 원본을 맨 앞에 둔다. 원본을 지우면 아이폰이 딸린 것까지 치운다
				if first < 0 && strings.EqualFold(o.Name, it.Name) {
					first = len(j.ids)
				}
				j.ids = append(j.ids, o.ID)
			}
			if first > 0 {
				j.ids[0], j.ids[first] = j.ids[first], j.ids[0]
			}
			jobs = append(jobs, j)
		}
		denied := 0
		for i, j := range jobs {
			if ctx.Err() != nil {
				break
			}
			progress(len(objects), i, len(jobs))
			if !safe(j.it) {
				log("외장하드에서 복사본을 확인하지 못해 남겨 둠: %s", j.it.Key)
				result.Unmatched++
				continue
			}
			errs, err := s.Delete(j.ids)
			if err != nil {
				log("지우기 실패: %s %v", j.it.Key, err)
				if err == wpd.DeviceGone || err == wpd.Busy {
					return &Error{NoDevice, err}
				}
			}
			if len(errs) > 0 && errs[0] != nil {
				if errs[0] == wpd.AccessDenied {
					if denied++; denied >= 5 && len(asked) == 0 { // 첫 다섯 장이 모두 거절되면 그만둔다
						return &Error{NotAllowed, errs[0]}
					}
					continue
				}
				log("지우기 결과: %s %v", j.it.Key, errs)
			}
			asked = append(asked, j.it)
		}
		progress(len(objects), len(jobs), len(jobs))
		return nil
	})
	if len(asked) > 0 {
		gone, e := confirm(phone, asked)
		if e != nil {
			log("지운 뒤 확인하지 못함: %v", e)
			if err == nil {
				err = e
			}
		}
		result.Gone = gone
		result.Refused = len(asked) - len(gone)
	}
	return result, err
}

// confirm 은 파일 창구로 다시 들어가 정말 사라졌는지 본다. 아이폰이 파일을 치우는 데 잠깐 걸리므로 몇 번 되풀이한다.
func confirm(phone *apple.Phone, asked []*library.Item) ([]*library.Item, error) {
	a, err := phone.Files(20 * time.Second)
	if err != nil {
		return nil, err
	}
	defer a.Close()
	var gone []*library.Item
	left := asked
	for try := 0; len(left) > 0 && try < 8; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try) * 400 * time.Millisecond)
		}
		paths := make([]string, len(left))
		for i, it := range left {
			paths[i] = it.Files[0].Path
		}
		var still []*library.Item
		err := a.StatMany(paths, func(i int, _ apple.Info, err error) {
			if apple.IsMissing(err) {
				gone = append(gone, left[i])
			} else {
				still = append(still, left[i])
			}
		})
		if err != nil {
			return gone, err
		}
		left = still
	}
	return gone, nil
}
