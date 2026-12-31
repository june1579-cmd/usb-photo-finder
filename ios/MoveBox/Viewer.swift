import AVKit
import PhotosUI
import SwiftUI
import UIKit

/// 사진 한 장씩 크게 보기.
struct Viewer: View {
    let spot: Spot
    @State var list: [Shot]
    @State var index: Int
    var album: String?
    @State private var bars = true
    @State private var details = false
    @State private var share: Sharing?
    @State private var working = false
    @State private var asking = false
    @State private var albums = false
    @Environment(\.dismiss) private var dismiss
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    private var shot: Shot? { list.indices.contains(index) ? list[index] : nil }

    var body: some View {
        ZStack {
            (bars ? theme.page : Color.black).ignoresSafeArea()
            if !list.isEmpty { Pager(store: spot.store, list: list, big: { [store = spot.store, book = spot.library.book] in $0.big(store, book) }, index: $index, bars: $bars).ignoresSafeArea() }
            if bars, let s = shot { VStack(spacing: 0) { top(s); Spacer(); bottom(s) } }
        }
        .statusBarHidden(!bars)
        .animation(.easeOut(duration: 0.15), value: bars)
        .sheet(isPresented: $details) { if let s = shot { Details(spot: spot, shot: s).presentationDetents([.medium, .large]).presentationBackground(theme.page) } }
        .sheet(item: $share) { ShareSheet(items: $0.items) }
        .sheet(isPresented: $albums) { if let s = shot { AlbumPicker(spot: spot, ids: [s.id]) } }
        .alert(m.notice?.title ?? "", isPresented: Binding(get: { m.notice != nil }, set: { if !$0 { m.notice = nil } })) { Button(t("확인", "OK")) {} } message: { Text(m.notice?.text ?? "") }
    }

    private func top(_ s: Shot) -> some View {
        let w = Say.taken(s.taken, s.tz)
        return ZStack {
            VStack(spacing: 1) { Text(w.day).font(.subheadline.weight(.semibold)); Text(w.time).font(.caption).foregroundStyle(theme.dim) }.accessibilityElement(children: .combine)
            HStack {
                Button { dismiss() } label: { Image(systemName: "chevron.left").font(.title3.weight(.semibold)).frame(width: 44, height: 44) }.accessibilityLabel(t("뒤로", "Back")).accessibilityIdentifier("close")
                Spacer()
                Button { details = true } label: { Image(systemName: "info.circle").font(.title3).frame(width: 44, height: 44) }.accessibilityLabel(t("자세히", "Details")).accessibilityIdentifier("info")
            }
        }
        .foregroundStyle(theme.ink)
        .padding(.horizontal, 6).padding(.vertical, 4)
        .background(theme.page.opacity(0.94).ignoresSafeArea(edges: .top))
    }

    private func bottom(_ s: Shot) -> some View {
        HStack {
            tool("square.and.arrow.up", t("공유", "Share")) { send(s) }
            Spacer()
            tool(s.fav ? "heart.fill" : "heart", s.fav ? t("즐겨찾기에서 빼기", "Remove from Favorites") : t("즐겨찾기", "Favorite")) { love(s) }
            Spacer()
            tool("rectangle.stack.badge.plus", t("앨범에 넣기", "Add to album")) { albums = true }
            Spacer()
            tool("square.and.arrow.down", t("아이폰에 저장", "Save to iPhone")) { save(s) }
            Spacer()
            tool("trash", t("휴지통으로 옮기기", "Move to trash")) { asking = true }
                .confirmationDialog(t("휴지통으로 옮길까요?", "Move to Recently Deleted?"), isPresented: $asking, titleVisibility: .visible) {
                    Button(t("휴지통으로 옮기기", "Move"), role: .destructive) { trash(s) }
                } message: { Text(t("30일 동안 '최근 삭제된 항목'에 있다가 \(spot.place.name)에서 지워집니다. 아이폰에 있는 사진은 그대로입니다.", "It stays in Recently Deleted for 30 days and is then removed from \(spot.place.name). Photos on this iPhone are not touched.")) }
        }
        .foregroundStyle(theme.strong)
        .padding(.horizontal, 14).padding(.vertical, 4)
        .background(theme.page.opacity(0.94).ignoresSafeArea(edges: .bottom))
        .overlay(alignment: .top) { if working { ProgressView().progressViewStyle(.linear).tint(theme.drive) } }
        .disabled(working)
    }

