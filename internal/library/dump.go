package library

import (
	"database/sql"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"movebox/internal/apple"
)

// Dump 는 지워지지 않는 사진의 까닭을 찾기 위해 사진 앱의 목록에 적힌 상태를 그대로 적는다. 읽기만 한다.
func Dump(a *apple.AFC, temp string, w io.Writer) error {
	dir, err := os.MkdirTemp(temp, "dump")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "Photos.sqlite")
	for _, suffix := range []string{"", "-wal"} {
		f, err := os.Create(file + suffix)
		if err != nil {
			return err
		}
		err = a.ReadFile(photoData+"/Photos.sqlite"+suffix, listLimit, f, func(int64, int64) {})
		f.Close()
		if err != nil {
			os.Remove(file + suffix)
			if suffix == "" {
				return err
			}
		}
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(file)+"?_pragma=busy_timeout(2000)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	show := func(title, table, from string) {
		have, err := columns(db, table)
		var pick []string
		for _, c := range slices.Sorted(maps.Keys(have)) {
			if telling.MatchString(c) && !private.MatchString(c) {
				pick = append(pick, c)
			}
		}
		fmt.Fprintf(w, "#### %s (%v)\n%s\n", title, err, strings.Join(pick, "|"))
		if len(pick) == 0 {
			return
		}
		rows, err := db.Query("SELECT " + strings.Join(pick, ",") + " FROM " + table + " " + from)
		if err != nil {
			fmt.Fprintln(w, "못 읽음", err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			cells := make([]sql.NullString, len(pick))
			to := make([]any, len(pick))
			for i := range cells {
				to[i] = &cells[i]
			}
			if rows.Scan(to...) != nil {
				continue
			}
			line := make([]string, len(pick))
			for i, c := range cells {
				line[i] = c.String
			}
			fmt.Fprintln(w, strings.Join(line, "|"))
		}
	}
	show("사진", "ZASSET", "ORDER BY ZDATECREATED DESC")
	show("덧붙은 것", "ZADDITIONALASSETATTRIBUTES", "ORDER BY ZASSET")
	show("자료", "ZINTERNALRESOURCE", "ORDER BY ZASSET, ZRESOURCETYPE")
	return nil
}

// 상태를 알려 주는 칸만 적고, 장소나 사람처럼 사사로운 칸은 적지 않는다.
var (
	telling = regexp.MustCompile(`PTP|TRASH|STATE|TYPE|KIND|DATE$|FILENAME|DIRECTORY|AVAILAB|SIZE$|LENGTH$|CHOICE|VERSION|RECIPE|CLASS|ADJUST|COMPLETE|HIDDEN|DURATION|INDEX$|UTI|IMPORTEDBY|PLAYBACK|^Z_PK$|^ZASSET$|SCOPE|FILEID|DEFERRED|TIMEZONE|EXIFTIME`)
	private = regexp.MustCompile(`LATITUDE|LONGITUDE|LOCATION|DESCRIPTION|TITLE|PERSON|COMMENT|CAPTION|FACE|SUGGEST|MOMENT|HIGHLIGHT|ANALYSIS|DATA$|BLOB`)
)
