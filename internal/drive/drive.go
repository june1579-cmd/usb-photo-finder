// Package drive 는 외장하드를 찾고, 디스크에 정말 적혔는지 확인하는 데 필요한 Windows 기능을 모은다.
package drive

import "strings"

// Drive 는 사진을 넣을 수 있는 드라이브 하나다.
type Drive struct {
	Root     string `json:"root"`  // E:\
	Label    string `json:"label"` // 붙여 둔 이름
	FS       string `json:"fs"`    // NTFS, exFAT, FAT32
	Total    int64  `json:"total"`
	Free     int64  `json:"free"`
	External bool   `json:"external"` // USB 로 연결된 드라이브
	Camera   bool   `json:"camera"`   // 카메라 메모리 카드로 보인다
	System   bool   `json:"system"`   // Windows 가 깔린 드라이브
	Serial   string `json:"serial"`   // 드라이브 문자가 바뀌어도 알아보기 위한 번호
}

// TooBigForFAT 는 FAT32 드라이브에 넣을 수 없는 크기인지 본다.
func (d Drive) TooBigForFAT(size int64) bool {
	return strings.HasPrefix(strings.ToUpper(d.FS), "FAT") && size >= 4<<30-1
}

// Best 는 처음에 골라 둘 드라이브를 정한다. 지난번에 쓴 것 → 하나뿐인 외장하드 → 가장 큰 외장하드.
func Best(all []Drive, lastSerial string) *Drive {
	var best *Drive
	for i := range all {
		d := &all[i]
		if lastSerial != "" && d.Serial == lastSerial {
			return d
		}
		if d.External && !d.Camera && (best == nil || d.Total > best.Total) {
			best = d
		}
	}
	return best
}
