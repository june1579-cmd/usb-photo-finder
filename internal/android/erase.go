package android

import (
	"context"
	"errors"
	"slices"
	"strings"

	"movebox/internal/erase"
	"movebox/internal/library"
	"movebox/internal/phone"
	"movebox/internal/wpd"
)

// Erase 는 옮긴 사진을 휴대폰에서 지운다. 지우기 바로 전에 복사본(safe)과, 그 번호가 아직 같은 파일인지를 다시 확인한다.
func (p *Phone) Erase(ctx context.Context, items []*library.Item, safe func(*library.Item) bool, progress erase.Progress, log func(string, ...any)) (erase.Result, error) {
	var result erase.Result
	var asked []*library.Item
	denied := 0
	for i, it := range items {
		if ctx.Err() != nil {
			break
		}
		progress(len(items), i, len(items))
		var ids []string
		ok := true
		err := p.line.call("지울 것 확인", 0, func(s *wpd.Session) error {
			for _, f := range it.Files {
				e, have := p.find(f.Path)
				if !have {
					ok = false
					return nil
				}
				o, err := s.Look(e.id)
				if err != nil {
					ok = false
					return err
				}
				if o.Size != f.Size || !strings.EqualFold(o.Name, f.Path[strings.LastIndex(f.Path, "/")+1:]) || o.Dir {
					ok = false
					return nil
				}
				ids = append(ids, e.id)
			}
			return nil
		})
		if phone.CodeOf(err) != "" {
			return p.confirm(asked, result, log), &erase.Error{Reason: erase.NoDevice, Err: err}
		}
		if !ok || !safe(it) {
			result.Keep(it, erase.NoCopy)
			if len(result.Kept) <= 20 {
				log("휴대폰의 파일이나 복사본을 확인하지 못해 남겨 둠: %s (%v)", it.Key, err)
			}
			continue
		}
		var each []error
		err = p.line.call("지우기", 0, func(s *wpd.Session) (err error) { each, err = s.Delete(ids); return })
		if phone.CodeOf(err) != "" {
			return p.confirm(append(asked, it), result, log), &erase.Error{Reason: erase.NoDevice, Err: err}
		}
		if len(each) > 0 && each[0] != nil {
			log("지우기 결과: %s %v", it.Key, each)
			if errors.Is(each[0], wpd.AccessDenied) || errors.Is(each[0], wpd.MTPDenied) {
				if denied++; denied >= 5 && len(asked) == 0 { // 첫 다섯 장이 모두 거절되면 그만둔다
					return result, &erase.Error{Reason: erase.NotAllowed, Err: each[0]}
				}
				result.Keep(it, erase.Refused)
				continue
			}
		} else if err != nil {
			log("지우기 실패: %s %v", it.Key, err)
		}
		asked = append(asked, it)
	}
	progress(len(items), len(items), len(items))
	return p.confirm(asked, result, log), nil
}

// confirm 은 폴더를 다시 읽어 정말 사라졌는지 본다.
func (p *Phone) confirm(asked []*library.Item, result erase.Result, log func(string, ...any)) erase.Result {
	here := map[string]map[string]bool{} // 폴더 번호 → 지금 있는 파일 이름(소문자)
	for _, it := range asked {
		e, ok := p.find(it.Files[0].Path)
		if !ok {
			continue
		}
		names, seen := here[e.folder]
		if !seen {
			err := p.line.call("지운 뒤 확인", 0, func(s *wpd.Session) error {
				list, err := s.List(e.folder)
				names = map[string]bool{}
				for _, o := range list {
					names[strings.ToLower(o.Name)] = true
				}
				return err
			})
			if err != nil {
				log("지운 뒤 확인하지 못함: %v", err)
				names = nil
			}
			here[e.folder] = names
		}
		name := it.Files[0].Path[strings.LastIndex(it.Files[0].Path, "/")+1:]
		if names == nil || names[strings.ToLower(name)] {
			result.Keep(it, erase.Refused)
			continue
		}
		result.Gone = append(result.Gone, it)
	}
	p.mu.Lock()
	for _, it := range result.Gone {
		for _, f := range it.Files {
			delete(p.files, f.Path)
		}
	}
	p.mu.Unlock()
	slices.SortStableFunc(result.Gone, func(a, b *library.Item) int { return a.Wall.Compare(b.Wall) })
	return result
}
