package fakephone

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"movebox/internal/wpd"
)

// Explorer 는 이 가짜 아이폰이 Windows 에 보이는 모습이다. 진짜 아이폰(iOS 26.6)에서 보고 배운 대로 흉내 낸다.
//
//   - 이 아이폰으로 찍은 것은 IMG_0001.MOV, IMG_E0001.MOV(편집한 모습), IMG_0001.AAE(편집 기록), IMG_O0001.AAE(찍을 때의 기록)로 보인다.
//   - 받은 것은 부분마다 다른 이름(ABCD1234.MP4, EFGHE5678.MOV, IJKL9012.AAE)과 파일이 만들어진 시각으로 보인다.
//   - 부분을 하나 지우면 목록에서만 사라지고 지웠다는 표시가 남는다. 모든 부분에 표시가 되어야 사진이 정말로 지워진다.
//   - 편집한 동영상의 첫 장면 그림은 보여 주지 않으면서, 그것까지 지워지기를 기다린다. 그래서 그런 동영상은 지워지지 않는다.
//   - 지우다 만 사진은 케이블을 다시 꽂으면 다시 보인다.
type Explorer struct {
	Root  string
	Shots []Shot

	Convert  bool          // '자동' 설정: HEIC 를 JPG 로 바꿔 보내 이름과 크기가 달라 보인다
	Tags     bool          // 꼬리표를 목록과 함께 준다
	Holes    bool          // 그 꼬리표가 군데군데 빠져 있다
	Ask      bool          // 꼬리표를 물으면 답한다
	NoDate   bool          // 날짜를 주지 않는다
	Shift    time.Duration // 다른 시간대로 말한다
	Refuse   bool          // 지우기를 허락하지 않는다
	Fixed    bool          // 지울 수 없다고 표시한다
	Empty    bool          // 잠겨 있어 비어 보인다
	Merge    bool          // 이름이 같은 다른 사진을 한 폴더에 섞어 보인다
	Obeys    bool          // 첫 장면 그림을 기다리지 않는다(고쳐진 iOS)
	Stubborn string        // 이 이름이 든 것은 지웠다고 하지만 그대로 있다

	Asked   int // 꼬리표를 물은 횟수
	Deleted []string

	gone  map[int]int // 사진 → 지웠다고 표시된 부분
	parts map[string]part
}

type part struct {
	shot int
	bit  int
	name string
	file string // 아이폰 안의 파일 이름
}

var dcf = regexp.MustCompile(`^[A-Z0-9_]{4}\d{4}$`)

// Replug 는 케이블을 뺐다가 다시 꽂은 것이다.
func (e *Explorer) Replug() { e.parts = nil; e.gone = nil }

func (e *Explorer) size(name string) (int64, bool) {
	st, err := os.Stat(filepath.Join(e.Root, filepath.FromSlash(name)))
	if err != nil {
		return 0, false
	}
	return st.Size(), true
}

// have 는 사진 한 장을 이루는 부분들이다. 보여 주지 않는 것은 이름이 비어 있다.
func (e *Explorer) have(i int) (out []part, sizes []int64) {
	s := e.Shots[i]
	dir := s.Where
	if dir == "" {
		dir = "DCIM/" + s.Dir
	}
	base := strings.TrimSuffix(s.Name, path.Ext(s.Name))
	edits := "PhotoData/Mutations/" + dir + "/" + base + "/Adjustments/"
	shown := base
	if s.Origin != "" {
		shown = strings.ToUpper(strings.TrimSuffix(s.Origin, path.Ext(s.Origin)))
	}
	n := 0
	add := func(file string, bit int, mark string) {
		size, ok := e.size(file)
		if !ok {
			return
		}
		ext, b := strings.ToUpper(path.Ext(file)), shown
		if !dcf.MatchString(b) { // 받은 것은 부분마다 새로 이름을 짓는다
			x := (i+1)*7919 + n*104729
			b = string([]byte{byte('A' + x%26), byte('A' + x/26%26), byte('A' + x/676%26), byte('A' + x/17576%26)}) + fmt.Sprintf("%04d", x%10000)
		}
		n++
		if ext == ".PLIST" {
			ext = ".AAE"
		}
		if e.Convert && (ext == ".HEIC" || ext == ".HEIF") { // 진짜 아이폰이 어림잡는 크기다
			ext = ".JPG"
			switch {
			case size < 1000000:
				size = size * 3
			case size < 2000000:
				size = size * 23 / 10
			default:
				size = size * 2
			}
		}
		out = append(out, part{i, bit, b[:4] + mark + b[4:] + ext, path.Base(file)})
		sizes = append(sizes, size)
	}
	add(dir+"/"+s.Name, 1, "")
	if s.Live > 0 {
		add(dir+"/"+base+".MOV", 0x1000, "")
	}
	switch {
	case s.Edited > 0 && s.Video:
		add(edits+"FullSizeRender.mov", 8, "E")
	case s.Edited > 0:
		add(edits+"FullSizeRender.heic", 4, "E")
		add(edits+"FullSizeRender.mov", 0x400, "E")
	}
	add(dir+"/"+base+".AAE", 0x40, "O")
	add(edits+"Adjustments.plist", 2, "")
	if s.Video && !e.Obeys {
		if size, ok := e.size(edits + "FullSizeRender.jpg"); ok {
			out, sizes = append(out, part{i, 4, "", "FullSizeRender.jpg"}), append(sizes, size)
		}
	}
	return out, sizes
}

