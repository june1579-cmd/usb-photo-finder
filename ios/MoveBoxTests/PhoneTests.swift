import Contacts
import EventKit
import Network
import Photos
import XCTest
@testable import MoveBox

/// 가상 아이폰 안에서 도는 시험. 사진 앱, 연락처, 캘린더와 진짜로 주고받는다.
@MainActor
final class PhoneTests: XCTestCase {
    func testSay() {
        Lang.korean = true
        XCTAssertEqual(Say.size(0), "0B"); XCTAssertEqual(Say.size(1_234_567), "1.2MB"); XCTAssertEqual(Say.size(345_678), "346KB"); XCTAssertEqual(Say.size(12_400_000_000), "12.4GB")
        XCTAssertEqual(Say.long(75), "1:15"); XCTAssertEqual(Say.long(3675), "1:01:15"); XCTAssertEqual(Say.month(2026, 12), "2026년 12월")
        Lang.korean = false; XCTAssertEqual(Say.month(2026, 12), "December 2026"); Lang.korean = true
        XCTAssertTrue(Pins.isAddress("192.168.0.4")); XCTAssertFalse(Pins.isAddress("a.ts.net"))
    }

    private static var mine: Place?
    private func place() async throws -> Place { // QR 은 한 번만 쓸 수 있다. 처음 연결해 받은 열쇠를 함께 쓴다
        if let p = Self.mine { return p }
        guard let t = ProcessInfo.processInfo.environment["MB_LINK"], let qr = Place.read(link: t) else { throw XCTSkip("PC 서버가 없음") }
        let pins = Pins(); pins.set([qr.mark])
        let p = try await qr.joined(wire: PhoneWire(pins), device: "unittest", model: "iPhone14,2")
        XCTAssertNotEqual(p.key, qr.key)
        do { _ = try await qr.joined(wire: PhoneWire(pins), device: "unittest", model: "iPhone14,2"); XCTFail("QR 을 두 번 씀") } catch { XCTAssertEqual(error as? Trouble, .denied) }
        Self.mine = p
        return p
    }

    private struct Rig { var store: Store; var library: Library; var keeper: Keeper; var source: PhotoSource; var carrier: PhoneCarrier; var box: URL }
    private func rig(_ p: Place, asleep: Bool = false) throws -> Rig {
        let pins = Pins(); pins.set([p.mark])
        let store = Store(p, wire: PhoneWire(pins), device: "unittest", model: "iPhone14,2"), lib = Library(store, try Book(Base(":memory:"))), src = PhotoSource(), car = PhoneCarrier(pins, name: "app.movebox.test." + Names.random(4))
        let box = FileManager.default.temporaryDirectory.appending(path: "box-" + Names.random(4))
        let k = Keeper(lib, source: src, carrier: car, budget: Budget(200 << 20), box: box, korean: true, owner: "시험", most: 16 << 20)
        car.landed = { await k.landed($0) }
        car.sleep(asleep)
        return Rig(store: store, library: lib, keeper: k, source: src, carrier: car, box: box)
    }

    /// 다른 인증서를 내미는 PC 와는 이야기하지 않는다.
    func testPin() async throws {
        var p = try await place()
        let good = try rig(p), i = try await good.store.info()
        XCTAssertEqual(i.id, p.id)
        let near = await good.store.route.near; XCTAssertTrue(near)
        p.mark = Data(repeating: 7, count: 32).base64url
        let bad = try rig(p)
        do { _ = try await bad.store.info(); XCTFail("지문이 다른데 연결됨") } catch { XCTAssertEqual(error as? Trouble, .away) }
    }

