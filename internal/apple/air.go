package apple

import (
	"context"
	"net"
	"strconv"
	"time"
)

// 케이블 없이 같은 Wi-Fi 로 부르기. Microsoft Store 의 'Apple 기기' 앱은 Wi-Fi 에 있는 아이폰을 알려 주지 않으므로,
// 앱이 알려 준 자리로 직접 연결한다. 케이블로 신뢰할 때 나눈 열쇠가 있어야 하므로 다른 PC 는 이렇게 할 수 없다.

func (d Device) air(port int) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 6 * time.Second, KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: 15 * time.Second, Interval: 10 * time.Second, Count: 6}}
	c, err := dialer.Dial("tcp", net.JoinHostPort(d.Address, strconv.Itoa(port)))
	if err != nil {
		return nil, fail(Unplugged, err, "Wi-Fi")
	}
	return c, nil
}

// AllowAir 는 이 아이폰이 신뢰한 PC 의 연결을 Wi-Fi 로도 받게 한다. 케이블로 꽂혀 있을 때 한 번 하면 된다.
func (p *Phone) AllowAir() error {
	l, err := p.session()
	if err != nil {
		return err
	}
	defer l.c.Close()
	var now struct{ Value bool }
	where := map[string]any{"Domain": "com.apple.mobile.wireless_lockdown", "Key": "EnableWifiConnections"}
	if l.ask("GetValue", where, &now) == nil && now.Value {
		return nil
	}
	where["Value"] = true
	return l.ask("SetValue", where, nil)
}

// beat 는 Wi-Fi 로 연결했을 때 아이폰이 끊지 않도록 "아직 있음"을 주고받는다.
func (p *Phone) beat(ctx context.Context) {
	if p.Device.Address == "" {
		return
	}
	c, err := p.service("com.apple.mobile.heartbeat")
	if err != nil {
		return
	}
	l := newLink(c)
	go func() { <-ctx.Done(); c.Close() }()
	go func() {
		for {
			var m struct{ Command string }
			if l.read(&m) != nil {
				return
			}
			if m.Command == "Marco" && l.write(map[string]any{"Command": "Polo"}, false) != nil {
				return
			}
		}
	}()
}
