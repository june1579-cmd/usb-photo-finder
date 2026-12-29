package library

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // 설치할 것 없이 사진 앱의 목록을 읽는다

	"movebox/internal/apple"
)

// row 는 사진 앱의 목록에 적힌 한 줄이다.
type row struct {
	taken      time.Time
	wall       time.Time
	trashed    bool
	hidden     bool
	screenshot bool
	length     time.Duration
	original   string
	added      time.Time
	uuid       string
	tried      int64
	adjusted   bool
}

const listLimit = 4 << 30

// readList 는 사진 앱의 목록을 잠시 내려받아 읽는다. 폴더 → 파일 이름(소문자) → 줄.
// 아이폰은 충전하는 동안 사진을 정리하느라 이 목록을 고쳐 쓰곤 한다. 받는 사이에 바뀌었으면 다시 받는다.
func readList(a *apple.AFC, temp string, progress Progress) (rows map[string]map[string]row, err error) {
	for try := 1; ; try++ {
		before, e1 := a.Stat(photoData + "/Photos.sqlite")
		rows, err = copyList(a, temp, progress)
		after, e2 := a.Stat(photoData + "/Photos.sqlite")
		if a.Err() != nil || e1 != nil || e2 != nil || try == 3 || (err == nil && before == after) {
			return rows, err
		}
	}
}

func copyList(a *apple.AFC, temp string, progress Progress) (map[string]map[string]row, error) {
	dir, err := os.MkdirTemp(temp, "list")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	db := filepath.Join(dir, "Photos.sqlite")
	for _, suffix := range []string{"", "-wal"} { // -wal 은 아직 본문에 합쳐지지 않은 최근 내용
		f, err := os.Create(db + suffix)
		if err != nil {
			return nil, err
		}
		err = a.ReadFile(photoData+"/Photos.sqlite"+suffix, listLimit, f, func(done, total int64) {
			if suffix == "" {
				progress("list", done, total)
			}
		})
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			if suffix == "-wal" && apple.IsMissing(err) {
				os.Remove(db + suffix)
				continue
			}
			return nil, err
		}
	}
	return parseList(db)
}

func parseList(file string) (map[string]map[string]row, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(file)+"?_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	table := "ZASSET"
	have, err := columns(db, table)
	if err != nil {
		return nil, err
	}
	if len(have) == 0 { // iOS 13 까지의 이름
		table = "ZGENERICASSET"
		if have, err = columns(db, table); err != nil {
			return nil, err
		}
	}
	if !have["ZDIRECTORY"] || !have["ZFILENAME"] || !have["ZDATECREATED"] {
		return nil, errors.New("사진 앱의 목록 형식을 알 수 없음")
	}
	more, err := columns(db, "ZADDITIONALASSETATTRIBUTES")
	if err != nil {
		return nil, err
	}
	pick := func(have map[string]bool, prefix, name string) string {
		if have[name] {
			return prefix + name
		}
		return "NULL"
	}
	join := ""
	if more["ZASSET"] {
		join = " LEFT JOIN ZADDITIONALASSETATTRIBUTES b ON b.ZASSET = a.Z_PK"
	} else {
		more = nil
	}
	mark := "ZADJUSTMENTSSTATE"
	if !have[mark] { // iOS 15 까지의 이름
		mark = "ZHASADJUSTMENTS"
	}
	query := fmt.Sprintf("SELECT a.ZDIRECTORY, a.ZFILENAME, a.ZDATECREATED, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s FROM %s a%s WHERE a.ZFILENAME IS NOT NULL",
		pick(have, "a.", "ZTRASHEDSTATE"), pick(have, "a.", "ZHIDDEN"), pick(have, "a.", "ZKINDSUBTYPE"), pick(have, "a.", "ZDURATION"),
		pick(more, "b.", "ZTIMEZONEOFFSET"), pick(more, "b.", "ZORIGINALFILENAME"), pick(have, "a.", "ZADDEDDATE"), pick(have, "a.", "ZUUID"), pick(more, "b.", "ZPTPTRASHEDSTATE"), pick(have, "a.", mark), table, join)
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]row{}
	for rows.Next() {
		var dir, name, original, uuid sql.NullString
		var created, length, zone, added sql.NullFloat64
		var trashed, hidden, sub, tried, adjusted sql.NullInt64
		if err = rows.Scan(&dir, &name, &created, &trashed, &hidden, &sub, &length, &zone, &original, &added, &uuid, &tried, &adjusted); err != nil {
			return nil, err
		}
		if !dir.Valid || dir.String == "" {
			continue
		}
		r := row{trashed: trashed.Int64 != 0, hidden: hidden.Int64 != 0, screenshot: sub.Int64 == 10, original: original.String, uuid: strings.ToUpper(uuid.String), tried: tried.Int64, adjusted: adjusted.Int64 != 0}
		if length.Valid && length.Float64 > 0 && length.Float64 < 1e7 {
			r.length = time.Duration(length.Float64 * float64(time.Second))
		}
		if created.Valid && created.Float64 > -3e9 && created.Float64 < 3e9 { // Apple 은 2001년 1월 1일부터 센다
			r.taken = time.UnixMilli(int64((created.Float64 + 978307200) * 1000))
			r.wall = wallOf(r.taken)
			if zone.Valid && zone.Float64 >= -14*3600 && zone.Float64 <= 14*3600 { // 여행지에서 찍은 사진은 그곳의 날짜로 정리한다
				r.wall = r.taken.UTC().Add(time.Duration(zone.Float64) * time.Second).Truncate(time.Second)
			}
		}
		if added.Valid && added.Float64 > 0 && added.Float64 < 3e9 {
			r.added = time.UnixMilli(int64((added.Float64 + 978307200) * 1000))
		}
		d := "/" + strings.Trim(dir.String, "/")
		if out[d] == nil {
			out[d] = map[string]row{}
		}
		out[d][strings.ToLower(name.String)] = r
	}
	return out, rows.Err()
}

func columns(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query("SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if err = rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}