    /// 사진 보관함의 것을 모두 보관하고, 원본과 바이트까지 같은지 본다. 라이브 포토도 만들어 넣는다.
    func testEverything() async throws {
        let p = try await place()
        guard PhotoSource.allowed == .authorized else { throw XCTSkip("사진 접근이 없음") }
        let dir = FileManager.default.temporaryDirectory, pair = try await LiveMaker.make(in: dir, name: "IMG_3001", when: Date(timeIntervalSince1970: 1_798_300_000))
        let made = try await PhotoSource.insert([("photo", pair.photo), ("live", pair.video)], name: "IMG_3001.JPG", taken: 1_798_300_000_000, fav: true)
        XCTAssertEqual(made?.mediaSubtypes.contains(.photoLive), true, "라이브 포토로 들어가지 않음")
        let r = try rig(p)
        try await r.library.refresh()
        let all = r.source.assets(hidden: true)
        print("[측정] 사진 \(all.count)장, 종류 \(Dictionary(grouping: all, by: \.kind).mapValues(\.count))")
        for a in all.prefix(4) { let o = PHFetchOptions(); let x = PHAsset.fetchAssets(withLocalIdentifiers: [a.id], options: o).firstObject!; let z = await r.source.zone(a); print("[측정] \(a.name) 시차 적힌 값 \(PhotoSource.written(x).map(String.init) ?? "없음") 쓰는 값 \(z) 파일 \(try await r.source.resources(a))") }
        let began = Date()
        await r.keeper.look(all); await r.keeper.start(); await r.keeper.finish()
        let s = await r.keeper.status
        print("[측정] 보관 \(s.kept)장 \(s.bytes >> 20)MB \(String(format: "%.1f", Date().timeIntervalSince(began)))초, 건너뜀 \(s.skipped), 문제 \(String(describing: s.trouble))")
        XCTAssertNil(s.trouble); XCTAssertEqual(s.kept, all.count); XCTAssertEqual(s.skipped, 0)
        XCTAssertEqual(try FileManager.default.contentsOfDirectory(atPath: r.box.path).count, 0)
        let checked = try await Clear(library: r.library, source: r.source).check(all)
        XCTAssertEqual(checked.not, []); XCTAssertEqual(checked.safe.count, all.count)
        let live = try XCTUnwrap(all.first { $0.kind == 2 }), k = try XCTUnwrap(r.library.book.kept(r.library.id, live.id))
        XCTAssertEqual(Set(k.files.map(\.r)), ["photo", "live"])
        for f in k.files { let sum = try await Keeper.sum(r.source, live, f.r); XCTAssertEqual(sum, f.h) }
        let shot = try XCTUnwrap(r.library.book.shot(r.library.id, k.photo)); XCTAssertEqual(shot.kind, 2); XCTAssertTrue(shot.fav)
        let note = try XCTUnwrap(shot.tile), data = try await r.store.read(note.k, note.a..<note.a + note.n), tile = try XCTUnwrap(UIImage(data: data))
        print("[측정] 작은 사진 \(tile.size) \(data.count)B"); XCTAssertGreaterThanOrEqual(min(tile.size.width, tile.size.height), 290)

        // 보관한 것을 다시 사진 앱에 넣으면 라이브 포토 그대로 돌아온다
        var back: [(role: String, file: URL)] = []
        for f in k.files { let u = dir.appending(path: Names.random(4) + Names.split(f.k).ext); try await r.store.fetch(f.k, to: u); back.append((f.r, u)) }
        let again = try await PhotoSource.insert(back, name: "IMG_3001.JPG", taken: live.taken, fav: false)
        XCTAssertEqual(again?.mediaSubtypes.contains(.photoLive), true)
        XCTAssertEqual(again?.creationDate?.ms, live.taken)
    }

    /// iOS 에 맡겨 보내는 길(앱이 잠든 사이)로도 간다.
    func testAsleep() async throws {
        let p = try await place()
        guard PhotoSource.allowed == .authorized else { throw XCTSkip("사진 접근이 없음") }
        let r = try rig(p, asleep: true), all = Array(r.source.assets(hidden: true).filter { $0.kind != 1 }.prefix(8)).map { a in var b = a; b.name = "B" + a.name; return b } // 다른 이름으로 새로 보낸다
        _ = try await r.source.resources(XCTUnwrap(all.first)) // 막 켠 가상 아이폰은 사진 앱의 첫 대답이 몇 분씩 늦기도 한다
        let began = Date()
        await r.keeper.look(all); await r.keeper.start()
        let limit = Task { try await Task.sleep(for: .seconds(240)); await r.keeper.stop() }
        await r.keeper.finish(); limit.cancel()
        let s = await r.keeper.status
        print("[측정] 뒤에서 보관 \(s.kept)장 \(String(format: "%.1f", Date().timeIntervalSince(began)))초 문제 \(String(describing: s.trouble))")
        XCTAssertNil(s.trouble); XCTAssertEqual(s.kept, all.count)
        try await r.library.erase(all.compactMap { r.library.book.kept(r.library.id, $0.id)?.photo })
    }

