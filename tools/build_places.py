"""GeoNames(CC-BY 4.0) 자료로 오프라인 지역 이름 표 만들기.
국내: 읍·면·동(ADM3) 중심점 + 한글 '시도 시군구 동'
해외: 인구 1만5천 이상 도시 + 한글 이름(있으면)
"""
import gzip, re, sys, os
H = re.compile("[가-힣]")
src = sys.argv[1] if len(sys.argv) > 1 else "/tmp/geo"
out = os.path.join(os.path.dirname(__file__), "..", "photofinder", "data")

def ko(alt):
    for n in alt.split(","):
        if H.search(n):
            return n
    return None

rows = [l.rstrip("\n").split("\t") for l in open(f"{src}/KR.txt", encoding="utf-8")]
a1, a2 = {}, {}
for r in rows:
    if r[6] == "A" and r[7] == "ADM1":
        a1[r[10]] = ko(r[3]) or r[1]
    if r[6] == "A" and r[7] == "ADM2":
        a2[(r[10], r[11])] = ko(r[3]) or r[1]
short = {"서울특별시": "서울", "부산광역시": "부산", "대구광역시": "대구", "인천광역시": "인천", "광주광역시": "광주",
         "대전광역시": "대전", "울산광역시": "울산", "세종특별자치시": "세종", "제주특별자치도": "제주", "전라북도": "전북", "전북특별자치도": "전북",
         "강원특별자치도": "강원"}
n = 0
with gzip.open(f"{out}/places_kr.tsv.gz", "wt", encoding="utf-8") as f:
    for r in rows:
        if r[6] == "A" and r[7] == "ADM3":
            name = ko(r[3])
            if not name:
                continue
            p1 = short.get(a1.get(r[10], ""), a1.get(r[10], ""))
            p2 = a2.get((r[10], r[11]), "")
            label = " ".join(x for x in (p1, p2, name) if x)
            f.write(f"{float(r[4]):.5f}\t{float(r[5]):.5f}\t{label}\n")
            n += 1
print("kr", n)
country_ko = {"JP": "일본", "CN": "중국", "TW": "대만", "HK": "홍콩", "MO": "마카오", "US": "미국", "CA": "캐나다",
              "TH": "태국", "VN": "베트남", "PH": "필리핀", "ID": "인도네시아", "MY": "말레이시아", "SG": "싱가포르",
              "AU": "호주", "NZ": "뉴질랜드", "FR": "프랑스", "DE": "독일", "GB": "영국", "IT": "이탈리아", "ES": "스페인",
              "PT": "포르투갈", "MX": "멕시코", "BR": "브라질", "PE": "페루", "LK": "스리랑카", "MV": "몰디브", "IN": "인도",
              "KH": "캄보디아", "LA": "라오스", "MN": "몽골", "RU": "러시아", "TR": "튀르키예", "AE": "아랍에미리트",
              "CH": "스위스", "AT": "오스트리아", "NL": "네덜란드", "GR": "그리스", "CZ": "체코", "HU": "헝가리",
              "MA": "모로코", "ZA": "남아공", "KR": "한국", "KP": "북한", "GU": "괌", "MP": "사이판", "FJ": "피지",
              "CR": "코스타리카", "NI": "니카라과", "EC": "에콰도르", "CL": "칠레", "AR": "아르헨티나", "NP": "네팔"}
m = 0
with gzip.open(f"{out}/places_world.tsv.gz", "wt", encoding="utf-8") as f:
    for l in open(f"{src}/cities15000.txt", encoding="utf-8"):
        r = l.rstrip("\n").split("\t")
        if r[8] == "KR":
            continue
        c = country_ko.get(r[8], r[8])
        f.write(f"{float(r[4]):.4f}\t{float(r[5]):.4f}\t{c} {ko(r[3]) or r[1]}\n")
        m += 1
print("world", m)
