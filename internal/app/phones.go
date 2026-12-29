package app

import (
	"context"
	"slices"
	"time"

	"movebox/internal/android"
	"movebox/internal/apple"
	"movebox/internal/phone"
	"movebox/internal/wpd"
)

// 꽂혀 있는 휴대폰을 살피고, 고른 것의 사진 목록을 읽는다.

// usbView 는 Windows 에 보이는 휴대폰들이다. 꽂거나 뺄 때만 새로 묻는다.
type usbView struct {
	ids  []string
	list []wpd.Device
	at   time.Time
}

// look 은 지금 꽂혀 있는 휴대폰들을 찾는다. service 는 이 PC 에 Apple 창구가 있는지, shut 은 창구가 없어 읽을 수 없는 아이폰이 꽂혀 있는지다.
func (a *App) look() (list []plugged, service, shut bool) {
	found, err := apple.Devices()
	service = apple.CodeOf(err) != apple.NoService
	for _, d := range found {
		list = append(list, plugged{ID: d.UDID, Kind: phone.IPhone, open: func() (handset, error) { return openIPhone(d, &a.pics, a.log.Printf) }})
	}
	ids := wpd.Present()
	if !slices.Equal(ids, a.seen.ids) || len(a.seen.list) < len(ids) && time.Since(a.seen.at) > 3*time.Second {
		a.seen.at = time.Now()
		var now []wpd.Device
		if err := wpd.Do(func() (err error) { now, err = wpd.Devices(); return }); err != nil {
			a.log.Printf("휴대폰 찾기: %v", err)
		}
		if !slices.Equal(now, a.seen.list) {
			for _, d := range now {
				a.log.Printf("Windows 에 보이는 장치: %q %q", d.Name, d.Maker)
			}
		}
		a.seen.ids, a.seen.list = ids, now
	}
	for _, d := range a.seen.list {
		if d.Apple {
			shut = shut || !service
			continue
		}
		list = append(list, plugged{ID: d.ID, Kind: android.KindOf(d), Name: d.Name, open: func() (handset, error) {
			p, err := android.Open(d)
			if err != nil {
				return nil, err
			}
			return &galaxy{Phone: p, count: &a.pics, log: a.log.Printf}, nil
		}})
	}
	return list, service, shut
}

func (a *App) watchPhone() {
	started := false // Apple 기기 앱을 한 번 열어 보았는지
	trouble := map[string]string{}
	for ; ; a.sleep(1000 * time.Millisecond) {
		select {
		case <-a.quit:
			return
		default:
		}
		if a.Busy() {
			continue
		}
		list, service, shut := a.look()
		a.mu.Lock()
		h, want := a.phone, a.want
		if want != "" && !slices.ContainsFunc(list, func(p plugged) bool { return p.ID == want }) {
			a.want, want = "", ""
		}
		same := h != nil && a.lib != nil && !a.reread && h.Alive() && (want == "" || want == h.ID()) && slices.ContainsFunc(list, func(p plugged) bool { return p.ID == h.ID() })
		a.st.NoApple = !service
		if same {
			for i := range list {
				if list[i].On = list[i].ID == h.ID(); list[i].On {
					list[i].Name = a.st.Phone.Name
				} else if old := slices.IndexFunc(a.st.Phones, func(p plugged) bool { return p.ID == list[i].ID }); old >= 0 && list[i].Name == "" {
					list[i].Name = a.st.Phones[old].Name
				}
			}
		}
		a.st.Phones = list
		a.mu.Unlock()
		if same {
			if time.Since(a.spaceAt) > 20*time.Second { // iOS 는 지운 자리를 조금 뒤에 비우기도 한다
				a.lookSpace(false)
			}
			continue
		}
		last := ""
		if h != nil {
			last = h.ID()
		}
		a.forget()
		if len(list) == 0 {
			if !shut {
				a.set(func(s *state) { s.Phase = PhasePhone })
				continue
			}
			if !started {
				started = true
				a.openApple()
				continue
			}
			a.set(func(s *state) { s.Phase = PhaseApple })
			continue
		}
		slices.SortStableFunc(list, func(x, y plugged) int { return order(x, want, last) - order(y, want, last) })
		phase := Phase("")
		for _, p := range list {
			h, err := p.open()
			if err == nil {
				if err = a.read(h); err == nil {
					a.met(h)
					delete(trouble, p.ID)
					phase = ""
					break
				}
				a.log.Printf("목록 읽기 실패: %v", err)
				h.Close()
				a.forget()
			}
			if t := err.Error(); t != trouble[p.ID] {
				trouble[p.ID] = t
				a.log.Printf("휴대폰 열기(%s): %v", p.Kind, err)
			}
			if phase == "" {
				phase = waitingFor(err, p.Kind)
			}
		}
		if phase != "" {
			a.set(func(s *state) { s.Phase = phase })
		}
	}
}

// order 는 여러 휴대폰 가운데 먼저 열어 볼 순서다: 고른 것, 보던 것, 나머지.
func order(p plugged, want, last string) int {
	switch p.ID {
	case want:
		return 0
	case last:
		return 1
	}
	return 2
}

// waitingFor 는 열지 못한 까닭에 맞는 안내 화면이다.
func waitingFor(err error, kind phone.Kind) Phase {
	switch code := phone.CodeOf(err); {
	case code == phone.NotPaired && kind == phone.IPhone:
		return PhaseTrust
	case code == phone.NotPaired, code == phone.Refused && kind != phone.IPhone:
		return PhaseAllow
	case code == phone.Locked:
		return PhaseLocked
	}
	return PhasePhone
}

