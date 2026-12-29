package app

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"movebox/internal/drive"
	"movebox/internal/phone"
)

// 사진을 넣을 드라이브와 폴더를 정한다.

func (a *App) watchDrives() {
	last := drive.Letters()
	a.lookDrives()
	a.mu.Lock()
	on := a.st.Settings.Cloud.On
	a.mu.Unlock()
	if on {
		if err := a.cloudOn(); err != nil {
			a.log.Printf("앱 서버를 열지 못함: %v", err)
			a.set(func(s *state) { s.Cloud.Problem = "open" })
		}
	}
	for a.sleep(1200 * time.Millisecond) {
		if now := drive.Letters(); now != last {
			last = now
			a.lookDrives()
		}
	}
}

func (a *App) lookDrives() {
	a.mu.Lock()
	places := slices.Clone(a.st.Settings.Places)
	a.mu.Unlock()
	all := drive.List(places)
	a.mu.Lock()
	a.st.Drives = all
	before := a.st.Drive
	a.st.Drive = drive.Best(all, before, a.st.Settings.Serial)
	if now := a.st.Drive; (before == nil) != (now == nil) || before != nil && !before.Same(*now) {
		a.log.Printf("저장할 곳: %s", describe(now))
	}
	busy := a.busy
	a.mu.Unlock()
	if !busy {
		go a.settle()
	}
	a.cloudDrive()
}

func describe(d *drive.Drive) string {
	if d == nil {
		return "없음"
	}
	kind := "PC 안의 디스크"
	switch {
	case d.Network:
		kind = "네트워크"
	case d.Stick:
		kind = "USB 메모리"
	case d.External:
		kind = "외장하드"
	case d.System:
		kind = "Windows 드라이브"
	}
	return d.Root + " " + d.Label + " " + kind + " " + d.FS + " " + size(d.Total) + " 중 " + size(d.Free) + " 남음"
}

// kind 는 폴더 이름을 정할 휴대폰의 종류다. a.mu 를 쥔 채 부른다.
func (a *App) kind() phone.Kind {
	if a.st.Phone != nil {
		return a.st.Phone.Kind
	}
	return phone.IPhone
}

// folderOf 는 이 드라이브에서 이 휴대폰의 사진을 넣을 폴더다. 직접 고른 폴더 → 앞서 쓰던 폴더 → 새 폴더 순서로 정한다.
// 언어를 바꿔도 앞서 옮긴 폴더를 계속 쓴다.
func folderOf(d drive.Drive, kind phone.Kind, s Settings) string {
	if f := s.Folders[d.Serial+"|"+string(kind)]; f != "" {
		return f
	}
	bases := []string{""}
	if d.System {
		bases = []string{drive.Own(d.Root), ""}
	}
	for _, b := range bases {
		for _, name := range folders[kind] {
			if _, err := os.Stat(filepath.Join(d.Root, b, name, ".movebox", "moved.jsonl")); err == nil {
				return filepath.Join(b, name)
			}
		}
	}
	return filepath.Join(bases[0], folders[kind][s.index()])
}

// settle 은 넣을 폴더를 정하고, 어떤 사진이 이미 거기 있는지 다시 센다. 디스크를 깨우느라 느릴 수 있어 자물쇠 밖에서 한다.
func (a *App) settle() {
	a.mu.Lock()
	d, kind, s := a.st.Drive, a.kind(), a.st.Settings
	s.Folders = maps.Clone(s.Folders)
	a.mu.Unlock()
	folder := ""
	if d != nil {
		folder = folderOf(*d, kind, s)
	}
	a.mu.Lock()
	if a.busy || a.st.Drive == nil != (d == nil) || d != nil && a.st.Drive.Root != d.Root || a.kind() != kind {
		a.mu.Unlock()
		return // 그사이 바뀌었으면 바꾼 쪽이 다시 한다
	}
	a.st.Folder = folder
	a.mu.Unlock()
	a.recount()
}

// root 는 사진을 넣을 폴더다. a.mu 를 쥔 채 부른다.
func (a *App) root() string {
	if a.st.Drive == nil || a.st.Folder == "" {
		return ""
	}
	return filepath.Join(a.st.Drive.Root, a.st.Folder)
}

func (a *App) useDrive(root string) error {
	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		return errBusy
	}
	i := slices.IndexFunc(a.st.Drives, func(d drive.Drive) bool { return d.Root == root })
	if i < 0 {
		a.mu.Unlock()
		return errors.New("그 드라이브가 없음")
	}
	d := a.st.Drives[i]
	err := a.take(&d, "")
	a.mu.Unlock()
	go a.settle()
	return err
}

// take 는 드라이브를 고른 것으로 하고 기억한다. a.mu 를 쥔 채 부른다.
func (a *App) take(d *drive.Drive, folder string) error {
	a.st.Drive, a.st.Folder = d, folder
	a.st.Settings.Serial = d.Serial
	if folder != "" {
		a.st.Settings.Folders[d.Serial+"|"+string(a.kind())] = folder
	}
	a.moved, a.st.Counted = nil, false
	a.log.Printf("고름: %s %s", describe(d), folder)
	return a.st.Settings.save(a.home)
}

// chooseFolder 는 폴더 고르기 창을 띄운다. 네트워크 폴더도 고를 수 있다.
func (a *App) chooseFolder() error {
	a.mu.Lock()
	start, busy := "", a.busy
	if a.st.Drive != nil {
		start = a.st.Drive.Root
	}
	places := slices.Clone(a.st.Settings.Places)
	a.mu.Unlock()
	if busy || a.desk == nil {
		return errBusy
	}
	picked := a.desk.PickFolder(a.Say("folder"), start)
	if picked == "" {
		return nil
	}
	picked = filepath.Clean(picked)
	if share := drive.Share(picked + `\`); share != "" && !slices.Contains(places, share) {
		places = append(places, share)
	}
	all := drive.List(places)
	list := slices.Clone(all)
	slices.SortStableFunc(list, func(a, b drive.Drive) int { return len(b.Root) - len(a.Root) })
	for _, d := range list {
		rel, ok := drive.Under(d.Root, picked)
		if !ok {
			continue
		}
		a.mu.Lock()
		if a.busy {
			a.mu.Unlock()
			return errBusy
		}
		if d.Network && drive.Share(d.Root) == d.Root {
			a.st.Settings.Places = places
		}
		if rel == "." { // 드라이브 맨 위를 고르면 그 안에 사진 폴더를 만든다
			rel = ""
			delete(a.st.Settings.Folders, d.Serial+"|"+string(a.kind()))
		}
		a.st.Drives = all
		err := a.take(&d, rel)
		a.mu.Unlock()
		go a.settle()
		return err
	}
	return errors.New("그 폴더에는 넣을 수 없음: " + picked)
}
