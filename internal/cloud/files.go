package cloud

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"movebox/internal/drive"
)

// 드라이브의 파일을 읽고 적는 일. S3 의 말투는 s3.go 에 있다.

const keep = ".keep" // 빈 폴더를 나타내는 이름. 웹하드에는 폴더라는 것이 없어서 쓴다. 드라이브에는 진짜 폴더를 만든다

// entry 는 목록의 한 줄이다. 폴더의 이름은 / 로 끝난다.
type entry struct {
	key  string
	size int64
	at   time.Time
}

func (e entry) dir() bool { return strings.HasSuffix(e.key, "/") }

func etag(size int64, at time.Time) string { return fmt.Sprintf(`"%x-%x"`, size, at.UnixNano()) }

func contentType(key string) string {
	switch ext := strings.ToLower(path.Ext(key)); ext {
	case ".heic", ".heif", ".hif":
		return "image/heic"
	case ".mov":
		return "video/quicktime"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".pdf":
		return "application/pdf"
	case ".txt", ".md", ".log", ".csv":
		return "text/plain; charset=utf-8"
	case ".json":
		return "application/json"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	default: // Windows 의 등록 정보에 따라 달라지지 않게 많이 쓰는 것은 위에 적었다
		if t := mime.TypeByExtension(ext); t != "" && !strings.HasPrefix(t, "text/html") {
			return t
		}
	}
	return "application/octet-stream"
}

// children 은 폴더 하나의 목록을 이름 순서로 돌려준다. dir 은 빈 글이거나 / 로 끝난다.
func (s *Server) children(dir string) ([]entry, error) {
	places := s.where()
	var out []entry
	if dir == "" {
		for _, a := range places.all() {
			if a.dir != "" {
				out = append(out, entry{key: a.prefix})
			}
		}
		return out, nil
	}
	at, err := places.path(dir)
	if err != nil {
		if errors.Is(err, errAway) {
			return nil, err
		}
		return nil, nil
	}
	list, err := os.ReadDir(at)
	if err != nil {
		if s.away() {
			return nil, errAway
		}
		return nil, nil // 아직 만들지 않은 폴더는 빈 폴더와 같다
	}
	area := dir[:strings.IndexByte(dir, '/')+1]
	for _, d := range list {
		if dir == area && hiddenIn(area, d.Name()) || ignored(d.Name()) {
			continue
		}
		info, err := d.Info()
		if err != nil {
			continue
		}
		switch key := dir + keyName(d.Name()); {
		case d.IsDir():
			out = append(out, entry{key: key + "/"})
		case info.Mode().IsRegular():
			out = append(out, entry{key: key, size: info.Size(), at: info.ModTime()})
		}
	}
	slices.SortFunc(out, func(a, b entry) int { return strings.Compare(a.key, b.key) })
	return out, nil
}

// ignored 는 Windows 와 무브박스가 스스로 만드는 파일이다.
func ignored(name string) bool {
	switch strings.ToLower(name) {
	case "thumbs.db", "desktop.ini", "$recycle.bin", "system volume information", ".ds_store", keep:
		return true
	}
	return strings.HasSuffix(name, ".movebox-part") || strings.HasSuffix(name, ".moving") // 받는 중인 파일
}

// list 는 prefix 로 시작하는 것을 after 다음부터 이름 순서로 넘긴다. delimiter 가 있으면 그 아래 폴더는 한 줄로 묶는다. emit 이 거짓을 돌려주면 멈춘다.
func (s *Server) list(prefix string, delimiter bool, after string, emit func(entry) bool) error {
	prefix = clean(prefix)
	var walk func(dir string) (bool, error)
	walk = func(dir string) (bool, error) {
		all, err := s.children(dir)
		if err != nil {
			return false, err
		}
		for _, e := range all {
			if !strings.HasPrefix(e.key, prefix) && !(e.dir() && strings.HasPrefix(prefix, e.key)) {
				continue
			}
			if !e.dir() {
				if e.key > after && !emit(e) {
					return false, nil
				}
				continue
			}
			if delimiter && strings.HasPrefix(e.key, prefix) {
				if e.key > after && !emit(e) {
					return false, nil
				}
				continue
			}
			if e.key <= after && !strings.HasPrefix(after, e.key) { // 이 폴더는 앞쪽에서 이미 다 보냈다
				continue
			}
			if more, err := walk(e.key); !more || err != nil {
				return more, err
			}
		}
		return true, nil
	}
	_, err := walk(prefix[:strings.LastIndexByte(prefix, '/')+1])
	return err
}

