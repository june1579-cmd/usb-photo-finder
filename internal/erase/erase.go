// Package erase 는 드라이브로 옮긴 사진을 아이폰에서 지운다.
//
// Windows 에 보이는 이름은 아이폰 안의 자리와 다르다(202512_a\IMG_0001.HEIC). 다른 앱에서 저장했거나 받은 사진은 부분마다 이름이
// 새로 지어지고(XTGC3785.JPG) 날짜도 다르다. 그래서 아이폰이 파일마다 붙여 보내는 꼬리표로 어느 사진의 파일인지 확인한다(match.go).
// 조금이라도 헷갈리면 지우지 않고 남겨 둔다. 복사해 두지 않은 파일이 딸려 있는 사진도 남겨 둔다.
//
// 아이폰은 사진을 이루는 부분(원본, 편집한 모습, 편집 기록, 라이브 포토의 동영상)을 하나씩 지우게 하고, 모든 부분이 지워져야 사진을 지운다.
// 일부만 지우면 목록에서만 사라졌다가 케이블을 다시 꽂을 때 되살아난다. 그래서 모든 부분을 찾았을 때만 지운다.
package erase

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"movebox/internal/apple"
	"movebox/internal/library"
	"movebox/internal/wpd"
)

// Reason 은 하나도 지우지 못한 까닭이다.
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

// Why 는 사진 하나가 휴대폰에 남은 까닭이다.
type Why string

const (
	Unsure   Why = "unsure"   // 같은 사진인지 확신할 수 없다
	Uncopied Why = "uncopied" // 편집한 모습처럼 복사해 두지 않은 파일이 딸려 있다
	NoCopy   Why = "nocopy"   // 지우기 바로 전에 드라이브의 복사본을 확인하지 못했다
	Covered  Why = "covered"  // 편집한 동영상. 아이폰이 케이블로는 지우지 않는다
	Unlisted Why = "unlisted" // 아이폰이 PC 에 보여 주지 않는다
	Halfway  Why = "halfway"  // 지난번에 지우다 말아, 케이블을 다시 꽂아야 다시 보인다
	Refused  Why = "refused"  // 지우라고 했지만 아직 남아 있다
)

// Kept 는 지우지 못하고 남은 것이다.
type Kept struct {
	Item *library.Item
	Why  Why
}

// Result 는 지운 결과다.
type Result struct {
	Gone []*library.Item // 휴대폰에서 사라진 것을 확인함
	Kept []Kept
}

// Keep 은 남은 것을 적는다.
func (r *Result) Keep(it *library.Item, why Why) { r.Kept = append(r.Kept, Kept{it, why}) }

// Count 는 그런 까닭으로 남은 것의 수다.
func (r Result) Count(why Why) (n int) {
	for _, k := range r.Kept {
		if k.Why == why {
			n++
		}
	}
	return n
}

// Progress 는 지우는 동안의 모습이다. 찾는 동안에는 found 만, 지우는 동안에는 done 과 total 이 늘어난다.
type Progress func(found, done, total int)

var monthFolder = regexp.MustCompile(`^(\d{4})(\d{2})(_|__|_[a-z]+)$`)

// Refuses 는 이 아이폰이 첫 장면 그림이 딸린 편집한 동영상(library.Item.Cover)을 케이블로는 지우지 않는다는 것을 미리 아는지다.
//
// 아이폰은 그 그림까지 지워지기를 기다리면서도 그림을 PC 에 보여 주지 않는다. iOS 17 부터 26 까지 그렇다(26.6 에서 직접 보았다).
// 다른 iOS 에서는 하나를 지워 보고 안다. 원본과 편집한 모습을 다 지웠다고 적혀 있는데도 남은 것이 있으면 해 볼 것도 없다.
func Refuses(version string, all []*library.Item) bool {
	major, _, _ := strings.Cut(version, ".")
	if n, err := strconv.Atoi(major); err == nil && n >= 17 && n <= 26 {
		return true
	}
	const both = library.PartOriginal | library.PartVideo
	return slices.ContainsFunc(all, func(it *library.Item) bool { return it.Cover() && it.Tried&both == both })
}

// eraser 는 한 장씩 지우고, 정말 사라졌는지 본다.
type eraser struct {
	s     *wpd.Session
	phone *apple.Phone
	files *apple.AFC
	log   func(string, ...any)
	said  map[*library.Item]string // 지울 때 아이폰이 한 말
}

