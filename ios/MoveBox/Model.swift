import BackgroundTasks
import Observation
import Photos
import SwiftUI

struct Prefs: Codable, Equatable {
    var theme = "sea"
    var lang = ""             // 비어 있으면 아이폰의 언어
    var cellular = false      // 셀룰러 데이터로도 보관한다
    var hidden = true         // 가린 사진도 보관한다
    var albums = true         // 앨범도 그대로 만든다
    var auto = true           // 저절로 보관한다
    var columns = 4
    var device = Names.random(6)

    init() {}
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self), d = Prefs()
        theme = try c.decodeIfPresent(String.self, forKey: .theme) ?? d.theme
        lang = try c.decodeIfPresent(String.self, forKey: .lang) ?? d.lang
        cellular = try c.decodeIfPresent(Bool.self, forKey: .cellular) ?? d.cellular
        hidden = try c.decodeIfPresent(Bool.self, forKey: .hidden) ?? d.hidden
        albums = try c.decodeIfPresent(Bool.self, forKey: .albums) ?? d.albums
        auto = try c.decodeIfPresent(Bool.self, forKey: .auto) ?? d.auto
        columns = try c.decodeIfPresent(Int.self, forKey: .columns) ?? d.columns
        device = try c.decodeIfPresent(String.self, forKey: .device) ?? d.device
    }
}

/// 보관할 곳 하나의 지금 모습.
@MainActor @Observable
final class Spot: Identifiable {
    enum Reach: Equatable { case asking, cable, near, far, web, bad(Trouble) }

    private(set) var place: Place
    @ObservationIgnored let store: Store
    @ObservationIgnored let quiet: Store         // 저절로 하는 일에 쓴다. 셀룰러를 쓰지 않기로 했으면 Wi-Fi 나 케이블로만 부른다
    @ObservationIgnored let library: Library
    @ObservationIgnored let keeper: Keeper
    var reach = Reach.asking
    var info: PCInfo?
    var status = Keeper.Status()
    var shots: [Shot] = []
    var trashed: [Shot] = []
    var albums: [Album] = []
    var bytes: Int64 = 0
    var turn = 0                 // 사진 목록이 바뀔 때마다 늘어난다
    var held = false             // PC 가 케이블로 옮기는 중이라 기다린다
    var given = 0                // 이 PC 에서 받아 아이폰에 넣은 사진. PC 에 이미 있으므로 다시 보내지 않는다
    @ObservationIgnored var counted = -1 // PC 가 목록에 올린 사진의 수
    @ObservationIgnored var old = false  // 소식을 모르는 옛 판의 PC
    @ObservationIgnored private var busy = false
    @ObservationIgnored private var redo = false
    @ObservationIgnored private var sealed = false
    @ObservationIgnored private var loading = false
    @ObservationIgnored private var again = false

    nonisolated let id: String

    init(_ p: Place, _ m: Model) {
        id = p.id
        place = p
        let model = ProcessInfo.processInfo.machine
        store = Store(p, wire: m.wire, device: m.prefs.device, model: model, neighbors: { await Net.neighbors($0) }, cable: { [cable = m.cable] in cable.door }, changed: { q in Task { @MainActor in Model.shared.learned(q) } })
        quiet = store.automatic { [carrier = m.carrier] in carrier.cellular }
        library = Library(store, m.book)
        keeper = Keeper(Library(quiet, m.book), source: m.source, carrier: m.carrier, budget: m.budget, box: m.home.appending(path: "outbox"), korean: Lang.korean, owner: Models.name(model))
        Task { [weak self, keeper] in
            await keeper.set(notify: { s in Task { @MainActor in self?.told(s) } })
            let s = await keeper.status
            self?.status = s
        }
    }

    func learned(_ p: Place) { place.at = p.at; place.outside = p.outside }
    func set(_ p: Place) { let (at, out) = (place.at, place.outside); place = p; place.at = at; place.outside = out }

    private func told(_ s: Keeper.Status) {
        let more = s.kept != status.kept
        status = s
        if more { Task { await reload() } }
    }

    var works: Bool { if case .bad = reach { return false }; return reach != .asking }

