// Package wpd 는 Windows 의 '휴대용 장치' 기능으로 아이폰의 사진을 지운다.
//
// 파일 창구(AFC)로 사진 파일을 직접 지우면 사진 앱에 빈 칸이 남는다. 탐색기가 쓰는 이 길로 지우면 아이폰이 스스로
// 사진 앱에서 함께 지운다. iCloud 사진이 켜져 있으면 아이폰이 허락하지 않는다. 지운 것은 '최근 삭제된 항목'에 남지 않는다.
package wpd

import (
	"fmt"
	"time"
)

// Object 는 아이폰이 Windows 에 보여 주는 파일 하나다.
type Object struct {
	ID        string
	Folder    string
	Name      string
	Size      int64
	Created   time.Time // 찍은 곳의 시계로 본 시각(UTC 로 적어 둔다)
	CanDelete bool
}

// HRESULT 는 Windows 가 돌려준 오류 번호다.
type HRESULT uint32

func (h HRESULT) Error() string { return fmt.Sprintf("0x%08X", uint32(h)) }

const (
	AccessDenied HRESULT = 0x80070005
	NotFound     HRESULT = 0x80070490
	FileNotFound HRESULT = 0x80070002
	Busy         HRESULT = 0x800700AA
	DeviceGone   HRESULT = 0x8007001F
)
