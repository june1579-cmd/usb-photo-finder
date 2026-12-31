package cloud

import (
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 큰 동영상은 조각으로 나누어 받는다. 도중에 끊겨도 받은 조각은 남아 있어 나머지만 보내면 된다.
// 조각의 크기를 미리 알면 한 파일의 제자리에 바로 적고, 모르면(다른 S3 프로그램) 조각마다 파일로 두었다가 잇는다.

type part struct {
	Size int64  `json:"n"`
	Sum  string `json:"h"`
}

type upload struct {
	Key    string       `json:"key"`
	At     int64        `json:"at"`    // 파일에 적을 날짜
	Fresh  bool         `json:"fresh"` // 이미 있으면 덮어쓰지 않는다
	Piece  int64        `json:"piece"` // 조각 크기. 0 이면 조각마다 파일로 둔다
	Parts  map[int]part `json:"parts"`
	mu     sync.Mutex
	dir    string // 이 올리기의 폴더
	noted  time.Time
	placed bool
}

var uploadName = regexp.MustCompile(`^[0-9a-f]{24}$`)

func (u *upload) whole() string      { return filepath.Join(u.dir, "all.movebox-part") }
func (u *upload) piece(n int) string { return filepath.Join(u.dir, strconv.Itoa(n)+".movebox-part") }
func (u *upload) save() error {
	b, err := json.Marshal(u)
	if err != nil {
		return err
	}
	temp := filepath.Join(u.dir, "parts.new")
	if err = os.WriteFile(temp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(temp, filepath.Join(u.dir, "parts.json"))
}

func (s *Server) beginUpload(w http.ResponseWriter, r *http.Request, key string) error {
	if err := s.busy(key); err != nil {
		return err
	}
	if _, err := s.where().path(key); err != nil {
		return err
	}
	in, err := s.inbox(key)
	if err != nil {
		return err
	}
	id := random(12)
	u := &upload{Key: key, Fresh: r.Header.Get("If-None-Match") == "*", Parts: map[int]part{}, dir: filepath.Join(in, id)}
	if at := takenAt(r); !at.IsZero() {
		u.At = at.UnixMilli()
	}
	if n, err := strconv.ParseInt(r.Header.Get("X-Movebox-Piece"), 10, 64); err == nil && n >= 1<<20 && n <= 5<<30 {
		u.Piece = n
	}
	if err = os.MkdirAll(u.dir, 0o755); err != nil {
		return s.trouble(err)
	}
	if err = u.save(); err != nil {
		return s.trouble(err)
	}
	s.mu.Lock()
	s.uploads[id] = u
	s.mu.Unlock()
	writeXML(w, struct {
		XMLName               xml.Name `xml:"InitiateMultipartUploadResult"`
		Space                 string   `xml:"xmlns,attr"`
		Bucket, Key, UploadId string
	}{Space: xmlSpace, Bucket: Bucket, Key: key, UploadId: id})
	return nil
}

// find 는 하던 올리기를 찾는다. 무브박스를 껐다 켰어도 드라이브에 적어 둔 것에서 이어 간다.
func (s *Server) find(id, key string) (*upload, error) {
	if !uploadName.MatchString(id) {
		return nil, errUpload
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if u := s.uploads[id]; u != nil {
		if u.Key != key {
			return nil, errUpload
		}
		return u, nil
	}
	s.mu.Unlock()
	in, err := s.inbox(key)
	s.mu.Lock()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(in, id, "parts.json"))
	u := &upload{dir: filepath.Join(in, id)}
	if err != nil || json.Unmarshal(b, u) != nil || u.Key != key {
		return nil, errUpload
	}
	if u.Parts == nil {
		u.Parts = map[int]part{}
	}
	if other := s.uploads[id]; other != nil {
		return other, nil
	}
	s.uploads[id] = u
	return u, nil
}

func (s *Server) putPart(w http.ResponseWriter, r *http.Request, q url.Values, key string) error {
	if err := s.busy(key); err != nil {
		return err
	}
	u, err := s.find(q.Get("uploadId"), key)
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(q.Get("partNumber"))
	if err != nil || n < 1 || n > 10000 {
		return errName
	}
	want, err := wanted(r)
	if err != nil {
		return err
	}
	if u.Piece > 0 && want.size > u.Piece {
		return errName
	}
	if free, ok := s.free(); ok && want.size > free-spare {
		return errFull
	}
	var got received
	if u.Piece > 0 {
		got, err = s.settle(u, n, r.Body, want)
	} else if got, err = s.receive(u.dir, r.Body, want); err == nil {
		err = s.trouble(os.Rename(got.temp, u.piece(n)))
	}
	if err != nil {
		return err
	}
	sum := hex.EncodeToString(got.sum[:])
	u.mu.Lock()
	defer u.mu.Unlock()
	u.Parts[n] = part{got.size, sum}
	if err = u.save(); err != nil {
		return s.trouble(err)
	}
	w.Header().Set("ETag", `"`+sum+`"`)
	w.Header().Set("X-Amz-Checksum-Sha256", got.digest())
	return nil
}

// settle 은 조각을 한 파일의 제자리에 바로 적는다. 다 적고 검사까지 마친 것만 받은 것으로 친다.
func (s *Server) settle(u *upload, n int, body io.Reader, want checks) (got received, err error) {
	u.mu.Lock()
	delete(u.Parts, n) // 같은 조각을 다시 받는 중이면, 다 받을 때까지는 없는 것이다
	u.mu.Unlock()
	f, err := os.OpenFile(u.whole(), os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return got, s.trouble(err)
	}
	defer func() {
		if e := f.Close(); err == nil {
			err = s.trouble(e)
		}
	}()
	return s.pour(io.NewOffsetWriter(f, int64(n-1)*u.Piece), f, body, want)
}

func (s *Server) partList(w http.ResponseWriter, id, key string) error {
	u, err := s.find(id, key)
	if err != nil {
		return err
	}
	type line struct {
		PartNumber int
		ETag       string
		Size       int64
	}
	out := struct {
		XMLName               xml.Name `xml:"ListPartsResult"`
		Space                 string   `xml:"xmlns,attr"`
		Bucket, Key, UploadId string
		IsTruncated           bool
		Part                  []line
	}{Space: xmlSpace, Bucket: Bucket, Key: key, UploadId: id}
	u.mu.Lock()
	for n := 1; len(out.Part) < len(u.Parts) && n <= 10000; n++ {
		if p, ok := u.Parts[n]; ok {
			out.Part = append(out.Part, line{n, `"` + p.Sum + `"`, p.Size})
		}
	}
	u.mu.Unlock()
	writeXML(w, out)
	return nil
}

func (s *Server) endUpload(w http.ResponseWriter, r *http.Request, id, key string) error {
	if err := s.busy(key); err != nil {
		return err
	}
	var in struct {
		Part []struct {
			PartNumber int
			ETag       string
		}
	}
	if err := xml.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in); err != nil || len(in.Part) == 0 {
		return &s3Error{400, "MalformedXML", "조각 목록을 읽지 못했습니다"}
	}
	u, err := s.find(id, key)
	if err != nil {
		return err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.placed {
		return errUpload
	}
	var total int64
	for i, p := range in.Part {
		have, ok := u.Parts[p.PartNumber]
		if !ok || strings.Trim(p.ETag, `"`) != have.Sum || i > 0 && p.PartNumber <= in.Part[i-1].PartNumber {
			return errPart
		}
		if u.Piece > 0 && (p.PartNumber != i+1 || i < len(in.Part)-1 && have.Size != u.Piece) {
			return errPart
		}
		total += have.Size
	}
	if u.Piece == 0 { // 조각 파일들을 잇는다
		if err = s.join(u, func(yield func(int) bool) {
			for _, p := range in.Part {
				if !yield(p.PartNumber) {
					return
				}
			}
		}); err != nil {
			return s.trouble(err)
		}
	} else if err = os.Truncate(u.whole(), total); err != nil {
		return s.trouble(err)
	}
	if st, err := os.Stat(u.whole()); err != nil || st.Size() != total {
		return errPart
	}
	at := time.Time{}
	if u.At != 0 {
		at = time.UnixMilli(u.At)
	}
	info, err := s.place(u.whole(), key, at, u.Fresh)
	if err != nil {
		if errors.Is(err, errPresent) { // 그사이 다른 길로 옮겨졌다. 받아 둔 것은 다시 쓸 일이 없다
			u.placed = true
			s.dropUpload(id)
		}
		return err
	}
	u.placed = true
	s.dropUpload(id)
	writeXML(w, struct {
		XMLName           xml.Name `xml:"CompleteMultipartUploadResult"`
		Space             string   `xml:"xmlns,attr"`
		Bucket, Key, ETag string
	}{Space: xmlSpace, Bucket: Bucket, Key: key, ETag: etag(info.Size(), info.ModTime())})
	return nil
}

func (s *Server) join(u *upload, parts func(func(int) bool)) error {
	to, err := os.Create(u.whole())
	if err != nil {
		return err
	}
	for n := range parts {
		var from *os.File
		if from, err = os.Open(u.piece(n)); err != nil {
			break
		}
		_, err = io.Copy(to, from)
		if from.Close(); err != nil {
			break
		}
	}
	if err == nil {
		err = to.Sync()
	}
	if e := to.Close(); err == nil {
		err = e
	}
	return err
}

func (s *Server) dropUpload(id string) {
	if !uploadName.MatchString(id) {
		return
	}
	s.mu.Lock()
	u := s.uploads[id]
	delete(s.uploads, id)
	s.mu.Unlock()
	if u != nil {
		_ = os.RemoveAll(u.dir)
	}
}

// sweep 은 받다 만 지 7일이 지난 것을 치운다.
func (s *Server) sweep(now time.Time) {
	for _, a := range s.where().all() {
		if a.dir == "" {
			continue
		}
		in := filepath.Join(a.dir, ".movebox", "in")
		if a.prefix == Inner {
			in = filepath.Join(a.dir, "in")
		}
		list, _ := os.ReadDir(in)
		for _, d := range list {
			if st, err := d.Info(); err == nil && now.Sub(st.ModTime()) > maxValid {
				_ = os.RemoveAll(filepath.Join(in, d.Name()))
			}
		}
	}
}