    /// 지금 어느 길로 이어져 있는지 본다.
    func look() async {
        guard place.isPC else { reach = .web; return }
        switch await store.route.way {
        case .cable: reach = .cable
        case .near: reach = .near
        case .far: reach = .far
        case nil: break
        }
    }

    /// PC 가 새로 찾은 사진을 읽는다.
    func reread() async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        if (try? await library.refresh()) == true { await reload() }
    }

    /// 보관한 곳의 새 기록을 읽는다.
    func refresh() async {
        if busy { redo = true; return }
        busy = true
        defer { busy = false }
        repeat { redo = false; await read() } while redo
    }

    private func read() async {
        do {
            if place.isPC, !(await store.route.still()) { reach = .asking }
            if place.isPC { let i = try await store.info(); info = i; held = i.moving ?? false; counted = i.indexed ?? -1; if let x = i.signed { Model.shared.heard(x) } } else if !sealed { try await store.sealed(); sealed = true }
            if try await library.swapped() { await keeper.reset() }
            try await library.refresh()
            await look()
            await reload()
            let key = place.id + "|swept", now = Date().timeIntervalSince1970
            if now - (Double(library.book.note(key) ?? "") ?? 0) > 86400 {
                library.book.note(key, String(now))
                if try await library.sweep() > 0 { await reload() }
                try? await Bin.sweep(store)
            }
        } catch let x as Trouble { reach = .bad(x) } catch {}
    }

    func reload() async {
        if loading { again = true; return }
        loading = true
        defer { loading = false }
        repeat {
            again = false
            let b = library.book, p = id
            let r = await Task.detached(priority: .userInitiated) { (b.shots(p), b.trashed(p), b.albums(p)) }.value
            shots = r.0; trashed = r.1; albums = r.2
            bytes = r.0.reduce(0) { $0 + $1.size }
            turn += 1
        } while again
    }
}

extension ProcessInfo {
    /// iPhone14,2 같은 모델 번호
    var machine: String {
        if let sim = environment["SIMULATOR_MODEL_IDENTIFIER"] { return sim }
        var u = utsname()
        uname(&u)
        return withUnsafeBytes(of: &u.machine) { String(decoding: $0.prefix { $0 != 0 }, as: UTF8.self) }
    }
}

/// 앱 전체의 상태.
@MainActor @Observable
final class Model {
    static let shared = Model()

    @ObservationIgnored let home: URL
    @ObservationIgnored let book: Book
    @ObservationIgnored let pins = Pins()
    @ObservationIgnored let wire: PhoneWire
    @ObservationIgnored let carrier: PhoneCarrier
    @ObservationIgnored let cable = Cable()
    @ObservationIgnored let budget = Budget(400 << 20)
    @ObservationIgnored let source = PhotoSource()
    @ObservationIgnored let net = Net()

    var spots: [Spot] = []
    var viewing: String? { didSet { UserDefaults.standard.set(viewing, forKey: "viewing") } }
    var prefs = Prefs() { didSet { if prefs != oldValue { saved(from: oldValue) } } }
    var photos = PhotoSource.allowed
    var assets: [Asset] = []
    var looked = false
    var network = Net.Now()
    var arrived: [URL] = []       // 다른 앱에서 건네받은 파일
    private(set) var term = Signed.now // 이 앱이 열리는 기한
    private(set) var once = false { didSet { if once != oldValue { carrier.cellular(cellular) } } } // 이번에는 셀룰러로 보관하기로 했다
    var adding = 0 { didSet { listen() } } // PC 를 더하는 화면이 떠 있다
    @ObservationIgnored private var scanning = false
    @ObservationIgnored private var rescan = false
    @ObservationIgnored private var rest: UIBackgroundTaskIdentifier = .invalid
    @ObservationIgnored private var ticking: Task<Void, Never>?
    @ObservationIgnored private(set) var front = false
    @ObservationIgnored var people: People!
    @ObservationIgnored private(set) var inbox: Inbox!

