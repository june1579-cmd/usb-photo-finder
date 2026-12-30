import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import XCTest
@testable import Core

/// 진짜 무브박스 서버(cmd/cloudserver)와, 따로 만들어진 S3 서버(versitygw)에 똑같은 시험을 한다.
final class ServerTests: XCTestCase {
    func both(_ f: (Place) async throws -> Void) async throws {
        var ran = 0
        for make in [Servers.pc, { try Servers.s3() }] as [() async throws -> Place] {
            let p: Place
            do { p = try await make() } catch is XCTSkip { continue }
            ran += 1
            do { try await f(p) } catch { XCTFail("\(p.kind): \(error)"); throw error }
        }
        if ran == 0 { throw XCTSkip("서버가 없음") }
    }

    /// PC 가 꺼지거나 자리가 바뀌었을 때: 오래 헤매지 않고 알아차리고, 새 자리를 찾아낸다.
    func testPCGone() async throws {
        actor Dead: Wire { // 아무 대답이 없는 PC. 살아 있는 자리만 대답한다
            var alive: String?, id = "", asked = 0
            func live(_ a: String?, _ i: String) { alive = a; id = i }
            func send(_ r: URLRequest, body: Data?) async throws -> (Data, HTTPURLResponse) {
                asked += 1
                if let alive, r.url?.host == alive { return (Data(id.utf8), HTTPURLResponse(url: r.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!) }
                try await Task.sleep(nanoseconds: UInt64(r.timeoutInterval * 1e9))
                throw URLError(.timedOut)
            }
            func save(_ r: URLRequest, to file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> HTTPURLResponse { throw URLError(.timedOut) }
            func load(_ r: URLRequest, from file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> (Data, HTTPURLResponse) { throw URLError(.timedOut) }
        }
        actor Count { var n = 0; func up() { n += 1 } }
        let w = Dead(), c = Count(), link = "movebox://pair?d=" + Data(#"{"v":1,"t":"pc","a":["192.168.0.9:28460"],"f":"m","i":"abc","k":"K","n":"PC","s":"S"}"#.utf8).base64url
        let p = try XCTUnwrap(Place.read(link: link))
        await w.live("192.168.0.9", p.id)
        let r = Route(p, wire: w, neighbors: { port in await c.up(); return (1...254).map { "192.168.0.\($0):\(port)" } })
        let first = try await r.base(); XCTAssertEqual(first.host, "192.168.0.9")
        await w.live(nil, "")
        var began = Date()
        let still = await r.still(); XCTAssertFalse(still); XCTAssertLessThan(Date().timeIntervalSince(began), 5)
        began = Date()
        do { _ = try await r.base(); XCTFail() } catch { XCTAssertEqual(error as? Trouble, .away) }
        XCTAssertLessThan(Date().timeIntervalSince(began), 12)
        began = Date()
        do { _ = try await r.base(); XCTFail() } catch { XCTAssertEqual(error as? Trouble, .away) }
        XCTAssertLessThan(Date().timeIntervalSince(began), 5) // 이웃을 또 훑지 않는다
        let n = await c.n; XCTAssertEqual(n, 1)
        // 공유기가 PC 의 번호를 바꿨다
        let q = Route(p, wire: w, neighbors: { port in (1...254).map { "192.168.0.\($0):\(port)" } })
        await w.live("192.168.0.77", p.id)
        let now = try await q.base(); XCTAssertEqual(now.host, "192.168.0.77")
        let at = await q.place.at; XCTAssertEqual(at.first, "192.168.0.77:28460")
    }

    /// QR 은 한 번만 쓰인다. 그것으로 이 아이폰만의 열쇠를 받고 나면 아무도 다시 쓸 수 없다.
    func testJoin() async throws {
        let qr = try await Servers.qr(), mine = try await qr.joined(wire: PlainWire(), device: "내 아이폰", model: "iPhone14,2")
        XCTAssertNotEqual(mine.key, qr.key); XCTAssertNotEqual(mine.secret, qr.secret); XCTAssertEqual(mine.id, qr.id)
        let i = try await Store(mine, wire: PlainWire(), device: "내 아이폰", model: "m").info(); XCTAssertEqual(i.id, qr.id)
        for who in ["내 아이폰", "남의 아이폰"] {
            do { _ = try await Store(qr, wire: PlainWire(), device: who, model: "m").info(); XCTFail("QR 로 들어감") } catch { XCTAssertEqual(error as? Trouble, .denied) }
            do { _ = try await qr.joined(wire: PlainWire(), device: who, model: "m", patience: 2); XCTFail("QR 을 또 씀") } catch { XCTAssertEqual(error as? Trouble, .denied) }
        }
        // 열쇠를 준 대답이 가다가 끊겨도 다시 받아 연결한다. 그 사이에 다른 기기는 끼어들지 못한다
        final class Lossy: Wire, @unchecked Sendable {
            let real = PlainWire(), lock = NSLock(); var lose = 4, between: (() async -> Void)?
            func send(_ r: URLRequest, body: Data?) async throws -> (Data, HTTPURLResponse) {
                let x = try await real.send(r, body: body)
                if r.url?.path == "/x/pair", lock.withLock({ lose -= 1; return lose >= 0 }) { await between?(); throw URLError(.networkConnectionLost) }
                return x
            }
            func save(_ r: URLRequest, to file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> HTTPURLResponse { try await real.save(r, to: file, moved: moved) }
            func load(_ r: URLRequest, from file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> (Data, HTTPURLResponse) { try await real.load(r, from: file, moved: moved) }
        }
        let again = try await Servers.qr(), w = Lossy()
        w.between = { do { _ = try await Store(again, wire: PlainWire(), device: "남의 아이폰", model: "m").pair(); XCTFail("끼어듦") } catch { XCTAssertEqual(error as? Trouble, .denied) } }
        let back = try await again.joined(wire: w, device: "내 아이폰", model: "m")
        _ = try await Store(back, wire: PlainWire(), device: "내 아이폰", model: "m").info()
        do { _ = try await Store(mine, wire: PlainWire(), device: "내 아이폰", model: "m").info(); XCTFail("전에 쓰던 열쇠가 남음") } catch { XCTAssertEqual(error as? Trouble, .denied) }
    }

    /// 열쇠를 따로 주지 않는 옛 판의 PC 와는 QR 에 든 것으로 연결한다.
    func testOldPC() async throws {
        struct Old: Wire {
            func send(_ r: URLRequest, body: Data?) async throws -> (Data, HTTPURLResponse) {
                let p = r.url!.path, info = Data(#"{"name":"PC","id":"abc","total":10,"free":5}"#.utf8)
                return (p == "/hello" ? Data("abc".utf8) : p == "/x/info" ? info : Data("404 page not found".utf8), HTTPURLResponse(url: r.url!, statusCode: p == "/hello" || p == "/x/info" ? 200 : 404, httpVersion: nil, headerFields: nil)!)
            }
            func save(_ r: URLRequest, to file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> HTTPURLResponse { throw URLError(.timedOut) }
            func load(_ r: URLRequest, from file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> (Data, HTTPURLResponse) { throw URLError(.timedOut) }
        }
        let p = try XCTUnwrap(Place.read(link: "movebox://pair?d=" + Data(#"{"v":1,"t":"pc","a":["192.168.0.9:28460"],"f":"m","i":"abc","k":"K","n":"PC","s":"S"}"#.utf8).base64url))
        let q = try await p.joined(wire: Old(), device: "d", model: "m")
        XCTAssertEqual(q.key, "K"); XCTAssertEqual(q.secret, "S")
    }

    func testFiles() async throws {
        try await both { p in
            let s = Store(p, wire: PlainWire(), device: "d", model: "iPhone14,2"), dir = "files/시험 \(Names.random(3))/"
            let names = ["계약서 (최종).pdf", "a+b&c=d#1.txt", "100%.txt", "it's \"ok\".txt", "사진/속 폴더/x.txt"]
            for (i, n) in names.enumerated() { try await s.write(dir + n, Data("내용 \(i)".utf8), type: Names.type(n)) }
            let top = try await s.all(dir, folders: true)
            XCTAssertEqual(Set(top.map(\.name)), ["계약서 (최종).pdf", "a+b&c=d#1.txt", "100%.txt", "it's \"ok\".txt", "사진"], "\(p.kind)")
            XCTAssertEqual(top.filter(\.isFolder).count, 1)
            for (i, n) in names.enumerated() { let d = try await s.read(dir + n); XCTAssertEqual(d, Data("내용 \(i)".utf8), n) }
            let part = try await s.read(dir + "100%.txt", 1..<4); XCTAssertEqual(part, Data("내용 2".utf8).subdata(in: 1..<4))
            let missing = try await s.size(dir + "없음"); XCTAssertNil(missing)
            do { _ = try await s.read(dir + "없음"); XCTFail() } catch { XCTAssertEqual(error as? Trouble, .missing) }
            do { try await s.write(dir + "100%.txt", Data(), fresh: true); XCTFail() } catch { XCTAssertEqual(error as? Trouble, .present) }
            try await s.move(dir + "100%.txt", dir + "백 퍼센트.txt")
            do { try await s.move(dir + "백 퍼센트.txt", dir + "계약서 (최종).pdf"); XCTFail() } catch { XCTAssertEqual(error as? Trouble, .present) }
            try await s.move(dir + "사진/", dir + "새 이름/")
            let moved = try await s.read(dir + "새 이름/속 폴더/x.txt"); XCTAssertEqual(moved, Data("내용 4".utf8))
            let file = FileManager.default.temporaryDirectory.appendingPathComponent(Names.random(4))
            try await s.fetch(dir + "백 퍼센트.txt", to: file); XCTAssertEqual(try Data(contentsOf: file), Data("내용 2".utf8))
            try await s.write(dir + "빈 폴더/" + Names.keep, Data())
            let after = try await s.all(dir, folders: true); XCTAssertTrue(after.contains { $0.key == dir + "빈 폴더/" }, "\(after)")
            try await s.drop(dir)
            let none = try await s.all(dir); XCTAssertEqual(none.count, 0)
        }
    }

    func testBigFile() async throws {
        try await both { p in
            let s = Store(p, wire: PlainWire(), device: "d", model: "m"), d = FakeSource.noise((5 << 20) * 2 + 99, 5), f = FileManager.default.temporaryDirectory.appendingPathComponent(Names.random(4))
            try d.write(to: f)
            try await s.send(f, to: "files/큰 파일.bin", piece: 5 << 20)
            let back = try await s.read("files/큰 파일.bin"); XCTAssertEqual(back, d)
            try await s.remove(["files/큰 파일.bin"])
        }
    }

    func testMany() async throws {
        try await both { p in
            let s = Store(p, wire: PlainWire(), device: "d", model: "m"), dir = "files/많이 \(Names.random(3))/"
            try await withThrowingTaskGroup(of: Void.self) { g in
                for i in 0..<130 { g.addTask { try await s.write(dir + "\(i).txt", Data("\(i)".utf8)) } }
                try await g.waitForAll()
            }
            var got: [Item] = [], token = ""
            repeat { let (a, n) = try await s.list(dir, token: token, most: 50); got += a; token = n ?? "" } while !token.isEmpty
            XCTAssertEqual(got.count, 130); XCTAssertEqual(Set(got.map(\.key)).count, 130)
            try await s.remove(got.map(\.key))
            let none = try await s.all(dir); XCTAssertEqual(none.count, 0)
        }
    }

    func testWrongKey() async throws {
        try await both { p in
            var q = p; q.secret = "wrong"
            let s = Store(q, wire: PlainWire(), device: "d", model: "m")
            do { _ = try await s.all("files/"); XCTFail() } catch { XCTAssertEqual(error as? Trouble, .denied) }
            var r = p; r.at = ["http://127.0.0.1:1"]
            let t = Store(r, wire: PlainWire(), device: "d", model: "m")
            do { _ = try await t.all("files/"); XCTFail() } catch { XCTAssertEqual(error as? Trouble, .away) }
        }
    }

    /// 처음 보관하고, 다시 봐도 더 보내지 않고, 앱을 새로 깔아도 두 번 보내지 않는다.
    func testKeep() async throws {
        try await both { p in
            let source = FakeSource(), assets = source.fill(30)
            let r = try Rig(p, source: source)
            try await r.library.refresh()
            let began = r.library.book.shots(r.library.id).count
            await r.keeper.look(assets, albums: [assets[0].id: ["A1"], assets[1].id: ["A1"]])
            var al = Op("album", "A1", at: Date().ms); al.name = "여름"
            await r.keeper.add([al])
            await r.keeper.start(); await r.keeper.finish()
            let st = await r.keeper.status
            XCTAssertNil(st.trouble); XCTAssertEqual(st.kept, 30); XCTAssertEqual(st.skipped, 0)
            let b = r.library.book, id = r.library.id
            XCTAssertEqual(b.shots(id).count - began, 30)
            XCTAssertEqual(b.albums(id).first { $0.id == "A1" }?.count, 2)
            XCTAssertEqual(b.shots(id).filter(\.fav).count, 4)
            for a in assets { // 보관한 파일이 원본과 같은지
                let k = b.kept(id, a.id)!
                XCTAssertEqual(k.files.count, source.files[a.id]!.count)
                for f in k.files { let d = try await r.library.store.read(f.k); XCTAssertEqual(d, source.files[a.id]!.first { $0.role == f.r }!.data); XCTAssertEqual(f.h, Signer.sha256(d)) }
                let t = b.shot(id, k.photo)!.tile!, tile = try await r.library.store.read(t.k, t.a..<t.a + t.n)
                XCTAssertEqual(String(decoding: tile, as: UTF8.self), "tile:\(a.id)")
            }
            XCTAssertEqual(try FileManager.default.contentsOfDirectory(atPath: r.box.path).count, 0)

            let sentBefore = r.carrier.count
            await r.keeper.look(assets); await r.keeper.start(); await r.keeper.finish()
            XCTAssertEqual(r.carrier.count, sentBefore)

            let again = try Rig(p, source: source, device: "device02") // 앱을 지웠다 새로 깔았다
            try await again.library.refresh()
            XCTAssertEqual(again.library.book.shots(id), b.shots(id))
            await again.keeper.look(assets); await again.keeper.start(); await again.keeper.finish()
            XCTAssertEqual(again.carrier.count, 0)
            let s2 = await again.keeper.status; XCTAssertEqual(s2.kept, 30)

            // 아이폰에서 지워도 되는지: 그대로인 것은 되고, 보관함에서 바뀐 것과 고친 것은 안 된다
            let clear = Clear(library: r.library, source: source)
            var all = assets
            all[3].mod = 2
            XCTAssertEqual(Clear.candidates(all, b, id).count, 29)
            let victim = b.kept(id, assets[4].id)!.files[0].k
            try await r.library.store.write(victim, Data("상한 파일".utf8))
            let res = try await clear.check(all)
            XCTAssertEqual(Set(res.not), [assets[3].id, assets[4].id]); XCTAssertEqual(res.safe.count, 28)
            let res2 = try await Clear(library: again.library, source: source).check(assets)
            XCTAssertEqual(res2.not, [assets[4].id])
            try await r.library.erase(b.shots(id).map(\.id))
            XCTAssertEqual(b.shots(id).count, 0)
        }
    }

    /// 큰 동영상을 나누어 보내다 끊기고, 앱이 꺼졌다 켜져도 이어서 보낸다.
    func testBigAndBroken() async throws {
        try await both { p in
            for tells in [true, false] {
                let source = FakeSource(); source.tells = tells
                let id = "VIDEO-\(tells)-\(p.kind)/L0/001", movie = FakeSource.noise((5 << 20) * 5 + 12345, tells ? 77 : 78)
                source.files[id] = [(role: "video", name: "IMG_9000.MOV", data: movie)]
                let a = Asset(id: id, mod: 1, taken: 1_700_000_000_000 + (tells ? 0 : 5000), zone: 0, kind: 1, w: 1920, h: 1080, secs: 12.3, fav: false, name: "IMG_9000.MOV")
                let file = FileManager.default.temporaryDirectory.appendingPathComponent("db-" + Names.random(5)).path, box = FileManager.default.temporaryDirectory.appendingPathComponent("box-" + Names.random(5))
                var sent = 0
                do {
                    let r = try Rig(p, source: source, base: Base(file), most: 5 << 20, budget: 10 << 20, box: box)
                    r.carrier.cut = { _, n in n > 3 } // 세 조각까지만 간다
                    try await r.library.refresh()
                    await r.keeper.look([a]); await r.keeper.start(); await r.keeper.finish()
                    let st = await r.keeper.status
                    XCTAssertEqual(st.trouble, .away)
                    await r.keeper.stop()
                    try await Task.sleep(nanoseconds: 700_000_000)
                    sent = 3
                }
                let r = try Rig(p, source: source, base: Base(file), most: 5 << 20, budget: 10 << 20, box: box)
                await r.keeper.look([a]); await r.keeper.start(); await r.keeper.finish()
                let st = await r.keeper.status
                XCTAssertNil(st.trouble); XCTAssertEqual(st.kept, 1)
                XCTAssertEqual(r.carrier.count, 6 - sent, "보낸 조각은 다시 보내지 않는다 \(p.kind)")
                let k = r.library.book.kept(r.library.id, id)!
                let back = try await r.library.store.read(k.files[0].k); XCTAssertEqual(back.count, movie.count); XCTAssertEqual(back, movie)
                XCTAssertEqual(k.files[0].h, Signer.sha256(movie))
                XCTAssertEqual(try FileManager.default.contentsOfDirectory(atPath: box.path).count, 0)
                try await r.library.erase([k.photo])
            }
        }
    }

    /// 이름과 찍은 때가 같은 다른 사진은 번호를 붙여 따로 두고, 보관한 뒤에 편집한 사진은 편집본만 더 보낸다.
    func testClashAndEdit() async throws {
        try await both { p in
            let one = FakeSource(), a = one.fill(6, from: 100), r1 = try Rig(p, source: one)
            try await r1.library.refresh()
            await r1.keeper.look(a); await r1.keeper.start(); await r1.keeper.finish()
            let two = FakeSource(); var b = two.fill(6, from: 100) // 같은 이름, 같은 때, 다른 내용
            for i in b.indices { b[i].id = "OTHER-\(i)/L0/001"; two.files[b[i].id] = two.files["ASSET-\(100 + i)/L0/001"]!.map { ($0.role, $0.name, FakeSource.noise($0.data.count + 7, UInt64(i + 333))) } }
            let r2 = try Rig(p, source: two, device: "device09")
            try await r2.library.refresh()
            await r2.keeper.look(b); await r2.keeper.start(); await r2.keeper.finish()
            let s2 = await r2.keeper.status; XCTAssertNil(s2.trouble); XCTAssertEqual(s2.kept, 6)
            try await r1.library.refresh()
            let ids = r1.library.book.shots(r1.library.id).map(\.id)
            XCTAssertEqual(ids.count, 12, "\(ids)"); XCTAssertEqual(ids.filter { $0.hasSuffix(" (2)") }.count, 6)
            for x in b { for f in r2.library.book.kept(r2.library.id, x.id)!.files { let d = try await r2.library.store.read(f.k); XCTAssertEqual(d, two.files[x.id]!.first { $0.role == f.r }!.data) } }
            for x in a { for f in r1.library.book.kept(r1.library.id, x.id)!.files { let d = try await r1.library.store.read(f.k); XCTAssertEqual(d, one.files[x.id]!.first { $0.role == f.r }!.data) } }

            let before = r1.carrier.count
            var c = a
            c[1].mod = 5; one.files[c[1].id]!.append((role: "edited", name: "FullSizeRender.jpg", data: FakeSource.noise(40_000, 4242)))
            c[2].mod = 5; c[2].fav.toggle()
            await r1.keeper.look(c); await r1.keeper.start(); await r1.keeper.finish()
            XCTAssertEqual(r1.carrier.count - before, 1, "편집본 하나만")
            let k = r1.library.book.kept(r1.library.id, c[1].id)!
            XCTAssertTrue(k.files.contains { $0.k.hasSuffix("_편집본.JPG") })
            XCTAssertEqual(r1.library.book.shot(r1.library.id, r1.library.book.kept(r1.library.id, c[2].id)!.photo)?.fav, c[2].fav)
            one.files[c[1].id]!.removeAll { $0.role == "edited" }; one.files[c[1].id]!.append((role: "edited", name: "FullSizeRender.jpg", data: FakeSource.noise(41_000, 4243)))
            c[1].mod = 6
            await r1.keeper.look(c); await r1.keeper.start(); await r1.keeper.finish()
            let e = r1.library.book.kept(r1.library.id, c[1].id)!.files.first { $0.r == "edited" }!
            let d = try await r1.library.store.read(e.k); XCTAssertEqual(d, FakeSource.noise(41_000, 4243)) // 다시 편집하면 새 편집본으로 바뀐다
            try await r1.library.erase(r1.library.book.shots(r1.library.id).map(\.id))
        }
    }

    /// PC 의 드라이브를 다른 것으로 바꾸면, 옛 드라이브에 있던 것을 보관했다고 믿지 않고 새 드라이브에 다시 보관한다.
    func testSwap() async throws {
        let p = try Servers.s3(), source = FakeSource(), base = try Base(":memory:"), a = try Rig(p, source: source, base: base), assets = source.fill(3, from: 700)
        var gone = try await a.library.swapped(); XCTAssertFalse(gone)
        await a.keeper.look(assets); await a.keeper.start(); await a.keeper.finish()
        gone = try await a.library.swapped(); XCTAssertFalse(gone)
        var q = p; q.folder = "t" + Names.random(4) + "/"
        let b = try Rig(q, source: source, base: base)
        await b.keeper.look(assets); var s = await b.keeper.status; XCTAssertEqual(s.kept, 3)
        gone = try await b.library.swapped(); XCTAssertTrue(gone)
        await b.keeper.reset(); try await b.library.refresh()
        XCTAssertEqual(b.library.book.shots(b.library.id).count, 0)
        await b.keeper.look(assets); s = await b.keeper.status; XCTAssertEqual(s.kept, 0)
        await b.keeper.start(); await b.keeper.finish(); s = await b.keeper.status; XCTAssertEqual(s.kept, 3)
        let files = try await b.library.store.all("photos/").count; XCTAssertEqual(files, 5)
    }

    /// 두 기기가 함께 쓰고, 기록이 많아지면 하나로 합친다.
    func testTwoDevices() async throws {
        let p = try Servers.s3(), source = FakeSource()
        let a = try Rig(p, source: source), b = try Rig(p, source: source, device: "device02")
        let assets = source.fill(4, from: 300)
        await a.keeper.look(assets); await a.keeper.start(); await a.keeper.finish()
        try await b.library.refresh()
        let ids = b.library.book.shots(b.library.id).map(\.id); XCTAssertEqual(ids.count, 4)
        try await b.library.favorite([ids[0]], true); try await b.library.trash([ids[1]], true)
        let album = try await b.library.album(named: "둘이서"); try await b.library.put([ids[2]], in: album, true)
        try await a.library.refresh()
        XCTAssertEqual(a.library.book.shots(a.library.id), b.library.book.shots(b.library.id)); XCTAssertEqual(a.library.book.trashed(a.library.id).map(\.id), [ids[1]])
        XCTAssertEqual(a.library.book.albums(a.library.id).map(\.name), ["둘이서"])
        for i in 0..<Library.tooMany { try await a.library.favorite([ids[3]], i % 2 == 0) }
        try await a.library.refresh() // 합친다
        let logs = try await a.library.store.all(Names.log).count, bases = try await a.library.store.all(Names.base).count
        XCTAssertEqual(logs, 0); XCTAssertEqual(bases, 1)
        try await b.library.refresh()
        XCTAssertEqual(a.library.book.shots(a.library.id), b.library.book.shots(b.library.id))
        let c = try Rig(p, source: source, device: "device03"); try await c.library.refresh()
        XCTAssertEqual(a.library.book.shots(a.library.id), c.library.book.shots(c.library.id)); XCTAssertEqual(c.library.book.trashed(c.library.id).count, 1)
        let late = try await c.library.sweep(now: Date().addingTimeInterval(31 * 86400)); XCTAssertEqual(late, 1)
        let photo = try await c.library.store.all("photos/").count; XCTAssertEqual(photo, 6) // 파일 일곱 가운데 휴지통에 넣은 한 장의 것이 지워졌다
    }

    func testBrokenPhoto() async throws {
        try await both { p in
            let source = FakeSource(), assets = source.fill(5, from: 500)
            source.broken = [assets[2].id]
            let r = try Rig(p, source: source)
            await r.keeper.look(assets); await r.keeper.start(); await r.keeper.finish()
            let st = await r.keeper.status
            XCTAssertNil(st.trouble); XCTAssertEqual(st.kept, 4); XCTAssertEqual(st.skipped, 1)
            XCTAssertEqual(try FileManager.default.contentsOfDirectory(atPath: r.box.path).count, 0)
            try await r.library.erase(r.library.book.shots(r.library.id).map(\.id))
        }
    }

    func testSpeed() async throws {
        try await both { p in
            let source = FakeSource(), assets = source.fill(300, from: 1000, size: 700_000)
            let r = try Rig(p, source: source, most: 64 << 20, budget: 200 << 20), t = Date()
            await r.keeper.look(assets); await r.keeper.start(); await r.keeper.finish()
            let s = Date().timeIntervalSince(t), st = await r.keeper.status
            print("[측정] \(p.kind) 300장 \(st.bytes >> 20)MB \(String(format: "%.1f", s))초")
            XCTAssertEqual(st.kept, 300)
            try await r.library.erase(r.library.book.shots(r.library.id).map(\.id))
        }
    }
}
