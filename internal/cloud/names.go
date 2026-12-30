package cloud

import (
	"path/filepath"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// 앱이 쓰는 이름(key)과 드라이브 안의 자리를 잇는다.
//
//	photos/2026-12/20261229_113000_IMG_0001.HEIC → D:\아이폰 사진\2026-12\20261229_113000_IMG_0001.HEIC
//	files/계약서.pdf                             → D:\무브박스\파일\계약서.pdf

const (
	Photos = "photos/"
	Files  = "files/"
	People = "people/"
	Inner  = ".movebox/" // 기록장, 작은 사진, 휴지통. 드라이브에서는 숨은 폴더다
)

// Places 는 앱이 보는 네 자리가 드라이브의 어느 폴더인지다.
type Places struct {
	Photos string `json:"photos"`
	Files  string `json:"files"`
	People string `json:"people"`
	Inner  string `json:"inner"`
}

func (p Places) all() [4]struct{ prefix, dir string } {
	return [4]struct{ prefix, dir string }{{Inner, p.Inner}, {Files, p.Files}, {People, p.People}, {Photos, p.Photos}} // 이름 순서
}

// Windows 에서 쓸 수 없는 글자는 모양이 같은 큰 글자로 적어 둔다.
const (
	barred = `<>:"\|?*`
	stands = "＜＞：＂＼｜？＊"
)

var (
	toDisk, fromDisk = func() (a, b *strings.Replacer) {
		var x, y []string
		wide := []rune(stands)
		for i, c := range barred {
			x, y = append(x, string(c), string(wide[i])), append(y, string(wide[i]), string(c))
		}
		return strings.NewReplacer(x...), strings.NewReplacer(y...)
	}()
	devices = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
		"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}
)

// diskName 은 이름 한 마디를 드라이브에 적을 수 있는 이름으로 바꾼다.
func diskName(s string) (string, bool) {
	if s == "" || s == "." || s == ".." || len(s) > 240 || strings.ContainsFunc(s, func(r rune) bool { return r < 32 || r == 127 || r == '/' }) {
		return "", false
	}
	s = toDisk.Replace(s)
	switch end := s[len(s)-1]; end { // 끝의 점과 빈칸은 Windows 가 몰래 뺀다
	case '.':
		s = s[:len(s)-1] + "．"
	case ' ':
		s = s[:len(s)-1] + "␠"
	}
	if stem, _, _ := strings.Cut(s, "."); devices[strings.ToUpper(strings.TrimSpace(stem))] {
		s = "＿" + s
	}
	return s, true
}

// keyName 은 드라이브의 이름을 앱이 보는 이름으로 되돌린다.
func keyName(s string) string {
	if rest, ok := strings.CutPrefix(s, "＿"); ok {
		if stem, _, _ := strings.Cut(rest, "."); devices[strings.ToUpper(strings.TrimSpace(stem))] {
			s = rest
		}
	}
	if head, ok := strings.CutSuffix(s, "．"); ok {
		s = head + "."
	} else if head, ok := strings.CutSuffix(s, "␠"); ok {
		s = head + " "
	}
	return norm.NFC.String(fromDisk.Replace(s))
}

// clean 은 이름을 한 가지 모양으로 맞춘다. 맥과 아이폰은 한글을 자모로 풀어 보내기도 한다.
func clean(key string) string { return norm.NFC.String(key) }

// path 는 이름이 가리키는 드라이브의 자리다.
func (p Places) path(key string) (string, error) {
	key = clean(key)
	for _, area := range p.all() {
		rest, ok := strings.CutPrefix(key, area.prefix)
		if !ok {
			continue
		}
		if area.dir == "" {
			return "", errAway
		}
		out := area.dir
		if rest == "" {
			return out, nil
		}
		rest = strings.TrimSuffix(rest, "/") // 빗금만 남은 이름(files//)은 아래에서 걸린다. 큰 폴더를 통째로 가리키게 두지 않는다
		for i, part := range strings.Split(rest, "/") {
			name, ok := diskName(part)
			if !ok || i == 0 && hiddenIn(area.prefix, name) {
				return "", errName
			}
			out = filepath.Join(out, name)
		}
		return out, nil
	}
	return "", errMissing
}

// hiddenIn 은 앱에 보이지 않는 이름인지 본다. 옮긴 기록(.movebox)이 사진 폴더 안에 있다.
func hiddenIn(prefix, name string) bool {
	return prefix != Inner && strings.EqualFold(name, ".movebox")
}