    private init() {
        home = URL.applicationSupportDirectory.appending(path: "MoveBox")
        try? FileManager.default.createDirectory(at: home.appending(path: "outbox"), withIntermediateDirectories: true)
        var h = home, v = URLResourceValues()
        v.isExcludedFromBackup = true
        try? h.setResourceValues(v)
        let db = home.appending(path: "book.sqlite").path
        if let b = try? Book(Base(db)) { book = b } else { // 망가졌으면 새로 만든다. 보관한 곳의 기록장에서 다시 채운다
            for x in ["", "-wal", "-shm"] { try? FileManager.default.removeItem(atPath: db + x) }
            book = (try? Book(Base(db))) ?? (try! Book(Base(":memory:")))
        }
        wire = PhoneWire(pins)
        carrier = PhoneCarrier(pins)
        if let d = try? Data(contentsOf: home.appending(path: "prefs.json")), let p = try? JSONDecoder().decode(Prefs.self, from: d) { prefs = p } else { keep(prefs) }
        Lang.pick(prefs.lang)
        viewing = UserDefaults.standard.string(forKey: "viewing")
        var list = (try? JSONDecoder().decode([Place].self, from: Data(contentsOf: home.appending(path: "places.json")))) ?? []
        for i in list.indices { list[i].secret = Vault.get(list[i].id) }
        pins.set(list.map(\.mark).filter { !$0.isEmpty })
        spots = list.map { Spot($0, self) }
        people = People(self)
        inbox = Inbox(self)
        carrier.cellular(prefs.cellular)
        carrier.landed = { l in
            guard let t = Keeper.read(l.ticket) else { return }
            let k = await MainActor.run { Model.shared.spots.first { $0.id == t.place }?.keeper }
            await k?.landed(l)
        }
        carrier.wake()
        source.changed = { Task { @MainActor in Model.shared.touched() } }
        net.changed = { n in Task { @MainActor in Model.shared.moved(n) } }
        cable.changed = { _ in Task { @MainActor in await Model.shared.plugged() } }
        net.start()
        tidy()
    }

    var spot: Spot? { spots.first { $0.id == viewing } ?? spots.first }
    var pc: Spot? { spots.first { $0.place.isPC } }

    func say(_ title: String, _ text: String) { Ask.tell(title, text) }
    func say(_ e: Error, _ s: Spot?) {
        if e is CancellationError { return }
        let m = Say.problem(e, pc: s?.place.isPC ?? false)
        say(m.title, m.text)
    }

    // MARK: 적어 두기

    private func keep(_ p: Prefs) { try? JSONEncoder().encode(p).write(to: home.appending(path: "prefs.json"), options: .atomic) }

    private func saved(from old: Prefs) {
        keep(prefs)
        Lang.pick(prefs.lang)
        if old.cellular != prefs.cellular { carrier.cellular(cellular) }
        if old.hidden != prefs.hidden || old.albums != prefs.albums || old.auto != prefs.auto || old.cellular != prefs.cellular { Task { await scan() } }
    }

    private func write() {
        let list = spots.map(\.place)
        try? JSONEncoder().encode(list).write(to: home.appending(path: "places.json"), options: .atomic)
        pins.set(list.map(\.mark).filter { !$0.isEmpty })
    }

    func learned(_ p: Place) { spots.first { $0.id == p.id }?.learned(p); write() }

    /// 아무도 보내지 않는, 꺼내다 만 파일을 치운다.
    private func tidy() {
        let keepers = spots.map(\.keeper), box = home.appending(path: "outbox")
        Task.detached {
            var mine = Set<String>()
            for k in keepers { mine.formUnion(await k.files) }
            let edge = Date().addingTimeInterval(-600) // 지금 꺼내고 있는 것은 아직 적혀 있지 않다
            for f in (try? FileManager.default.contentsOfDirectory(at: box, includingPropertiesForKeys: [.contentModificationDateKey])) ?? [] where !mine.contains(f.lastPathComponent) {
                if let at = try? f.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate, at < edge { try? FileManager.default.removeItem(at: f) }
            }
        }
    }

    // MARK: 보관할 곳

