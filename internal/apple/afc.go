package apple

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"movebox/internal/phone"
)

// 파일 창구(AFC)의 일 번호
const (
	opStatus     = 0x01
	opData       = 0x02
	opReadDir    = 0x03
	opFileInfo   = 0x0A
	opDeviceInfo = 0x0B
	opOpen       = 0x0D
	opOpened     = 0x0E
	opRead       = 0x0F
	opClose      = 0x14
	opLock       = 0x1B // 동기화 자리 맡기
	opHash       = 0x1D // 아이폰이 스스로 계산하는 SHA-1
	opReadAt     = 0x27
)

var afcMagic = []byte("CFA6LPAA")

const afcHeader = 40

// Status 는 파일 창구가 돌려준 결과 번호다.
type Status uint64

const (
	ReadError    Status = 4
	InvalidArg   Status = 7
	NotFound     Status = 8
	NotSupported Status = 15
)

func (s Status) Error() string { return "AFC 결과 " + strconv.FormatUint(uint64(s), 10) }

// Is 는 파일이 없다는 결과를 공통의 뜻으로 읽게 한다.
func (s Status) Is(target error) bool {
	return target == phone.ErrMissing && (s == NotFound || s == ReadError)
}

// IsMissing 은 그 파일이나 폴더가 없다는 뜻인지 본다.
func IsMissing(err error) bool { return phone.IsMissing(err) }

// AFC 는 아이폰의 파일 창구다. 요청마다 번호가 붙어서, 답을 기다리지 않고 여러 요청을 잇달아 보낼 수 있다.
// 이렇게 하면 케이블이 쉬는 틈이 없어 한 번에 하나씩 묻는 것보다 빠르다.
type AFC struct {
	conn     net.Conn
	r        *bufio.Reader
	wmu      sync.Mutex // 보내기
	mu       sync.Mutex // 아래 값들
	pending  map[uint64]*Call
	next     uint64
	err      error
	patience time.Duration // 이만큼 아무 답이 없으면 끊긴 것으로 본다
}

func newAFC(c net.Conn, patience time.Duration) *AFC {
	a := &AFC{conn: c, r: bufio.NewReaderSize(c, 64<<10), pending: map[uint64]*Call{}, patience: patience}
	go a.listen()
	return a
}

// Close 는 연결을 닫는다. 기다리던 요청은 모두 끊김 오류로 끝난다.
func (a *AFC) Close() {
	a.stop(fail(Unplugged, nil, "닫음"))
}

// Err 는 연결이 끊긴 까닭이다. 살아 있으면 nil.
func (a *AFC) Err() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.err
}

func (a *AFC) stop(err error) {
	a.mu.Lock()
	if a.err != nil {
		a.mu.Unlock()
		return
	}
	a.err = err
	calls := a.pending
	a.pending = map[uint64]*Call{}
	a.mu.Unlock()
	a.conn.Close()
	for _, c := range calls {
		c.Finish(nil, 0, err)
	}
}

func (a *AFC) listen() {
	var head [afcHeader]byte
	for {
		if _, err := io.ReadFull(a.r, head[:]); err != nil {
			a.stop(fail(Unplugged, err, ""))
			return
		}
		total := binary.LittleEndian.Uint64(head[8:])
		number := binary.LittleEndian.Uint64(head[24:])
		kind := binary.LittleEndian.Uint64(head[32:])
		if string(head[:8]) != string(afcMagic) || total < afcHeader || total > 256<<20 {
			a.stop(fail(Broken, nil, "파일 창구 응답"))
			return
		}
		a.mu.Lock()
		call := a.pending[number]
		a.mu.Unlock()
		size := int(total - afcHeader)
		var body []byte
		if call != nil && size <= cap(call.Into) {
			body = call.Into[:size]
		} else {
			body = make([]byte, size)
		}
		_ = a.conn.SetReadDeadline(time.Now().Add(a.patience))
		if _, err := io.ReadFull(a.r, body); err != nil {
			a.stop(fail(Unplugged, err, ""))
			return
		}
		a.mu.Lock()
		delete(a.pending, number)
		if len(a.pending) == 0 {
			_ = a.conn.SetReadDeadline(time.Time{})
		} else {
			_ = a.conn.SetReadDeadline(time.Now().Add(a.patience))
		}
		a.mu.Unlock()
		if call == nil {
			continue
		}
		var trouble error
		var handle uint64
		switch {
		case kind == opStatus && len(body) < 8:
			trouble = fail(Broken, nil, "결과 번호가 없음")
		case kind == opStatus:
			if s := Status(binary.LittleEndian.Uint64(body)); s != 0 {
				trouble = s
			}
			body = nil
		case kind == opOpened && len(body) >= 8:
			handle = binary.LittleEndian.Uint64(body)
		}
		call.Finish(body, handle, trouble)
	}
}

