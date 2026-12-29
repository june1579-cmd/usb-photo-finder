package fakephone

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gen2brain/h265/heic"
	_ "modernc.org/sqlite"
)

// Shot 은 가짜 아이폰에 넣을 사진이나 동영상 하나다.
type Shot struct {
	Dir     string // 100APPLE
	Name    string // IMG_0001.HEIC
	Size    int
	Taken   time.Time
	Zone    int // 찍은 곳의 시간대(초)
	Video   bool
	Screen  bool
	Seconds float64
	Live    int  // 라이브 포토 동영상의 크기
	Edited  int  // 편집한 결과의 크기
	Moving  int  // 편집한 라이브 포토의 동영상 크기
	Cover   int  // 편집한 동영상에 딸린 첫 장면 그림의 크기
	Once    bool // 편집 기록이 하나뿐이다. 둘이면 찍을 때의 기록(.AAE)이 DCIM 에도 있다
	Tried   int  // 케이블로 이미 지웠다고 적혀 있는 부분(ZPTPTRASHEDSTATE)
	Absent  bool // 사진 앱에는 있지만 PC 에는 보여 주지 않는다
	Trashed bool
	Hidden  bool
	NoRow   bool      // 사진 앱의 목록에 없음
	NoFile  bool      // 목록에만 있고 파일은 iCloud 에
	Where   string    // DCIM 밖의 자리(PhotoData/CPLAssets/group1). Name 은 그 안의 이름
	Origin  string    // 원래 이름
	Added   time.Time // 이 아이폰에 들어온 때. 비어 있으면 찍은 때
	Thumb   bool
	Real    bool // 속까지 진짜 HEIC. 사진 앱의 작은 사진이 없을 때를 시험한다
	Sparse  bool // 자리만 차지하는 빈 파일(화면을 시험할 때 디스크를 아낀다)
}

// Build 는 root 에 아이폰의 Media 폴더를 만든다. list 가 참이면 사진 앱의 목록도 만든다.
func Build(root string, shots []Shot, list bool) error {
	sparse := false
	file := func(rel string, size int, at time.Time) error {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		f, err := os.Create(p)
		if err != nil {
			return err
		}
		h := fnv.New64a()
		h.Write([]byte(rel))
		if sparse {
			_, _ = f.WriteString(rel)
			err = f.Truncate(int64(size))
		} else {
			_, err = io.CopyN(f, rand.New(rand.NewSource(int64(h.Sum64()))), int64(size))
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err == nil {
			err = os.Chtimes(p, at, at)
		}
		return err
	}
	for i, s := range shots {
		sparse = s.Sparse
		dir := s.Where
		if dir == "" {
			dir = "DCIM/" + s.Dir
		}
		base := strings.TrimSuffix(s.Name, path.Ext(s.Name))
		if !s.NoFile {
			if err := file(dir+"/"+s.Name, s.Size, s.Taken); err != nil {
				return err
			}
			if s.Real {
				if err := realPhoto(filepath.Join(root, filepath.FromSlash(dir), s.Name), i, s); err != nil {
					return err
				}
			}
			if s.Live > 0 {
				if err := file(dir+"/"+base+".MOV", s.Live, s.Taken); err != nil {
					return err
				}
			}
			if s.Edited > 0 {
				ext := ".heic"
				if s.Video {
					ext = ".mov"
				}
				where := "PhotoData/Mutations/" + dir + "/" + base + "/Adjustments/"
				for _, f := range []struct {
					name string
					size int
				}{{"FullSizeRender" + ext, s.Edited}, {"FullSizeRender.mov", s.Moving}, {"FullSizeRender.jpg", s.Cover}, {"Adjustments.plist", 300}} {
					if f.size > 0 {
						if err := file(where+f.name, f.size, s.Taken); err != nil {
							return err
						}
					}
				}
				if !s.Once {
					if err := file(dir+"/"+base+".AAE", 500, s.Taken); err != nil {
						return err
					}
				}
			}
		}
		if s.Thumb {
			if err := thumb(filepath.Join(root, "PhotoData", "Thumbnails", "V2", filepath.FromSlash(dir), s.Name, "5005.JPG"), i, s); err != nil {
				return err
			}
		}
	}
	_ = os.MkdirAll(filepath.Join(root, "DCIM", ".MISC"), 0o755)
	if !list {
		return nil
	}
	return photosList(root, shots)
}

func photosList(root string, shots []Shot) error {
	temp, err := os.MkdirTemp("", "photos")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	name := filepath.Join(temp, "Photos.sqlite")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(name)+"?_pragma=journal_mode(wal)&_pragma=wal_autocheckpoint(0)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	run := func(q string, args ...any) {
		if err == nil {
			_, err = db.Exec(q, args...)
		}
	}
	run(`CREATE TABLE ZASSET (Z_PK INTEGER PRIMARY KEY, Z_ENT INTEGER, Z_OPT INTEGER, ZHIDDEN INTEGER, ZFAVORITE INTEGER, ZKIND INTEGER, ZKINDSUBTYPE INTEGER,
		ZSAVEDASSETTYPE INTEGER, ZTRASHEDSTATE INTEGER, ZDATECREATED TIMESTAMP, ZADDEDDATE TIMESTAMP, ZDURATION FLOAT, ZDIRECTORY VARCHAR, ZFILENAME VARCHAR, ZUUID VARCHAR, ZADJUSTMENTSSTATE INTEGER)`)
	run(`CREATE TABLE ZADDITIONALASSETATTRIBUTES (Z_PK INTEGER PRIMARY KEY, ZASSET INTEGER, ZORIGINALFILESIZE INTEGER, ZTIMEZONEOFFSET INTEGER, ZTIMEZONENAME VARCHAR, ZORIGINALFILENAME VARCHAR, ZPTPTRASHEDSTATE INTEGER)`)
	flag := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	for i, s := range shots {
		if i == len(shots)/2 { // 절반은 본문에, 나머지는 아직 합쳐지지 않은 -wal 에 남긴다
			run("PRAGMA wal_checkpoint(TRUNCATE)")
		}
		if s.NoRow {
			continue
		}
		dir := s.Where
		if dir == "" {
			dir = "DCIM/" + s.Dir
		}
		sub := 0
		switch {
		case s.Live > 0:
			sub = 2
		case s.Screen:
			sub = 10
		case s.Video:
			sub = 100
		}
		origin := s.Origin
		if origin == "" {
			origin = s.Name
		}
		when := float64(s.Taken.UnixMilli())/1000 - 978307200
		added := when
		if !s.Added.IsZero() {
			added = float64(s.Added.UnixMilli())/1000 - 978307200
		}
		run("INSERT INTO ZASSET VALUES (?,3,1,?,0,?,?,3,?,?,?,?,?,?,?,?)", i+1, flag(s.Hidden), flag(s.Video), sub, flag(s.Trashed), when, added, s.Seconds, dir, s.Name, uuid(i), 2*flag(s.Edited > 0))
		run("INSERT INTO ZADDITIONALASSETATTRIBUTES VALUES (?,?,?,?,?,?,?)", i+1, i+1, s.Size, s.Zone, "Asia/Seoul", origin, s.Tried)
	}
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Join(root, "PhotoData"), 0o755); err != nil {
		return err
	}
	for _, suffix := range []string{"", "-wal"} { // 사진 앱이 쓰는 중인 것처럼, 닫지 않은 채 베낀다
		data, err := os.ReadFile(name + suffix)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(root, "PhotoData", "Photos.sqlite"+suffix), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// uuid 는 i 번째 사진의 고유 번호다.
func uuid(i int) string { return fmt.Sprintf("%08X-1A2B-4C3D-8E4F-%012X", 0xA0000000+i*7919, i+1) }

// thumb 은 사진 앱이 만들어 두는 작은 사진이다.
func thumb(name string, seed int, s Shot) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return jpeg.Encode(f, scene(seed, s), &jpeg.Options{Quality: 80})
}

