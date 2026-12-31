package cloud

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// S3 방식의 말투. 아이폰 앱은 PC 와도 웹하드와도 이 말 하나로 이야기한다.

const (
	Bucket   = "movebox"
	xmlSpace = "http://s3.amazonaws.com/doc/2006-03-01/"
	timeForm = "2006-01-02T15:04:05.000Z"
)

func (s *Server) s3(w http.ResponseWriter, r *http.Request) {
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	q := r.URL.Query()
	var err error
	switch {
	case bucket == "":
		if r.Method != http.MethodGet {
			err = errNever
			break
		}
		type b struct{ Name, CreationDate string }
		writeXML(w, struct {
			XMLName xml.Name `xml:"ListAllMyBucketsResult"`
			Space   string   `xml:"xmlns,attr"`
			Buckets struct{ Bucket []b }
		}{Space: xmlSpace, Buckets: struct{ Bucket []b }{[]b{{Bucket, "2026-01-01T00:00:00.000Z"}}}})
	case bucket != Bucket:
		err = errNotBucket
	case key == "":
		err = s.bucket(w, r, q)
	default:
		err = s.object(w, r, q, clean(key))
	}
	if err != nil {
		s.refuse(w, r, err)
	}
}

func (s *Server) bucket(w http.ResponseWriter, r *http.Request, q url.Values) error {
	switch {
	case r.Method == http.MethodHead, r.Method == http.MethodPut:
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodPost && q.Has("delete"):
		return s.deleteMany(w, r)
	case r.Method == http.MethodGet && q.Has("location"):
		writeXML(w, struct {
			XMLName xml.Name `xml:"LocationConstraint"`
			Space   string   `xml:"xmlns,attr"`
		}{Space: xmlSpace})
	case r.Method == http.MethodGet && q.Get("list-type") == "2":
		return s.listing(w, q)
	default:
		return errNever
	}
	return nil
}

type listed struct {
	Key, LastModified, ETag string
	Size                    int64
	StorageClass            string
}

func (s *Server) listing(w http.ResponseWriter, q url.Values) error {
	most := 1000
	if v := q.Get("max-keys"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return errName
		}
		most = min(n, 1000)
	}
	if d := q.Get("delimiter"); d != "" && d != "/" {
		return errName
	}
	after := q.Get("start-after")
	if t := q.Get("continuation-token"); t != "" {
		b, err := base64.RawURLEncoding.DecodeString(t)
		if err != nil {
			return errName
		}
		after = string(b)
	}
	type common struct{ Prefix string }
	out := struct {
		XMLName               xml.Name `xml:"ListBucketResult"`
		Space                 string   `xml:"xmlns,attr"`
		Name, Prefix          string
		Delimiter             string `xml:",omitempty"`
		StartAfter            string `xml:",omitempty"`
		EncodingType          string `xml:",omitempty"`
		KeyCount, MaxKeys     int
		IsTruncated           bool
		NextContinuationToken string `xml:",omitempty"`
		Contents              []listed
		CommonPrefixes        []common
	}{Space: xmlSpace, Name: Bucket, MaxKeys: most, Delimiter: q.Get("delimiter"), StartAfter: q.Get("start-after"), EncodingType: q.Get("encoding-type")}
	show := func(k string) string {
		if out.EncodingType == "url" {
			return escape(k, false)
		}
		return k
	}
	out.Prefix = show(q.Get("prefix"))
	last := ""
	err := s.list(q.Get("prefix"), out.Delimiter != "", after, func(e entry) bool {
		if out.KeyCount == most {
			out.IsTruncated = most > 0
			return false
		}
		out.KeyCount++
		if last = e.key; e.dir() {
			out.CommonPrefixes = append(out.CommonPrefixes, common{show(e.key)})
		} else {
			out.Contents = append(out.Contents, listed{show(e.key), e.at.UTC().Format(timeForm), etag(e.size, e.at), e.size, "STANDARD"})
		}
		return true
	})
	if err != nil {
		return err
	}
	if out.IsTruncated {
		out.NextContinuationToken = base64.RawURLEncoding.EncodeToString([]byte(last))
	}
	writeXML(w, out)
	return nil
}

func (s *Server) deleteMany(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Object []struct{ Key string }
		Quiet  bool
	}
	if err := xml.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in); err != nil || len(in.Object) > 1000 {
		return &s3Error{400, "MalformedXML", "지울 목록을 읽지 못했습니다"}
	}
	type gone struct{ Key string }
	type bad struct{ Key, Code, Message string }
	out := struct {
		XMLName xml.Name `xml:"DeleteResult"`
		Space   string   `xml:"xmlns,attr"`
		Deleted []gone
		Error   []bad
	}{Space: xmlSpace}
	for _, o := range in.Object {
		if err := s.remove(clean(o.Key)); err != nil {
			e := asS3(err)
			out.Error = append(out.Error, bad{o.Key, e.Code, e.Text})
		} else if !in.Quiet {
			out.Deleted = append(out.Deleted, gone{o.Key})
		}
	}
	writeXML(w, out)
	return nil
}

func (s *Server) object(w http.ResponseWriter, r *http.Request, q url.Values, key string) error {
	s.live.Add(1)
	defer s.live.Add(-1)
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if q.Has("uploadId") {
			return s.partList(w, q.Get("uploadId"), key)
		}
		return s.get(w, r, q, key)
	case http.MethodPut:
		switch {
		case q.Has("uploadId"):
			return s.putPart(w, r, q, key)
		case r.Header.Get("X-Amz-Copy-Source") != "":
			return s.copyObject(w, r, key)
		}
		return s.put(w, r, key)
	case http.MethodDelete:
		if q.Has("uploadId") {
			s.dropUpload(q.Get("uploadId"))
		} else if err := s.remove(key); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	case http.MethodPost:
		switch {
		case q.Has("uploads"):
			return s.beginUpload(w, r, key)
		case q.Has("uploadId"):
			return s.endUpload(w, r, q.Get("uploadId"), key)
		}
	}
	return errNever
}

