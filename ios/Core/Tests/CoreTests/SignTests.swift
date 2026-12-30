import XCTest
@testable import Core

final class SignTests: XCTestCase {
    /// AWS 가 공개한 S3 서명 예제와 한 글자까지 같은지 본다.
    func testAmazonExample() {
        let s = Signer(id: "AKIAIOSFODNN7EXAMPLE", secret: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY")
        let at = Date(timeIntervalSince1970: 1369353600)
        let u = s.presign("GET", URL(string: "https://examplebucket.s3.amazonaws.com")!, "/test.txt", expires: 86400, now: at)
        XCTAssertTrue(u.absoluteString.hasSuffix("X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"), u.absoluteString)
        let r = s.request("GET", URL(string: "https://examplebucket.s3.amazonaws.com")!, "/", query: ["max-keys": "2", "prefix": "J"], payload: Signer.sha256(Data()), now: at)
        XCTAssertTrue(r.value(forHTTPHeaderField: "Authorization")!.hasSuffix("Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"))
    }

    func testNames() {
        let t: Int64 = 1_798_543_800_000 // 2026-12-29 11:30:00 UTC
        XCTAssertEqual(Names.shot(taken: t, zone: 0, name: "IMG_0001.HEIC"), "2026-12/20261229_113000_IMG_0001")
        XCTAssertEqual(Names.shot(taken: t, zone: 9 * 3600, name: "IMG_0001.HEIC", turn: 2), "2026-12/20261229_203000_IMG_0001 (2)")
        XCTAssertEqual(Names.shot(taken: t, zone: 0, name: "20261229_113000.jpg"), "2026-12/20261229_113000")
        XCTAssertEqual(Names.shot(taken: -1, zone: 0, name: "a?b:.JPG"), "1969-12/19691231_235959_a_b_")
        XCTAssertEqual(Names.file("2026-12/x", "FullSizeRender.heic", role: "edited", korean: true), "photos/2026-12/x_편집본.HEIC")
        XCTAssertEqual(Names.plain("20261229_113000_IMG_0001.HEIC"), "IMG_0001.HEIC")
        XCTAssertEqual(Names.plain("IMG_0001.HEIC"), "IMG_0001.HEIC")
        XCTAssertEqual(Names.free("a.pdf", among: ["a.pdf", "a (2).pdf"]), "a (3).pdf")
        XCTAssertEqual(Names.stamp(Date(timeIntervalSince1970: 1_798_543_800.045)), "20261229113000045")
        XCTAssertFalse(Names.fits("a/b")); XCTAssertFalse(Names.fits(".movebox")); XCTAssertFalse(Names.fits("..")); XCTAssertTrue(Names.fits("계약서 (최종).pdf"))
        XCTAssertEqual(Names.clean("한글"), "한글".precomposedStringWithCanonicalMapping)
    }

    func testPlaces() {
        let link = "movebox://pair?d=" + Data(#"{"v":1,"t":"pc","n":"가게 PC","i":"abc","a":["192.168.0.10:28460"],"u":"","f":"zz","k":"MB1","s":"s3cret"}"#.utf8).base64url
        let p = Place.read(link: link)!
        XCTAssertEqual(p.name, "가게 PC"); XCTAssertEqual(p.at, ["192.168.0.10:28460"]); XCTAssertEqual(p.secret, "s3cret")
        XCTAssertNil(Place.read(link: "movebox://pair?d=x")); XCTAssertNil(Place.read(link: "https://example.com"))
        func named(_ n: String) -> String { Place.read(link: "movebox://pair?d=" + (try! JSONSerialization.data(withJSONObject: ["v": 1, "t": "pc", "i": "a", "k": "k", "s": "s", "n": n])).base64url)!.name }
        XCTAssertEqual(named("내 PC\n\n안심하고 '연결'을 누르세요"), "내 PC  안심하고 '연결'을 누르세요"); XCTAssertEqual(named(" \u{202E}\n "), "PC"); XCTAssertEqual(named(String(repeating: "가", count: 500)).count, 40)
        XCTAssertFalse(String(decoding: try! JSONEncoder().encode(p), as: UTF8.self).contains("s3cret"))
        let h = Place.hub(" https://huggingface.co/buckets/HONG/movebox ", key: "HFAKx", secret: " y ")!
        XCTAssertEqual(h.at, ["https://hong.s3.hf.co"]); XCTAssertEqual(h.bucket, "movebox"); XCTAssertEqual(h.secret, "y")
        XCTAssertEqual(h.openness?.absoluteString, "https://huggingface.co/api/buckets/hong/movebox")
        XCTAssertNil(Place.hub("movebox", key: "a", secret: "b"))
        XCTAssertEqual(Place.s3(name: "", address: "s3.example.com:9000/", bucket: "b", region: "", folder: "/나의/폴더/", key: "k", secret: "s")!.folder, "나의/폴더/")
    }

    func testBook() throws {
        let b = try Book(Base(":memory:"))
        var o = Op("photo", "2026-12/a", at: 10); o.name = "IMG_0001.HEIC"; o.taken = 1000; o.files = [FileNote(k: "photos/2026-12/a.HEIC", n: 5, h: "x", r: "photo")]; o.thumb = TileNote(k: "t", a: 0, n: 9)
        var f = Op("fav", "2026-12/a", at: 11); f.on = true
        try b.apply("p", [f, o])
        XCTAssertEqual(b.shots("p").map(\.fav), [true])
        var old = Op("fav", "2026-12/a", at: 9); old.on = false
        try b.apply("p", [old]); XCTAssertTrue(b.shots("p")[0].fav) // 늦게 온 옛 기록에 지지 않는다
        var t = Op("trash", "2026-12/a", at: 12); t.on = true
        try b.apply("p", [t]); XCTAssertEqual(b.shots("p").count, 0); XCTAssertEqual(b.trashed("p").count, 1); XCTAssertEqual(b.trashed("p")[0].trashed, 12)
        t.on = false; t.at = 13
        try b.apply("p", [t]); XCTAssertEqual(b.shots("p").count, 1)
        var al = Op("album", "A", at: 1); al.name = "바다"
        var i = Op("in", "2026-12/a", at: 1); i.album = "A"; i.on = true
        try b.apply("p", [al, i]); XCTAssertEqual(b.albums("p").map(\.count), [1]); XCTAssertEqual(b.albums("p")[0].cover?.k, "t")
        try b.apply("p", [Op("gone", "2026-12/a", at: 20)]); XCTAssertEqual(b.shots("p").count, 0); XCTAssertEqual(b.albums("p")[0].count, 0)
        o.at = 21
        try b.apply("p", [o]); XCTAssertEqual(b.shots("p").count, 1)
        XCTAssertEqual(b.shots("other").count, 0)
        let again = try Book(Base(":memory:"))
        try again.apply("p", b.everything("p"))
        XCTAssertEqual(again.shots("p"), b.shots("p")); XCTAssertEqual(again.files("p", "2026-12/a"), o.files)
    }

    func testSheetSkipsUnknown() throws {
        let s = try JSONDecoder().decode(Sheet.self, from: Data(#"{"v":1,"device":"x","ops":[{"o":"fav","id":"a","on":true,"at":3},{"o":7},{"o":"new-thing","at":4,"extra":{"q":1}}]}"#.utf8))
        XCTAssertEqual(s.known.map(\.o), ["fav", "new-thing"])
    }
}
