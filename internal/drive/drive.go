// Package drive 는 사진을 넣을 드라이브를 찾고, 디스크에 정말 적혔는지 확인하는 데 필요한 Windows 기능을 모은다.
package drive

import (
	"path/filepath"
	"strings"
)

// Drive 는 사진을 넣을 수 있는 드라이브 하나다. 외장하드, USB 메모리, 메모리 카드, PC 안의 디스크, 네트워크 드라이브 모두 된다.
type Drive struct {
	Root     string `json:"root"`  // E:\, \\서버\공유\
	Label    string `json:"label"` // 붙여 둔 이름
	FS       string `json:"fs"`    // NTFS, exFAT, FAT32
	Total    int64  `json:"total"`
	Free     int64  `json:"free"`
	External bool   `json:"external"` // USB 로 연결된 드라이브
	Stick    bool   `json:"stick"`    // 그 가운데 USB 메모리나 메모리 카드
	Network  bool   `json:"network"`  // 네트워크 드라이브
	Camera   bool   `json:"camera"`   // 카메라 메모리 카드로 보인다
	System   bool   `json:"system"`   // Windows 가 깔린 드라이브
	Serial   string `json:"serial"`   // 드라이브 문자가 바뀌어도 알아보기 위한 번호
}

// TooBigForFAT 는 FAT32 드라이브에 넣을 수 없는 크기인지 본다.
func (d Drive) TooBigForFAT(size int64) bool {
	return strings.HasPrefix(strings.ToUpper(d.FS), "FAT") && size >= 4<<30-1
}

// Same 은 다시 꽂은 것이 같은 드라이브인지 본다.
func (d Drive) Same(o Drive) bool { return d.Serial == o.Serial && d.Network == o.Network }

const enough = 1 << 30 // 이만큼도 남지 않은 드라이브는 저절로 고르지 않는다

// Best 는 골라 둘 드라이브를 정한다. 지금 쓰는 것 → 지난번에 쓴 것 → 가장 큰 외장하드. PC 안의 디스크와 네트워크 드라이브는 사용자가 고를 때만 쓴다.
func Best(all []Drive, now *Drive, lastSerial string) *Drive {
	var best *Drive
	if now != nil {
		for i := range all { // 번호가 같은 드라이브가 둘이면(통째로 복제한 디스크) 문자까지 같은 것을 고른다
			if all[i].Same(*now) && (best == nil || all[i].Root == now.Root) {
				best = &all[i]
			}
		}
	}
	for i := range all {
		if best == nil && lastSerial != "" && all[i].Serial == lastSerial {
			best = &all[i]
		}
	}
	if best != nil {
		return best
	}
	for i := range all {
		if d := &all[i]; d.External && !d.Camera && d.Free >= enough && (best == nil || d.Total > best.Total) {
			best = d
		}
	}
	return best
}

// Share 는 \\서버\공유\폴더 에서 \\서버\공유\ 만 떼어 낸다. 네트워크 자리가 아니면 빈 글이다.
func Share(path string) string {
	if !strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) {
		return ""
	}
	parts := strings.Split(strings.Trim(path, `\`), `\`)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	return `\\` + parts[0] + `\` + parts[1] + `\`
}

// Under 는 path 가 root 안에 있으면 그 아래의 자리를 돌려준다.
func Under(root, path string) (string, bool) {
	sep := string(filepath.Separator)
	if !strings.HasPrefix(strings.ToLower(strings.TrimSuffix(path, sep)+sep), strings.ToLower(strings.TrimSuffix(root, sep)+sep)) {
		return "", false
	}
	rel, err := filepath.Rel(root, path)
	return rel, err == nil
}