    private func tool(_ icon: String, _ name: String, _ act: @escaping () -> Void) -> some View {
        Button(action: act) { Image(systemName: icon).font(.title3).frame(width: 48, height: 44) }.accessibilityLabel(name)
    }

    private func run(_ f: @escaping () async throws -> Void) {
        working = true
        Task { do { try await f() } catch { m.say(error, spot) }; working = false }
    }

    private func love(_ s: Shot) {
        list[index].fav.toggle()
        let on = list[index].fav
        run { do { try await spot.library.favorite([s.id], on); await spot.reload() } catch { if let i = list.firstIndex(where: { $0.id == s.id }) { list[i].fav = s.fav }; throw error } }
    }

    private func trash(_ s: Shot) {
        run {
            try await spot.library.trash([s.id], true)
            await spot.reload()
            guard let i = list.firstIndex(where: { $0.id == s.id }) else { return }
            list.remove(at: i)
            if list.isEmpty { dismiss() } else if index >= list.count { index = list.count - 1 }
        }
    }

    private func send(_ s: Shot) { run { share = Sharing(items: try await Take.files(spot, [s])) } }
    private func save(_ s: Shot) {
        run {
            let n = try await Take.save(spot, [s])
            if n > 0 { m.say(t("아이폰에 저장했습니다", "Saved to this iPhone"), t("사진 앱에서 볼 수 있습니다.", "You can find it in Photos.")) }
        }
    }
}

struct Sharing: Identifiable { let id = UUID(); var items: [Any] }

struct ShareSheet: UIViewControllerRepresentable {
    var items: [Any]
    func makeUIViewController(context: Context) -> UIActivityViewController { UIActivityViewController(activityItems: items, applicationActivities: nil) }
    func updateUIViewController(_ v: UIActivityViewController, context: Context) {}
}

/// 보관한 사진을 꺼내 오는 일들.
enum Take {
    /// 공유할 파일들. 편집한 사진은 편집한 모습을 꺼낸다.
    static func files(_ spot: Spot, _ shots: [Shot], step: (@Sendable (Int) -> Void)? = nil) async throws -> [URL] {
        let folder = FileManager.default.temporaryDirectory.appending(path: "share-" + Names.random(4))
        var out: [URL] = []
        for (i, s) in shots.enumerated() {
            let files = spot.library.book.files(spot.id, s.id)
            guard let f = shown(files) else { continue }
            let last = String(f.k.split(separator: "/").last ?? "")
            out.append(try await Originals.shared.named(spot.store, f, Names.plain(last), in: folder))
            step?(i + 1)
        }
        return out
    }

    /// 크게 볼 때 보일 파일
    static func shown(_ files: [FileNote]) -> FileNote? { for r in ["edited", "editedvideo", "photo", "video", "raw"] { if let f = files.first(where: { $0.r == r }) { return f } }; return files.first }

    /// 사진 앱에 다시 넣는다. 넣은 수를 돌려준다.
    @MainActor static func save(_ spot: Spot, _ shots: [Shot], step: (@Sendable (Int) -> Void)? = nil) async throws -> Int {
        let m = Model.shared
        if m.photos == .notDetermined { await m.askPhotos() }
        guard m.photos == .authorized || m.photos == .limited else { throw Trouble.odd(0, t("사진 접근을 허용해 주세요", "Please allow access to Photos")) }
        var n = 0
        for (i, s) in shots.enumerated() {
            let notes = spot.library.book.files(spot.id, s.id), edited = notes.contains { $0.r.hasPrefix("edited") }
            let want = notes.filter { edited ? $0.r.hasPrefix("edited") : $0.r != "raw" || !notes.contains { $0.r == "photo" } }
            var files: [(role: String, file: URL)] = []
            for f in want { files.append((f.r == "editedvideo" && s.kind != 1 ? "skip" : f.r, try await Originals.shared.get(spot.store, f))) }
            if let a = try await PhotoSource.insert(files, name: s.name, taken: s.taken, fav: s.fav), let x = PhotoSource.make(a) { // 다시 보관하느라 두 벌이 되지 않게 적어 둔다
                n += 1
                if !edited { try? spot.library.book.keep(spot.id, x.id, .init(mod: x.mod, photo: s.id, files: notes)) }
            }
            step?(i + 1)
        }
        return n
    }
}