// received 는 받아 적은 파일이다. 아직 제 이름이 아니다.
type received struct {
	temp string
	size int64
	sum  [32]byte
}

func (r received) digest() string { return base64.StdEncoding.EncodeToString(r.sum[:]) }

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// inbox 는 받는 동안 쓰는 숨은 폴더다. 다 받으면 이름만 바꾸면 되도록 같은 자리(같은 드라이브) 안에 둔다.
func (s *Server) inbox(key string) (string, error) {
	for _, a := range s.where().all() {
		if strings.HasPrefix(key, a.prefix) {
			if a.dir == "" {
				return "", errAway
			}
			base := filepath.Join(a.dir, ".movebox")
			if a.prefix == Inner {
				base = a.dir
			}
			dir := filepath.Join(base, "in")
			if _, err := os.Stat(dir); err != nil {
				if err = os.MkdirAll(dir, 0o755); err != nil {
					return "", s.trouble(err)
				}
				drive.Hide(base)
			}
			return dir, nil
		}
	}
	return "", errMissing
}

// trouble 은 디스크 오류를 앱이 알아듣는 오류로 바꾼다.
func (s *Server) trouble(err error) error {
	var known *s3Error
	switch {
	case err == nil || errors.As(err, &known):
		return err
	case errors.Is(err, fs.ErrNotExist) && !s.away():
		return errMissing
	}
	switch drive.Kind(err) {
	case "full":
		return errFull
	case "gone":
		return errAway
	case "toobig":
		return &s3Error{400, "EntityTooLarge", "이 드라이브(FAT32)에는 4GB 가 넘는 파일을 넣을 수 없습니다"}
	}
	return err
}

type checks struct {
	sha  string // 보낸 쪽이 적은 SHA-256(16진수). 없으면 빈 글
	md5  string // Content-MD5
	size int64  // -1 이면 모름
}

// receive 는 내용을 받아 적으면서 검사값을 센다.
func (s *Server) receive(dir string, r io.Reader, want checks) (got received, err error) {
	f, err := os.OpenFile(filepath.Join(dir, random(8)+".movebox-part"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return got, s.trouble(err)
	}
	got.temp = f.Name()
	defer func() {
		if e := f.Close(); err == nil {
			err = s.trouble(e)
		}
		if err != nil {
			os.Remove(got.temp)
		}
	}()
	temp := got.temp
	got, err = s.pour(f, f, r, want)
	got.temp = temp
	return got, err
}

// pour 는 내용을 to 에 적으면서 센다. 보낸 쪽이 적은 크기, 검사값과 다르면 오류다.
func (s *Server) pour(to io.Writer, f *os.File, r io.Reader, want checks) (got received, err error) {
	sha, sum5 := sha256.New(), md5.New()
	w := io.MultiWriter(to, sha)
	if want.md5 != "" {
		w = io.MultiWriter(to, sha, sum5)
	}
	got.size, err = io.CopyBuffer(struct{ io.Writer }{w}, struct{ io.Reader }{r}, make([]byte, 1<<20))
	if err != nil {
		if drive.Kind(err) != "" {
			return got, s.trouble(err)
		}
		return got, errShort
	}
	sha.Sum(got.sum[:0])
	switch {
	case want.size >= 0 && got.size != want.size:
		return got, errShort
	case want.sha != "" && !strings.EqualFold(want.sha, hex.EncodeToString(got.sum[:])):
		return got, errDigest
	case want.md5 != "" && want.md5 != base64.StdEncoding.EncodeToString(sum5.Sum(nil)):
		return got, errDigest
	}
	return got, s.trouble(f.Sync())
}

// place 는 받아 적은 파일에 제 이름을 준다. fresh 면 이미 있을 때 덮어쓰지 않는다.
func (s *Server) place(temp, key string, at time.Time, fresh bool) (os.FileInfo, error) {
	to, err := s.where().path(key)
	if err != nil {
		return nil, err
	}
	if !at.IsZero() {
		_ = drive.SetTimes(temp, at)
	}
	if err = os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return nil, s.trouble(err)
	}
	if st, e := os.Stat(to); e == nil && (fresh || st.IsDir()) {
		return nil, errPresent
	}
	if fresh {
		err = drive.RenameNew(temp, to)
	} else {
		err = os.Rename(temp, to)
	}
	if err != nil {
		if _, e := os.Stat(to); e == nil && fresh {
			return nil, errPresent
		}
		return nil, s.trouble(err)
	}
	s.touched(key)
	return os.Stat(to)
}