    /// 보관할 곳을 더하거나, 같은 곳이면 새 열쇠로 바꾼다.
    func add(_ p: Place) async throws {
        var p = p
        pins.set(spots.map(\.place.mark).filter { !$0.isEmpty } + [p.mark])
        defer { write() }
        if let old = spots.first(where: { $0.id == p.id })?.place { p.photos = old.photos; p.videos = old.videos; p.people = old.people; if p.outside.isEmpty { p.outside = old.outside } }
        if p.isPC { p = try await p.joined(wire: wire, device: prefs.device, model: ProcessInfo.processInfo.machine, cable: { [cable] in cable.door }) }
        let s = Spot(p, self)
        if !p.isPC {
            try await s.store.sealed()
            _ = try await s.store.list(Names.log, most: 1)
        }
        Vault.put(p.id, p.secret)
        if let i = spots.firstIndex(where: { $0.id == p.id }) { await spots[i].keeper.stop(); spots[i] = s } else { spots.append(s) }
        if viewing == nil { viewing = p.id }
        write()
        listen()
        await s.refresh()
        await scan()
    }

    func change(_ p: Place) {
        spots.first { $0.id == p.id }?.set(p)
        write()
        Task { await scan() }
    }

    func rename(_ p: Place) { spots.first { $0.id == p.id }?.set(p); write() }

    func forget(_ s: Spot) async {
        await s.keeper.stop()
        spots.removeAll { $0.id == s.id }
        inbox.none(s)
        if viewing == s.id { viewing = spots.first?.id }
        Vault.drop(s.id)
        try? book.forget(s.id)
        write()
        listen()
        tidy()
    }

    // MARK: 보관하기

    func askPhotos() async {
        photos = await PHPhotoLibrary.requestAuthorization(for: .readWrite)
        source.watch()
        await scan()
    }

    @ObservationIgnored private var soon: Task<Void, Never>?
    /// 사진 앱에 무언가 바뀌었다. 잇달아 바뀌면 모아서 한 번 본다.
    private func touched() {
        soon?.cancel()
        soon = Task { try? await Task.sleep(for: .seconds(2)); if !Task.isCancelled { await scan() } }
    }

    private func moved(_ n: Net.Now) {
        guard n != network else { return }
        network = n
        if n.on, !n.cellular { once = false } // Wi-Fi 로 돌아왔다
        Task {
            if thrifty { for s in spots where s.reach != .cable { await s.keeper.stop() } }
            for s in spots { await s.store.route.lost() }
            await refresh()
        }
    }

    // MARK: 어느 길로 보낼지

    /// 저절로 하는 일에 셀룰러 데이터를 써도 되는지.
    var cellular: Bool { prefs.cellular || once }
    /// 지금은 셀룰러뿐이고, 저절로 하는 일에는 셀룰러를 쓰지 않는다.
    var thrifty: Bool { network.on && network.cellular && !cellular }
    /// 저절로 하는 일을 지금 이곳과 해도 되는지. 케이블로는 언제든 된다.
    func ready(_ s: Spot) -> Bool { s.reach == .cable || network.on && !thrifty }
    private var open: Bool { photos == .authorized || photos == .limited }
    func may(_ s: Spot) -> Bool { prefs.auto && open && ready(s) }

    /// 이번에만 셀룰러로 보관한다. Wi-Fi 에 연결되거나 다 보관하면 다시 쓰지 않는다.
    func spend() { once = true }

    /// 케이블을 꽂았거나 뺐다.
    private func plugged() async {
        for s in spots where s.place.isPC { await s.refresh() }
        carrier.renew() // 기다리던 것도 새 길로 간다
        await scan()
    }

    /// 케이블로 온 PC 를 맞을 창구를 열거나 닫는다. 앱이 깨어 있고 PC 를 쓰는 동안에만 연다.
    private func listen() { if front || Night.going, adding > 0 || spots.contains(where: { $0.place.isPC }) { cable.start() } else { cable.stop() } }

    /// PC 에서 받아 넣은 사진을 적어 둔다. 그 PC 에는 이미 있으므로 다시 보내지 않는다. 고치면 새 사진으로 본다.
    func gave(_ a: PHAsset, _ s: Spot) { if let x = PhotoSource.make(a) { book.note("\(s.id)|gift|\(x.id)", String(x.mod)) } }

