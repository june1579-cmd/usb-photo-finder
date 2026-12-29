package library_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"movebox/internal/apple"
	"movebox/internal/fakephone"
	"movebox/internal/library"
)

func TestDump(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 12, 3, 1, 2, 3, 0, time.UTC)
	if err := fakephone.Build(root, []fakephone.Shot{{Dir: "100APPLE", Name: "IMG_0500.HEIC", Size: 5000, Taken: at, Zone: 9 * 3600}}, true); err != nil {
		t.Fatal(err)
	}
	fake, err := fakephone.Start(root, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer fake.Close()
	t.Setenv("USBMUXD_SOCKET_ADDRESS", fake.Address())
	d, _ := apple.Devices()
	p, err := apple.Open(d[0])
	if err != nil {
		t.Fatal(err)
	}
	a, err := p.Files(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var b bytes.Buffer
	if err := library.Dump(a, t.TempDir(), &b); err != nil {
		t.Fatal(err)
	}
	if s := b.String(); !strings.Contains(s, "IMG_0500.HEIC") || !strings.Contains(s, "ZTRASHEDSTATE") || strings.Contains(s, "LATITUDE") {
		t.Fatal(s)
	}
}
