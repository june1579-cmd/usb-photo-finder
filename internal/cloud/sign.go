package cloud

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// S3 방식의 서명(AWS Signature Version 4)을 확인한다. 열쇠의 비밀 글자는 한 번도 네트워크를 지나지 않는다.
// 머리글(Authorization)에 적는 방식과 주소 뒤에 붙이는 방식(미리 서명한 주소)을 모두 받는다.

const (
	algorithm = "AWS4-HMAC-SHA256"
	stampForm = "20060102T150405Z"
	unsigned  = "UNSIGNED-PAYLOAD"
	maxSkew   = time.Hour // PC 와 아이폰의 시계가 조금 달라도 받아 준다
	maxValid  = 7 * 24 * time.Hour
)

// s3Error 는 S3 방식의 오류다.
type s3Error struct {
	Status int
	Code   string
	Text   string
}

func (e *s3Error) Error() string { return e.Code + " " + e.Text }

var (
	errDenied    = &s3Error{http.StatusForbidden, "AccessDenied", "서명이 필요합니다"}
	errNoKey     = &s3Error{http.StatusForbidden, "InvalidAccessKeyId", "모르는 열쇠입니다"}
	errSignature = &s3Error{http.StatusForbidden, "SignatureDoesNotMatch", "서명이 맞지 않습니다"}
	errSkewed    = &s3Error{http.StatusForbidden, "RequestTimeTooSkewed", "시계가 너무 다릅니다"}
	errExpired   = &s3Error{http.StatusForbidden, "AccessDenied", "주소의 기한이 지났습니다"}
	errMissing   = &s3Error{http.StatusNotFound, "NoSuchKey", "그런 파일이 없습니다"}
	errNotBucket = &s3Error{http.StatusNotFound, "NoSuchBucket", "그런 보관함이 없습니다"}
	errName      = &s3Error{http.StatusBadRequest, "InvalidArgument", "쓸 수 없는 이름입니다"}
	errPresent   = &s3Error{http.StatusPreconditionFailed, "PreconditionFailed", "이미 있습니다"}
	errDigest    = &s3Error{http.StatusBadRequest, "BadDigest", "받은 내용이 보낸 것과 다릅니다"}
	errShort     = &s3Error{http.StatusBadRequest, "IncompleteBody", "끝까지 오지 않았습니다"}
	errFull      = &s3Error{http.StatusInsufficientStorage, "QuotaExceeded", "드라이브에 자리가 없습니다"}
	errAway      = &s3Error{http.StatusServiceUnavailable, "ServiceUnavailable", "저장할 드라이브가 연결되어 있지 않습니다"}
	errBusy      = &s3Error{http.StatusServiceUnavailable, "SlowDown", "PC 가 케이블로 옮기는 중입니다"}
	errUpload    = &s3Error{http.StatusNotFound, "NoSuchUpload", "그런 올리기가 없습니다"}
	errPart      = &s3Error{http.StatusBadRequest, "InvalidPart", "빠진 조각이 있습니다"}
	errNever     = &s3Error{http.StatusNotImplemented, "NotImplemented", "쓰지 않는 기능입니다"}
)

func asS3(err error) *s3Error {
	var e *s3Error
	if errors.As(err, &e) {
		return e
	}
	return &s3Error{http.StatusInternalServerError, "InternalError", err.Error()}
}

// escape 는 서명에 쓰는 글자 바꾸기다. 영문, 숫자와 -_.~ 만 그대로 둔다.
func escape(s string, slash bool) string {
	const digits = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s) + len(s)/2)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '~', c == '/' && !slash:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(digits[c>>4])
			b.WriteByte(digits[c&15])
		}
	}
	return b.String()
}

func mac(key []byte, text string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(text))
	return h.Sum(nil)
}

