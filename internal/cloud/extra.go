package cloud

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path"
	"strings"

	"movebox/internal/drive"
	"movebox/internal/preview"
)

const trash = Inner + "trash/"

// loose 는 앱이 통째로 옮기거나 지워도 되는 것인지 본다: 파일 보관함과 휴지통 안에 든 것. 사진 폴더와 기록장은 건드리지 못한다.
func loose(key string) bool {
	for _, area := range []string{Files, trash} {
		if rest, ok := strings.CutPrefix(key, area); ok && strings.Trim(rest, "/") != "" {
			return true
		}
	}
	return false
}

// 웹하드에는 없고 PC 라서 할 수 있는 일들. 서명은 이미 확인했다.
func (s *Server) extras() *http.ServeMux {
	mux := http.NewServeMux()
	handle := func(pattern string, f func(w http.ResponseWriter, r *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := f(w, r); err != nil {
				s.refuse(w, r, err)
			}
		})
	}
	read := func(r *http.Request, into any) error {
		if json.NewDecoder(http.MaxBytesReader(nil, r.Body, 8<<20)).Decode(into) != nil {
			return errName
		}
		return nil
	}

	handle("GET /x/info", func(w http.ResponseWriter, r *http.Request) error {
		total, free := s.host.Space()
		s.mu.RLock()
		outside, port := s.outside, s.port
		s.mu.RUnlock()
		at := []string{}
		for _, a := range Addresses() {
			at = append(at, net.JoinHostPort(a, itoa(port)))
		}
		ready, waiting := s.index.progress()
		reply(w, map[string]any{"name": s.host.Name(), "version": s.host.Version(), "id": s.keys.server(), "total": total, "free": free, "outside": outside, "at": at,
			"indexed": ready, "waiting": waiting, "backup": s.host.Backup(BackupAsk{}), "moving": s.held.Load(), "signed": s.host.Signed(s.keys.phone(r.Header.Get("X-Movebox-Device")))})
		return nil
	})

	handle("GET /x/thumb", func(w http.ResponseWriter, r *http.Request) error {
		key := clean(r.URL.Query().Get("key"))
		if strings.HasPrefix(key, Drive) {
			return s.driveTile(w, key)
		}
		f, st, err := s.open(key)
		if err != nil {
			return err
		}
		defer f.Close()
		b, err := preview.Tile(path.Base(key), f, st.Size())
		if err != nil {
			return errMissing
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		_, _ = w.Write(b)
		return nil
	})

	handle("POST /x/move", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ From, To string }
		if err := read(r, &in); err != nil {
			return err
		}
		from, to := clean(in.From), clean(in.To)
		if !loose(from) || !loose(to) {
			return errName
		}
		if err := s.move(from, to); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})

	handle("POST /x/drop", func(w http.ResponseWriter, r *http.Request) error { // 폴더를 통째로 지운다. 파일 보관함과 휴지통 안에서만
		var in struct{ Prefix string }
		if err := read(r, &in); err != nil {
			return err
		}
		key := clean(in.Prefix)
		if !strings.HasSuffix(key, "/") || !loose(key) && key != trash {
			return errName
		}
		at, err := s.where().path(key)
		if err != nil {
			return err
		}
		if err = os.RemoveAll(at); err != nil {
			return s.trouble(err)
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})

	// 드라이브에서 다시 읽어 검사값을 센다. 앱은 이것이 아이폰의 원본과 같을 때만 아이폰에서 지운다.
	handle("POST /x/sum", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Keys []string }
		if err := read(r, &in); err != nil {
			return err
		}
		type line struct {
			Key  string `json:"k"`
			Size int64  `json:"n"`
			Sum  string `json:"h"`
		}
		out := []line{}
		for _, k := range in.Keys {
			l := line{Key: k}
			if at, err := s.where().path(k); err == nil {
				if st, err := os.Stat(at); err == nil && st.Mode().IsRegular() {
					h := sha256.New()
					if err := drive.ReadBack(at, 0, st.Size(), h); err == nil {
						l.Size, l.Sum = st.Size(), hex.EncodeToString(h.Sum(nil))
					} else {
						s.log("앱 서버: 다시 읽지 못함 %s: %v", k, err)
					}
				}
			}
			if r.Context().Err() != nil {
				return errors.New("앱이 기다리지 않음")
			}
			out = append(out, l)
		}
		reply(w, out)
		return nil
	})

	handle("GET /x/news", func(w http.ResponseWriter, r *http.Request) error { // 앱이 열려 있는 동안 몇 초마다 묻는 짧은 소식
		ready, waiting := s.index.progress()
		reply(w, map[string]any{"inbox": s.outbox.left(r.Header.Get("X-Movebox-Device")), "moving": s.held.Load(), "indexed": ready, "waiting": waiting, "away": s.away(), "signed": s.host.Signed(s.keys.phone(r.Header.Get("X-Movebox-Device")))})
		return nil
	})
	handle("GET /x/drive", s.drivePage)
	handle("GET /x/inbox", s.inboxList)
	handle("POST /x/inbox", s.inboxTold)

	handle("GET /x/share", func(w http.ResponseWriter, r *http.Request) error { reply(w, s.shares.list()); return nil })
	handle("POST /x/share", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Title string
			Items []ShareItem
			Days  int
			Drop  string
		}
		if err := read(r, &in); err != nil {
			return err
		}
		if in.Drop != "" {
			if err := s.shares.drop(in.Drop); err != nil {
				return err
			}
			reply(w, map[string]bool{"ok": true})
			return nil
		}
		for i := range in.Items {
			it := &in.Items[i]
			it.Key = clean(it.Key)
			at, err := s.where().path(it.Key)
			if err != nil || strings.HasPrefix(it.Key, Inner) || strings.HasPrefix(it.Key, People) {
				return errName
			}
			st, err := os.Stat(at)
			if err != nil || !st.Mode().IsRegular() {
				return errMissing
			}
			if it.Size = st.Size(); it.Name == "" {
				it.Name = path.Base(it.Key)
			}
		}
		if len(in.Items) == 0 || len(in.Items) > 2000 || in.Days < 1 || in.Days > 365 {
			return errName
		}
		sh, err := s.shares.add(in.Title, in.Items, in.Days)
		if err != nil {
			return err
		}
		reply(w, map[string]any{"token": sh.Token, "path": "/s/" + sh.Token, "until": sh.Until})
		return nil
	})

	handle("GET /x/backup", func(w http.ResponseWriter, r *http.Request) error { reply(w, s.host.Backup(BackupAsk{})); return nil })
	handle("POST /x/backup", func(w http.ResponseWriter, r *http.Request) error {
		var in BackupAsk
		if err := read(r, &in); err != nil {
			return err
		}
		if in.Address = ""; nearby(r.RemoteAddr) {
			in.Address, _, _ = net.SplitHostPort(r.RemoteAddr)
		}
		reply(w, s.host.Backup(in))
		return nil
	})
	return mux
}
