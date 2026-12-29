package android

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	fullStamp = regexp.MustCompile(`(?:^|\D)((?:19|20)\d{2})[-_.]?(0[1-9]|1[0-2])[-_.]?(0[1-9]|[12]\d|3[01])[-_ .T]*([01]\d|2[0-3])[-_.:]?([0-5]\d)[-_.:]?([0-5]\d)`)
	dayStamp  = regexp.MustCompile(`(?:^|\D)(20\d{2})[-_.]?(0[1-9]|1[0-2])[-_.]?(0[1-9]|[12]\d|3[01])(?:\D|$)`)
	msStamp   = regexp.MustCompile(`(?:^|\D)(1[2-9]\d{11})(?:\D|$)`)
)

// when 은 찍은 곳의 시계로 본 시각이다(UTC 로 적어 둔다). 안드로이드는 찍은 시각을 따로 알려 주지 않는다.
// 휴대폰 카메라는 파일 이름에 찍은 시각을 적으므로 그것을 먼저 믿고, 없으면 파일을 마지막으로 고친 시각을 쓴다.
func when(name string, modified, now time.Time) time.Time {
	stem := strings.TrimSuffix(name, path.Ext(name))
	good := func(t time.Time) bool { return t.Year() >= 1990 && t.Before(now.Add(48*time.Hour)) }
	if m := fullStamp.FindStringSubmatch(stem); m != nil {
		if t, ok := date(m[1:]); ok && good(t) {
			if strings.HasPrefix(strings.ToUpper(stem), "PXL_") { // 픽셀은 세계 표준시로 적는다
				t = wall(t.In(time.Local))
			}
			return t
		}
	}
	if m := msStamp.FindStringSubmatch(stem); m != nil { // 1733450000000: 카카오톡 같은 앱이 저장한 때
		ms, _ := strconv.ParseInt(m[1], 10, 64)
		if t := wall(time.UnixMilli(ms)); good(t) {
			return t
		}
	}
	if m := dayStamp.FindStringSubmatch(stem); m != nil { // IMG-20261229-WA0001: 날짜만 안다
		if t, ok := date(append(m[1:4:4], "12", "00", "00")); ok && good(t) {
			if d := modified.Sub(t); d > -12*time.Hour && d < 12*time.Hour {
				return modified
			}
			return t
		}
	}
	if good(modified) {
		return modified
	}
	return now
}

func date(m []string) (time.Time, bool) {
	var n [6]int
	for i := range n {
		n[i], _ = strconv.Atoi(m[i])
	}
	t := time.Date(n[0], time.Month(n[1]), n[2], n[3], n[4], n[5], 0, time.UTC)
	return t, t.Day() == n[2] // 2월 30일 같은 것은 날짜가 아니다
}

// wall 은 그 시간대의 시계에 보이는 숫자를 UTC 로 옮겨 적는다.
func wall(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

// instant 는 시계에 보이는 숫자가 이 PC 의 시간대에서 어느 순간인지다.
func instant(w time.Time) time.Time {
	return time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, time.Local)
}