// send 는 요청을 보내고 바로 돌아온다. into 가 있으면 답을 거기에 받는다.
func (a *AFC) send(op uint64, head, into []byte) (*Call, error) {
	c := phone.NewCall(into)
	packet := make([]byte, afcHeader+len(head))
	copy(packet, afcMagic)
	binary.LittleEndian.PutUint64(packet[8:], uint64(len(packet)))
	binary.LittleEndian.PutUint64(packet[16:], uint64(len(packet)))
	binary.LittleEndian.PutUint64(packet[32:], op)
	copy(packet[afcHeader:], head)

	a.wmu.Lock()
	defer a.wmu.Unlock()
	a.mu.Lock()
	if a.err != nil {
		defer a.mu.Unlock()
		return nil, a.err
	}
	binary.LittleEndian.PutUint64(packet[24:], a.next)
	a.pending[a.next] = c // 답이 먼저 와도 놓치지 않게 보내기 전에 적어 둔다
	a.next++
	_ = a.conn.SetReadDeadline(time.Now().Add(a.patience))
	a.mu.Unlock()
	_ = a.conn.SetWriteDeadline(time.Now().Add(a.patience))
	if _, err := a.conn.Write(packet); err != nil {
		err = fail(Unplugged, err, "")
		a.stop(err)
		return nil, err
	}
	return c, nil
}

func (a *AFC) do(op uint64, head []byte) ([]byte, error) {
	c, err := a.send(op, head, nil)
	if err != nil {
		return nil, err
	}
	return c.Wait()
}

func cstring(s string) []byte { return append([]byte(s), 0) }

func words(ns ...uint64) []byte {
	out := make([]byte, 0, 8*len(ns))
	for _, n := range ns {
		out = binary.LittleEndian.AppendUint64(out, n)
	}
	return out
}

func split(body []byte) []string {
	return strings.Split(strings.TrimSuffix(string(body), "\x00"), "\x00")
}

func pairs(body []byte) map[string]string {
	parts := split(body)
	out := make(map[string]string, len(parts)/2)
	for i := 0; i+1 < len(parts); i += 2 {
		out[parts[i]] = parts[i+1]
	}
	return out
}

func names(body []byte) []string {
	var out []string
	for _, n := range split(body) {
		if n != "" && n != "." && n != ".." {
			out = append(out, n)
		}
	}
	return out
}

// Names 는 폴더 안의 이름들이다.
func (a *AFC) Names(dir string) ([]string, error) {
	body, err := a.do(opReadDir, cstring(dir))
	if err != nil {
		return nil, err
	}
	return names(body), nil
}

// Info 는 파일 하나의 크기와 시각이다.
type Info struct {
	Size  int64
	MTime time.Time
	BTime time.Time
	Dir   bool
}

func info(body []byte) (Info, error) {
	m := pairs(body)
	size, err := strconv.ParseInt(m["st_size"], 10, 64)
	if err != nil {
		return Info{}, fail(Broken, err, "파일 정보")
	}
	stamp := func(key string) time.Time {
		n, _ := strconv.ParseInt(m[key], 10, 64)
		if n <= 0 {
			return time.Time{}
		}
		return time.Unix(0, n)
	}
	return Info{Size: size, MTime: stamp("st_mtime"), BTime: stamp("st_birthtime"), Dir: m["st_ifmt"] == "S_IFDIR"}, nil
}

// Stat 은 파일 정보를 읽는다.
func (a *AFC) Stat(path string) (Info, error) {
	body, err := a.do(opFileInfo, cstring(path))
	if err != nil {
		return Info{}, err
	}
	return info(body)
}