// remove 는 한 장의 모든 부분을 지우라고 한다. first 는 첫 부분에 대한 답, err 는 연결이 끊긴 것이다.
func (e *eraser) remove(j job) (first error, err error) {
	var said []string
	for i, o := range j.objects {
		began := time.Now()
		each, err := e.s.Delete([]string{o.ID})
		took := time.Since(began)
		one := err
		if len(each) > 0 {
			one = each[0]
		}
		said = append(said, fmt.Sprintf("%s %v %.1f초", o.Name, one, took.Seconds()))
		e.said[j.it] = strings.Join(said, ", ")
		if i == 0 {
			first = one
		}
		if wpd.Lost(one) || one == wpd.Busy || wpd.Lost(err) {
			return first, one
		}
		if one == wpd.AccessDenied && i == 0 || took > 20*time.Second && one != nil { // 답하지 않는 것을 붙들고 있지 않는다
			break
		}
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

// kindOf 는 기록에 적을 사진의 종류다.
func kindOf(it *library.Item) string {
	kind := "사진"
	switch {
	case it.Video:
		kind = "동영상"
	case it.Live:
		kind = "라이브"
	}
	if it.Edited {
		kind = "편집한 " + kind
	}
	if it.Alias != "" {
		kind = "받은 " + kind
	}
	return kind
}

// Run 은 items 를 아이폰에서 지운다. all 은 아이폰의 전체 목록(같은 이름을 가려내는 데 쓴다).
// safe 는 지우기 바로 전에 드라이브의 복사본을 다시 확인한다. refuses 는 Refuses 로 미리 안 것이다.
func Run(ctx context.Context, phone *apple.Phone, all, items []*library.Item, safe func(*library.Item) bool, refuses bool, progress Progress, log func(string, ...any)) (Result, error) {
	var result Result
	var asked, todo []*library.Item
	for _, it := range items {
		if it.Cover() && refuses {
			result.Keep(it, Covered)
			continue
		}
		todo = append(todo, it)
	}
	if n := len(result.Kept); n > 0 {
		log("케이블로 지울 수 없는 편집한 동영상 %d개는 빼고 지움", n)
	}
	if len(todo) == 0 {
		return result, nil
	}
	e := &eraser{phone: phone, log: log, said: map[*library.Item]string{}}
	defer func() {
		if e.files != nil {
			e.files.Close()
		}
	}()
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
		e.s = s

		months := map[string]bool{} // 지울 사진이 있을 만한 달의 폴더부터 뒤진다
		around := func(t time.Time) {
			for _, d := range []int{-1, 0, 1} { // 시간대가 달라 앞뒤 달에 들어 있을 수 있다
				months[t.AddDate(0, 0, d).Format("200601")] = true
			}
		}
		for _, it := range todo {
			around(it.Wall)
			for _, t := range []time.Time{it.Added, it.Files[0].BTime, it.Files[0].MTime} {
				if !t.IsZero() {
					around(t.Local())
				}
			}
		}
		var objects []wpd.Object
		known, visited := map[string]bool{}, map[string]bool{}
		locked, skipped, blank := 0, 0, 0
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
				if o.Name == "" { // Windows 가 이름조차 모르는 것
					blank++
					return
				}
				objects = append(objects, o)
				if !o.CanDelete {
					locked++
				}
				if len(objects)%50 == 0 {
					progress(len(objects), 0, 0)
				}
			})
			log("Windows 에 보이는 파일 %d개, 폴더 %d개(아직 안 본 폴더 %d개), 지울 수 없다고 표시된 것 %d개, 이름을 모르는 것 %d개 · %.1f초 (%v)", len(objects), len(visited), skipped, locked, blank, time.Since(began).Seconds(), err)
			return err
		}
		err = scan(false)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(objects) == 0 && skipped == 0 {
			return &Error{Hidden, err}
		}
		l := &labels{ask: s.Tag, known: map[string]wpd.Tag{}}
		began := time.Now()
		m := newMatcher(all, todo, objects, l)
		jobs, left := m.plan(todo)
		if lost := m.missing(left); lost > 0 && skipped > 0 && l.lost == nil { // 받은 사진은 찍은 달이 아닌 폴더에 있기도 하다
			log("%d개가 보이지 않아 나머지 폴더도 살펴봄", lost)
			if scan(true); ctx.Err() != nil {
				return ctx.Err()
			}
			m = newMatcher(all, todo, objects, l)
			jobs, left = m.plan(todo)
		}
		if l.lost != nil {
			return &Error{NoDevice, l.lost}
		}
		if len(objects) == 0 {
			return &Error{Reason: Hidden}
		}
		if locked == len(objects) {
			return &Error{Reason: NotAllowed}
		}
		log("꼬리표: 목록과 함께 옴 %v · 물어서 들음 %d · 답 없음 %d · 짝 찾기 %.1f초", l.given, l.heard, l.silent, time.Since(began).Seconds())
		told := 0
		for _, it := range todo {
			how, ok := left[it]
			if !ok {
				continue
			}
			why, text := Unsure, "같은 사진을 확신할 수 없어"
			switch {
			case how == uncopied:
				why, text = Uncopied, "복사해 두지 않은 파일이 딸려 있어"
			case how == absent && it.Tried != 0:
				why, text = Halfway, "지난번에 지우다 말아 지금은 보이지 않아"
			case how == absent:
				why, text = Unlisted, "아이폰이 보여 주지 않아"
			}
			result.Keep(it, why)
			if told++; told <= 200 {
				log("%s 남겨 둠: [%s] %s (%s) %d %s 표시 %d · %s", text, kindOf(it), it.Key, it.Alias, it.Files[0].Size, it.Wall.Format(time.DateTime), it.Tried, m.describe(it))
			}
		}
		slices.SortStableFunc(jobs, func(a, b job) int { // 해 보아야 아는 것은 맨 나중에
			return rankOf(a.it) - rankOf(b.it)
		})
		count := map[string]int{}
		for _, j := range jobs {
			count[kindOf(j.it)]++
		}
		log("지울 것: %v · 남겨 둘 것 %d개", count, len(left))

		denied, shown := 0, map[string]int{}
		for i, j := range jobs {
			if ctx.Err() != nil {
				break
			}
			progress(len(objects), i, len(jobs))
			if j.it.Cover() && refuses {
				result.Keep(j.it, Covered)
				continue
			}
			if !safe(j.it) {
				log("드라이브에서 복사본을 확인하지 못해 남겨 둠: %s", j.it.Key)
				result.Keep(j.it, NoCopy)
				continue
			}
			first, err := e.remove(j)
			if kind := kindOf(j.it); shown[kind] < 3 || first != nil && shown["?"] < 40 {
				if shown[kind]++; first != nil {
					shown["?"]++
				}
				log("지우기 [%s] %s → %s", kind, j.it.Key, e.said[j.it])
			}
			if err != nil {
				log("지우기 실패: %s %v", j.it.Key, err)
				asked = append(asked, j.it)
				return &Error{NoDevice, err}
			}
			if first == wpd.AccessDenied {
				if denied++; denied >= 5 && len(asked) == 0 { // 첫 다섯 장이 모두 거절되면 그만둔다
					return &Error{NotAllowed, first}
				}
				result.Keep(j.it, Refused)
				continue
			}
			if j.it.Cover() { // 이 아이폰이 이런 동영상을 지우는지는 해 보아야 안다
				if refuses = !e.gone(j.it, 5*time.Second); refuses {
					log("편집한 동영상을 케이블로는 지우지 않는 아이폰: %s", j.it.Key)
					result.Keep(j.it, Covered)
					continue
				}
			}
			asked = append(asked, j.it)
		}
		progress(len(objects), len(jobs), len(jobs))
		return nil
	})
	if len(asked) > 0 {
		gone, e2 := confirm(phone, asked)
		if e2 != nil {
			log("지운 뒤 확인하지 못함: %v", e2)
			if err == nil {
				err = e2
			}
		}
		result.Gone = gone
		done := map[*library.Item]bool{}
		for _, it := range gone {
			done[it] = true
		}
		told := 0
		for _, it := range asked {
			if done[it] {
				continue
			}
			result.Keep(it, Refused)
			if told++; told <= 60 {
				log("지웠다고 했지만 남아 있음: [%s] %s (%s) %s 표시 %d · %s", kindOf(it), it.Key, it.Alias, it.Wall.Format(time.DateTime), it.Tried, e.said[it])
			}
		}
	}
	return result, err
}

func rankOf(it *library.Item) int {
	if it.Cover() {
		return 1
	}
	return 0
}

// missing 은 보이지 않는 사진의 수다. 아직 보지 않은 폴더에 있을 수 있다.
func (m *matcher) missing(left map[*library.Item]finding) (n int) {
	for it, how := range left {
		if how == absent || how == unsure && !m.seen(it) {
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