func (s *Server) get(w http.ResponseWriter, r *http.Request, q url.Values, key string) error {
	f, st, err := s.open(key)
	if err != nil {
		return err
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", contentType(key))
	if v := q.Get("response-content-type"); v != "" {
		h.Set("Content-Type", v)
	}
	if v := q.Get("response-content-disposition"); v != "" {
		h.Set("Content-Disposition", v)
	}
	h.Set("ETag", etag(st.Size(), st.ModTime()))
	h.Set("X-Content-Type-Options", "nosniff")
	if id, ok := strings.CutPrefix(key, Inbox); ok {
		http.ServeContent(w, r, "", st.ModTime(), &counting{ReadSeeker: f, b: s.outbox, id: id})
		return nil
	}
	http.ServeContent(w, r, "", st.ModTime(), f)
	return nil
}

// wanted 는 보낸 쪽이 적은 검사값이다.
func wanted(r *http.Request) (checks, error) {
	c := checks{size: r.ContentLength, md5: r.Header.Get("Content-Md5")}
	switch sum := r.Header.Get("X-Amz-Content-Sha256"); {
	case strings.HasPrefix(sum, "STREAMING-"):
		return c, errNever
	case len(sum) == 64:
		c.sha = sum
	}
	if c.size < 0 {
		return c, &s3Error{http.StatusLengthRequired, "MissingContentLength", "크기를 적어 주세요"}
	}
	return c, nil
}

// takenAt 은 파일에 적어 둘 날짜(찍은 때)다. 밀리초로 온다.
func takenAt(r *http.Request) time.Time {
	if ms, err := strconv.ParseInt(r.Header.Get("X-Movebox-Time"), 10, 64); err == nil && ms != 0 {
		return time.UnixMilli(ms)
	}
	return time.Time{}
}

func (s *Server) put(w http.ResponseWriter, r *http.Request, key string) error {
	want, err := wanted(r)
	if err != nil {
		return err
	}
	if strings.HasSuffix(key, "/") {
		return errName
	}
	if err = s.busy(key); err != nil {
		return err
	}
	to, err := s.where().path(key)
	if err != nil {
		return err
	}
	if strings.HasSuffix(key, "/"+keep) && strings.HasPrefix(key, Files) { // 빈 폴더 만들기
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<10))
		if err = os.MkdirAll(strings.TrimSuffix(to, keep), 0o755); err != nil {
			return s.trouble(err)
		}
		w.Header().Set("ETag", etag(0, time.Unix(0, 0)))
		return nil
	}
	fresh := r.Header.Get("If-None-Match") == "*"
	st, e := os.Stat(to)
	if fresh && e == nil {
		return errPresent
	}
	if m := r.Header.Get("If-Match"); m != "" && (e != nil || m != etag(st.Size(), st.ModTime())) {
		return errPresent
	}
	if free, ok := s.free(); ok && want.size > free-spare {
		return errFull
	}
	dir, err := s.inbox(key)
	if err != nil {
		return err
	}
	got, err := s.receive(dir, r.Body, want)
	if err != nil {
		return err
	}
	info, err := s.place(got.temp, key, takenAt(r), fresh)
	if err != nil {
		os.Remove(got.temp)
		return err
	}
	w.Header().Set("ETag", etag(info.Size(), info.ModTime()))
	w.Header().Set("X-Amz-Checksum-Sha256", got.digest())
	return nil
}

const spare = 200 << 20 // 드라이브를 끝까지 채우지 않는다

func (s *Server) copyObject(w http.ResponseWriter, r *http.Request, key string) error {
	from, err := url.PathUnescape(strings.TrimPrefix(r.Header.Get("X-Amz-Copy-Source"), "/"))
	if err != nil {
		return errName
	}
	bucket, src, _ := strings.Cut(from, "/")
	if bucket != Bucket {
		return errNotBucket
	}
	info, err := s.copyFile(clean(src), key)
	if err != nil {
		return err
	}
	writeXML(w, struct {
		XMLName            xml.Name `xml:"CopyObjectResult"`
		Space              string   `xml:"xmlns,attr"`
		LastModified, ETag string
	}{Space: xmlSpace, LastModified: info.ModTime().UTC().Format(timeForm), ETag: etag(info.Size(), info.ModTime())})
	return nil
}

func writeXML(w http.ResponseWriter, v any) {
	body, err := xml.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	_, _ = w.Write(append([]byte(xml.Header), body...))
}

// refuse 는 오류를 S3 의 말투로 알린다.
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, err error) {
	e := asS3(err)
	if e.Status >= 500 || e.Status == http.StatusBadRequest {
		s.log("앱 서버: %s %s → %v", r.Method, r.URL.Path, err)
	}
	if errors.Is(err, errShort) { // 받다 만 연결은 다시 쓰지 않는다
		w.Header().Set("Connection", "close")
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(e.Status)
	if r.Method != http.MethodHead {
		body, _ := xml.Marshal(struct {
			XMLName       xml.Name `xml:"Error"`
			Code, Message string
		}{Code: e.Code, Message: e.Text})
		_, _ = w.Write(append([]byte(xml.Header), body...))
	}
}
