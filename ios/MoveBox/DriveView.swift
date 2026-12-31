import QuickLook
import SwiftUI
import UIKit

/// 드라이브의 목록을 200개씩 받아 둔다.
@MainActor @Observable
final class Drive {
    static let part = 200

    let store: Store
    private(set) var ask = DriveAsk()
    private(set) var page: DrivePage?        // 첫 토막. 합계와 폴더가 들어 있다
    private(set) var turn = 0                // 목록이 통째로 바뀔 때마다 늘어난다
    private(set) var trouble: Trouble?
    private(set) var old = false             // PC 의 무브박스가 이 화면을 모르는 옛 판이다
    @ObservationIgnored private var parts: [Int: [DriveFile]] = [:]
    @ObservationIgnored private var asking: [Int: Task<Void, Never>] = [:]
    @ObservationIgnored private var run = 0
    @ObservationIgnored var got: ((Int) -> Void)? // 토막 하나가 왔다

    init(_ s: Store) { store = s }

    var total: Int { page?.total ?? 0 }
    var folders: [DriveFolder] { page?.folders ?? [] }

    func item(_ i: Int) -> DriveFile? {
        guard i >= 0, let p = parts[i / Drive.part], i % Drive.part < p.count else { return nil }
        return p[i % Drive.part]
    }

    /// 처음부터 다시 본다. 새 목록이 올 때까지는 보던 것을 그대로 둔다.
    func look(_ a: DriveAsk) async {
        run += 1
        let mine = run
        ask = a
        for t in asking.values { t.cancel() }
        asking = [:]
        do {
            let p = try await store.drive(a, from: 0, most: Drive.part)
            guard mine == run else { return }
            parts = [0: p.items]; page = p; trouble = nil; old = false; turn += 1
        } catch Trouble.missing { if mine == run { old = true } } catch let t as Trouble { if mine == run { trouble = t } } catch {}
    }

    /// i 번째가 든 토막을 받아 온다.
    @discardableResult func want(_ i: Int) -> Task<Void, Never>? {
        let n = i / Drive.part
        guard i >= 0, i < total, parts[n] == nil else { return nil }
        if let t = asking[n] { return t }
        let mine = run, a = ask
        let t = Task {
            let p = try? await store.drive(a, from: n * Drive.part, most: Drive.part)
            guard mine == run else { return }
            asking[n] = nil
            guard let p else { return }
            if p.v == page?.v { parts[n] = p.items; got?(n) } else { await look(a) } // 보는 사이에 드라이브가 바뀌었다
        }
        asking[n] = t
        return t
    }

    func have(_ r: Range<Int>) async { for n in Set(r.map { $0 / Drive.part }).sorted() { await want(n * Drive.part)?.value } }

    /// 보고 있는 동안 드라이브가 바뀌었는지 본다.
    func peek() async {
        guard let now = page, trouble == nil else { return await look(ask) }
        let mine = run
        guard let p = try? await store.drive(ask, from: 0, most: 1), mine == run else { return }
        if p.v != now.v || p.gone != now.gone { await look(ask) } else if p.busy != now.busy || p.seen != now.seen { page!.busy = p.busy; page!.seen = p.seen }
    }
}

// MARK: 화면

/// 저장소 드라이브의 모든 파일. 보고, 재생하고, 아이폰에 가져온다. 여기서 드라이브의 것을 바꾸거나 지우지는 않는다.
struct DriveView: View {
    let spot: Spot
    @State private var drive: Drive
    @State private var kind = ""
    @State private var area = ""
    @State private var dir = ""
    @State private var find = ""
    @State private var said = ""             // 다 적은 뒤의 찾는 말
    @AppStorage("driveSort") private var sort = "date"
    @AppStorage("driveUp") private var up = false
    @AppStorage("driveRows") private var rows = false
    @AppStorage("driveTree") private var tree = false
    @State private var choosing = false
    @State private var chosen: [String: DriveFile] = [:]
    @State private var viewing: At?
    @State private var asked: DriveFile?     // 아이폰이 열지 못하는 파일을 어떻게 할지 묻는다
    @State private var look: URL?
    @State private var share: Sharing?
    @State private var doing: String?
    @State private var work: Task<Void, Never>?
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    struct At: Identifiable { let id = UUID(); var index: Int }

    init(spot: Spot) { self.spot = spot; _drive = State(initialValue: Drive(spot.store)) }

    static let kinds = ["", "photo", "video", "doc", "audio", "etc"]
    static func title(_ k: String) -> String {
        switch k {
        case "photo": return t("사진", "Photos")
        case "video": return t("동영상", "Videos")
        case "doc": return t("문서", "Documents")
        case "audio": return t("음악", "Music")
        case "etc": return t("그 밖", "Other")
        default: return t("모두", "All")
        }
    }
    private static func count(_ n: Int) -> String { t("\(Say.count(n))개", n == 1 ? "1 item" : "\(Say.count(n)) items") }

    private var ask: DriveAsk { var a = DriveAsk(); a.kind = kind; a.area = area; a.tree = tree; a.dir = tree ? dir : ""; a.find = said; a.sort = sort; a.up = up; return a }