// openApple 은 설치되어 있는 'Apple 기기'를 연다. 이 앱이 떠 있어야 아이폰과 통하는 창구가 생긴다.
func (a *App) openApple() bool {
	a.set(func(s *state) { s.Phase, s.Starting = PhaseApple, true })
	ok := startApple(a.log)
	if ok {
		for i := 0; i < 24 && !apple.ServiceRunning(); i++ {
			a.sleep(500 * time.Millisecond)
		}
	}
	a.set(func(s *state) { s.Starting = false })
	return ok
}

// usePhone 은 여러 휴대폰 가운데 하나를 고른다.
func (a *App) usePhone(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy {
		return errBusy
	}
	a.want = id
	return nil
}

func (a *App) forget() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.phone != nil {
		a.phone.Close()
	}
	a.phone, a.lib, a.moved, a.ledger, a.reread = nil, nil, nil, nil, false
	a.st.Phone, a.st.Library, a.st.Reading, a.st.Counted = nil, nil, nil, false
}

// lookSpace 는 휴대폰의 남은 자리를 다시 물어 화면에 고쳐 적는다.
func (a *App) lookSpace(tell bool) {
	a.spaceAt = time.Now()
	a.mu.Lock()
	h := a.phone
	a.mu.Unlock()
	if h == nil {
		return
	}
	total, free, how := h.Space()
	if total == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.phone != h || a.st.Phone == nil {
		return
	}
	if tell || a.st.Phone.Free-free > 1e9 || free-a.st.Phone.Free > 1e9 {
		a.log.Printf("휴대폰의 남은 자리: %s 중 %s (%s)", size(total), size(free), how)
	}
	info := *a.st.Phone
	info.Total, info.Free = total, free
	a.st.Phone = &info
}

func (a *App) read(h handset) error {
	began := time.Now()
	info := h.About()
	total, free, how := h.Space()
	if total == 0 && how != "" {
		a.log.Printf("저장 공간을 알 수 없음: %s", how)
	}
	info.Total, info.Free = total, free
	a.spaceAt = time.Now()
	a.log.Printf("휴대폰: %s · %s · %s · %s · %s 중 %s 남음 (%s)", info.Kind, info.Name, info.Model, info.Version, size(total), size(free), how)
	a.set(func(s *state) {
		s.Phase, s.Phone, s.Reading = PhaseReading, &info, &readingInfo{}
		for i := range s.Phones {
			if s.Phones[i].On = s.Phones[i].ID == h.ID(); s.Phones[i].On {
				s.Phones[i].Name = info.Name
			}
		}
	})
	lib, err := h.Read(a.temp, func(stage string, done, total int64) {
		a.set(func(s *state) { s.Reading = &readingInfo{Stage: stage, Done: done, Total: total} })
	}, a.log.Printf)
	if err != nil {
		return err
	}
	photos, videos, edited, live, unseen, own := 0, 0, 0, 0, 0, 0
	sum := libraryInfo{Count: len(lib.Items), Trashed: lib.Trashed, CloudOnly: lib.CloudOnly, ByList: lib.ByList}
	for _, it := range lib.Items {
		sum.Bytes += it.Size
		for _, c := range []struct {
			on bool
			n  *int
		}{{it.Hidden, &sum.Hidden}, {it.Video, &videos}, {!it.Video, &photos}, {it.Edited, &edited}, {it.Live, &live}, {it.Unseen, &unseen}, {it.Cover(), &own}} {
			if c.on {
				*c.n++
			}
		}
	}
	a.log.Printf("목록: 사진 %d · 동영상 %d · %s · 라이브 %d · 편집 %d(볼 수 없는 것 %d, 첫 장면 그림이 딸린 동영상 %d) · 숨김 %d · 지운 항목 %d · iCloud 에만 %d · 사진 앱 목록 %v (%v) · %.1f초",
		photos, videos, size(sum.Bytes), live, edited, unseen, own, sum.Hidden, sum.Trashed, sum.CloudOnly, lib.ByList, lib.ListErr, time.Since(began).Seconds())
	a.mu.Lock()
	a.phone, a.lib, a.moved, a.ledger, a.reread = h, lib, nil, nil, false
	sum.V = int(time.Now().UnixMilli() % 1e9)
	a.st.Library, a.st.Reading, a.st.Phase, a.st.Counted = &sum, nil, PhaseReady, false
	a.mu.Unlock()
	a.settle() // 휴대폰의 종류에 따라 넣을 폴더가 달라진다
	return nil
}

// waitPhone 은 같은 휴대폰이 다시 꽂힐 때까지 기다린다. 사용자가 멈추면 거짓.
func (a *App) waitPhone(ctx context.Context) bool {
	a.log.Printf("휴대폰이 다시 연결되기를 기다림")
	a.mu.Lock()
	old := a.phone
	a.st.Move.Wait, a.st.Move.Speed = "phone", 0
	a.mu.Unlock()
	kind, key := old.About().Kind, old.Key()
	old.Close()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(700 * time.Millisecond):
		}
		list, _, _ := a.look()
		wait := "phone"
		for _, p := range list {
			if p.Kind != kind || kind == phone.IPhone && p.ID != key {
				continue
			}
			h, err := p.open()
			if err == nil && h.Key() != key { // 같은 종류의 다른 휴대폰
				h.Close()
				continue
			}
			if err == nil {
				if err = h.Ready(); err == nil {
					a.mu.Lock()
					a.phone = h
					a.mu.Unlock()
					a.log.Printf("휴대폰이 다시 연결됨")
					return true
				}
				h.Close()
			}
			switch waitingFor(err, kind) {
			case PhaseLocked:
				wait = "locked"
			case PhaseTrust:
				wait = "trust"
			case PhaseAllow:
				wait = "allow"
			}
		}
		a.set(func(s *state) { s.Move.Wait = wait })
	}
}
