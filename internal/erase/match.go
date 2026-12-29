package erase

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"movebox/internal/library"
	"movebox/internal/wpd"
)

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

const note = ".aae" // 편집 기록. 편집한 결과를 따로 복사하므로 옮기지 않는다

// prints 는 이 사진의 파일들이 Windows 에 보일 때의 형식과 크기다.
// '자동' 설정의 아이폰은 HEIC 를 JPG 로 바꿔 보내면서 크기를 어림잡아 말한다: 1MB 아래는 3배, 2MB 아래는 2.3배, 그 위는 2배.
func prints(it *library.Item) (out []print) {
	for _, f := range it.Files {
		p := printOf(f.Path, f.Size)
		out = append(out, p)
		if p.ext == ".heic" || p.ext == ".heif" {
			out = append(out, print{".jpg", f.Size * 3}, print{".jpg", f.Size * 23 / 10}, print{".jpg", f.Size * 2})
		}
	}
	return out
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

// labels 는 파일의 꼬리표를 물어 외워 둔다.
type labels struct {
	ask    func(id string) (wpd.Tag, error)
	known  map[string]wpd.Tag
	given  bool  // Windows 가 목록과 함께 준다. 몇몇은 빠져 있을 수 있다
	heard  int   // 물어서 들은 횟수
	silent int   // 물었지만 듣지 못한 횟수
	lost   error // 묻다가 휴대폰이 빠졌다
}

func (l *labels) of(o wpd.Object) wpd.Tag {
	if o.Tag.Asset != "" {
		return o.Tag
	}
	if t, ok := l.known[o.ID]; ok {
		return t
	}
	if l.deaf() || l.lost != nil {
		return wpd.Tag{}
	}
	t, err := l.ask(o.ID)
	if wpd.Lost(err) {
		l.lost = err
		return wpd.Tag{}
	}
	if l.known[o.ID] = t; t.Asset != "" {
		l.heard++
	} else {
		l.silent++
	}
	return t
}

// deaf 는 물어도 답하지 않는 아이폰인지다.
func (l *labels) deaf() bool { return l.heard == 0 && l.silent >= 5 }

// mute 는 이 아이폰이 꼬리표를 주지 않는지다.
func (l *labels) mute() bool { return !l.given && l.deaf() }

// works 는 이 아이폰이 꼬리표를 준다는 것을 확인했는지다.
func (l *labels) works() bool { return l.given || l.heard > 0 }

// matcher 는 아이폰 목록과 Windows 목록의 같은 사진을 잇는다.
type matcher struct {
	groups map[string][]*group        // 이름 → 폴더별 묶음
	twins  map[string][]*library.Item // 이름 → 아이폰에서 번호가 같은 사진들
	sizes  map[print][]*group         // 형식과 크기 → 묶음
	same   map[print][]*library.Item  // 형식과 크기 → 원본이 그러한 사진들
	picked map[*library.Item]bool     // 지우려고 고른 것
	files  map[print][]wpd.Object     // 형식과 크기 → 파일들
	spots  map[string][]wpd.Object    // 폴더와 시각 → 파일들. 한 사진의 부분들은 폴더와 시각이 같다
	owned  map[string][]wpd.Object    // 사진의 고유 번호 → 파일들(꼬리표가 목록과 함께 왔을 때)
	all    []wpd.Object
	labels *labels
}

// finding 은 짝을 찾은 결과다.
type finding int

const (
	sure     finding = iota // 이 사진의 파일들이 틀림없다
	unsure                  // 같은 사진인지 확신할 수 없다
	uncopied                // 이 사진에 복사해 두지 않은 파일이 딸려 있다
	absent                  // 이 사진의 파일이 하나도 보이지 않는다
)

func newMatcher(all, items []*library.Item, objects []wpd.Object, l *labels) *matcher {
	m := &matcher{groups: map[string][]*group{}, twins: map[string][]*library.Item{}, sizes: map[print][]*group{}, same: map[print][]*library.Item{},
		picked: map[*library.Item]bool{}, files: map[print][]wpd.Object{}, spots: map[string][]wpd.Object{}, owned: map[string][]wpd.Object{}, all: objects, labels: l}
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
		p := printOf(o.Name, o.Size)
		if m.files[p] = append(m.files[p], o); p.ext != note && !slices.Contains(m.sizes[p], g) {
			m.sizes[p] = append(m.sizes[p], g)
		}
		at := spot(o, 0)
		m.spots[at] = append(m.spots[at], o)
		if o.Tag.Asset != "" {
			l.given = true
			m.owned[o.Tag.Asset] = append(m.owned[o.Tag.Asset], o)
		}
	}
	return m
}

