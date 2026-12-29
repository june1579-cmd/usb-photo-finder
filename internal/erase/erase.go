// Package erase 는 외장하드로 옮긴 사진을 아이폰에서 지운다.
//
// Windows 에 보이는 이름은 아이폰 안의 자리와 다르다(202512__\IMG_0001.HEIC). 그래서 이름이 같고, 크기나 찍은 시각까지 맞는 것만
// 같은 사진으로 본다. 다른 앱에서 저장했거나 받은 사진은 이름까지 다르게(XTGC3785.JPG) 보이므로 크기와 찍은 시각이 모두 맞는 것을 찾는다.
// 조금이라도 헷갈리면 지우지 않고 남겨 둔다. 복사해 두지 않은 파일이 딸려 있는 사진도 남겨 둔다.
package erase

import (
	"context"
	"errors"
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
	Edited    int             // 그 가운데 편집한 사진
}

// Progress 는 지우는 동안의 모습이다. 찾는 동안에는 found 만, 지우는 동안에는 done 과 total 이 늘어난다.
type Progress func(found, done, total int)

var monthFolder = regexp.MustCompile(`^(\d{4})(\d{2})(_|__|_[a-z]+)$`)

var variant = regexp.MustCompile(`^(.{4})[EO](\d{4,})$`)

// base 는 확장자와 편집본 표시(IMG_E0001, IMG_O0001)를 뗀 이름이다.
func base(name string) string {
	b := strings.ToUpper(strings.TrimSuffix(name, path.Ext(name)))
	if m := variant.FindStringSubmatch(b); m != nil {
		return m[1] + m[2]
	}
	return b
}

// print 는 이름이 달라도 같은 파일을 찾기 위한 표시다.
type print struct {
	ext  string
	size int64
}

func printOf(name string, size int64) print { return print{strings.ToLower(path.Ext(name)), size} }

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
	sizes  map[print][]*group         // 형식과 크기 → 묶음
	same   map[print][]*library.Item  // 형식과 크기 → 원본이 그러한 사진들
	picked map[*library.Item]bool     // 지우려고 고른 것
}

// finding 은 짝을 찾은 결과다.
type finding int

const (
	sure     finding = iota // 같은 사진이 확실하다
	unsure                  // 같은 사진인지 확신할 수 없다
	uncopied                // 이 사진에 복사해 두지 않은 파일이 딸려 있다
)