// realPhoto 는 속까지 진짜인 HEIC 를 크기에 맞춰 적는다.
func realPhoto(name string, seed int, s Shot) error {
	var b bytes.Buffer
	if err := heic.Encode(&b, scene(seed, s)); err != nil {
		return err
	}
	if rest := s.Size - b.Len(); rest >= 8 {
		b.Write(append(binary.BigEndian.AppendUint32(nil, uint32(rest)), "free"...))
		b.Write(make([]byte, rest-8))
	}
	if err := os.WriteFile(name, b.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Chtimes(name, s.Taken, s.Taken)
}

// Scene 은 다른 가짜 휴대폰도 같은 그림을 쓰게 한다.
func Scene(seed int, screen bool) image.Image { return scene(seed, Shot{Screen: screen}) }

// scene 은 바다와 하늘 그림이다.
func scene(seed int, s Shot) image.Image {
	r := rand.New(rand.NewSource(int64(seed)*7919 + 13))
	w, h := 256, 192
	if s.Screen || r.Intn(3) == 0 {
		w, h = 192, 256
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	hour := float64(r.Intn(100)) / 100
	mix := func(a, b [3]float64, t float64) color.RGBA {
		return color.RGBA{uint8(a[0] + (b[0]-a[0])*t), uint8(a[1] + (b[1]-a[1])*t), uint8(a[2] + (b[2]-a[2])*t), 255}
	}
	skies := [][2][3]float64{{{86, 160, 214}, {206, 232, 244}}, {{52, 70, 128}, {250, 166, 120}}, {{120, 144, 156}, {214, 222, 224}}, {{24, 32, 66}, {112, 96, 140}}, {{250, 200, 150}, {255, 236, 200}}}
	seas := [][2][3]float64{{{40, 120, 140}, {14, 60, 90}}, {{70, 90, 120}, {30, 36, 70}}, {{110, 170, 170}, {40, 110, 120}}, {{200, 180, 140}, {170, 146, 104}}}
	sky, sea := skies[r.Intn(len(skies))], seas[r.Intn(len(seas))]
	line := int(float64(h) * (0.35 + 0.3*r.Float64()))
	sx, sy, sr := float64(w)*r.Float64(), float64(line)*(0.3+0.6*r.Float64()), 10+20*r.Float64()
	bx, bw, bh := float64(w)*(0.2+0.6*r.Float64()), 6+14*r.Float64(), 30+50*r.Float64()
	board := color.RGBA{uint8(120 + r.Intn(135)), uint8(80 + r.Intn(160)), uint8(60 + r.Intn(180)), 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var c color.RGBA
			if y < line {
				c = mix(sky[0], sky[1], float64(y)/float64(line))
				if d := math.Hypot(float64(x)-sx, float64(y)-sy); d < sr {
					c = color.RGBA{255, 244, 214, 255}
				}
			} else {
				wave := math.Sin(float64(x)/9+float64(y)/3+hour*9) * 0.08
				c = mix(sea[0], sea[1], math.Min(1, math.Max(0, float64(y-line)/float64(h-line)+wave)))
			}
			if dy := float64(y) - float64(line) - 10; math.Pow((float64(x)-bx-dy*0.3)/bw, 2)+math.Pow((dy-bh/2)/bh*1.6, 2) < 1 {
				c = board
			}
			if s.Screen {
				c = color.RGBA{246, 247, 249, 255}
				if row := y / 18; y > 24 && y%18 < 9 && x > 14 && x < 60+(row*37+seed*13)%110 {
					c = color.RGBA{190, 198, 206, 255}
				}
				if y < 16 {
					c = color.RGBA{40, 90, 160, 255}
				}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// Album 은 화면을 시험할 때 쓸 그럴듯한 사진첩이다.
func Album(n, months int) []Shot {
	r := rand.New(rand.NewSource(7))
	kst := 9 * 3600
	end := time.Date(2026, 12, 29, 6, 0, 0, 0, time.UTC)
	var out []Shot
	weights := make([]float64, months)
	var sum float64
	for i := range weights {
		weights[i] = 0.25 + r.Float64()*r.Float64()*2
		sum += weights[i]
	}
	num := 1
	for m := 0; m < months; m++ {
		first := end.AddDate(0, m-months+1, 0)
		k := int(weights[m] / sum * float64(n))
		for i := 0; i < k; i++ {
			at := time.Date(first.Year(), first.Month(), 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(float64(27*24*time.Hour) * float64(i) / float64(k)))
			if at.After(end) {
				break
			}
			s := Shot{Dir: fmt.Sprintf("%dAPPLE", 100+num/1000), Name: fmt.Sprintf("IMG_%04d.HEIC", num%10000), Size: 1400000 + r.Intn(1600000), Taken: at, Zone: kst, Thumb: true, Sparse: true}
			switch {
			case r.Intn(9) == 0:
				s.Name, s.Video, s.Seconds, s.Size = strings.Replace(s.Name, ".HEIC", ".MOV", 1), true, 4+r.Float64()*90, 8e6+r.Intn(60e6)
			case r.Intn(4) == 0:
				s.Live = 2e6
			case r.Intn(12) == 0:
				s.Edited = 1.8e6
			case r.Intn(20) == 0:
				s.Name, s.Screen, s.Size = strings.Replace(s.Name, ".HEIC", ".PNG", 1), true, 400000
			case r.Intn(60) == 0:
				s.Hidden = true
			case r.Intn(60) == 0:
				s.Thumb = false
			case r.Intn(25) == 0:
				s.Thumb, s.Real = false, true
			}
			num++
			out = append(out, s)
		}
	}
	return out
}

// Odd 는 케이블로 지우기 까다로운 것들이다: 받은 사진과 동영상, 첫 장면 그림이 딸린 편집한 동영상(own 개), PC 에 보여 주지 않는 사진(2개).
func Odd(at time.Time, own int) []Shot {
	var out []Shot
	add := func(s Shot) {
		n := len(out)
		s.Dir, s.Taken, s.Zone, s.Thumb, s.Sparse = "108APPLE", at.Add(time.Duration(n)*97*time.Minute), 9*3600, true, true
		s.Added = s.Taken.Add(29*time.Hour + 13*time.Second)
		s.Name = fmt.Sprintf("IMG_%04d%s", 8001+n, s.Name)
		out = append(out, s)
	}
	for i := range own {
		add(Shot{Name: ".MP4", Origin: fmt.Sprintf("바다 %d & 파도.mp4", i), Size: 9e6 + i, Video: true, Seconds: 7 + float64(i), Edited: 5e6 + i, Cover: 300000 + i, Once: true, Tried: []int{0, 11}[i%2]})
	}
	for i := range 4 {
		add(Shot{Name: ".JPG", Origin: fmt.Sprintf("KakaoTalk_%d.jpg", i), Size: 800000 + i, Tried: i % 2})
	}
	add(Shot{Name: ".MOV", Origin: "받은 영상.mov", Size: 7e6, Video: true, Seconds: 5, Edited: 4e6})
	add(Shot{Name: ".HEIC", Size: 1.2e6, Absent: true})
	add(Shot{Name: ".HEIC", Size: 1.3e6, Absent: true})
	return out
}