// many 는 n 개의 요청을 window 개씩 겹쳐 보내고, 답을 차례대로 each 에 넘긴다.
func (a *AFC) many(n, window int, op uint64, head func(int) []byte, each func(int, []byte, error) error) error {
	calls := make([]*Call, 0, window)
	next := 0
	for i := 0; i < n; i++ {
		for next < n && next-i < window {
			c, err := a.send(op, head(next), nil)
			if err != nil {
				return err
			}
			calls = append(calls, c)
			next++
		}
		body, err := calls[0].Wait()
		calls = calls[1:]
		if CodeOf(err) != "" { // 연결이 끊긴 것. 파일 하나의 문제(Status)는 each 가 정한다
			return err
		}
		if err = each(i, body, err); err != nil {
			return err
		}
	}
	return nil
}

// StatMany 는 여러 파일의 정보를 한꺼번에 읽는다.
func (a *AFC) StatMany(paths []string, each func(i int, info Info, err error)) error {
	return a.many(len(paths), 128, opFileInfo, func(i int) []byte { return cstring(paths[i]) }, func(i int, body []byte, err error) error {
		var f Info
		if err == nil {
			f, err = info(body)
		}
		each(i, f, err)
		return nil
	})
}

// NamesMany 는 여러 폴더의 이름들을 한꺼번에 읽는다.
func (a *AFC) NamesMany(dirs []string, each func(i int, names []string, err error)) error {
	return a.many(len(dirs), 32, opReadDir, func(i int) []byte { return cstring(dirs[i]) }, func(i int, body []byte, err error) error {
		if err != nil {
			each(i, nil, err)
		} else {
			each(i, names(body), nil)
		}
		return nil
	})
}

// Space 는 아이폰의 전체 용량과 남은 용량이다.
func (a *AFC) Space() (total, free int64, err error) {
	body, err := a.do(opDeviceInfo, nil)
	if err != nil {
		return 0, 0, err
	}
	m := pairs(body)
	total, _ = strconv.ParseInt(m["FSTotalBytes"], 10, 64)
	free, _ = strconv.ParseInt(m["FSFreeBytes"], 10, 64)
	return total, free, nil
}

// OpenCall 은 파일 열기를 미리 보내 둔다. 답은 Handle 로 읽는다.
func (a *AFC) OpenCall(path string) (*Call, error) {
	return a.send(opOpen, append(words(1), cstring(path)...), nil)
}

// ReadAtCall 은 파일의 off 부터 len(into) 만큼 읽기를 보내 둔다. 자리를 함께 보내므로 답의 순서가 바뀌어도 섞이지 않는다.
func (a *AFC) ReadAtCall(handle uint64, off int64, into []byte) (*Call, error) {
	return a.send(opReadAt, words(handle, uint64(len(into)), uint64(off)), into)
}

// ReadCall 은 이어 읽기를 보낸다. 자리를 지정하지 못하므로 한 번에 하나씩만 보낸다(옛 iOS 용).
func (a *AFC) ReadCall(handle uint64, into []byte) (*Call, error) {
	return a.send(opRead, words(handle, uint64(len(into))), into)
}

// CloseCall 은 파일 닫기를 보내고 답은 기다리지 않는다.
func (a *AFC) CloseCall(handle uint64) {
	_, _ = a.send(opClose, words(handle), nil)
}

// Hash 는 아이폰이 직접 계산한 원본의 SHA-1 이다. 큰 동영상은 몇 초 걸린다.
func (a *AFC) Hash(path string) ([]byte, error) {
	body, err := a.do(opHash, cstring(path))
	if err != nil {
		return nil, err
	}
	if len(body) != 20 {
		return nil, fail(Broken, nil, "검사값 길이 %d", len(body))
	}
	return body, nil
}