    /// 아이폰의 사진을 훑어 보관할 것을 정하고, 보낼 수 있으면 보낸다.
    func scan(now: Bool = false) async {
        if scanning { rescan = true; return }
        scanning = true
        defer { scanning = false }
        repeat {
            rescan = false
            guard photos == .authorized || photos == .limited else { return }
            source.watch()
            let src = source, hidden = prefs.hidden, all = await Aside.lists.get { src.assets(hidden: hidden) }
            assets = all
            looked = true
            let groups = prefs.albums && !spots.isEmpty ? await Aside.lists.get { src.albums() } : []
            for s in spots {
                let gifts = book.notes(s.id + "|gift|"), mine = all.filter { $0.kind == 1 ? s.place.videos : s.place.photos }
                let want = gifts.isEmpty ? mine : mine.filter { gifts[$0.id] != String($0.mod) }
                s.given = mine.count - want.count
                let map = await albums(groups, s)
                await s.keeper.look(want, albums: map)
                if may(s) || now && open && ready(s) { if s.works, !s.held { await s.keeper.start() } } else { await s.keeper.stop() }
            }
            if once, spots.allSatisfy({ $0.status.left == 0 }) { once = false }
        } while rescan
    }

    /// 아이폰의 앨범을 보관한 곳에도 만든다. 사진마다 어느 앨범에 드는지 돌려준다.
    private func albums(_ groups: [PhotoSource.Group], _ s: Spot) async -> [String: [String]] {
        guard !groups.isEmpty else { return [:] }
        let b = book, id = s.id
        let (map, ops) = await Task.detached(priority: .utility) { () -> ([String: [String]], [Op]) in
            var map: [String: [String]] = [:], ops: [Op] = []
            let now = Date().ms, kept = b.kept(id), names = Dictionary(b.albums(id).map { ($0.id, $0.name) }, uniquingKeysWith: { a, _ in a })
            try? b.base.together {
                for g in groups {
                    let key = "\(id)|album|\(g.id)"
                    let a: String
                    if let old = b.note(key) { a = old } else if let same = names.first(where: { $0.value == g.name })?.key { a = same; b.note(key, same) } else { a = "a" + Names.random(6); b.note(key, a) }
                    if b.note(key + "|named") != g.name { // 새 앨범이거나 이름을 바꿨다
                        if names[a] != g.name { var o = Op("album", a, at: now); o.name = g.name; ops.append(o) }
                        b.note(key + "|named", g.name)
                    }
                    var inside: Set<String>?
                    for x in g.assets {
                        map[x, default: []].append(a)
                        guard let p = kept[x]?.photo, b.note("\(key)|\(p)") == nil else { continue } // 한 번 넣은 뒤에 보관한 곳에서 뺀 것은 다시 넣지 않는다
                        if inside == nil { inside = Set(b.shots(id, album: a).map(\.id)) }
                        if !inside!.contains(p) { var o = Op("in", p, at: now); o.album = a; o.on = true; ops.append(o) }
                        b.note("\(key)|\(p)", "1")
                    }
                }
            }
            return (map, ops)
        }.value
        if !ops.isEmpty { await s.keeper.add(ops) }
        return map
    }

    func refresh() async {
        await withTaskGroup(of: Void.self) { g in for s in spots { g.addTask { await s.refresh() } } }
        await scan()
    }

    /// PC 가 이 앱을 언제까지 열리게 해 두었는지 알려 주었다. 달라졌으면 하루 전 알림도 다시 맞춘다.
    func heard(_ x: PCInfo.Signed) {
        Signed.heard(x)
        let now = Signed.now
        guard now != term else { return }
        term = now
        Task { await Signed.remind() }
    }

    // MARK: 앞으로 나올 때와 뒤로 갈 때

