import Contacts
import EventKit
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
        let began = Date()
        await r.keeper.look(all); await r.keeper.start()
        let limit = Task { try await Task.sleep(for: .seconds(90)); await r.keeper.stop() }
        await r.keeper.finish(); limit.cancel()
        let s = await r.keeper.status
        print("[측정] 뒤에서 보관 \(s.kept)장 \(String(format: "%.1f", Date().timeIntervalSince(began)))초 문제 \(String(describing: s.trouble))")
        XCTAssertNil(s.trouble); XCTAssertEqual(s.kept, all.count)
        try await r.library.erase(all.compactMap { r.library.book.kept(r.library.id, $0.id)?.photo })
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