    var body: some View {
        VStack(spacing: 0) {
            if case .bad(let x) = spot.reach { TroubleBar(trouble: x, spot: spot) } else if let x = drive.trouble { TroubleBar(trouble: x, spot: spot) }
            if drive.old { note(t("PC의 무브박스를 새 판으로 바꿔 주세요", "Update MoveBox on your PC"), t("이 화면은 PC와 아이폰의 무브박스가 모두 새 판이어야 나옵니다.", "This screen needs the new version on both the PC and the iPhone.")) } else {
                chips
                if tree { path }
                files
            }
        }
        .background(theme.page.ignoresSafeArea())
        .searchable(text: $find, prompt: t("드라이브에서 찾기", "Search the drive"))
        .toolbar { bar }
        .toolbar(choosing ? .hidden : .automatic, for: .tabBar)
        .overlay(alignment: .bottom) { if let doing { strip(doing) } }
        .task(id: find) { try? await Task.sleep(for: .milliseconds(300)); if !Task.isCancelled { said = find.trimmingCharacters(in: .whitespaces) } }
        .task(id: Looking(ask: ask, on: spot.works)) {
            await drive.look(ask)
            while !Task.isCancelled { // 보고 있는 동안에만 드라이브를 따라간다
                try? await Task.sleep(for: .seconds(drive.page?.busy == true ? 1.5 : spot.reach == .far ? 20 : 5))
                if Task.isCancelled { return }
                await drive.peek()
            }
        }
        .fullScreenCover(item: $viewing) { DriveViewer(spot: spot, drive: drive, at: $0.index) }
        .quickLookPreview($look)
        .sheet(item: $share) { ShareSheet(items: $0.items) }
        .confirmationDialog(asked?.name ?? "", isPresented: Binding(get: { asked != nil }, set: { if !$0 { asked = nil } }), titleVisibility: .visible, presenting: asked) { f in
            Button(t("아이폰에 저장", "Save to iPhone")) { save([f]) }
            Button(t("공유", "Share")) { send([f]) }
        } message: { f in Text(Say.size(f.n) + ", " + Say.moment(f.at)) }
        .onChange(of: choosing) { _, on in if !on { chosen = [:] } }
    }

    private struct Looking: Equatable { var ask: DriveAsk; var on: Bool }