func spot(o wpd.Object, shift int64) string {
	return fmt.Sprintf("%s\x00%d", o.Folder, o.Created.Unix()+shift)
}

func sameSize(it *library.Item, g *group) bool {
	return slices.ContainsFunc(g.objects, func(o wpd.Object) bool { return printOf(o.Name, o.Size) == printOf(it.Files[0].Path, it.Files[0].Size) })
}

// close 는 두 시각이 맞는지 본다. 아이폰과 Windows 가 다른 시간대로 말할 수 있어 15분의 배수만큼 어긋난 것은 받아들인다.
func close(a, b time.Time) bool {
	if a.IsZero() || b.IsZero() {
		return false
	}
	d := a.Sub(b).Abs()
	rest := d % (15 * time.Minute)
	return d <= 26*time.Hour && (rest <= 2*time.Second || rest >= 15*time.Minute-2*time.Second)
}

// near 는 찍은 시각이 맞는지 본다. 받은 사진은 아이폰에 들어온 때나 파일이 만들어진 때로 보이기도 한다.
func near(it *library.Item, o wpd.Object) bool {
	return close(it.Wall, o.Created) || close(it.Added.UTC(), o.Created) || close(it.Files[0].BTime.UTC(), o.Created) || close(it.Files[0].MTime.UTC(), o.Created)
}

func sameTime(it *library.Item, g *group) bool {
	return slices.ContainsFunc(g.objects, func(o wpd.Object) bool { return near(it, o) })
}

// find 는 Windows 에 보이는 것 가운데 이 사진의 파일들을 찾는다.
// 이 아이폰으로 찍은 것은 이름과 크기로 찾고, 그것으로 모르면 꼬리표를, 꼬리표가 없는 옛 아이폰에서는 크기와 시각을 본다.
func (m *matcher) find(it *library.Item) ([]wpd.Object, finding) {
	if it.Unseen {
		return nil, uncopied
	}
	if it.UUID != "" && m.labels.given {
		return m.byTag(it, m.gather(it))
	}
	mine, how := m.byName(it)
	// 받은 사진은 보낸 휴대폰의 번호로 보이기도 해서, 번호가 같은 다른 사진과 헷갈릴 수 있다. 그런 것은 이름과 크기가 맞아도 꼬리표로 한 번 더 본다
	b := base(it.Name)
	if plain := it.Alias == "" && len(m.twins[b]) == 1 && len(m.groups[b]) == 1; how == sure && (plain || it.UUID == "" || m.labels.mute()) {
		return mine, how
	}
	if it.UUID != "" && !m.labels.mute() {
		parts := m.gather(it)
		if len(parts) > 0 || m.labels.works() {
			return m.byTag(it, parts)
		}
		if how == sure {
			return mine, how
		}
	}
	if how == unsure {
		mine, how = m.byPrint(it)
	}
	if how == unsure && !m.seen(it) {
		how = absent
	}
	return mine, how
}

// seen 은 이 사진일 수도 있는 것이 하나라도 보이는지다.
func (m *matcher) seen(it *library.Item) bool {
	return len(m.groups[base(it.Name)]) > 0 || slices.ContainsFunc(prints(it), func(p print) bool { return len(m.files[p]) > 0 })
}

// gather 는 이 사진의 것일 만한 파일들의 꼬리표를 물어 이 사진의 것만 모은다. 모든 파일에 물으면 오래 걸린다.
func (m *matcher) gather(it *library.Item) (mine []wpd.Object) {
	asked := map[string]bool{}
	try := func(o wpd.Object) {
		if !asked[o.ID] {
			if asked[o.ID] = true; m.labels.of(o).Asset == it.UUID {
				mine = append(mine, o)
			}
		}
	}
	for _, o := range m.owned[it.UUID] {
		try(o)
	}
	for _, p := range prints(it) {
		for _, o := range m.files[p] {
			try(o)
		}
	}
	for _, b := range []string{base(it.Name), base(it.Alias)} {
		for _, g := range m.groups[b] {
			for _, o := range g.objects {
				try(o)
			}
		}
	}
	if len(mine) == 0 { // 형식을 바꿔 보내는 동영상은 크기를 짐작할 수 없다
		for _, o := range m.all {
			if near(it, o) {
				try(o)
			}
		}
	}
	for i := 0; i < len(mine); i++ { // 하나를 찾았으면 나머지 부분은 바로 곁에 있다
		for _, o := range m.beside(mine[i]) {
			try(o)
		}
	}
	return mine
}

