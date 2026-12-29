package apple

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"sync"

	"howett.net/plist"
)

// link 는 길이(4바이트)와 plist 하나를 번갈아 주고받는 대화다. 아이폰의 일꾼 대부분이 이렇게 말한다.
type link struct {
	c   net.Conn
	r   *bufio.Reader
	wmu sync.Mutex
}

func newLink(c net.Conn) *link { return &link{c: c, r: bufio.NewReaderSize(c, 256<<10)} }

func (l *link) write(v any, binaryForm bool) error {
	form := plist.XMLFormat
	if binaryForm {
		form = plist.BinaryFormat
	}
	body, err := plist.Marshal(v, form)
	if err != nil {
		return err
	}
	l.wmu.Lock()
	defer l.wmu.Unlock()
	if _, err = l.c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), body...)); err != nil {
		return fail(Unplugged, err, "보내기")
	}
	return nil
}

func (l *link) length() (int, error) {
	var b [4]byte
	if _, err := io.ReadFull(l.r, b[:]); err != nil {
		return 0, fail(Unplugged, err, "받기")
	}
	return int(binary.BigEndian.Uint32(b[:])), nil
}

func (l *link) take(n int) ([]byte, error) {
	if n < 0 || n > 256<<20 {
		return nil, fail(Broken, nil, "크기 %d", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(l.r, b); err != nil {
		return nil, fail(Unplugged, err, "받기")
	}
	return b, nil
}

func (l *link) read(v any) error {
	n, err := l.length()
	if err != nil {
		return err
	}
	b, err := l.take(n)
	if err != nil {
		return err
	}
	if _, err = plist.Unmarshal(b, v); err != nil {
		return fail(Broken, err, "답")
	}
	return nil
}