    private func note(_ a: String, _ b: String) -> some View {
        VStack(spacing: 8) { Text(a).font(.title3.weight(.semibold)).foregroundStyle(theme.ink); Text(b).foregroundStyle(theme.dim) }.multilineTextAlignment(.center).padding(30).frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    /// 종류마다 몇 개인지. 누르면 그것만 본다.
    private var chips: some View {
        let counts = drive.page?.counts ?? [:], all = counts.values.reduce(0, +)
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(DriveView.kinds, id: \.self) { k in
                    let n = k.isEmpty ? all : counts[k] ?? 0, on = kind == k
                    Button { kind = k } label: {
                        HStack(spacing: 5) { Text(DriveView.title(k)).fontWeight(.semibold); Text(Say.count(n)).monospacedDigit().opacity(0.75) }.font(.subheadline)
                            .padding(.horizontal, 12).padding(.vertical, 7)
                            .foregroundStyle(on ? theme.page : theme.ink).background(on ? theme.ink : theme.panel, in: RoundedRectangle(cornerRadius: 8))
                    }.disabled(n == 0 && !on).opacity(n == 0 && !on ? 0.45 : 1).accessibilityAddTraits(on ? .isSelected : []).accessibilityIdentifier("kind-" + (k.isEmpty ? "all" : k))
                }
            }.padding(.horizontal, 14).padding(.vertical, 8)
        }
    }

    /// 폴더별로 볼 때 지금 어디인지. 누르면 그 폴더로 돌아간다.
    private var path: some View {
        let parts = dir.isEmpty ? [] : dir.split(separator: "/").map(String.init)
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                ForEach(0...parts.count, id: \.self) { i in
                    if i > 0 { Image(systemName: "chevron.right").font(.caption2).foregroundStyle(theme.dim) }
                    Button(i == 0 ? spot.place.name : parts[i - 1]) { dir = parts.prefix(i).joined(separator: "/") }.font(.subheadline.weight(i == parts.count ? .semibold : .regular)).foregroundStyle(i == parts.count ? theme.ink : theme.strong).disabled(i == parts.count)
                }
            }.padding(.horizontal, 14).padding(.bottom, 8)
        }.defaultScrollAnchor(.trailing).accessibilityIdentifier("drivePath")
    }

    @ViewBuilder private var files: some View {
        if let p = drive.page {
            if p.gone { note(t("PC에 드라이브가 없습니다", "The drive is not connected"), t("드라이브를 PC에 꽂으면 여기에 모든 파일이 나옵니다.", "Plug it into the PC and every file on it appears here.")) } else if p.total == 0, p.folders.isEmpty, !p.busy { note(said.isEmpty && kind.isEmpty && area.isEmpty ? t("파일이 없습니다", "No files") : t("조건에 맞는 파일이 없습니다", "Nothing matches"), "") } else {
                HStack {
                    Text(p.busy ? t("드라이브를 살피는 중, 지금까지 \(DriveView.count(p.seen))", "Looking through the drive, \(DriveView.count(p.seen)) so far") : DriveView.count(p.total) + ", " + Say.size(p.bytes)).monospacedDigit().accessibilityIdentifier("driveSum")
                    Spacer()
                    if !area.isEmpty { Text(DriveView.areas.first { $0.0 == area }?.1 ?? "") }
                }.font(.caption).foregroundStyle(theme.dim).padding(.horizontal, 14).padding(.bottom, 6)
                DriveGrid(drive: drive, turn: drive.turn, rows: rows, columns: Binding(get: { m.prefs.columns }, set: { m.prefs.columns = $0 }), theme: theme, sharp: spot.reach == .cable || spot.reach == .near, choosing: $choosing, chosen: $chosen,
                          open: { i in if let f = drive.item(i) { open(f, i) } }, enter: { dir = $0.p }, pull: { await drive.look(ask) })
                    .ignoresSafeArea(edges: .horizontal)
            }
        } else if drive.trouble == nil { ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity) } else { Spacer() }
    }

    static var areas: [(String, String)] { [("", t("드라이브 전체", "Whole drive")), ("moved", t("휴대폰에서 옮긴 것", "Moved from phones")), ("rest", t("그 밖의 파일", "Everything else"))] }

    @ToolbarContentBuilder private var bar: some ToolbarContent {
        ToolbarItemGroup(placement: .topBarTrailing) {
            if choosing { Button(t("완료", "Done")) { choosing = false }.fontWeight(.semibold).accessibilityIdentifier("doneChoosing") } else {
                Menu {
                    if !rows { Zoomer(columns: Binding(get: { m.prefs.columns }, set: { m.prefs.columns = $0 })) }
                    Picker(t("보는 모양", "View"), selection: $rows) { Label(t("바둑판", "Grid"), systemImage: "square.grid.3x3").tag(false); Label(t("목록", "List"), systemImage: "list.bullet").tag(true) }
                    Toggle(isOn: Binding(get: { tree }, set: { tree = $0; dir = "" })) { Label(t("폴더별로", "By folder"), systemImage: "folder") }
                    Picker(t("정렬", "Sort"), selection: Binding(get: { sort }, set: { sort = $0; up = $0 == "name" || $0 == "kind" })) { Text(t("날짜", "Date")).tag("date"); Text(t("이름", "Name")).tag("name"); Text(t("크기", "Size")).tag("size"); Text(t("종류", "Kind")).tag("kind") }
                    Button { up.toggle() } label: { Label(DriveView.way(sort, up), systemImage: up ? "arrow.up" : "arrow.down") }
                    Picker(t("어디", "Where"), selection: $area) { ForEach(DriveView.areas, id: \.0) { Text($0.1).tag($0.0) } }
                } label: { Image(systemName: area.isEmpty ? "ellipsis.circle" : "ellipsis.circle.fill") }.accessibilityLabel(t("보기 방식", "View options")).accessibilityIdentifier("driveMenu")
                Button(t("선택", "Select")) { choosing = true }.disabled(drive.total == 0).accessibilityIdentifier("chooseFiles")
            }
        }
        if choosing {
            ToolbarItemGroup(placement: .bottomBar) {
                let list = Array(chosen.values)
                Button { send(list) } label: { Image(systemName: "square.and.arrow.up") }.disabled(list.isEmpty).accessibilityLabel(t("공유", "Share"))
                Spacer()
                Text(list.isEmpty ? t("파일을 고르세요", "Select files") : DriveView.count(list.count) + ", " + Say.size(list.reduce(0) { $0 + $1.n })).font(.subheadline).foregroundStyle(theme.ink)
                Spacer()
                Button { save(list) } label: { Image(systemName: "square.and.arrow.down") }.disabled(list.isEmpty).accessibilityLabel(t("아이폰에 저장", "Save to iPhone")).accessibilityIdentifier("saveFiles")
            }
        }
    }

    /// 지금의 순서. 누르면 거꾸로 선다.
    static func way(_ sort: String, _ up: Bool) -> String {
        switch sort {
        case "name": return up ? t("가나다순", "A to Z") : t("거꾸로", "Z to A")
        case "size": return up ? t("작은 것부터", "Smallest first") : t("큰 것부터", "Largest first")
        case "kind": return up ? t("종류순", "By kind") : t("거꾸로", "Reversed")
        default: return up ? t("오래된 것부터", "Oldest first") : t("새것부터", "Newest first")
        }
    }

    private func strip(_ text: String) -> some View {
        HStack(spacing: 12) {
            ProgressView(); Text(text).font(.subheadline).monospacedDigit().lineLimit(1).truncationMode(.middle)
            Spacer()
            Button(t("그만", "Stop")) { work?.cancel() }.font(.subheadline.weight(.semibold)).foregroundStyle(theme.strong)
        }.padding(.horizontal, 16).padding(.vertical, 12).foregroundStyle(theme.ink).background(theme.panel)
    }

    // MARK: 하는 일

    private func open(_ f: DriveFile, _ i: Int) {
        if f.shows { viewing = At(index: i) } else if f.k == "etc" { asked = f } else { // 문서와 음악은 받아서 바로 연다
            run { look = try await Fetch.named(spot, [f]) { n in Task { @MainActor in say(t("받는 중", "Downloading"), n, f.n) } }.first }
        }
    }

    private func say(_ what: String, _ n: Int64, _ all: Int64) { if doing != nil { doing = what + " \(Int(min(100, n * 100 / max(1, all))))%" } }

    private func run(_ f: @escaping () async throws -> Void) {
        guard work == nil else { return }
        doing = t("받는 중", "Downloading")
        work = Task { do { try await f() } catch { if !Task.isCancelled { m.say(error, spot) } }; doing = nil; work = nil }
    }

    private func send(_ list: [DriveFile]) {
        let all = list.reduce(0) { $0 + $1.n }
        run { share = Sharing(items: try await Fetch.named(spot, list) { n in Task { @MainActor in say(t("받는 중", "Downloading"), n, all) } }); choosing = false }
    }

    private func save(_ list: [DriveFile]) {
        let all = list.reduce(0) { $0 + $1.n }
        run { let r = try await Fetch.save(spot, list) { n in Task { @MainActor in say(t("아이폰에 넣는 중", "Saving"), n, all) } }; choosing = false; m.say(t("아이폰에 저장했습니다", "Saved to this iPhone"), r) }
    }
}