// byTag 는 꼬리표로 찾은 파일들이 모두 복사해 둔 것인지 본다.
func (m *matcher) byTag(it *library.Item, mine []wpd.Object) ([]wpd.Object, finding) {
	if len(mine) == 0 {
		return nil, absent
	}
	original := it.Tried&library.PartOriginal != 0 // 지난번에 원본까지 지우고 딸린 것만 남았다
	for _, o := range mine {
		role, known := m.part(it, o)
		if !known {
			return nil, uncopied
		}
		original = original || role == library.Original
	}
	if !original {
		return nil, unsure
	}
	return mine, sure
}

const asNote library.Role = 255

// part 는 이 파일이 사진의 어느 부분인지다. 복사해 두지 않은 것이면 거짓.
func (m *matcher) part(it *library.Item, o wpd.Object) (library.Role, bool) {
	p := printOf(o.Name, o.Size)
	for _, f := range it.Files {
		if p == printOf(f.Path, f.Size) {
			return f.Role, true
		}
	}
	if p.ext == note {
		return asNote, true
	}
	name := m.labels.of(o).File
	for _, f := range it.Files { // '자동' 설정: 형식을 바꿔 보내 크기와 확장자가 다르다
		if name != "" && base(name) == base(path.Base(f.Path)) && library.IsVideo(o.Name) == library.IsVideo(f.Path) && !library.IsRaw(o.Name) {
			return f.Role, true
		}
	}
	return 0, false
}

// byPrint 는 이름이 다르게 보이는 사진을 찾는다. 형식, 바이트까지 같은 크기, 시각이 모두 맞아야 한다.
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
			if how == sure {
				if mine, how = m.rest(it, mine); how == sure {
					g.used = true
				}
			}
			return mine, how
		}
	}
	return nil, unsure
}

// rest 는 다른 이름으로 보이는 나머지 부분을 크기와 시각으로 찾아 보탠다. 하나라도 찾지 못하면 손대지 않는다. 일부만 지우면 사진은 그대로 남는다.
func (m *matcher) rest(it *library.Item, mine []wpd.Object) ([]wpd.Object, finding) {
	for i, f := range it.Files {
		p := printOf(f.Path, f.Size)
		if i == 0 || it.Cover() && f.Role == library.Edited && !library.IsVideo(f.Path) || slices.ContainsFunc(mine, func(o wpd.Object) bool { return printOf(o.Name, o.Size) == p }) {
			continue
		}
		var fit []wpd.Object
		for _, o := range m.files[p] {
			if o.Folder == mine[0].Folder && close(o.Created, mine[0].Created) {
				fit = append(fit, o)
			}
		}
		if len(fit) != 1 {
			return nil, unsure
		}
		mine = append(mine, fit[0])
	}
	var notes []wpd.Object // 편집 기록은 크기도 이름도 알 수 없다. 같은 폴더, 같은 시각에 이 사진의 것만 있으면 이 사진의 기록이다
	others := false
	for _, o := range m.beside(mine[0]) {
		switch {
		case slices.ContainsFunc(mine, func(x wpd.Object) bool { return x.ID == o.ID }):
		case strings.EqualFold(path.Ext(o.Name), note):
			notes = append(notes, o)
		default:
			others = true
		}
	}
	if len(notes) > 0 && others {
		return nil, unsure
	}
	return append(mine, notes...), sure
}

