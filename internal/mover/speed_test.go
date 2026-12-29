package mover_test

import (
	"context"
	"os"
	"testing"
	"time"

	"movebox/internal/fakephone"
)

// TestSpeed 는 MOVEBOX_SPEED=1 일 때만 돈다. 프로그램 쪽의 최고 속도와, 느린 케이블에서 겹쳐 청하기의 효과를 잰다.
func TestSpeed(t *testing.T) {
	if os.Getenv("MOVEBOX_SPEED") == "" {
		t.Skip()
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	list := []fakephone.Shot{{Dir: "100APPLE", Name: "IMG_0001.MOV", Video: true, Size: 700 << 20, Taken: at}}
	for i := 0; i < 200; i++ {
		list = append(list, fakephone.Shot{Dir: "100APPLE", Name: "IMG_1" + string(rune('A'+i%26)) + string(rune('A'+i/26)) + ".HEIC", Size: 1800000 + i*777, Taken: at.Add(time.Duration(i) * time.Minute)})
	}
	b := setup(t, list)
	r, err := b.run(context.Background(), nil)
	t.Logf("최고 속도: %.0f MB/s %v %d개", float64(r.Bytes)/1e6/r.Seconds, err, r.Items)
	b.check()
}