/// 드라이브의 파일을 아이폰에 가져온다.
enum Fetch {
    /// 공유하거나 열어 볼 수 있게 원래 이름으로 받아 둔다.
    @MainActor static func named(_ spot: Spot, _ list: [DriveFile], moved: @escaping @Sendable (Int64) -> Void) async throws -> [URL] {
        let folder = FileManager.default.temporaryDirectory.appending(path: "open-" + Names.random(4))
        var out: [URL] = [], base: Int64 = 0
        guard Put.free > list.reduce(0, { $0 + $1.n }) + (100 << 20) else { throw CocoaError(.fileWriteOutOfSpace) }
        for f in list {
            let from = base
            if f.shows { out.append(try await Originals.shared.named(spot.store, f.note, f.name, in: folder) { moved(from + $0) }) } else {
                try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
                let have = Set(((try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? []).map { $0.lowercased() }), to = folder.appending(path: Names.free(f.name, among: have))
                try await spot.store.fetch(f.key, to: to) { moved(from + $0) }
                out.append(to)
            }
            base += f.n
        }
        return out
    }

    /// 사진과 동영상은 사진 앱에, 나머지는 '파일' 앱의 무브박스 폴더에 넣는다. 무엇을 어디에 넣었는지 알려 줄 말을 돌려준다.
    @MainActor static func save(_ spot: Spot, _ list: [DriveFile], moved: @escaping @Sendable (Int64) -> Void) async throws -> String {
        let m = Model.shared, dir = FileManager.default.temporaryDirectory.appending(path: "save-" + Names.random(4)), rest = Rest()
        if list.contains(where: \.shows), m.photos == .notDetermined { await m.askPhotos() }
        guard !list.contains(where: \.shows) || m.photos == .authorized || m.photos == .limited else { throw Trouble.odd(0, t("사진 접근을 허용해 주세요", "Please allow access to Photos")) }
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir); rest.end() }
        var photos = 0, files = 0, odd = 0, base: Int64 = 0
        for f in list {
            guard Put.free > f.n + (150 << 20) else { throw CocoaError(.fileWriteOutOfSpace) }
            let u = dir.appending(path: Names.random(4) + Names.split(f.name).ext), from = base
            try await spot.store.fetch(f.key, to: u) { moved(from + $0) }
            base += f.n
            if f.shows, let a = try? await Put.photo([.init(name: f.name, video: f.k == "video", at: f.t * 1000, file: u)]) { for x in a { m.gave(x, spot) }; photos += 1; continue }
            if f.shows { odd += 1 }
            try Put.file(u, f.name, at: f.t * 1000)
            files += 1
        }
        return Say.put(photos: photos, files: files, odd: odd)
    }
}

// MARK: 목록

/// 폴더는 줄로, 파일은 바둑판이나 줄로 놓는다. 칸의 자리를 셈으로 바로 알아내므로 파일이 몇십만 개여도 가볍다.
final class Shelves: UICollectionViewLayout {
    static let line: CGFloat = 58, gap: CGFloat = 2
    var folders = 0, files = 0, columns = 4, rows = false
    private(set) var side: CGFloat = 0
    private var width: CGFloat = 0, n = 1

    override func prepare() {
        super.prepare()
        guard let v = collectionView else { return }
        width = v.bounds.width - v.adjustedContentInset.left - v.adjustedContentInset.right
        n = rows ? 1 : max(1, width > 600 ? columns * 2 : columns)
        side = ((width - CGFloat(n - 1) * Shelves.gap) / CGFloat(n) * 3).rounded(.down) / 3
    }

    private var top: CGFloat { folders == 0 ? 0 : CGFloat(folders) * Shelves.line + 8 }
    private var step: CGFloat { rows ? Shelves.line : side + Shelves.gap }

    override var collectionViewContentSize: CGSize { CGSize(width: max(0, width), height: top + CGFloat((files + n - 1) / n) * step) }

    func frame(_ p: IndexPath) -> CGRect {
        if p.section == 0 { return CGRect(x: 0, y: CGFloat(p.item) * Shelves.line, width: width, height: Shelves.line) }
        let r = CGFloat(p.item / n)
        return rows ? CGRect(x: 0, y: top + r * step, width: width, height: Shelves.line) : CGRect(x: CGFloat(p.item % n) * (side + Shelves.gap), y: top + r * step, width: side, height: side)
    }

    override func layoutAttributesForItem(at p: IndexPath) -> UICollectionViewLayoutAttributes? {
        guard p.item < (p.section == 0 ? folders : files) else { return nil }
        let a = UICollectionViewLayoutAttributes(forCellWith: p)
        a.frame = frame(p)
        return a
    }

    override func layoutAttributesForElements(in rect: CGRect) -> [UICollectionViewLayoutAttributes]? {
        var out: [UICollectionViewLayoutAttributes] = []
        if rect.minY < top, folders > 0 {
            let a = max(0, Int(rect.minY / Shelves.line)), b = min(folders - 1, Int(rect.maxY / Shelves.line))
            if a <= b { for i in a...b { if let x = layoutAttributesForItem(at: IndexPath(item: i, section: 0)) { out.append(x) } } }
        }
        if files > 0, step > 0, rect.maxY >= top {
            let a = max(0, Int((rect.minY - top) / step)) * n, b = min(files - 1, (Int((rect.maxY - top) / step) + 1) * n - 1)
            if a <= b { for i in a...b { if let x = layoutAttributesForItem(at: IndexPath(item: i, section: 1)) { out.append(x) } } }
        }
        return out
    }

    override func shouldInvalidateLayout(forBoundsChange b: CGRect) -> Bool { b.width != collectionView?.bounds.width }
}

struct DriveGrid: UIViewControllerRepresentable {
    var drive: Drive
    var turn: Int
    var rows: Bool
    @Binding var columns: Int
    var theme: Theme
    var sharp: Bool                          // 가까운 길로 이어져 있어 크게 볼 때 원본을 받아도 되는지
    @Binding var choosing: Bool
    @Binding var chosen: [String: DriveFile]
    var open: (Int) -> Void
    var enter: (DriveFolder) -> Void
    var pull: () async -> Void

    func makeUIViewController(context: Context) -> DriveController { DriveController() }
    func updateUIViewController(_ v: DriveController, context: Context) { v.take(self) }
}

final class DriveController: UICollectionViewController {
    private var me: DriveGrid?
    private let flow = Shelves()
    private var pinch: Pinch?
    private var ask: DriveAsk?
    private var turn = -1
    private var per = 0
    private let bubble = UILabel()           // 넘기는 동안 어디쯤인지 알려 준다
    private var hush: Task<Void, Never>?

