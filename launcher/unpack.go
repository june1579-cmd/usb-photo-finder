package main

import (
	"archive/zip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// app 은 sort 의 프로그램 글(Python 과 화면). runtime.id 는 함께 써야 하는 실행 파일 묶음의 이름표다.
//
//go:embed all:app
var app embed.FS

//go:embed runtime.id
var runtimeID string

const gone = "프로그램 파일이 모자랍니다. sort 폴더에 든 것을 모두 함께 두셔야 합니다."

// prepare 는 실행에 필요한 파일이 없거나 판이 다르면 parts 폴더의 조각을 이어 붙여 푼다.
func prepare(home string, tell func(done, total int64)) error {
	run, want := filepath.Join(home, "runtime"), strings.TrimSpace(runtimeID)
	have := func(dir string) bool {
		b, err := os.ReadFile(filepath.Join(dir, "id.txt"))
		return err == nil && strings.TrimSpace(string(b)) == want
	}
	if have(run) {
		dropParts(home)
		return nil
	}
	names, _ := filepath.Glob(filepath.Join(home, "parts", want+".*"))
	sort.Strings(names)
	if len(names) == 0 {
		return errors.New(gone)
	}
	r, err := join(names)
	if err != nil {
		return err
	}
	defer r.Close()
	z, err := zip.NewReader(r, r.size)
	if err != nil {
		return errors.New(gone + "\n(" + err.Error() + ")")
	}
	var total, done int64
	for _, f := range z.File {
		total += int64(f.UncompressedSize64)
	}
	fresh := filepath.Join(home, "runtime.new")
	if err = os.RemoveAll(fresh); err != nil {
		return err
	}
	last := time.Now()
	buf := make([]byte, 1<<20)
	for _, f := range z.File {
		if !filepath.IsLocal(f.Name) {
			return errors.New("묶음이 이상합니다: " + f.Name)
		}
		to := filepath.Join(fresh, filepath.FromSlash(f.Name))
		if err = os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return why(err)
		}
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return why(err)
		}
		out, err := os.Create(to)
		if err != nil {
			return why(err)
		}
		for {
			n, e := in.Read(buf)
			if n > 0 {
				if _, err = out.Write(buf[:n]); err != nil {
					break
				}
				if done += int64(n); time.Since(last) > 120*time.Millisecond {
					last = time.Now()
					tell(done, total)
				}
			}
			if e == io.EOF {
				break
			}
			if e != nil {
				err = e
				break
			}
		}
		if e := out.Close(); err == nil {
			err = e
		}
		in.Close()
		if err != nil {
			return why(err)
		}
	}
	tell(total, total)
	if !have(fresh) {
		return errors.New("묶음이 이 프로그램과 맞지 않습니다")
	}
	old := filepath.Join(home, "runtime.old")
	_ = os.RemoveAll(old)
	if err = os.Rename(run, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return why(err)
	}
	for i := 0; ; i++ { // 백신이 막 푼 파일을 들여다보는 동안에는 이름을 못 바꾼다
		if err = os.Rename(fresh, run); err == nil {
			break
		}
		if i > 40 {
			return why(err)
		}
		time.Sleep(250 * time.Millisecond)
	}
	r.Close()
	_ = os.RemoveAll(old)
	dropParts(home)
	return nil
}

var partName = regexp.MustCompile(`^rt-[0-9a-f]{10}\.\d{3}$`)

// dropParts 는 다 풀고 남은 조각만 지운다. 그 폴더에 다른 파일이 있으면 그 파일과 폴더는 남는다.
func dropParts(home string) {
	dir := filepath.Join(home, "parts")
	names, _ := os.ReadDir(dir)
	for _, n := range names {
		if partName.MatchString(n.Name()) {
			_ = os.Remove(filepath.Join(dir, n.Name()))
		}
	}
	_ = os.Remove(dir) // 비어 있을 때만 지워진다
}

func why(err error) error {
	return fmt.Errorf("실행에 필요한 파일을 풀지 못했습니다. 드라이브에 1.5GB 넘게 남아 있는지 확인해 주세요.\n(%w)", err)
}

// putApp 은 exe 안의 프로그램 글을 runtime\app\<내용 번호> 에 꺼내 둔다. exe 만 바꾸면 새 판이 된다.
func putApp(run string) (string, error) {
	h := sha256.New()
	var names []string
	_ = fs.WalkDir(app, "app", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, p)
		}
		return err
	})
	for _, n := range names {
		b, _ := app.ReadFile(n)
		fmt.Fprintf(h, "%s %d\n", n, len(b))
		h.Write(b)
	}
	base := filepath.Join(run, "app")
	dir := filepath.Join(base, hex.EncodeToString(h.Sum(nil))[:12])
	if _, err := os.Stat(filepath.Join(dir, "ok")); err == nil {
		return dir, nil
	}
	_ = os.RemoveAll(base)
	for _, n := range names {
		b, _ := app.ReadFile(n)
		to := filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(n, "app/")))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(to, b, 0o644); err != nil {
			return "", err
		}
	}
	return dir, os.WriteFile(filepath.Join(dir, "ok"), nil, 0o644)
}

// parts 는 나뉜 조각들을 하나의 파일처럼 읽는다.
type parts struct {
	files []*os.File
	at    []int64
	size  int64
}

func join(names []string) (*parts, error) {
	p := &parts{}
	for _, n := range names {
		f, err := os.Open(n)
		if err != nil {
			p.Close()
			return nil, err
		}
		s, err := f.Stat()
		if err != nil {
			p.Close()
			return nil, err
		}
		p.files, p.at = append(p.files, f), append(p.at, p.size)
		p.size += s.Size()
	}
	return p, nil
}

func (p *parts) ReadAt(b []byte, off int64) (int, error) {
	n := 0
	for n < len(b) {
		if off >= p.size {
			return n, io.EOF
		}
		i := sort.Search(len(p.at), func(i int) bool { return p.at[i] > off }) - 1
		end := p.size
		if i+1 < len(p.at) {
			end = p.at[i+1]
		}
		k, err := p.files[i].ReadAt(b[n:n+int(min(int64(len(b)-n), end-off))], off-p.at[i])
		n += k
		off += int64(k)
		if err != nil && err != io.EOF {
			return n, err
		}
		if k == 0 {
			return n, io.ErrUnexpectedEOF
		}
	}
	return n, nil
}

func (p *parts) Close() {
	for _, f := range p.files {
		_ = f.Close()
	}
}