func newMatcher(all, items []*library.Item, objects []wpd.Object) *matcher {
	m := &matcher{groups: map[string][]*group{}, twins: map[string][]*library.Item{}, sizes: map[print][]*group{}, same: map[print][]*library.Item{}, picked: map[*library.Item]bool{}}
	for _, it := range items {
		m.picked[it] = true
	}
	for _, it := range all {
		b, k := base(it.Name), printOf(it.Files[0].Path, it.Files[0].Size)
		m.twins[b] = append(m.twins[b], it)
		m.same[k] = append(m.same[k], it)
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
		if p := printOf(o.Name, o.Size); p.ext != ".aae" && !slices.Contains(m.sizes[p], g) {
			m.sizes[p] = append(m.sizes[p], g)
		}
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
	if mine, how := m.byName(it); how != unsure {
		return mine, how
	}
	return m.byPrint(it)
}

// byPrint 는 이름이 다르게 보이는 사진을 찾는다. 형식, 바이트까지 같은 크기, 찍은 시각이 모두 맞아야 한다.
func (m *matcher) byPrint(it *library.Item) ([]wpd.Object, finding) {
	p := printOf(it.Files[0].Path, it.Files[0].Size)
	for _, o := range m.same[p] { // 똑같은 것이 여럿이면 어느 것이 어느 것인지 알 수 없다. 모두 지우기로 고른 것이 아니면 손대지 않는다
		if d := o.Wall.Sub(it.Wall).Abs(); o != it && d <= 26*time.Hour && !m.picked[o] {
			return nil, unsure
		}
	}
	for _, g := range m.sizes[p] {
		if g.used || g.mixed() || !slices.ContainsFunc(g.objects, func(o wpd.Object) bool { return printOf(o.Name, o.Size) == p && near(it, o) }) {
			continue
		}
		others := []*library.Item{it}
		for _, o := range m.twins[base(g.objects[0].Name)] { // 이 묶음의 이름이 마침 다른 사진의 이름과 같을 수도 있다
			if o != it {
				others = append(others, o)
			}
		}
		if mine, how := own(it, g, others); how != unsure {
			g.used = how == sure
			return mine, how
		}
	}
	return nil, unsure
}

func (m *matcher) byName(it *library.Item) ([]wpd.Object, finding) {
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
	original := false
	alone := !slices.ContainsFunc(twins, func(t *library.Item) bool { // 번호가 같은 다른 사진의 것이 이 묶음에 섞여 있지 않은지
		return t != it && slices.ContainsFunc(g.objects, func(o wpd.Object) bool {
			return o.Created.IsZero() || near(t, o) || printOf(o.Name, o.Size) == printOf(t.Files[0].Path, t.Files[0].Size)
		})
	})
	for _, o := range g.objects {
		ext := strings.ToLower(path.Ext(o.Name))
		role, exact := library.Original, false
		for _, f := range it.Files {
			if o.Size == f.Size && (strings.EqualFold(o.Name, path.Base(f.Path)) || printOf(o.Name, o.Size) == printOf(f.Path, f.Size) && near(it, o)) {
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
	list := func(groups []*group) string {
		var out []string
		for _, g := range groups {
			for _, o := range g.objects {
				out = append(out, fmt.Sprintf("%s/%s %d %s", o.Folder, o.Name, o.Size, o.Created.Format(time.DateTime)))
			}
		}
		if len(out) == 0 {
			return "없음"
		}
		return strings.Join(out[:min(len(out), 8)], ", ")
	}
	return "이름이 같은 것: " + list(m.groups[base(it.Name)]) + " · 크기가 같은 것: " + list(m.sizes[printOf(it.Files[0].Path, it.Files[0].Size)])
}

func has(it *library.Item, role library.Role) bool {
	return slices.ContainsFunc(it.Files, func(f library.File) bool { return f.Role == role })
}

// job 은 지울 사진 하나다.
type job struct {
	it      *library.Item
	objects []wpd.Object
	kind    string
}

// 사진의 종류. 편집한 사진은 Windows 에 파일 여러 개로 보인다.
const (
	plain = "편집 안 함"
	once  = "편집함"
	twice = "편집 기록이 둘"
)

func kindOf(objects []wpd.Object) string {
	kind := plain
	for _, o := range objects {
		b := strings.ToUpper(strings.TrimSuffix(o.Name, path.Ext(o.Name)))
		if variant.MatchString(b) && b[4] == 'O' {
			return twice
		}
		if base(o.Name) != b || strings.EqualFold(path.Ext(o.Name), ".aae") {
			kind = once
		}
	}
	return kind
}

// plan 은 지울 사진마다 Windows 에 보이는 파일을 찾는다.
func (m *matcher) plan(items []*library.Item) (jobs []job, left map[*library.Item]finding) {
	left = map[*library.Item]finding{}
	for _, it := range items {
		found, how := m.find(it)
		if how != sure {
			left[it] = how
			continue
		}
		jobs = append(jobs, job{it, found, kindOf(found)})
	}
	return jobs, left
}

// way 는 한 사진에 딸린 파일들을 지우는 순서다.
type way string

const (
	originalFirst way = "원본 먼저"
	originalLast  way = "원본 나중"
	notesFirst    way = "편집 기록 먼저"
)

// eraser 는 지우는 순서를 아이폰에서 배워 가며 지운다.
// 편집한 사진은 순서에 따라 원본만 사라진 척하고 사진 앱에는 그대로 남기도 한다. 한 장씩 해 보고 정말 사라지는 순서를 찾은 뒤 나머지에 쓴다.
type eraser struct {
	s      *wpd.Session
	phone  *apple.Phone
	files  *apple.AFC
	log    func(string, ...any)
	ways   map[string][]way
	proven map[string]bool
	told   int
}

func arrange(j job, w way) []wpd.Object {
	rank := func(o wpd.Object) int {
		b := strings.ToUpper(strings.TrimSuffix(o.Name, path.Ext(o.Name)))
		note, other := strings.EqualFold(path.Ext(o.Name), ".aae"), base(o.Name) != b
		first := o.Size == j.it.Files[0].Size && strings.EqualFold(path.Ext(o.Name), path.Ext(j.it.Files[0].Path)) || strings.EqualFold(o.Name, j.it.Name)
		switch {
		case first && w == originalFirst:
			return 0
		case first || !note && !other: // 원본과 라이브 포토의 동영상
			return 9
		case note && w == notesFirst:
			return 1
		case note:
			return 3
		}
		return 2 // 편집한 모습
	}
	out := slices.Clone(j.objects)
	slices.SortStableFunc(out, func(a, b wpd.Object) int { return rank(a) - rank(b) })
	return out
}

var errStubborn = errors.New("이 아이폰이 케이블로는 지우지 않는 종류")

// remove 는 한 장을 지우라고 한다.
func (e *eraser) remove(j job) (first error, err error) {
	ways := e.ways[j.kind]
	if len(ways) == 0 {
		return errStubborn, nil
	}
	list := arrange(j, ways[0])
	var said []string
	for i, o := range list {
		began := time.Now()
		each, err := e.s.Delete([]string{o.ID})
		took := time.Since(began)
		var one error
		if len(each) > 0 {
			one = each[0]
		} else {
			one = err
		}
		said = append(said, fmt.Sprintf("%s %v %.1f초", o.Name, one, took.Seconds()))
		if i == 0 {
			first = one
		}
		if one == wpd.DeviceGone || one == wpd.Busy || err == wpd.DeviceGone {
			return first, wpd.DeviceGone
		}
		if one == wpd.AccessDenied && i == 0 || took > 20*time.Second && one != nil { // 답하지 않는 것을 붙들고 있지 않는다
			break
		}
	}
	good := e.proven[j.kind]
	if !good && j.kind != plain {
		if good = e.gone(j.it, 5*time.Second); good {
			e.proven[j.kind] = true
		} else {
			e.ways[j.kind] = ways[1:]
		}
	}
	if e.told < 12 && j.kind != plain || first != nil && e.told < 40 {
		e.told++
		e.log("지우기 [%s, %s] %s → %s · 사라짐 %v", j.kind, ways[0], j.it.Key, strings.Join(said, ", "), good)
	}
	return first, nil
}

// gone 은 사진이 아이폰에서 정말 사라졌는지 파일 창구로 본다.
func (e *eraser) gone(it *library.Item, wait time.Duration) bool {
	for end := time.Now().Add(wait); ; time.Sleep(300 * time.Millisecond) {
		if e.files == nil || e.files.Err() != nil { // 오래 쉬면 아이폰이 창구를 닫는다
			if e.files != nil {
				e.files.Close()
			}
			var err error
			if e.files, err = e.phone.Files(20 * time.Second); err != nil {
				e.log("확인 창구를 열지 못함: %v", err)
				e.files = nil
				return false
			}
		}
		missing := false
		err := e.files.StatMany([]string{it.Files[0].Path}, func(_ int, _ apple.Info, err error) { missing = apple.IsMissing(err) })
		if err == nil && missing || time.Now().After(end) {
			return err == nil && missing
		}
	}
}

// Run 은 items 를 아이폰에서 지운다. all 은 아이폰의 전체 목록(같은 이름을 가려내는 데 쓴다).
// safe 는 지우기 바로 전에 외장하드의 복사본을 다시 확인한다.
func Run(ctx context.Context, phone *apple.Phone, all, items []*library.Item, safe func(*library.Item) bool, progress Progress, log func(string, ...any)) (Result, error) {
	var result Result
	var asked []*library.Item
	kinds := map[*library.Item]string{}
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

		months := map[string]bool{} // 지울 사진이 있을 만한 달의 폴더부터 뒤진다
		near := func(t time.Time) {
			for _, d := range []int{-1, 0, 1} { // 시간대가 달라 앞뒤 달에 들어 있을 수 있다
				months[t.AddDate(0, 0, d).Format("200601")] = true
			}
		}
		for _, it := range items {
			near(it.Wall)
			if !it.Added.IsZero() {
				near(it.Added.Local())
			}
		}
		var objects []wpd.Object
		known, visited := map[string]bool{}, map[string]bool{}
		locked, skipped := 0, 0
		scan := func(every bool) error {
			skipped = 0
			began := time.Now()
			err := s.Walk(ctx, func(folder string) bool {
				f := monthFolder.FindStringSubmatch(folder)
				if f == nil {
					return true
				}
				if visited[folder] {
					return false
				}
				if !every && !months[f[1]+f[2]] {
					skipped++
					return false
				}
				visited[folder] = true
				return true
			}, func(o wpd.Object) {
				if known[o.ID] {
					return
				}
				known[o.ID] = true
				objects = append(objects, o)
				if !o.CanDelete {
					locked++
				}
				if len(objects)%50 == 0 {
					progress(len(objects), 0, 0)
				}
			})
			log("Windows 에 보이는 파일 %d개, 폴더 %d개(아직 안 본 폴더 %d개), 지울 수 없다고 표시된 것 %d개 · %.1f초 (%v)", len(objects), len(visited), skipped, locked, time.Since(began).Seconds(), err)
			return err
		}
		err = scan(false)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(objects) == 0 && skipped == 0 {
			return &Error{Hidden, err}
		}
		m := newMatcher(all, items, objects)
		jobs, left := m.plan(items)
		if lost := m.lost(left); lost > 0 && skipped > 0 { // 받은 사진은 찍은 달이 아닌 폴더에 있기도 하다
			log("%d개가 보이지 않아 나머지 폴더도 살펴봄", lost)
			if scan(true); ctx.Err() != nil {
				return ctx.Err()
			}
			m = newMatcher(all, items, objects)
			jobs, left = m.plan(items)
		}
		if len(objects) == 0 {
			return &Error{Reason: Hidden}
		}
		if locked == len(objects) {
			return &Error{Reason: NotAllowed}
		}
		told := 0
		for _, it := range items {
			how, ok := left[it]
			if !ok {
				continue
			}
			why, n := "같은 사진을 확신할 수 없어", &result.Unmatched
			if how == uncopied {
				why, n = "복사해 두지 않은 파일이 딸려 있어", &result.Uncopied
			}
			*n++
			if told++; told <= 30 {
				log("%s 남겨 둠: %s (%s) %d %s · %s", why, it.Key, it.Alias, it.Files[0].Size, it.Wall.Format(time.DateTime), m.describe(it))
			}
		}
		count := map[string]int{}
		for _, j := range jobs {
			count[j.kind]++
			kinds[j.it] = j.kind
		}
		log("지울 것: %v · 남겨 둘 것 %d개", count, len(left))

		e := &eraser{s: s, phone: phone, log: log, proven: map[string]bool{}, ways: map[string][]way{
			plain: {originalFirst},
			once:  {originalFirst, originalLast, notesFirst},
			twice: {originalLast, notesFirst, originalFirst},
		}}
		defer func() {
			if e.files != nil {
				e.files.Close()
			}
		}()
		denied, stubborn := 0, 0
		for i, j := range jobs {
			if ctx.Err() != nil {
				break
			}
			progress(len(objects), i, len(jobs))
			if len(e.ways[j.kind]) == 0 {
				stubborn++
				continue
			}
			if !safe(j.it) {
				log("외장하드에서 복사본을 확인하지 못해 남겨 둠: %s", j.it.Key)
				result.Unmatched++
				continue
			}
			first, err := e.remove(j)
			if err != nil {
				log("지우기 실패: %s %v", j.it.Key, err)
				return &Error{NoDevice, err}
			}
			if first == wpd.AccessDenied {
				if denied++; denied >= 5 && len(asked) == 0 { // 첫 다섯 장이 모두 거절되면 그만둔다
					return &Error{NotAllowed, first}
				}
				continue
			}
			asked = append(asked, j.it)
		}
		result.Refused, result.Edited = stubborn, stubborn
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
		result.Refused += len(asked) - len(gone)
		for _, it := range asked {
			if kinds[it] != plain && !slices.Contains(gone, it) {
				result.Edited++
			}
		}
	}
	return result, err
}

// lost 는 이름도 크기도 같은 것이 하나도 보이지 않는 사진의 수다.
func (m *matcher) lost(left map[*library.Item]finding) (n int) {
	for it, how := range left {
		if how == unsure && len(m.groups[base(it.Name)]) == 0 && len(m.sizes[printOf(it.Files[0].Path, it.Files[0].Size)]) == 0 {
			n++
		}
	}
	return n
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