    /// 사진 앱의 대답이 늦어도 앱의 다른 일은 멈추지 않고, '멈추기'도 바로 듣는다.
    func testSlowPhotos() async throws {
        let p = try await place()
        guard PhotoSource.allowed == .authorized else { throw XCTSkip("사진 접근이 없음") }
        let r = try rig(p), all = Array(r.source.assets(hidden: true).prefix(16)).map { a in var b = a; b.name = "C" + a.name; return b }, gate = DispatchSemaphore(value: 0)
        for _ in 0..<3 { Aside.photos.add { gate.wait() } } // 사진 앱이 대답하지 않는 것과 같다
        await r.keeper.set(lanes: 16); await r.keeper.look(all); await r.keeper.start()
        let asks = all.map { a in Task.detached { try await r.source.resources(a).count } }
        try await Task.sleep(for: .milliseconds(300))
        let began = Date()
        let n = await withTaskGroup(of: Int.self) { g in for i in 0..<64 { g.addTask { await Task.yield(); return i } }; return await g.reduce(0, +) }
        XCTAssertEqual(n, 2016)
        _ = try await r.store.info()
        await r.keeper.stop(); await r.keeper.finish()
        XCTAssertLessThan(Date().timeIntervalSince(began), 5, "사진 앱을 기다리느라 다른 일이 멈춤")
        for _ in 0..<3 { gate.signal() }
        for t in asks { let c = try await t.value; XCTAssertGreaterThan(c, 0) }
    }

    private func ctl(_ name: String, _ on: Bool) throws {
        guard let dir = ProcessInfo.processInfo.environment["MB_CTL"] else { throw XCTSkip("PC 에 일을 시킬 수 없음") }
        let u = URL(fileURLWithPath: dir).appending(path: name)
        if on { try Data().write(to: u) } else { try? FileManager.default.removeItem(at: u) }
    }

    /// 케이블을 꽂으면 케이블로, 빼면 Wi-Fi 로 간다. 보내는 중에 빼도 잃는 것이 없다.
    func testCable() async throws {
        let p = try await place(), pins = Pins(); pins.set([p.mark])
        try ctl("plug", false)
        await MainActor.run { Model.shared.cable.stop() } // 시험을 품은 앱도 같은 창구를 쓴다. 한 아이폰에 앱은 하나뿐이다
        let cable = Cable(); cable.start()
        defer { cable.stop(); try? ctl("plug", false); Task { @MainActor in Model.shared.cable.start() } }
        let s = Store(p, wire: PhoneWire(pins), device: "unittest", model: "iPhone14,2", cable: { cable.door })
        _ = try await s.info(); var way = await s.route.way; XCTAssertEqual(way, .near); XCTAssertNil(cable.door)
        try ctl("plug", true)
        for _ in 0..<80 where cable.door == nil { try await Task.sleep(for: .milliseconds(100)) }
        XCTAssertNotNil(cable.door, "PC 가 케이블로 이어 오지 않음")
        _ = try await s.info(); way = await s.route.way; XCTAssertEqual(way, .cable)

        let file = FileManager.default.temporaryDirectory.appending(path: "cable.bin"), n = 160 << 20
        var x = UInt64(7), data = Data(count: n)
        data.withUnsafeMutableBytes { b in let w = b.bindMemory(to: UInt64.self); for i in w.indices { x ^= x << 13; x ^= x >> 7; x ^= x << 17; w[i] = x } }
        try data.write(to: file)
        let sum = Signer.sha256(data), began = Date()
        try await s.send(file, to: "files/케이블.bin")
        let secs = Date().timeIntervalSince(began); print("[측정] 케이블 길로 160MB \(String(format: "%.1f", secs))초, 초당 \(Int(168 / secs))MB")
        way = await s.route.way; XCTAssertEqual(way, .cable)
        var got = try await s.sums(["files/케이블.bin"]); XCTAssertEqual(got["files/케이블.bin"]?.h, sum)

        let cut = Task { try await Task.sleep(for: .milliseconds(Int(secs * 400))); try ctl("plug", false) } // 보내는 중에 뺀다
        try await s.send(file, to: "files/케이블 2.bin"); _ = try? await cut.value
        for _ in 0..<40 where cable.door != nil { try await Task.sleep(for: .milliseconds(100)) }
        XCTAssertNil(cable.door)
        _ = try await s.info(); way = await s.route.way; XCTAssertEqual(way, .near)
        got = try await s.sums(["files/케이블 2.bin"]); XCTAssertEqual(got["files/케이블 2.bin"]?.h, sum, "보내는 중에 뺐더니 파일이 달라짐")

        cable.stop(); XCTAssertNil(cable.door); cable.start(); try ctl("plug", true) // 화면을 나갔다가 돌아왔을 때
        for _ in 0..<80 where cable.door == nil { try await Task.sleep(for: .milliseconds(100)) }
        XCTAssertNotNil(cable.door, "닫았다 다시 열면 이어지지 않음")
        try await s.remove(["files/케이블.bin", "files/케이블 2.bin"])
    }