/// 크게 볼 것 하나. 보관한 사진도 드라이브의 파일도 이것으로 보인다.
struct Big {
    var id: String
    var kind: Int                            // 1 이면 동영상
    var ready: UIImage?                      // 이미 있는 작은 사진
    var small: @Sendable () async -> UIImage?
    var files: () -> [FileNote]
}

extension Shot {
    func big(_ store: Store, _ book: Book) -> Big {
        Big(id: id, kind: kind, ready: tile.flatMap { Tiles.shared.cached(store.id, $0) }, small: { [tile] in if let tile { return await Tiles.shared.image(store, tile) }; return nil }, files: { book.files(store.id, id) })
    }
}

extension DriveFile {
    func big(_ store: Store) -> Big {
        Big(id: id, kind: k == "video" ? 1 : 0, ready: Tiles.shared.cached(store.id, self), small: { await Tiles.shared.image(store, self) }, files: { [note] })
    }
}

/// 옆으로 넘기기.
struct Pager<T: Identifiable>: UIViewControllerRepresentable where T.ID == String {
    let store: Store
    var list: [T]
    var big: (T) -> Big
    @Binding var index: Int
    @Binding var bars: Bool

    func makeCoordinator() -> Turn { Turn(self) }
    func makeUIViewController(context: Context) -> UIPageViewController {
        let p = UIPageViewController(transitionStyle: .scroll, navigationOrientation: .horizontal, options: [.interPageSpacing: 16])
        p.dataSource = context.coordinator; p.delegate = context.coordinator
        p.view.backgroundColor = .clear
        p.setViewControllers([context.coordinator.page(index)], direction: .forward, animated: false)
        return p
    }
    func updateUIViewController(_ p: UIPageViewController, context: Context) {
        context.coordinator.me = self
        if let now = p.viewControllers?.first as? Page {
            if list.indices.contains(index), now.big.id != list[index].id { p.setViewControllers([context.coordinator.page(index)], direction: .forward, animated: false) } // 보던 것을 지웠다
            now.bars(bars)
        }
    }

    final class Turn: NSObject, UIPageViewControllerDataSource, UIPageViewControllerDelegate {
        var me: Pager
        init(_ m: Pager) { me = m }
        func page(_ i: Int) -> Page {
            let p = Page(me.big(me.list[i]), me.store)
            p.tapped = { [weak self] in self?.me.bars.toggle() }
            return p
        }
        private func near(_ v: UIViewController, _ d: Int) -> UIViewController? {
            guard let p = v as? Page, let i = me.list.firstIndex(where: { $0.id == p.big.id }), me.list.indices.contains(i + d) else { return nil }
            return page(i + d)
        }
        func pageViewController(_ c: UIPageViewController, viewControllerBefore v: UIViewController) -> UIViewController? { near(v, -1) }
        func pageViewController(_ c: UIPageViewController, viewControllerAfter v: UIViewController) -> UIViewController? { near(v, 1) }
        func pageViewController(_ c: UIPageViewController, didFinishAnimating finished: Bool, previousViewControllers: [UIViewController], transitionCompleted: Bool) {
            guard transitionCompleted, let p = c.viewControllers?.first as? Page, let i = me.list.firstIndex(where: { $0.id == p.big.id }) else { return }
            me.index = i
        }
    }
}