// ReadFile 은 작은 파일을 통째로 읽는다. progress 에는 지금까지 받은 양과 전체 크기를 알린다.
func (a *AFC) ReadFile(path string, limit int64, w io.Writer, progress func(done, total int64)) error {
	st, err := a.Stat(path)
	if err != nil {
		return err
	}
	if st.Size > limit {
		return fmt.Errorf("%s 가 너무 큼(%d)", path, st.Size)
	}
	open, err := a.OpenCall(path)
	if err != nil {
		return err
	}
	h, err := open.Handle()
	if err != nil {
		return err
	}
	defer a.CloseCall(h)
	const step, depth = 512 << 10, 6
	type part struct {
		call *Call
		want int
	}
	var queue []part
	var sent, done int64
	for done < st.Size {
		for sent < st.Size && len(queue) < depth {
			n := min(int64(step), st.Size-sent)
			c, err := a.ReadAtCall(h, sent, make([]byte, n))
			if err != nil {
				return err
			}
			queue = append(queue, part{c, int(n)})
			sent += n
		}
		p := queue[0]
		queue = queue[1:]
		body, err := p.call.Wait()
		if no := Status(0); done == 0 && errors.As(err, &no) { // 자리를 대고 읽을 줄 모르는 오래된 iOS
			return a.readPlain(path, st.Size, w, progress)
		}
		if err != nil {
			return err
		}
		if len(body) != p.want {
			return io.ErrUnexpectedEOF
		}
		if _, err = w.Write(body); err != nil {
			return err
		}
		done += int64(len(body))
		if progress != nil {
			progress(done, st.Size)
		}
	}
	return nil
}

// readPlain 은 처음부터 차례로 읽는다.
func (a *AFC) readPlain(path string, size int64, w io.Writer, progress func(done, total int64)) error {
	f, err := a.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 512<<10)
	for done := int64(0); done < size; {
		c, err := a.ReadCall(f.handle, buf[:min(int64(len(buf)), size-done)])
		if err != nil {
			return err
		}
		body, err := c.Wait()
		if err == nil && len(body) == 0 {
			err = io.ErrUnexpectedEOF
		}
		if err == nil {
			_, err = w.Write(body)
		}
		if err != nil {
			return err
		}
		done += int64(len(body))
		if progress != nil {
			progress(done, size)
		}
	}
	return nil
}

// ReadHead 는 파일의 앞부분만 읽는다.
func (a *AFC) ReadHead(path string, n int, w io.Writer) error {
	f, err := a.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	b := make([]byte, n)
	got, err := f.ReadAt(b, 0)
	if got > 0 && err == io.EOF {
		err = nil
	}
	if err == nil {
		_, err = w.Write(b[:got])
	}
	return err
}

// File 은 아무 자리나 읽을 수 있게 연 파일이다.
type File struct {
	a      *AFC
	handle uint64
}

// Open 은 파일을 연다. 다 쓰면 Close 를 부른다.
func (a *AFC) Open(path string) (*File, error) {
	c, err := a.OpenCall(path)
	if err != nil {
		return nil, err
	}
	h, err := c.Handle()
	if err != nil {
		return nil, err
	}
	return &File{a, h}, nil
}

// ReadAt 은 io.ReaderAt 이다.
func (f *File) ReadAt(p []byte, off int64) (int, error) {
	done := 0
	for done < len(p) {
		c, err := f.a.ReadAtCall(f.handle, off+int64(done), p[done:min(len(p), done+1<<20)])
		if err != nil {
			return done, err
		}
		body, err := c.Wait()
		if err != nil {
			return done, err
		}
		if len(body) == 0 {
			return done, io.EOF
		}
		done += copy(p[done:], body) // 답은 이미 그 자리에 들어 있지만, 아니어도 맞게 한다
	}
	return done, nil
}

// Close 는 파일을 닫는다.
func (f *File) Close() { f.a.CloseCall(f.handle) }

// openLock 은 동기화 자리를 나타내는 파일을 연다. 내용은 건드리지 않는다.
func (a *AFC) openLock(path string) (uint64, error) {
	c, err := a.send(opOpen, append(words(2), cstring(path)...), nil)
	if err != nil {
		return 0, err
	}
	return c.Handle()
}

// lock 은 그 자리를 맡거나(2|4) 놓는다(8|4). 다른 프로그램이 맡고 있으면 오류다.
func (a *AFC) lock(handle uint64, how uint64) error {
	_, err := a.do(opLock, words(handle, how))
	return err
}