    func appear() {
        front = true
        photos = PhotoSource.allowed
        listen()
        carrier.sleep(false)
        budget.set(400 << 20)
        if rest != .invalid { UIApplication.shared.endBackgroundTask(rest); rest = .invalid }
        Task { await refresh(); await people.daily(); await Signed.remind() }
        ticking?.cancel()
        ticking = Task {
            var n = 0
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(4))
                if Task.isCancelled { return }
                n += 1
                for s in spots { await tick(s, slowly: n % 5 == 0) }
            }
        }
    }

    /// 앱이 열려 있는 동안 몇 초마다: 끊겼던 곳이 돌아왔는지, PC 가 옮기는 중인지, PC 에서 보낸 것이 있는지 본다. slowly 는 20초마다 참이다.
    private func tick(_ s: Spot, slowly: Bool) async {
        if case .bad = s.reach { if slowly { await s.refresh(); if s.works { await scan() } }; return }
        if !s.place.isPC || s.old { if slowly { await mend(s) }; return }
        if s.reach == .far, !slowly { return }
        do {
            let x = try await s.store.news()
            await s.look()
            if let g = x.signed { heard(g) }
            if x.moving != s.held { s.held = x.moving; if !x.moving { await s.refresh(); await scan() } } else if slowly, s.status.trouble != nil || x.away { await mend(s) }
            if x.indexed != s.counted, !(s.status.running && s.status.left > 0) { s.counted = x.indexed; await s.reread() }
            if x.inbox > 0 { inbox.open(s) } else { inbox.none(s) }
        } catch Trouble.missing { s.old = true } catch { if !Task.isCancelled { await s.refresh(); await scan() } }
    }

    private func mend(_ s: Spot) async {
        if s.status.trouble != nil { await s.refresh(); if s.works, may(s), !s.held { await s.keeper.start() } } else if !(await s.store.route.still()) { await s.refresh() }
    }

    func disappear() {
        front = false
        ticking?.cancel()
        if Night.going { return } // '지금 모두 보관'을 화면을 나가서도 이어서 하는 중이다
        settle()
    }

    /// 잠들 준비를 한다. 케이블의 창구를 닫고, 남은 것은 iOS 에 맡겨 Wi-Fi 로 보내게 한다.
    func settle() {
        budget.set(roomy())
        Night.plan()
        let wired = spots.contains { $0.reach == .cable }
        guard rest == .invalid, spots.contains(where: { $0.status.running }) else { listen(); carrier.sleep(true); return }
        rest = UIApplication.shared.beginBackgroundTask { [self] in stopRest() }
        Task { // 잠들기 전에 되도록 많이 꺼내 iOS 에 맡긴다
            if wired { for s in spots where s.reach == .cable { await s.keeper.flush() } } // 이미 보낸 것의 기록까지는 케이블로 마친다
            if !front { listen(); carrier.sleep(true) }
            if wired { for s in spots { await s.store.route.lost() } }
            for s in spots where !thrifty { await s.keeper.flush() }
            while UIApplication.shared.backgroundTimeRemaining > 6, front == false, spots.contains(where: { $0.status.running && $0.status.trouble == nil && $0.status.left > 0 }) { try? await Task.sleep(for: .seconds(1)) }
            for s in spots where !thrifty { await s.keeper.flush() }
            stopRest()
        }
    }

    private func stopRest() {
        guard rest != .invalid else { return }
        UIApplication.shared.endBackgroundTask(rest)
        rest = .invalid
    }

    /// 잠든 사이에 보낼 것을 꺼내 둘 자리. 남은 자리의 3분의 1, 많아도 1.5GB.
    private func roomy() -> Int64 {
        let free = (try? home.resourceValues(forKeys: [.volumeAvailableCapacityForImportantUsageKey]))?.volumeAvailableCapacityForImportantUsage ?? 0
        return min(1536 << 20, max(128 << 20, free / 3))
    }

    /// 뒤에서 깨어났을 때 한 차례 보관한다.
    func work(until: @escaping @MainActor () -> Bool) async {
        photos = PhotoSource.allowed
        for _ in 0..<20 where !network.on { try? await Task.sleep(for: .milliseconds(100)) } // 막 깨어났으면 어느 네트워크인지 알 때까지 잠깐 기다린다
        guard !thrifty else { return }
        await refresh()
        await Signed.remind()
        await people.daily()
        while !until(), spots.contains(where: { $0.status.running && $0.status.trouble == nil && $0.status.left > 0 }) { try? await Task.sleep(for: .milliseconds(500)) }
        for s in spots { await s.keeper.flush() }
    }
}

