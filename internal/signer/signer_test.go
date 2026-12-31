package signer

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// 시험 프로그램을 MOVEBOX_AS_SIGNER 를 넣어 다시 부르면 가짜 도우미가 된다. 무엇을 할지는 그 값에 적는다.
func TestMain(m *testing.M) {
	how := os.Getenv("MOVEBOX_AS_SIGNER")
	if how == "" {
		os.Exit(m.Run())
	}
	in := bufio.NewScanner(os.Stdin)
	in.Scan()
	switch how {
	case "echo": // 받은 말을 그대로 돌려준다
		fmt.Fprintln(os.Stderr, "INFO 이 줄은 기록에 남는다")
		fmt.Fprintln(os.Stderr, "INFO Logging in to Apple ID: n***y@movebox.invalid")
		fmt.Println("JSON 이 아닌 줄")
		fmt.Printf("{\"progress\":0.5}\n{\"done\":{\"email\":%q,\"team\":\"T\",\"until\":7}}\n", in.Text())
	case "ask":
		for n := 1; ; n++ {
			fmt.Printf("{\"ask\":\"code\",\"sms\":%v,\"choose\":false,\"numbers\":[{\"id\":3,\"text\":\"••12\"}],\"wrong\":null}\n", n > 1)
			in.Scan()
			if strings.Contains(in.Text(), "123456") {
				fmt.Println(`{"done":{"email":"m***","team":"T","until":7}}`)
				return
			}
			if in.Text() == "" || in.Text() == "{}" {
				fmt.Println(`{"error":{"kind":"stop","code":0,"text":"그만둠"}}`)
				os.Exit(1)
			}
		}
	case "fail":
		fmt.Println(`{"error":{"kind":"certs","code":7460,"text":"자리 없음 <me@movebox.invalid>"}}`)
		os.Exit(1)
	case "mute":
		os.Exit(101)
	case "hang":
		time.Sleep(time.Minute)
	}
}

type notes struct {
	mu   sync.Mutex
	said []string
}

func (n *notes) log(f string, a ...any) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.said = append(n.said, fmt.Sprintf(f, a...))
}

func helper(t *testing.T, how string) (*Helper, *notes) {
	t.Setenv("MOVEBOX_AS_SIGNER", how)
	Program = os.Args[0]
	t.Cleanup(func() { Program = "" })
	n := &notes{}
	return New(t.TempDir(), n.log), n
}

func TestTalk(t *testing.T) {
	h, n := helper(t, "echo")
	a, err := h.Login(t.Context(), "me@movebox.invalid", "비밀", "TEAM", nil)
	var got map[string]string
	if json.Unmarshal([]byte(a.Email), &got); err != nil || got["do"] != "login" || got["password"] != "비밀" || got["team"] != "TEAM" || a.Until != 7 {
		t.Error(a, err)
	}
	if len(n.said) != 1 || !strings.Contains(n.said[0], "이 줄은 기록에 남는다") {
		t.Error("기록:", n.said)
	}
	var steps []float64
	if err = h.Install(t.Context(), "a.ipa", "u", "d", "t", true, func(p float64) { steps = append(steps, p) }); err != nil || !slices.Equal(steps, []float64{.5}) {
		t.Error(steps, err)
	}
	h, _ = helper(t, "ask")
	asked := 0
	a, err = h.Login(t.Context(), "me", "pw", "", func(q Question) Answer {
		if asked++; asked == 1 {
			if q.SMS || len(q.Numbers) != 1 || q.Numbers[0].ID != 3 || q.Wrong != "" {
				t.Errorf("%+v", q)
			}
			return Answer{SMS: 3}
		}
		return Answer{Code: "123456"}
	})
	if err != nil || asked != 2 || a.Team != "T" {
		t.Error(a, asked, err)
	}
	if _, err = h.Login(t.Context(), "me", "pw", "", func(Question) Answer { return Answer{} }); KindOf(err) != "stop" {
		t.Error(err)
	}
	h, _ = helper(t, "fail")
	if _, err = h.Renew(t.Context(), "a", "n", "u", "d"); KindOf(err) != "certs" || err.Error() != "certs: 자리 없음 <***>" {
		t.Error(err)
	}
	h, _ = helper(t, "mute")
	if _, err = h.Status(t.Context()); KindOf(err) != "other" || !strings.Contains(err.Error(), "말없이 끝남") {
		t.Error(err)
	}
	h, _ = helper(t, "hang")
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	began := time.Now()
	if err = h.Logout(ctx); KindOf(err) != "stop" || time.Since(began) > 8*time.Second {
		t.Error(err, time.Since(began))
	}
}

// 프로그램에 든 도우미를 풀어 쓴다. 누가 바꿔 놓았으면 다시 풀고, 옛 판은 치운다.
func TestUnpack(t *testing.T) {
	h := New(filepath.Join(t.TempDir(), "signer"), t.Logf)
	was := program
	defer func() { program = was }()
	if program = nil; h.Ready() {
		t.Error("없는데 있다고 함")
	}
	if _, err := h.path(); KindOf(err) != "other" {
		t.Error(err)
	}
	program = []byte("첫 판")
	one, err := h.path()
	if err != nil || !h.Ready() {
		t.Fatal(err)
	}
	if err = os.WriteFile(one, []byte("바꿔 놓음"), 0o700); err != nil {
		t.Fatal(err)
	}
	if again, err := h.path(); err != nil || again != one {
		t.Error(again, err)
	}
	if b, _ := os.ReadFile(one); string(b) != "첫 판" {
		t.Error("바뀐 것을 그대로 씀")
	}
	program = []byte("다음 판")
	two, err := h.path()
	if err != nil || two == one {
		t.Error(two, err)
	}
	if left, _ := os.ReadDir(h.dir); len(left) != 1 || filepath.Join(h.dir, left[0].Name()) != two {
		t.Error("옛 판이 남음", left)
	}
}

// 진짜 도우미가 있으면(MOVEBOX_REAL_SIGNER) 로그인하지 않고도 알 수 있는 것을 물어본다. Apple 에는 닿지 않는다.
func TestReal(t *testing.T) {
	real := os.Getenv("MOVEBOX_REAL_SIGNER")
	if real == "" {
		t.Skip("진짜 도우미가 없음")
	}
	t.Setenv("USBMUXD_SOCKET_ADDRESS", "127.0.0.1:1")
	Program = real
	defer func() { Program = "" }()
	h := New(t.TempDir(), t.Logf)
	if err := h.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a, err := h.Status(t.Context()); err != nil || a.Email != "" {
		t.Error(a, err)
	}
	if err := h.run(t.Context(), map[string]any{"do": "vault"}, nil, nil); err != nil {
		t.Error("비밀을 두는 곳:", err)
	}
	if _, err := h.Renew(t.Context(), "app.movebox.personal.ABCDE12345", "MoveBox", "u", "d"); KindOf(err) != "login" {
		t.Error(err)
	}
	if err := h.Install(t.Context(), "x.ipa", "u", "d", "", false, nil); KindOf(err) != "phone" {
		t.Error(err)
	}
	if _, err := h.Login(t.Context(), "", "", "", nil); KindOf(err) != "password" {
		t.Error(err)
	}
	began := time.Now()
	for range 5 {
		_, _ = h.Status(t.Context())
	}
	t.Logf("한 번 부르는 데 %v", time.Since(began)/5)
}