final class Page: UIViewController, UIScrollViewDelegate {
    let big: Big
    var tapped: (() -> Void)?
    private let store: Store
    private let scroll = UIScrollView(), picture = UIImageView(), wait = UIActivityIndicatorView(style: .medium), words = UILabel()
    private var player: AVPlayerViewController?
    private var live: PHLivePhotoView?
    private var jobs: [Task<Void, Never>] = []

    init(_ b: Big, _ store: Store) { big = b; self.store = store; super.init(nibName: nil, bundle: nil) }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        scroll.delegate = self
        scroll.maximumZoomScale = 6
        scroll.showsVerticalScrollIndicator = false; scroll.showsHorizontalScrollIndicator = false
        scroll.contentInsetAdjustmentBehavior = .never
        picture.contentMode = .scaleAspectFit
        picture.isAccessibilityElement = true
        picture.accessibilityIdentifier = "picture"
        scroll.addSubview(picture)
        words.numberOfLines = 0; words.textAlignment = .center; words.font = .preferredFont(forTextStyle: .subheadline); words.textColor = .secondaryLabel; words.isHidden = true
        for v in [scroll, wait, words] as [UIView] { v.translatesAutoresizingMaskIntoConstraints = false; view.addSubview(v) }
        NSLayoutConstraint.activate([
            scroll.topAnchor.constraint(equalTo: view.topAnchor), scroll.bottomAnchor.constraint(equalTo: view.bottomAnchor), scroll.leadingAnchor.constraint(equalTo: view.leadingAnchor), scroll.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            wait.centerXAnchor.constraint(equalTo: view.centerXAnchor), wait.centerYAnchor.constraint(equalTo: view.centerYAnchor),
            words.centerXAnchor.constraint(equalTo: view.centerXAnchor), words.topAnchor.constraint(equalTo: view.centerYAnchor, constant: 24), words.widthAnchor.constraint(lessThanOrEqualToConstant: 280),
        ])
        let one = UITapGestureRecognizer(target: self, action: #selector(tap)), two = UITapGestureRecognizer(target: self, action: #selector(zoom(_:)))
        two.numberOfTapsRequired = 2
        one.require(toFail: two)
        view.addGestureRecognizer(one)
        if big.kind != 1 { scroll.addGestureRecognizer(two) }
        picture.image = big.ready
        if picture.image == nil { jobs.append(Task { [weak self, small = big.small] in if let i = await small(), self?.picture.image == nil { self?.picture.image = i } }) }
        load()
    }

    private func load() {
        let files = big.files()
        guard let f = Take.shown(files) else { return tell(Trouble.missing) }
        wait.startAnimating()
        jobs.append(Task { [weak self] in
            guard let self else { return }
            do {
                if big.kind == 1 {
                    let item = try await Movie.item(store, f)
                    wait.stopAnimating()
                    show(item)
                    return
                }
                let u = try await Originals.shared.get(store, f)
                guard let i = await Originals.picture(u) else { throw Trouble.odd(0, t("열 수 없는 사진 형식", "Unsupported format")) }
                if Task.isCancelled { return }
                wait.stopAnimating()
                picture.image = i
                if f.r == "photo", let v = files.first(where: { $0.r == "live" }) { move(u, try await Originals.shared.get(store, v)) }
            } catch { wait.stopAnimating(); if !Task.isCancelled { tell(error) } }
        })
    }

    private func tell(_ e: Error) {
        let m = Say.problem(e, pc: store.isPC)
        words.text = m.title + "\n" + m.text
        words.isHidden = false
    }

    private func show(_ item: AVPlayerItem) {
        try? AVAudioSession.sharedInstance().setCategory(.playback)
        let p = AVPlayerViewController()
        p.player = AVPlayer(playerItem: item)
        p.view.backgroundColor = .clear
        p.view.accessibilityIdentifier = "movie"
        addChild(p)
        p.view.frame = view.bounds
        p.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(p.view)
        p.didMove(toParent: self)
        player = p
        if seen { p.player?.play() }
        watch = item.observe(\.status) { [weak self] i, _ in
            if i.status == .failed { DispatchQueue.main.async { self?.words.text = t("아이폰에서 재생할 수 없는 동영상입니다. 공유를 눌러 다른 앱으로 열 수 있습니다.", "This iPhone can’t play this video. Use Share to open it in another app."); self?.words.isHidden = false; self?.view.bringSubviewToFront(self!.words) } }
        }
    }
    private var watch: NSKeyValueObservation?

