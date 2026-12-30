package outside

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// 밖에서 여는 주소에는 무슨 프로그램인지 드러나지 않는 이름이 들어가고, 한 번 지은 이름은 바뀌지 않는다.
func TestCalled(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	one, err := called(a)
	if err != nil || !regexp.MustCompile(`^pc-[0-9a-f]{8}$`).MatchString(one) {
		t.Fatal(one, err)
	}
	os.WriteFile(filepath.Join(a, "tailscaled.state"), []byte("{}"), 0o600)
	if again, _ := called(a); again != one {
		t.Error("이름이 바뀜", one, again)
	}
	if two, _ := called(b); two == one {
		t.Error("PC 마다 달라야 함", two)
	}
	old := t.TempDir() // 이름을 짓지 않던 판에서 이미 로그인한 PC
	os.WriteFile(filepath.Join(old, "tailscaled.state"), []byte("{}"), 0o600)
	for range 2 {
		if n, err := called(old); n != "movebox" || err != nil {
			t.Error("쓰던 주소가 바뀜", n, err)
		}
	}
}