    init() { super.init(collectionViewLayout: flow) }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        collectionView.register(FileTile.self, forCellWithReuseIdentifier: "t")
        collectionView.register(FileLine.self, forCellWithReuseIdentifier: "l")
        collectionView.register(FileLine.self, forCellWithReuseIdentifier: "f")
        collectionView.alwaysBounceVertical = true
        collectionView.allowsMultipleSelectionDuringEditing = true
        collectionView.accessibilityIdentifier = "drive"
        view.clipsToBounds = true
        let r = UIRefreshControl()
        r.addAction(UIAction { [weak self] _ in Task { await self?.me?.pull(); r.endRefreshing() } }, for: .valueChanged)
        collectionView.refreshControl = r
        pinch = Pinch(collectionView, now: { [weak self] in self?.me?.columns ?? 4 }) { [weak self] n, p, y in self?.zoom(n, p, y) }
        bubble.font = .systemFont(ofSize: 15, weight: .semibold); bubble.textColor = .white; bubble.textAlignment = .center
        bubble.backgroundColor = UIColor.black.withAlphaComponent(0.68); bubble.layer.cornerRadius = 8; bubble.clipsToBounds = true; bubble.alpha = 0; bubble.isAccessibilityElement = false
        view.addSubview(bubble)
    }

    func take(_ g: DriveGrid) {
        let old = me
        me = g
        collectionView.backgroundColor = UIColor(g.theme.page)
        g.drive.got = { [weak self] n in self?.fill(n) }
        let shape = flow.rows != g.rows
        if turn != g.turn || shape || old?.theme != g.theme {
            let fresh = ask != g.drive.ask || shape // 다른 조건이면 맨 위부터, 드라이브만 바뀌었으면 보던 자리 그대로
            turn = g.turn; ask = g.drive.ask
            flow.folders = g.drive.folders.count; flow.files = g.drive.total; flow.rows = g.rows; flow.columns = g.columns; per = g.columns
            flow.invalidateLayout()
            collectionView.reloadData()
            if fresh, old != nil { collectionView.setContentOffset(CGPoint(x: 0, y: -collectionView.adjustedContentInset.top), animated: false) }
        } else if per != g.columns { per = g.columns; flow.columns = g.columns; flow.invalidateLayout(); collectionView.layoutIfNeeded(); sharpen() }
        if g.choosing != collectionView.isEditing {
            collectionView.isEditing = g.choosing
            if !g.choosing { for i in collectionView.indexPathsForSelectedItems ?? [] { collectionView.deselectItem(at: i, animated: false) } }
        }
        if g.choosing { mark() }
    }

    /// 목록을 다시 받아도 고른 것은 그대로 골라 둔다.
    private func mark() {
        guard let me else { return }
        let on = Set(collectionView.indexPathsForSelectedItems ?? [])
        for i in collectionView.indexPathsForVisibleItems where i.section == 1 {
            let want = me.drive.item(i.item).map { me.chosen[$0.p] != nil } ?? false
            if want, !on.contains(i) { collectionView.selectItem(at: i, animated: false, scrollPosition: []) } else if !want, on.contains(i) { collectionView.deselectItem(at: i, animated: false) }
        }
    }

    private func zoom(_ n: Int, _ p: IndexPath?, _ y: CGFloat) {
        guard let me, !me.rows else { return }
        per = n
        me.columns = n
        UIView.animate(withDuration: 0.32, delay: 0, usingSpringWithDamping: 0.92, initialSpringVelocity: 0, options: [.allowUserInteraction, .beginFromCurrentState]) { [self] in
            flow.columns = n
            flow.invalidateLayout()
            collectionView.layoutIfNeeded()
            guard let p else { return }
            let i = collectionView.adjustedContentInset, end = max(-i.top, flow.collectionViewContentSize.height + i.bottom - collectionView.bounds.height)
            collectionView.contentOffset.y = min(end, max(-i.top, flow.frame(p).midY - y))
            collectionView.layoutIfNeeded()
        } completion: { [weak self] _ in self?.sharpen() }
    }

    override func numberOfSections(in collectionView: UICollectionView) -> Int { 2 }
    override func collectionView(_ collectionView: UICollectionView, numberOfItemsInSection section: Int) -> Int { section == 0 ? flow.folders : flow.files }

    override func collectionView(_ collectionView: UICollectionView, cellForItemAt i: IndexPath) -> UICollectionViewCell {
        guard let me else { return UICollectionViewCell() }
        if i.section == 0 {
            let c = collectionView.dequeueReusableCell(withReuseIdentifier: "f", for: i) as! FileLine
            if i.item < me.drive.folders.count { c.show(me.drive.folders[i.item], me.theme) }
            return c
        }
        let c = collectionView.dequeueReusableCell(withReuseIdentifier: me.rows ? "l" : "t", for: i)
        fill(c, i)
        if me.drive.item(i.item) == nil { me.drive.want(i.item) }
        return c
    }

    private func fill(_ c: UICollectionViewCell, _ i: IndexPath) {
        guard let me else { return }
        let f = me.drive.item(i.item)
        if let c = c as? FileLine { c.show(f, me.drive.store, me.theme, whole: !me.drive.ask.tree) }
        if let c = c as? FileTile { c.show(f, me.drive.store, me.theme, small: flow.side < 60); clear(c, f) }
    }

    /// 토막이 왔다. 보이는 칸을 채운다.
    private func fill(_ n: Int) {
        for i in collectionView.indexPathsForVisibleItems where i.section == 1 && i.item / Drive.part == n { if let c = collectionView.cellForItem(at: i) { fill(c, i) } }
        if collectionView.isEditing { mark() }
    }

    private func sharpen() { for i in collectionView.indexPathsForVisibleItems where i.section == 1 { if let c = collectionView.cellForItem(at: i) as? FileTile { clear(c, me?.drive.item(i.item)) } } }
    private func clear(_ c: FileTile, _ f: DriveFile?) {
        guard let me, me.sharp, flow.side > 170, let f, f.k == "photo" else { return }
        c.sharpen(me.drive.store, f, flow.side * traitCollection.displayScale)
    }

    override func collectionView(_ collectionView: UICollectionView, shouldSelectItemAt i: IndexPath) -> Bool { !collectionView.isEditing || i.section == 1 && me?.drive.item(i.item) != nil }
    override func collectionView(_ collectionView: UICollectionView, didSelectItemAt i: IndexPath) {
        guard let me else { return }
        if collectionView.isEditing { if let f = me.drive.item(i.item) { me.chosen[f.p] = f }; return }
        collectionView.deselectItem(at: i, animated: false)
        if i.section == 0 { if i.item < me.drive.folders.count { me.enter(me.drive.folders[i.item]) } } else { me.open(i.item) }
    }
    override func collectionView(_ collectionView: UICollectionView, didDeselectItemAt i: IndexPath) { if collectionView.isEditing, let f = me?.drive.item(i.item) { me?.chosen[f.p] = nil } }
    override func collectionView(_ collectionView: UICollectionView, willDisplay cell: UICollectionViewCell, forItemAt i: IndexPath) {
        guard collectionView.isEditing, i.section == 1, let me, let f = me.drive.item(i.item), me.chosen[f.p] != nil, !cell.isSelected else { return }
        collectionView.selectItem(at: i, animated: false, scrollPosition: [])
    }
    override func collectionView(_ collectionView: UICollectionView, shouldBeginMultipleSelectionInteractionAt indexPath: IndexPath) -> Bool { collectionView.isEditing && indexPath.section == 1 }

    override func scrollViewDidScroll(_ v: UIScrollView) {
        guard let me, v.isDragging || v.isDecelerating || v.isTracking, v.contentOffset.y > 120, me.drive.total > 80, let i = collectionView.indexPathForItem(at: CGPoint(x: 10, y: v.contentOffset.y + v.adjustedContentInset.top + 30)), i.section == 1, let f = me.drive.item(i.item) else { return }
        let w = Calendar.current.dateComponents([.year, .month], from: f.at)
        switch me.drive.ask.sort {
        case "name": bubble.text = String(f.name.prefix(2)).uppercased()
        case "size": bubble.text = Say.size(f.n)
        case "kind": bubble.text = DriveView.title(f.k)
        default: bubble.text = Say.month(w.year ?? 0, w.month ?? 1)
        }
        let s = bubble.intrinsicContentSize
        bubble.frame = CGRect(x: ((view.bounds.width - s.width - 24) / 2).rounded(), y: view.safeAreaInsets.top + 10, width: s.width + 24, height: 32)
        if bubble.alpha == 0 { UIView.animate(withDuration: 0.15) { self.bubble.alpha = 1 } }
        hush?.cancel()
        hush = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(900))
            if !Task.isCancelled { UIView.animate(withDuration: 0.25) { self?.bubble.alpha = 0 } }
        }
    }
}