/// 화면이 꺼져 있을 때도 보관한다.
enum Night {
    static let fresh = "app.movebox.refresh", night = "app.movebox.night"
    @MainActor private(set) static var going = false // '지금 모두 보관'을 화면을 나가서도 이어서 하는 중

    @MainActor static func register() {
        BGTaskScheduler.shared.register(forTaskWithIdentifier: fresh, using: .main) { t in MainActor.assumeIsolated { run(t, quick: true) } }
        BGTaskScheduler.shared.register(forTaskWithIdentifier: night, using: .main) { t in MainActor.assumeIsolated { run(t, quick: false) } }
    }

    static func plan() {
        let a = BGAppRefreshTaskRequest(identifier: fresh)
        a.earliestBeginDate = Date(timeIntervalSinceNow: 30 * 60)
        try? BGTaskScheduler.shared.submit(a)
        let b = BGProcessingTaskRequest(identifier: night)
        b.requiresNetworkConnectivity = true
        b.requiresExternalPower = true
        b.earliestBeginDate = Date(timeIntervalSinceNow: 60 * 60)
        try? BGTaskScheduler.shared.submit(b)
    }

    @MainActor private static func run(_ task: BGTask, quick: Bool) {
        plan()
        let m = Model.shared
        final class Flag { var over = false }
        let f = Flag(), began = Date()
        if !quick { m.carrier.sleep(false) } // 오래 할 수 있을 때는 바로 보낸다
        let w = Task { @MainActor in
            await m.work { f.over || (quick && Date().timeIntervalSince(began) > 20) }
            if !m.front { m.carrier.sleep(true) }
            task.setTaskCompleted(success: !f.over)
        }
        task.expirationHandler = { Task { @MainActor in f.over = true; if !m.front { m.carrier.sleep(true) }; _ = w } }
    }

    /// iOS 26 부터는 사용자가 누른 일을 화면을 나가도 끝까지 이어서 할 수 있다.
    @MainActor static func carryOn() {
        guard #available(iOS 26.0, *), let allowed = Bundle.main.object(forInfoDictionaryKey: "BGTaskSchedulerPermittedIdentifiers") as? [String], let wild = allowed.first(where: { $0.hasSuffix(".*") }) else { return }
        let id = String(wild.dropLast()) + Names.random(4), m = Model.shared
        guard BGTaskScheduler.shared.register(forTaskWithIdentifier: id, using: .main, launchHandler: { task in
            guard let task = task as? BGContinuedProcessingTask else { return task.setTaskCompleted(success: false) }
            MainActor.assumeIsolated {
                final class Flag { var over = false }
                let f = Flag()
                task.expirationHandler = { Task { @MainActor in f.over = true } }
                going = true
                m.carrier.sleep(false)
                Task { @MainActor in
                    while !f.over, m.spots.contains(where: { $0.status.running && $0.status.trouble == nil && $0.status.left > 0 }) {
                        let total = m.spots.reduce(0) { $0 + $1.status.total }, kept = m.spots.reduce(0) { $0 + $1.status.kept }
                        task.progress.totalUnitCount = Int64(max(1, total)); task.progress.completedUnitCount = Int64(kept)
                        task.updateTitle(t("사진 보관 중", "Keeping photos"), subtitle: t("\(Say.count(kept)) / \(Say.count(total))장", "\(Say.count(kept)) of \(Say.count(total))"))
                        try? await Task.sleep(for: .seconds(1))
                    }
                    going = false
                    if !m.front { m.settle() }
                    task.setTaskCompleted(success: true)
                }
            }
        }) else { return }
        let r = BGContinuedProcessingTaskRequest(identifier: id, title: t("사진 보관 중", "Keeping photos"), subtitle: t("화면을 나가도 이어집니다", "Continues when you leave the app"))
        r.strategy = .fail
        try? BGTaskScheduler.shared.submit(r)
    }
}