// beside 는 같은 폴더에 같은 시각으로 보이는 파일들이다. 한 사진을 이루는 부분들은 이렇게 함께 있다.
func (m *matcher) beside(o wpd.Object) (out []wpd.Object) {
	for shift := int64(-2); shift <= 2; shift++ {
		out = append(out, m.spots[spot(o, shift)]...)
	}
	return out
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

// marked 는 이름에 편집한 모습(IMG_E0001)이나 찍을 때의 기록(IMG_O0001)이라는 표시가 있는지다.
func marked(name string) bool {
	return base(name) != strings.ToUpper(strings.TrimSuffix(name, path.Ext(name)))
}

// own 은 묶음에서 이 사진의 파일만 골라낸다. 묶음에는 번호가 같은 다른 사진이 섞여 있을 수 있다.
// twins 는 아이폰에서 번호가 같은 사진들이다(이 사진도 들어 있다). 누구의 것인지 모르는 부분이 있으면 손대지 않는다.
func own(it *library.Item, g *group, twins []*library.Item) (mine []wpd.Object, how finding) {
	exact := func(o wpd.Object) (library.Role, bool) {
		for _, f := range it.Files {
			if o.Size == f.Size && (strings.EqualFold(o.Name, path.Base(f.Path)) || printOf(o.Name, o.Size) == printOf(f.Path, f.Size) && near(it, o)) {
				return f.Role, true
			}
		}
		return 0, false
	}
	theirs := func(o wpd.Object) bool { // 번호가 같은 다른 사진의 것일 수 있는지
		return slices.ContainsFunc(twins, func(t *library.Item) bool { return t != it && near(t, o) })
	}
	pure := !slices.ContainsFunc(g.objects, func(o wpd.Object) bool { // 원본이 모두 이 사진의 것이면 딸린 것도 모두 이 사진의 것이다
		_, ok := exact(o)
		return !ok && !marked(o.Name) && !strings.EqualFold(path.Ext(o.Name), note)
	})
	alone := pure || !slices.ContainsFunc(twins, func(t *library.Item) bool { // 번호가 같은 다른 사진의 것이 이 묶음에 섞여 있지 않은지
		return t != it && slices.ContainsFunc(g.objects, func(o wpd.Object) bool {
			return o.Created.IsZero() || near(t, o) || printOf(o.Name, o.Size) == printOf(t.Files[0].Path, t.Files[0].Size)
		})
	})
	original := false
	for _, o := range g.objects {
		if role, ok := exact(o); ok {
			original = original || role == library.Original
			mine = append(mine, o)
			continue
		}
		ext := strings.ToLower(path.Ext(o.Name))
		if !alone && (ext == note || marked(o.Name)) {
			switch me := near(it, o); {
			case me == theirs(o):
				return nil, unsure
			case !me:
				continue
			}
		}
		switch {
		case ext == note:
			mine = append(mine, o)
		case marked(o.Name): // IMG_E0001: 편집한 모습
			want := library.Edited
			if library.IsVideo(o.Name) && !it.Video {
				want = library.EditedVideo
			}
			if !has(it, want) {
				return nil, uncopied
			}
			mine = append(mine, o)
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
				t := m.labels.of(o)
				out = append(out, fmt.Sprintf("%s %s/%s %d %s %.8s %s", o.ID, o.Folder, o.Name, o.Size, o.Created.Format(time.DateTime), t.Asset, t.File))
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

// job 은 지울 사진 하나다. 사진 앱의 원본은 맨 나중에 지운다. 도중에 끊기면 다음에 이어서 지울 수 있다.
type job struct {
	it      *library.Item
	objects []wpd.Object
}

func (m *matcher) order(it *library.Item, objects []wpd.Object) []wpd.Object {
	rank := func(o wpd.Object) int {
		switch role, _ := m.part(it, o); {
		case strings.EqualFold(path.Ext(o.Name), note):
			return 1
		case role == library.Edited || role == library.EditedVideo, marked(o.Name):
			return 0
		case role == library.Original:
			return 3
		}
		return 2
	}
	out := slices.Clone(objects)
	slices.SortStableFunc(out, func(a, b wpd.Object) int { return rank(a) - rank(b) })
	return out
}

// plan 은 지울 사진마다 Windows 에 보이는 파일을 찾는다.
func (m *matcher) plan(items []*library.Item) (jobs []job, left map[*library.Item]finding) {
	left = map[*library.Item]finding{}
	taken := map[string]bool{}
	for _, it := range items {
		found, how := m.find(it)
		if how == sure && slices.ContainsFunc(found, func(o wpd.Object) bool { return taken[o.ID] }) { // 한 파일이 두 사진의 것일 수는 없다
			how = unsure
		}
		if how != sure {
			left[it] = how
			continue
		}
		for _, o := range found {
			taken[o.ID] = true
		}
		jobs = append(jobs, job{it, m.order(it, found)})
	}
	return jobs, left
}