// Walk 는 보이는 파일들을 넘긴다.
func (e *Explorer) Walk(each func(wpd.Object)) {
	e.parts = map[string]part{}
	if e.gone == nil {
		e.gone = map[int]int{}
	}
	if e.Empty {
		return
	}
	order := make([]int, len(e.Shots))
	for i := range order {
		order[i] = i
	}
	when := func(i int) time.Time {
		s := e.Shots[i]
		at := s.Taken
		if s.Origin != "" && !s.Added.IsZero() {
			at = s.Added
		}
		return at.UTC().Add(time.Duration(s.Zone) * time.Second).Truncate(time.Second)
	}
	sort.SliceStable(order, func(a, b int) bool { return when(order[a]).Before(when(order[b])) })
	n, used := 1, map[string]bool{}
	for _, i := range order {
		s, at := e.Shots[i], when(i)
		if s.Trashed || s.NoRow && e.Ask || s.Absent {
			continue
		}
		have, sizes := e.have(i)
		folder := ""
		for _, letter := range "abcdef" { // 이름이 겹치면 폴더를 나눈다
			folder = at.Format("200601") + "_" + string(letter)
			if e.Merge || len(have) == 0 || !used[folder+have[0].name] {
				break
			}
		}
		for k, p := range have {
			if n++; p.name == "" || e.gone[i]&p.bit != 0 {
				continue
			}
			used[folder+p.name] = true
			o := wpd.Object{ID: fmt.Sprintf("o%X", n), Folder: folder, Name: p.name, Size: sizes[k], Created: at.Add(e.Shift), CanDelete: !e.Fixed}
			if e.NoDate {
				o.Created = time.Time{}
			}
			e.parts[o.ID] = p
			if e.Tags && !(e.Holes && n%3 == 0) {
				o.Tag = e.tag(p)
			}
			each(o)
		}
	}
}

func (e *Explorer) tag(p part) wpd.Tag { return wpd.Tag{Asset: uuid(p.shot), File: p.file} }

// Tag 는 꼬리표를 묻는 말에 답한다.
func (e *Explorer) Tag(id string) (wpd.Tag, error) {
	e.Asked++
	p, ok := e.parts[id]
	switch {
	case !ok:
		return wpd.Tag{}, wpd.NoObject
	case !e.Ask:
		return wpd.Tag{}, nil
	}
	return e.tag(p), nil
}

// Delete 는 지우라는 말에 답한다.
func (e *Explorer) Delete(ids []string) []error {
	out := make([]error, len(ids))
	for k, id := range ids {
		p, ok := e.parts[id]
		if !ok {
			out[k] = wpd.NotFound
			continue
		}
		if e.Refuse {
			out[k] = wpd.AccessDenied
			continue
		}
		s := e.Shots[p.shot]
		if e.Stubborn != "" && strings.Contains(s.Name, e.Stubborn) {
			continue
		}
		e.gone[p.shot] |= p.bit
		delete(e.parts, id)
		have, _ := e.have(p.shot)
		all := true
		for _, x := range have {
			all = all && (e.gone[p.shot]|s.Tried)&x.bit != 0
		}
		if !all {
			continue
		}
		dir := s.Where
		if dir == "" {
			dir = "DCIM/" + s.Dir
		}
		base := strings.TrimSuffix(s.Name, path.Ext(s.Name))
		for _, f := range []string{dir + "/" + s.Name, dir + "/" + base + ".AAE", "PhotoData/Mutations/" + dir + "/" + base} {
			os.RemoveAll(filepath.Join(e.Root, filepath.FromSlash(f)))
		}
		if s.Live > 0 {
			os.Remove(filepath.Join(e.Root, filepath.FromSlash(dir+"/"+base+".MOV")))
		}
		e.Deleted = append(e.Deleted, s.Name)
	}
	return out
}