/// 파일 하나를 네모로 보인다. 작은 사진이 없으면 종류와 이름을 적는다.
final class FileTile: UICollectionViewCell {
    private let picture = UIImageView(), ext = UILabel(), name = UILabel(), play = UIImageView(), tick = UIImageView()
    private var job: Task<Void, Never>?, fine: Task<Void, Never>?
    private var tint = UIColor.systemBlue
    private var shown: DriveFile?

    override init(frame: CGRect) {
        super.init(frame: frame)
        picture.contentMode = .scaleAspectFill; picture.clipsToBounds = true
        ext.font = .systemFont(ofSize: 15, weight: .bold); ext.textAlignment = .center; ext.adjustsFontSizeToFitWidth = true; ext.minimumScaleFactor = 0.4
        name.font = .systemFont(ofSize: 11, weight: .medium); name.numberOfLines = 2; name.lineBreakMode = .byTruncatingMiddle
        play.image = UIImage(systemName: "play.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 12, weight: .semibold)); play.tintColor = .white
        play.layer.shadowOpacity = 0.6; play.layer.shadowRadius = 2; play.layer.shadowOffset = .zero
        for v in [picture, ext, name, play, tick] as [UIView] { v.translatesAutoresizingMaskIntoConstraints = false; contentView.addSubview(v) }
        let low = name.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -6)
        low.priority = .defaultHigh
        NSLayoutConstraint.activate([
            picture.topAnchor.constraint(equalTo: contentView.topAnchor), picture.bottomAnchor.constraint(equalTo: contentView.bottomAnchor), picture.leadingAnchor.constraint(equalTo: contentView.leadingAnchor), picture.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            ext.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 4), ext.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -4), ext.centerYAnchor.constraint(equalTo: contentView.centerYAnchor, constant: -8),
            name.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 6), name.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -6), low,
            play.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -6), play.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -6),
            tick.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -5), tick.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -5), tick.widthAnchor.constraint(equalToConstant: 22), tick.heightAnchor.constraint(equalToConstant: 22),
        ])
        isAccessibilityElement = true
        accessibilityIdentifier = "file"
    }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    func show(_ f: DriveFile?, _ store: Store, _ theme: Theme, small: Bool) {
        if let f, f == shown, picture.image != nil { return }
        job?.cancel(); fine?.cancel()
        shown = f
        tint = UIColor(theme.main)
        contentView.backgroundColor = UIColor(theme.panel)
        ext.textColor = UIColor(theme.dim); name.textColor = UIColor(theme.ink)
        picture.image = nil
        ext.text = nil; name.text = nil; play.isHidden = true
        guard let f else { accessibilityLabel = t("읽는 중", "Loading"); return }
        accessibilityLabel = f.name + ", " + DriveView.title(f.k) + ", " + Say.size(f.n)
        if f.shows, let i = Tiles.shared.cached(store.id, f) { picture.image = i; play.isHidden = f.k != "video"; return }
        if !f.shows || Tiles.shared.plain(store.id, f) { return words(f, small) }
        job = Task { [weak self] in
            let i = await Tiles.shared.image(store, f)
            guard !Task.isCancelled, let self, shown == f else { return }
            if let i { picture.image = i; play.isHidden = f.k != "video" } else { words(f, small) }
        }
    }

    private func words(_ f: DriveFile, _ small: Bool) { ext.text = f.ext.isEmpty ? "?" : f.ext; name.text = small ? nil : f.name }

    func sharpen(_ store: Store, _ f: DriveFile, _ side: CGFloat) {
        fine?.cancel()
        fine = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled, let i = await Tiles.shared.sharp(store, f.note, side), !Task.isCancelled, let self, shown == f else { return }
            job?.cancel()
            ext.text = nil; name.text = nil
            picture.image = i
        }
    }

    override func updateConfiguration(using state: UICellConfigurationState) {
        super.updateConfiguration(using: state)
        tick.isHidden = !state.isEditing
        contentView.alpha = state.isEditing && state.isSelected ? 0.62 : 1
        guard state.isEditing else { accessibilityTraits = shown?.shows == true ? .image : .button; return }
        let on = state.isSelected
        tick.image = UIImage(systemName: on ? "checkmark.circle.fill" : "circle", withConfiguration: UIImage.SymbolConfiguration(paletteColors: on ? [.white, tint] : [picture.image == nil ? .secondaryLabel : .white]).applying(UIImage.SymbolConfiguration(pointSize: 20)))
        accessibilityTraits = on ? [.button, .selected] : .button
    }

    override func prepareForReuse() { super.prepareForReuse(); job?.cancel(); fine?.cancel(); shown = nil; picture.image = nil }
}