    /// 라이브 포토는 길게 누르면 움직인다.
    private func move(_ a: URL, _ b: URL) {
        PHLivePhoto.request(withResourceFileURLs: [a, b], placeholderImage: nil, targetSize: .zero, contentMode: .aspectFit) { [weak self] l, info in
            guard let self, let l, (info[PHLivePhotoInfoIsDegradedKey] as? Bool) != true, live == nil else { return }
            let v = PHLivePhotoView(frame: picture.bounds)
            v.livePhoto = l
            v.contentMode = .scaleAspectFit
            v.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            v.accessibilityIdentifier = "live"
            picture.isUserInteractionEnabled = true
            picture.addSubview(v)
            live = v
            if seen { v.startPlayback(with: .hint) }
        }
    }

    private var seen = false
    override func viewDidAppear(_ animated: Bool) { super.viewDidAppear(animated); seen = true; player?.player?.play() }
    override func viewDidDisappear(_ animated: Bool) { super.viewDidDisappear(animated); seen = false; player?.player?.pause(); scroll.zoomScale = 1 }
    deinit { for j in jobs { j.cancel() } }

    func bars(_ on: Bool) { player?.showsPlaybackControls = true }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        if scroll.zoomScale == 1 { picture.frame = scroll.bounds; scroll.contentSize = scroll.bounds.size }
    }

    func viewForZooming(in scrollView: UIScrollView) -> UIView? { big.kind == 1 ? nil : picture }

    @objc private func tap() { tapped?() }
    @objc private func zoom(_ g: UITapGestureRecognizer) {
        if scroll.zoomScale > 1 { return scroll.setZoomScale(1, animated: true) }
        let p = g.location(in: picture), size = CGSize(width: scroll.bounds.width / 2.5, height: scroll.bounds.height / 2.5)
        scroll.zoom(to: CGRect(x: p.x - size.width / 2, y: p.y - size.height / 2, width: size.width, height: size.height), animated: true)
    }
}

/// 사진의 자세한 내용.
struct Details: View {
    let spot: Spot, shot: Shot
    @Environment(\.theme) private var theme
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        let files = spot.library.book.files(spot.id, shot.id), w = Say.taken(shot.taken, shot.tz)
        NavigationStack {
            List {
                Section {
                    LabeledContent(t("이름", "Name"), value: shot.name)
                    LabeledContent(t("찍은 때", "Taken"), value: w.day + " " + w.time)
                    if shot.w > 0 { LabeledContent(t("크기", "Dimensions"), value: "\(shot.w) × \(shot.h)") }
                    if shot.secs > 0 { LabeledContent(t("길이", "Length"), value: Say.long(shot.secs)) }
                    LabeledContent(t("보관한 곳", "Kept on"), value: spot.place.name)
                }
                Section(t("파일", "Files")) {
                    ForEach(files, id: \.k) { f in
                        VStack(alignment: .leading, spacing: 2) {
                            Text(f.k.split(separator: "/").last.map(String.init) ?? "").font(.subheadline)
                            Text(Details.role(f.r) + ", " + Say.size(f.n)).font(.caption).foregroundStyle(theme.dim)
                        }
                    }
                }
            }
            .navigationTitle(t("자세히", "Details")).navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button(t("완료", "Done")) { dismiss() } } }
        }
    }

    static func role(_ r: String) -> String {
        switch r {
        case "live": return t("라이브 포토의 동영상", "Live Photo video")
        case "edited", "editedvideo": return t("편집한 모습", "Edited version")
        case "raw": return "RAW"
        case "video": return t("동영상 원본", "Original video")
        default: return t("사진 원본", "Original photo")
        }
    }
}