func canonicalQuery(q url.Values) string {
	var parts []string
	for k, vs := range q {
		if k == "X-Amz-Signature" {
			continue
		}
		for _, v := range vs {
			parts = append(parts, escape(k, true)+"="+escape(v, true))
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, "&")
}

// signature 는 요청 하나의 서명이다. scope 는 "날짜/지역/s3/aws4_request" 다.
func signature(r *http.Request, signed []string, payload, stamp, scope, secret string) string {
	var b strings.Builder
	b.WriteString(r.Method + "\n" + escape(r.URL.Path, false) + "\n" + canonicalQuery(r.URL.Query()) + "\n")
	for _, h := range signed {
		v := r.Header.Values(h)
		if h == "host" {
			v = []string{r.Host}
		} else if h == "content-length" && len(v) == 0 {
			v = []string{strconv.FormatInt(r.ContentLength, 10)}
		}
		for i := range v {
			v[i] = strings.Join(strings.Fields(v[i]), " ")
		}
		b.WriteString(h + ":" + strings.Join(v, ",") + "\n")
	}
	b.WriteString("\n" + strings.Join(signed, ";") + "\n" + payload)
	sum := sha256.Sum256([]byte(b.String()))
	key := []byte("AWS4" + secret)
	for _, part := range strings.Split(scope, "/") {
		key = mac(key, part)
	}
	return hex.EncodeToString(mac(key, algorithm+"\n"+stamp+"\n"+scope+"\n"+hex.EncodeToString(sum[:])))
}

// verify 는 요청의 서명을 확인하고 열쇠의 이름을 돌려준다. secret 은 열쇠의 비밀 글자를 찾아 준다.
func verify(r *http.Request, now time.Time, secret func(id string) (string, bool)) (id string, err error) {
	q := r.URL.Query()
	var credential, signedList, given, stamp, payload string
	valid := maxSkew
	presigned := q.Get("X-Amz-Signature") != ""
	if presigned {
		if q.Get("X-Amz-Algorithm") != algorithm {
			return "", errDenied
		}
		credential, signedList, given, stamp = q.Get("X-Amz-Credential"), q.Get("X-Amz-SignedHeaders"), q.Get("X-Amz-Signature"), q.Get("X-Amz-Date")
		n, err := strconv.Atoi(q.Get("X-Amz-Expires"))
		if err != nil || n <= 0 || time.Duration(n)*time.Second > maxValid {
			return "", errDenied
		}
		valid, payload = time.Duration(n)*time.Second, unsigned
	} else {
		text, ok := strings.CutPrefix(r.Header.Get("Authorization"), algorithm)
		if !ok {
			return "", errDenied
		}
		for _, part := range strings.Split(text, ",") {
			k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
			switch k {
			case "Credential":
				credential = v
			case "SignedHeaders":
				signedList = v
			case "Signature":
				given = v
			}
		}
		stamp = r.Header.Get("X-Amz-Date")
		if payload = r.Header.Get("X-Amz-Content-Sha256"); payload == "" {
			return "", errDenied
		}
	}
	id, scope, _ := strings.Cut(credential, "/")
	parts := strings.Split(scope, "/")
	at, err := time.Parse(stampForm, stamp)
	if err != nil || len(parts) != 4 || parts[0] != at.Format("20060102") || parts[2] != "s3" || parts[3] != "aws4_request" {
		return "", errDenied
	}
	signed := strings.Split(signedList, ";")
	if !slices.Contains(signed, "host") || !slices.IsSorted(signed) {
		return "", errDenied
	}
	key, ok := secret(id)
	if !ok {
		return "", errNoKey
	}
	if !hmac.Equal([]byte(signature(r, signed, payload, stamp, scope, key)), []byte(given)) {
		return "", errSignature
	}
	if late := now.Sub(at); late < -maxSkew || late > valid { // 서명이 맞는 것만 시계를 따진다
		if presigned && late > valid {
			return "", errExpired
		}
		return "", errSkewed
	}
	return id, nil
}

// Sign 은 요청에 서명을 적는다. 시험과 PC 안에서 쓴다.
func Sign(r *http.Request, id, secret, payload string, now time.Time) {
	stamp := now.UTC().Format(stampForm)
	r.Header.Set("X-Amz-Date", stamp)
	r.Header.Set("X-Amz-Content-Sha256", payload)
	if r.Host == "" {
		r.Host = r.URL.Host
	}
	signed := []string{"host", "x-amz-content-sha256", "x-amz-date"}
	scope := stamp[:8] + "/us-east-1/s3/aws4_request"
	r.Header.Set("Authorization", algorithm+" Credential="+id+"/"+scope+", SignedHeaders="+strings.Join(signed, ";")+", Signature="+signature(r, signed, payload, stamp, scope, secret))
}