/// 파일이나 폴더 하나를 줄로 보인다.
final class FileLine: UICollectionViewCell {
    private let picture = UIImageView(), ext = UILabel(), name = UILabel(), more = UILabel(), edge = UIView(), tick = UIImageView()
    private var job: Task<Void, Never>?
    private var tint = UIColor.systemBlue, folder = false
    private var shown: DriveFile?
    private var start: NSLayoutConstraint!

    override init(frame: CGRect) {
        super.init(frame: frame)
        picture.contentMode = .scaleAspectFill; picture.clipsToBounds = true; picture.layer.cornerRadius = 5
        ext.font = .systemFont(ofSize: 11, weight: .bold); ext.textAlignment = .center; ext.adjustsFontSizeToFitWidth = true; ext.minimumScaleFactor = 0.5
        name.font = .preferredFont(forTextStyle: .body); name.lineBreakMode = .byTruncatingMiddle; name.adjustsFontForContentSizeCategory = true; name.maximumContentSizeCategory = .accessibilityMedium
        more.font = .systemFont(ofSize: 12); more.lineBreakMode = .byTruncatingMiddle
        let words = UIStackView(arrangedSubviews: [name, more])
        words.axis = .vertical; words.spacing = 1
        for v in [tick, picture, ext, words, edge] as [UIView] { v.translatesAutoresizingMaskIntoConstraints = false; contentView.addSubview(v) }
        start = picture.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 14)
        NSLayoutConstraint.activate([
            start, picture.centerYAnchor.constraint(equalTo: contentView.centerYAnchor), picture.widthAnchor.constraint(equalToConstant: 42), picture.heightAnchor.constraint(equalToConstant: 42),
            ext.leadingAnchor.constraint(equalTo: picture.leadingAnchor, constant: 2), ext.trailingAnchor.constraint(equalTo: picture.trailingAnchor, constant: -2), ext.centerYAnchor.constraint(equalTo: picture.centerYAnchor),
            words.leadingAnchor.constraint(equalTo: picture.trailingAnchor, constant: 12), words.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -14), words.centerYAnchor.constraint(equalTo: contentView.centerYAnchor),
            tick.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 14), tick.centerYAnchor.constraint(equalTo: contentView.centerYAnchor), tick.widthAnchor.constraint(equalToConstant: 22), tick.heightAnchor.constraint(equalToConstant: 22),
            edge.leadingAnchor.constraint(equalTo: words.leadingAnchor), edge.trailingAnchor.constraint(equalTo: contentView.trailingAnchor), edge.bottomAnchor.constraint(equalTo: contentView.bottomAnchor), edge.heightAnchor.constraint(equalToConstant: 0.5),
        ])
        isAccessibilityElement = true
        accessibilityTraits = .button
    }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    private func dress(_ theme: Theme) {
        tint = UIColor(theme.main)
        name.textColor = UIColor(theme.ink); more.textColor = UIColor(theme.dim); ext.textColor = UIColor(theme.dim); edge.backgroundColor = UIColor(theme.line)
    }

    func show(_ d: DriveFolder, _ theme: Theme) {
        dress(theme)
        folder = true
        picture.backgroundColor = .clear; picture.contentMode = .center
        picture.image = UIImage(systemName: "folder.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 24))?.withTintColor(UIColor(theme.drive), renderingMode: .alwaysOriginal)
        ext.text = nil
        name.text = d.name
        more.text = t("\(Say.count(d.c))개", "\(Say.count(d.c)) items") + ", " + Say.size(d.n)
        accessibilityLabel = d.name + ", " + t("폴더", "folder") + ", " + (more.text ?? "")
        accessibilityIdentifier = "folder"
    }

    func show(_ f: DriveFile?, _ store: Store, _ theme: Theme, whole: Bool) {
        if let f, f == shown, name.text != nil { return }
        dress(theme)
        folder = false
        job?.cancel()
        shown = f
        picture.contentMode = .scaleAspectFill; picture.backgroundColor = UIColor(theme.panel); picture.image = nil
        accessibilityIdentifier = "file"
        guard let f else { name.text = nil; more.text = nil; ext.text = nil; return }
        name.text = f.name
        more.text = Say.size(f.n) + ", " + Say.day(f.at) + (whole && !f.folder.isEmpty ? ", " + f.folder : "")
        accessibilityLabel = f.name + ", " + (more.text ?? "")
        ext.text = f.ext.isEmpty ? "?" : f.ext
        guard f.shows, !Tiles.shared.plain(store.id, f) else { return }
        if let i = Tiles.shared.cached(store.id, f) { picture.image = i; ext.text = nil; return }
        job = Task { [weak self] in
            let i = await Tiles.shared.image(store, f)
            guard !Task.isCancelled, let self, let i, shown == f else { return }
            picture.image = i; ext.text = nil
        }
    }

    override func updateConfiguration(using state: UICellConfigurationState) {
        super.updateConfiguration(using: state)
        let editing = state.isEditing && !folder, on = state.isSelected
        tick.isHidden = !editing
        start.constant = editing ? 48 : 14
        contentView.alpha = state.isEditing && folder ? 0.4 : state.isHighlighted ? 0.6 : 1
        if editing { tick.image = UIImage(systemName: on ? "checkmark.circle.fill" : "circle", withConfiguration: UIImage.SymbolConfiguration(paletteColors: on ? [.white, tint] : [.secondaryLabel]).applying(UIImage.SymbolConfiguration(pointSize: 20))) }
        accessibilityTraits = editing && on ? [.button, .selected] : .button
    }

    override func prepareForReuse() { super.prepareForReuse(); job?.cancel(); shown = nil; name.text = nil }
}

