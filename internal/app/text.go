package app

import "movebox/internal/phone"

// 화면 밖에서 쓰는 말. 화면 안의 말은 frontend/text.js 에 있다.
var said = map[string][2]string{ // 한국어, 영어
	"title":    {"무브박스", "MoveBox"},
	"moving":   {" 옮기는 중", " moved"},
	"folder":   {"사진을 넣을 폴더", "Folder for your photos"},
	"send":     {"아이폰으로 보낼 파일", "Files to send to your iPhone"},
	"window":   {"창을 열지 못했습니다. Microsoft Edge WebView2 가 있는지 확인해 주세요.", "The window could not open. Please check that Microsoft Edge WebView2 is installed."},
	"trayTip":  {"무브박스 - 아이폰 앱이 연결할 수 있습니다", "MoveBox - your iPhone app can connect"},
	"trayOpen": {"무브박스 열기", "Open MoveBox"},
	"trayQuit": {"끝내기 (아이폰 앱에서 열 수 없게 됩니다)", "Quit (your iPhone app will not be able to connect)"},
	"trayHead": {"무브박스는 계속 켜져 있습니다", "MoveBox is still running"},
	"trayText": {"아이폰 앱이 언제든 연결할 수 있게 시계 옆에 남아 있습니다. 끝내려면 이 그림을 오른쪽 단추로 누르세요.", "It stays next to the clock so your iPhone app can connect at any time. Right-click this icon to quit."},
	"closing":  {"아직 일하는 중입니다. 지금 닫으면 여기서 멈춥니다.\n지금까지 옮긴 것은 그대로 남고, 다음에 이어서 할 수 있습니다.\n\n닫을까요?", "MoveBox is still working. Closing it now stops here.\nEverything moved so far stays on the drive, and you can continue next time.\n\nClose MoveBox?"},
}

// 휴대폰 종류마다 만드는 폴더의 이름
var folders = map[phone.Kind][2]string{
	phone.IPhone:  {"아이폰 사진", "iPhone Photos"},
	phone.Galaxy:  {"갤럭시 사진", "Galaxy Photos"},
	phone.Android: {"휴대폰 사진", "Phone Photos"},
}

func (s Settings) index() int {
	if s.Lang == "en" {
		return 1
	}
	return 0
}

// Say 는 고른 언어의 말이다.
func (a *App) Say(what string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return said[what][a.st.Settings.index()]
}