    /// 셀룰러를 쓰지 않기로 하면 iOS 에 맡긴 것까지 모두 그렇게 표시되고, 쓰기로 바꾸면 모두 바뀐다.
    func testCellular() async throws {
        let pins = Pins(), car = PhoneCarrier(pins, name: "app.movebox.test." + Names.random(4)), file = FileManager.default.temporaryDirectory.appending(path: Names.random(4))
        try Data(count: 4 << 20).write(to: file)
        car.sleep(true); car.cellular(false)
        for i in 0..<3 { var r = URLRequest(url: URL(string: "https://192.0.2.7:9/\(i)")!); r.httpMethod = "PUT"; r.timeoutInterval = 600; car.start(r, file, "t\(i)") } // 대답이 없는 자리
        var all = await car.requests(); XCTAssertEqual(all.count, 3); XCTAssertTrue(all.allSatisfy { !$0.allowsCellularAccess })
        car.cellular(true)
        for _ in 0..<30 { all = await car.requests(); if all.count == 3, all.allSatisfy(\.allowsCellularAccess) { break }; try await Task.sleep(for: .milliseconds(100)) }
        XCTAssertEqual(all.count, 3); XCTAssertTrue(all.allSatisfy(\.allowsCellularAccess)); let t = await car.flying(); XCTAssertEqual(t, ["t0", "t1", "t2"])
        // 케이블의 문으로 가는 것은 iOS 에 맡기지 않는다
        final class Box: @unchecked Sendable { var l: Landed? }
        let b = Box(); car.landed = { b.l = $0 }
        car.start(URLRequest(url: URL(string: "https://127.0.0.1:5001/x")!), file, "wired")
        for _ in 0..<20 where b.l == nil { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertEqual(b.l?.ticket, "wired"); XCTAssertEqual(b.l?.status, 0)
        await car.quit()
    }

    /// 앞에서는 몇 개씩만 보내고 나머지는 차례를 기다린다. 앱이 잠들면 기다리던 것까지 모두 iOS 에 맡긴다.
    func testLine() async throws {
        let car = PhoneCarrier(Pins(), name: "app.movebox.test." + Names.random(4)), file = FileManager.default.temporaryDirectory.appending(path: Names.random(4))
        try Data(count: 1 << 20).write(to: file)
        final class Hall: @unchecked Sendable { let lock = NSLock(); var guests: [NWConnection] = []; func take(_ c: NWConnection) { lock.withLock { guests.append(c) }; c.start(queue: .global()) } }
        let mute = try NWListener(using: .tcp), hall = Hall() // 받기만 하고 대답하지 않는 자리
        mute.newConnectionHandler = { hall.take($0) }; mute.start(queue: .global()); defer { mute.cancel(); for c in hall.lock.withLock({ hall.guests }) { c.cancel() } }
        for _ in 0..<50 where mute.port == nil || mute.port == .any { try await Task.sleep(for: .milliseconds(50)) }
        let port = try XCTUnwrap(mute.port).rawValue, all = Set((0..<11).map { "t\($0)" })
        for t in all { var r = URLRequest(url: URL(string: "https://localhost:\(port)/\(t)")!); r.httpMethod = "PUT"; r.timeoutInterval = 600; car.start(r, file, t) }
        var now = await car.requests().count, t = await car.flying(); XCTAssertEqual(now, 4); XCTAssertEqual(t, all, "기다리는 것도 맡은 것이다")
        car.sleep(true)
        for _ in 0..<50 { now = await car.requests().count; if now == 11 { break }; try await Task.sleep(for: .milliseconds(100)) }
        XCTAssertEqual(now, 11); t = await car.flying(); XCTAssertEqual(t, all)
        await car.quit()
        // 하나가 끝나면 다음 것이 나간다
        final class Box: @unchecked Sendable { let lock = NSLock(); var done: [String] = [] }
        let b = Box(), quick = PhoneCarrier(Pins(), name: "app.movebox.test." + Names.random(4)); quick.landed = { l in b.lock.withLock { b.done.append(l.ticket) } }
        for t in all { quick.start(URLRequest(url: URL(string: "https://127.0.0.1:9/\(t)")!), file, t) } // 바로 거절하는 자리
        for _ in 0..<100 where b.lock.withLock({ b.done.count }) < 11 { try await Task.sleep(for: .milliseconds(100)) }
        XCTAssertEqual(Set(b.lock.withLock { b.done }), all); t = await quick.flying(); XCTAssertEqual(t, [])
        await quick.quit()
    }

    /// PC 에서 온 파일을 사진 앱에 넣는다. 찍은 때는 파일에 적힌 것을, 없으면 파일의 날짜를 쓴다.
    func testPut() async throws {
        guard PhotoSource.allowed == .authorized, let dir = ProcessInfo.processInfo.environment["MB_GIFTS"] else { throw XCTSkip("사진 접근이나 보낼 것이 없음") }
        func piece(_ n: String, video: Bool = false) throws -> Put.Piece {
            let from = URL(fileURLWithPath: dir).appending(path: n), to = FileManager.default.temporaryDirectory.appending(path: Names.random(4) + Names.split(n).ext)
            try FileManager.default.copyItem(at: from, to: to)
            return .init(name: n, video: video, at: 1_700_000_000_000, file: to)
        }
        let a = try await Put.photo([try piece("여름 바다.JPG")]).first; XCTAssertEqual(a?.creationDate?.ms, 1_563_085_810_000) // 2019-07-14 15:30:10 +09:00
        let b = try await Put.photo([try piece("안내 그림.png")]).first; XCTAssertEqual(b?.creationDate?.ms, 1_700_000_000_000)
        let c = try await Put.photo([try piece("강습 영상.mp4", video: true)]).first; XCTAssertEqual(c?.mediaType, .video); XCTAssertEqual(c?.creationDate?.ms, 1_722_560_400_000) // 2024-08-02 01:00 UTC
        let d = try await Put.photo([try piece("20250503_101500_IMG_9001.JPG")]).first; XCTAssertEqual(d.flatMap { PHAssetResource.assetResources(for: $0).first?.originalFilename }, "IMG_9001.JPG")
        do { _ = try await Put.photo([try piece("옛 영상.avi", video: true)]); XCTFail("사진 앱이 받을 수 없는 것") } catch {}
        // 짝이 맞는 것은 라이브 포토로, 짝이 아닌 것은 따로
        let live = try await LiveMaker.make(in: FileManager.default.temporaryDirectory, name: "IMG_3100", when: Date(timeIntervalSince1970: 1_798_200_000))
        let pair = try await Put.photo([.init(name: "IMG_3100.JPG", video: false, at: 0, file: live.photo), .init(name: "IMG_3100.MOV", video: true, at: 0, file: live.video)])
        XCTAssertEqual(pair.count, 1); XCTAssertEqual(pair.first?.mediaSubtypes.contains(.photoLive), true)
        let apart = try await Put.photo([try piece("여름 바다.JPG"), try piece("강습 영상.mp4", video: true)]); XCTAssertEqual(apart.count, 2)

        let u = FileManager.default.temporaryDirectory.appending(path: Names.random(4)); try Data("x".utf8).write(to: u)
        let one = try Put.file(u, "가격표.txt", at: 1_700_000_000_000); try Data("y".utf8).write(to: u); let two = try Put.file(u, "가격표.txt", at: 0)
        XCTAssertEqual(two.lastPathComponent, "가격표 (2).txt"); for x in [one, two] { try FileManager.default.removeItem(at: x) }
    }

    /// 다른 앱이 제자리에서 연 파일은 베껴 쓰고 원본은 그대로 둔다.
    func testHanded() async throws {
        let mine = URL.documentsDirectory.appending(path: "원본 \(Names.random(3)).txt"); try Data("원본".utf8).write(to: mine)
        defer { try? FileManager.default.removeItem(at: mine) }
        let copy = try await Handed.take(mine); XCTAssertNotEqual(copy, mine); XCTAssertEqual(try Data(contentsOf: copy), Data("원본".utf8)); XCTAssertEqual(copy.lastPathComponent, mine.lastPathComponent)
        try FileManager.default.removeItem(at: copy); XCTAssertTrue(FileManager.default.fileExists(atPath: mine.path))
        let temp = FileManager.default.temporaryDirectory.appending(path: Names.random(4)); try Data().write(to: temp); let same = try await Handed.take(temp); XCTAssertEqual(same, temp)
    }

    func testContacts() throws {
        let store = CNContactStore()
        guard CNContactStore.authorizationStatus(for: .contacts) == .authorized else { throw XCTSkip("연락처 접근이 없음") }
        let c = CNMutableContact()
        c.familyName = "신"; c.givenName = "파도"; c.organizationName = "바다 가게"
        c.phoneNumbers = [CNLabeledValue(label: CNLabelPhoneNumberMobile, value: CNPhoneNumber(stringValue: "010-1234-5678"))]
        c.emailAddresses = [CNLabeledValue(label: CNLabelHome, value: "wave@example.com" as NSString)]
        c.birthday = DateComponents(year: 1990, month: 5, day: 27)
        c.imageData = UIGraphicsImageRenderer(size: CGSize(width: 300, height: 300)).image { x in UIColor.systemTeal.setFill(); x.fill(CGRect(x: 0, y: 0, width: 300, height: 300)) }.jpegData(compressionQuality: 0.8)
        let r = CNSaveRequest(); r.add(c, toContainerWithIdentifier: nil); try store.execute(r)
        let then = Cards.read(store), mine = try XCTUnwrap(then.first { $0.name.contains("파도") })
        XCTAssertTrue(mine.vcard.contains("PHOTO")); XCTAssertNotNil(Cards.photo(mine.vcard))
        for k in 0..<3 { // 잇달아 읽어도 같아야 한다. 다르면 어느 줄이 다른지 적는다
            let a = Card.steady(mine.vcard).split(separator: "\n"), b = Card.steady(Cards.read(store).first { $0.id == mine.id }?.vcard ?? "").split(separator: "\n")
            if a != b { print("[측정] \(k)번째에 달라진 줄 \(b.difference(from: a).prefix(4).map { String(describing: $0).prefix(160) }), 사진 \(Cards.photo(mine.vcard)?.count ?? 0)B \(UIImage(data: Cards.photo(mine.vcard) ?? Data())?.size ?? .zero)") }
            Thread.sleep(forTimeInterval: 0.7)
        }
        XCTAssertEqual(Snapshot.lost(then, Cards.read(store), \.sum).missing, []); XCTAssertEqual(Snapshot.lost(then, Cards.read(store), \.sum).changed, [])

        let e = try store.unifiedContact(withIdentifier: mine.id, keysToFetch: [CNContactPhoneNumbersKey as CNKeyDescriptor]).mutableCopy() as! CNMutableContact
        e.phoneNumbers = []
        let u = CNSaveRequest(); u.update(e); try store.execute(u)
        XCTAssertEqual(Snapshot.lost(then, Cards.read(store), \.sum).changed.map(\.id), [mine.id])
        XCTAssertEqual(try Cards.write(store, [mine]), 1) // 그때 내용으로
        XCTAssertEqual(Snapshot.lost(then, Cards.read(store), \.sum).changed, [])

        let x = CNSaveRequest(); x.delete(try store.unifiedContact(withIdentifier: mine.id, keysToFetch: []).mutableCopy() as! CNMutableContact); try store.execute(x)
        XCTAssertEqual(Snapshot.lost(then, Cards.read(store), \.sum).missing.map(\.id), [mine.id])
        XCTAssertEqual(try Cards.write(store, [mine]), 1)
        let now = Cards.read(store), back = try XCTUnwrap(now.first { $0.name.contains("파도") })
        XCTAssertNotNil(Cards.photo(back.vcard)); XCTAssertTrue(back.vcard.contains("010-1234-5678")); XCTAssertTrue(back.vcard.contains("wave@example.com"))
        XCTAssertEqual(Snapshot.lost(then, now, \.sum).missing, [])
    }

    func testPlans() async throws {
        let store = EKEventStore()
        guard EKEventStore.authorizationStatus(for: .event) == .fullAccess, EKEventStore.authorizationStatus(for: .reminder) == .fullAccess else { throw XCTSkip("일정 접근이 없음") }
        let e = EKEvent(eventStore: store), start = Calendar.current.date(bySettingHour: 10, minute: 0, second: 0, of: Date().addingTimeInterval(-40 * 86400))!
        e.title = "서핑 강습; 둘째 주"; e.startDate = start; e.endDate = start.addingTimeInterval(5400); e.location = "송정해변"; e.notes = "보드 두 장"; e.calendar = store.defaultCalendarForNewEvents
        e.addAlarm(EKAlarm(relativeOffset: -1800))
        e.addRecurrenceRule(EKRecurrenceRule(recurrenceWith: .weekly, interval: 1, daysOfTheWeek: [EKRecurrenceDayOfWeek(EKWeekday(rawValue: Calendar.current.component(.weekday, from: start))!)], daysOfTheMonth: nil, monthsOfTheYear: nil, weeksOfTheYear: nil, daysOfTheYear: nil, setPositions: nil, end: nil))
        try store.save(e, span: .futureEvents)
        let r = EKReminder(eventStore: store)
        r.title = "왁스 주문"; r.calendar = store.defaultCalendarForNewReminders(); r.dueDateComponents = Calendar.current.dateComponents([.year, .month, .day, .hour, .minute], from: Date().addingTimeInterval(86400)); r.priority = 1
        try store.save(r, commit: true)

        let events = Plans.events(store), mine = try XCTUnwrap(events.first { $0.title.hasPrefix("서핑 강습") })
        XCTAssertEqual(events.filter { $0.title.hasPrefix("서핑 강습") }.count, 1, "되풀이하는 일정은 하나로"); XCTAssertEqual(mine.start, start.ms); XCTAssertEqual(mine.rules.first?.every, "WEEKLY"); XCTAssertEqual(mine.alarms, [-1800])
        let chores = await Plans.chores(store), todo = try XCTUnwrap(chores.first { $0.title == "왁스 주문" })
        XCTAssertEqual(Snapshot.lost(events, Plans.events(store), \.sum).missing, [])

        try store.remove(e, span: .futureEvents); try store.remove(r, commit: true)
        XCTAssertEqual(Snapshot.lost(events, Plans.events(store), \.sum).missing.map(\.id), [mine.id])
        XCTAssertEqual(try Plans.write(store, [mine], todo: false), 1); XCTAssertEqual(try Plans.write(store, [todo], todo: true), 1)
        let now = Plans.events(store), left = Snapshot.lost(events, now, \.sum)
        XCTAssertEqual(left.missing, [], "\(now.first { $0.title.hasPrefix("서핑") }.debugDescription) / \(mine)")
        let later = await Plans.chores(store)
        XCTAssertEqual(Snapshot.lost(chores, later, \.sum).missing, [])
    }
}