// MARK: 크게 보기

/// 드라이브의 사진과 동영상을 한 장씩 크게 본다. 옆으로 넘기면 목록의 다음 것이 이어서 나온다.
struct DriveViewer: View {
    let spot: Spot
    let drive: Drive
    @State private var list: [DriveFile]
    @State private var index: Int
    @State private var low: Int              // list 가 목록의 어디부터 어디까지인지
    @State private var high: Int
    private let turn: Int
    @State private var bars = true
    @State private var share: Sharing?
    @State private var working = false
    @State private var growing = false
    @Environment(\.dismiss) private var dismiss
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    init(spot: Spot, drive: Drive, at i: Int) {
        self.spot = spot; self.drive = drive; turn = drive.turn
        var a = i, b = i
        while a > 0, i - a < 60, drive.item(a - 1) != nil { a -= 1 }
        while b < drive.total - 1, b - i < 60, drive.item(b + 1) != nil { b += 1 }
        let l = (a...b).compactMap { drive.item($0) }.filter(\.shows), id = drive.item(i)?.p
        _list = State(initialValue: l); _index = State(initialValue: l.firstIndex { $0.p == id } ?? 0); _low = State(initialValue: a); _high = State(initialValue: b)
    }

    private var file: DriveFile? { list.indices.contains(index) ? list[index] : nil }

    var body: some View {
        ZStack {
            (bars ? theme.page : Color.black).ignoresSafeArea()
            if !list.isEmpty { Pager(store: spot.store, list: list, big: { [store = spot.store] in $0.big(store) }, index: $index, bars: $bars).ignoresSafeArea() }
            if bars, let f = file { VStack(spacing: 0) { top(f); Spacer(); bottom(f) } }
        }
        .statusBarHidden(!bars)
        .animation(.easeOut(duration: 0.15), value: bars)
        .sheet(item: $share) { ShareSheet(items: $0.items) }
        .alert(m.notice?.title ?? "", isPresented: Binding(get: { m.notice != nil }, set: { if !$0 { m.notice = nil } })) { Button(t("확인", "OK")) {} } message: { Text(m.notice?.text ?? "") }
        .task(id: index) { await grow() }
    }

    /// 끝에 가까워지면 목록의 앞뒤를 더 잇는다.
    private func grow() async {
        guard !growing, turn == drive.turn else { return }
        growing = true
        defer { growing = false }
        if index > list.count - 6, high < drive.total - 1 {
            let to = min(drive.total, high + 1 + Drive.part)
            await drive.have(high + 1..<to)
            guard turn == drive.turn else { return }
            list += (high + 1..<to).compactMap { drive.item($0) }.filter(\.shows)
            high = to - 1
        }
        if index < 5, low > 0 {
            let from = max(0, low - Drive.part)
            await drive.have(from..<low)
            guard turn == drive.turn else { return }
            let more = (from..<low).compactMap { drive.item($0) }.filter(\.shows)
            list = more + list; index += more.count
            low = from
        }
    }

    private func top(_ f: DriveFile) -> some View {
        ZStack {
            VStack(spacing: 1) { Text(f.name).font(.subheadline.weight(.semibold)).lineLimit(1).truncationMode(.middle); Text(Say.moment(f.at) + ", " + Say.size(f.n)).font(.caption).foregroundStyle(theme.dim) }.padding(.horizontal, 52).accessibilityElement(children: .combine).accessibilityIdentifier("fileName")
            HStack { Button { dismiss() } label: { Image(systemName: "chevron.left").font(.title3.weight(.semibold)).frame(width: 44, height: 44) }.accessibilityLabel(t("뒤로", "Back")).accessibilityIdentifier("close"); Spacer() }
        }
        .foregroundStyle(theme.ink).padding(.horizontal, 6).padding(.vertical, 4)
        .background(theme.page.opacity(0.94).ignoresSafeArea(edges: .top))
    }

    private func bottom(_ f: DriveFile) -> some View {
        HStack {
            Button { run { share = Sharing(items: try await Fetch.named(spot, [f]) { _ in }) } } label: { Image(systemName: "square.and.arrow.up").font(.title3).frame(width: 48, height: 44) }.accessibilityLabel(t("공유", "Share"))
            Spacer()
            Text(f.folder).font(.caption).foregroundStyle(theme.dim).lineLimit(1).truncationMode(.head)
            Spacer()
            Button { run { let s = try await Fetch.save(spot, [f]) { _ in }; m.say(t("아이폰에 저장했습니다", "Saved to this iPhone"), s) } } label: { Image(systemName: "square.and.arrow.down").font(.title3).frame(width: 48, height: 44) }.accessibilityLabel(t("아이폰에 저장", "Save to iPhone")).accessibilityIdentifier("saveFile")
        }
        .foregroundStyle(theme.strong).padding(.horizontal, 14).padding(.vertical, 4)
        .background(theme.page.opacity(0.94).ignoresSafeArea(edges: .bottom))
        .overlay(alignment: .top) { if working { ProgressView().progressViewStyle(.linear).tint(theme.drive) } }
        .disabled(working)
    }

    private func run(_ f: @escaping () async throws -> Void) {
        working = true
        Task { do { try await f() } catch { m.say(error, spot) }; working = false }
    }
}