// open 은 파일을 읽으려고 연다.
func (s *Server) open(key string) (*os.File, os.FileInfo, error) {
	at, err := s.locate(key)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(at)
	if err != nil {
		return nil, nil, s.trouble(err)
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = errMissing
	}
	if err != nil {
		f.Close()
		return nil, nil, s.trouble(err)
	}
	return f, st, nil
}

// remove 는 파일 하나를 지운다. 없으면 이미 지운 것으로 본다.
func (s *Server) remove(key string) error {
	if strings.HasPrefix(key, Drive) || strings.HasPrefix(key, Inbox) { // 읽기만 하는 자리
		return errNever
	}
	at, err := s.where().path(key)
	if err != nil {
		if errors.Is(err, errMissing) {
			return nil
		}
		return err
	}
	if path.Base(key) == keep { // 빈 폴더 치우기. 안에 무엇이 있으면 지워지지 않는다
		if dir := filepath.Dir(at); strings.Count(key, "/") > 1 {
			_ = os.Remove(dir)
		}
		return nil
	}
	st, err := os.Lstat(at)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && !s.away() {
			return nil
		}
		return s.trouble(err)
	}
	if st.IsDir() {
		return errName
	}
	if err = os.Remove(at); err != nil {
		return s.trouble(err)
	}
	s.touched(key)
	return nil
}

// copyFile 은 드라이브 안에서 복사한다.
func (s *Server) copyFile(from, to string) (os.FileInfo, error) {
	f, st, err := s.open(from)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dir, err := s.inbox(to)
	if err != nil {
		return nil, err
	}
	got, err := s.receive(dir, f, checks{size: st.Size()})
	if err != nil {
		return nil, err
	}
	info, err := s.place(got.temp, to, st.ModTime(), false)
	if err != nil {
		os.Remove(got.temp)
	}
	return info, err
}

// move 는 파일이나 폴더(이름이 / 로 끝남)를 통째로 옮긴다. 웹하드에서는 하나씩 복사하고 지워야 하지만 드라이브에서는 이름만 바꾸면 된다.
func (s *Server) move(from, to string) error {
	if strings.HasSuffix(from, "/") != strings.HasSuffix(to, "/") || strings.HasPrefix(to, from) && strings.HasSuffix(from, "/") {
		return errName
	}
	a, err := s.where().path(from)
	if err != nil {
		return err
	}
	b, err := s.where().path(to)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(a); err != nil {
		return s.trouble(err)
	}
	if err = os.MkdirAll(filepath.Dir(b), 0o755); err != nil {
		return s.trouble(err)
	}
	if err = drive.RenameNew(a, b); err != nil {
		if _, e := os.Lstat(b); e == nil && !strings.EqualFold(a, b) {
			return errPresent
		}
		return s.trouble(err)
	}
	s.touched(from)
	s.touched(to)
	return nil
}
