import SwiftUI

/// 보관한 사진 보기.
struct PhotosView: View {
    @Environment(\.theme) private var theme
    @State private var page = 0
    private var m: Model { Model.shared }

    var body: some View {
        NavigationStack {
            Group {
                if let s = m.spot {
                    if page == 0 { ShotList(spot: s, shots: s.shots, title: nil, empty: (t("아직 보관한 사진이 없습니다", "No photos kept yet"), t("'보관' 화면에서 시작하면 여기에 나타납니다.", "Start keeping in the Keep tab and they appear here."))) } else { AlbumsView(spot: s) }
                } else { NoPlace() }
            }
            .background(theme.page.ignoresSafeArea())
            .toolbar {
                ToolbarItem(placement: .principal) {
                    Picker("", selection: $page) { Text(t("모두", "All")).tag(0); Text(t("앨범", "Albums")).tag(1) }.pickerStyle(.segmented).frame(width: 170).accessibilityIdentifier("photoPages")
                }
                ToolbarItem(placement: .topBarLeading) { SpotPicker() }
            }
            .navigationBarTitleDisplayMode(.inline)
        }
    }
}

/// 보관할 곳이 둘 이상이면 어느 곳을 볼지 고른다.
struct SpotPicker: View {
    private var m: Model { Model.shared }
    var body: some View {
        if m.spots.count > 1, let s = m.spot {
            Menu {
                ForEach(m.spots) { x in Button { m.viewing = x.id } label: { if x.id == s.id { Label(x.place.name, systemImage: "checkmark") } else { Text(x.place.name) } } }
            } label: { Image(systemName: s.place.isPC ? "pc" : "cloud").accessibilityLabel(s.place.name) }
        }
    }
}

struct NoPlace: View {
    @Environment(\.theme) private var theme
    @State private var adding = false
    var body: some View {
        VStack(spacing: 14) {
            Text(t("보관할 곳이 없습니다", "No place to keep things yet")).font(.title3.weight(.semibold)).foregroundStyle(theme.ink)
            Text(t("PC나 웹하드를 먼저 정해 주세요.", "Choose your PC or a web storage first.")).foregroundStyle(theme.dim)
            Button(t("보관할 곳 정하기", "Choose a place")) { adding = true }.buttonStyle(Main())
        }
        .padding(30).frame(maxWidth: .infinity, maxHeight: .infinity)
        .sheet(isPresented: $adding) { AddPlace() }
    }
}

/// 사진 목록 하나. 모두 보기, 앨범, 즐겨찾기가 함께 쓴다.
struct ShotList: View {
    let spot: Spot
    let shots: [Shot]
    var title: String?
    var empty: (String, String)
    var album: String?
    @Environment(\.theme) private var theme
    @State private var choosing = false
    @State private var chosen: Set<String> = []
    @State private var jump: Int?
    @State private var viewing: Look?
    @State private var months = false
    @State private var share: Sharing?
    @State private var asking = false
    @State private var albums = false
    @State private var linking = false
    @State private var doing: String?
    @AppStorage("shotOrder") private var order = ShotOrder.new.rawValue
    @State private var kind = ShotKind.all
    @State private var arranged: (key: String, list: [Shot])?
    private var m: Model { Model.shared }

    struct Look: Identifiable { let id = UUID(); var index: Int }

    private var sort: ShotOrder { ShotOrder(rawValue: order) ?? .new }
    private var plain: Bool { sort == .new && kind == .all }
    private var key: String { "\(spot.id)|\(spot.turn)|\(shots.count)|\(sort.rawValue)|\(kind.rawValue)" }
    /// 고른 종류만, 고른 순서로 보인다. 많으면 뒤에서 줄 세우고, 그동안은 앞의 것을 그대로 둔다.
    private var shown: [Shot] { plain ? shots : arranged?.list ?? [] }

    static func title(_ o: ShotOrder) -> String {
        switch o {
        case .new: return t("새것부터", "Newest first")
        case .old: return t("오래된 것부터", "Oldest first")
        case .big: return t("큰 것부터", "Largest first")
        case .small: return t("작은 것부터", "Smallest first")
        case .name: return t("이름순", "By name")
        }
    }
    static func title(_ k: ShotKind) -> String {
        switch k {
        case .all: return t("모두", "All")
        case .photo: return t("사진", "Photos")
        case .video: return t("동영상", "Videos")
        case .live: return t("라이브 포토", "Live Photos")
        case .fav: return t("즐겨찾기", "Favorites")
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            if case .bad(let x) = spot.reach { TroubleBar(trouble: x, spot: spot) }
            if shots.isEmpty {
                VStack(spacing: 8) { Text(empty.0).font(.title3.weight(.semibold)).foregroundStyle(theme.ink); Text(empty.1).foregroundStyle(theme.dim).multilineTextAlignment(.center) }.padding(30).frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                if !plain { strip(shown) }
                Grid(spot: spot, shots: shown, turn: spot.turn, months: sort == .new || sort == .old, columns: Binding(get: { m.prefs.columns }, set: { m.prefs.columns = $0 }), theme: theme, choosing: $choosing, chosen: $chosen, jump: $jump, open: { viewing = Look(index: $0) }, pull: { await spot.refresh() })
                    .ignoresSafeArea(edges: .horizontal)
            }
        }
        .task(id: key) {
            guard !plain else { arranged = nil; return }
            let k = key, all = shots, (what, how) = (kind, sort)
            if arranged?.key == k { return }
            let list = await Task.detached(priority: .userInitiated) { all.arranged(what, how) }.value
            if !Task.isCancelled { arranged = (k, list) }
        }
        .navigationTitle(title ?? "")
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                if choosing { Button(t("완료", "Done")) { stop() }.fontWeight(.semibold).accessibilityIdentifier("doneChoosing") } else if !shots.isEmpty {
                    Menu {
                        if sort == .new || sort == .old { Button { months = true } label: { Label(t("날짜로 가기", "Go to date"), systemImage: "calendar") } }
                        Zoomer(columns: Binding(get: { m.prefs.columns }, set: { m.prefs.columns = $0 }))
                        Picker(t("정렬", "Sort"), selection: $order) { ForEach(ShotOrder.allCases, id: \.rawValue) { Text(ShotList.title($0)).tag($0.rawValue) } }
                        Picker(t("종류", "Kind"), selection: $kind) { ForEach(ShotKind.allCases, id: \.self) { Text(ShotList.title($0)).tag($0) } }
                    } label: { Image(systemName: plain ? "ellipsis.circle" : "ellipsis.circle.fill") }.accessibilityLabel(t("보기 방식", "View options")).accessibilityIdentifier("viewMenu")
                    Button(t("선택", "Select")) { choosing = true }.accessibilityIdentifier("choose")
                }
            }
            if choosing {
                ToolbarItemGroup(placement: .bottomBar) {
                    Button { send() } label: { Image(systemName: "square.and.arrow.up") }.accessibilityLabel(t("공유", "Share"))
                    Spacer()
                    Menu {
                        Button { albums = true } label: { Label(t("앨범에 넣기", "Add to album"), systemImage: "rectangle.stack.badge.plus") }
                        Button { love() } label: { Label(t("즐겨찾기", "Favorite"), systemImage: "heart") }
                        Button { save() } label: { Label(t("아이폰에 저장", "Save to iPhone"), systemImage: "square.and.arrow.down") }
                        if spot.place.isPC || chosen.count == 1 { Button { linking = true } label: { Label(t("링크 만들기", "Create a link"), systemImage: "link") } }
                        if let album { Button { run(t("앨범에서 빼는 중", "Removing")) { try await spot.library.put(Array(chosen), in: album, false) } } label: { Label(t("이 앨범에서 빼기", "Remove from album"), systemImage: "rectangle.stack.badge.minus") } }
                    } label: { Image(systemName: "ellipsis.circle") }.accessibilityLabel(t("더 보기", "More")).accessibilityIdentifier("chosenMenu")
                    Spacer()
                    Text(chosen.isEmpty ? t("사진을 고르세요", "Select photos") : Say.shots(chosen.count)).font(.subheadline).foregroundStyle(theme.ink)
                    Spacer()
                    Button { asking = true } label: { Image(systemName: "trash") }.accessibilityLabel(t("휴지통으로 옮기기", "Move to trash")).accessibilityIdentifier("trashChosen")
                        .confirmationDialog(t("\(Say.shots(chosen.count))을 휴지통으로 옮길까요?", "Move \(Say.shots(chosen.count)) to Recently Deleted?"), isPresented: $asking, titleVisibility: .visible) {
                            Button(t("휴지통으로 옮기기", "Move"), role: .destructive) { let ids = Array(chosen); run(t("옮기는 중", "Moving")) { try await spot.library.trash(ids, true) } }
                        } message: { Text(t("30일 뒤에 \(spot.place.name)에서 지워집니다. 아이폰에 있는 사진은 그대로입니다.", "Removed from \(spot.place.name) after 30 days. Photos on this iPhone are not touched.")) }
                }
            }
        }
        .toolbar(choosing ? .hidden : .automatic, for: .tabBar)
        .disabled(doing != nil)
        .overlay { if let doing { Doing(text: doing) } }
        .fullScreenCover(item: $viewing) { Viewer(spot: spot, list: shown, index: $0.index, album: album) }
        .sheet(isPresented: $months) { MonthPicker(shots: shown, up: sort == .old) { jump = $0 }.presentationDetents([.medium, .large]).presentationBackground(theme.page) }
        .sheet(item: $share) { ShareSheet(items: $0.items) }
        .sheet(isPresented: $albums) { AlbumPicker(spot: spot, ids: Array(chosen)) { stop() } }
        .sheet(isPresented: $linking) { LinkSheet(spot: spot, title: Say.shots(chosen.count), items: linked()) }
        .onChange(of: choosing) { _, on in if !on { chosen = [] } }
    }

    /// 무엇을 어떤 순서로 보고 있는지. 누르면 처음대로 돌아간다.
    private func strip(_ list: [Shot]) -> some View {
        HStack(spacing: 10) {
            Text([kind == .all ? nil : ShotList.title(kind), sort == .new ? nil : ShotList.title(sort)].compactMap { $0 }.joined(separator: ", ")).font(.subheadline.weight(.semibold)).foregroundStyle(theme.ink)
            Text(arranged == nil ? "" : Say.shots(list.count)).font(.subheadline).foregroundStyle(theme.dim)
            Spacer()
            Button(t("처음대로", "Reset")) { kind = .all; order = ShotOrder.new.rawValue }.font(.subheadline.weight(.semibold)).foregroundStyle(theme.strong).accessibilityIdentifier("resetOrder")
        }.padding(.horizontal, 14).padding(.vertical, 8).background(theme.panel).accessibilityElement(children: .contain).accessibilityIdentifier("arranged")
    }

    private func stop() { choosing = false; chosen = [] }
    private var picked: [Shot] { shots.filter { chosen.contains($0.id) } }
    private func linked() -> [LinkSheet.Piece] {
        picked.compactMap { s in Take.shown(spot.library.book.files(spot.id, s.id)).map { LinkSheet.Piece(key: $0.k, name: Names.plain(String($0.k.split(separator: "/").last ?? ""))) } }
    }

    private func run(_ text: String, _ f: @escaping () async throws -> Void) {
        guard !chosen.isEmpty else { return }
        doing = text
        Task { do { try await f(); await spot.reload(); stop() } catch { m.say(error, spot) }; doing = nil }
    }
    private func love() { let ids = Array(chosen); run(t("즐겨찾기에 넣는 중", "Adding")) { try await spot.library.favorite(ids, true) } }
    private func send() {
        let list = picked
        guard !list.isEmpty else { return }
        doing = t("사진을 받는 중", "Downloading")
        Task {
            do { share = Sharing(items: try await Take.files(spot, list) { n in Task { @MainActor in if doing != nil { doing = t("사진을 받는 중 \(n)/\(list.count)", "Downloading \(n) of \(list.count)") } } }) } catch { m.say(error, spot) }
            doing = nil
        }
    }
    private func save() {
        let list = picked
        run(t("아이폰에 넣는 중", "Saving")) {
            let n = try await Take.save(spot, list) { n in Task { @MainActor in if doing != nil { doing = t("아이폰에 넣는 중 \(n)/\(list.count)", "Saving \(n) of \(list.count)") } } }
            m.say(t("아이폰에 저장했습니다", "Saved to this iPhone"), t("\(Say.shots(n))을 사진 앱에 넣었습니다.", "\(Say.shots(n)) added to Photos."))
        }
    }
}

struct Doing: View {
    var text: String
    @Environment(\.theme) private var theme
    var body: some View {
        HStack(spacing: 12) { ProgressView(); Text(text).font(.subheadline.weight(.medium)).monospacedDigit() }
            .padding(.horizontal, 20).padding(.vertical, 14)
            .foregroundStyle(theme.ink).background(theme.panel, in: RoundedRectangle(cornerRadius: 10)).shadow(color: .black.opacity(0.18), radius: 14, y: 4)
    }
}

/// 연결이 안 될 때 화면 위에 한 줄로 알린다.
struct TroubleBar: View {
    var trouble: Trouble
    var spot: Spot
    @Environment(\.theme) private var theme
    var body: some View {
        let m = Say.trouble(trouble, pc: spot.place.isPC)
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            VStack(alignment: .leading, spacing: 2) { Text(m.title).font(.subheadline.weight(.semibold)); Text(m.text).font(.caption).foregroundStyle(theme.dim) }
            Spacer(minLength: 0)
            Button(t("다시", "Retry")) { Task { await spot.refresh(); await Model.shared.scan() } }.font(.subheadline.weight(.semibold)).foregroundStyle(theme.strong)
        }
        .foregroundStyle(theme.ink)
        .padding(.horizontal, 16).padding(.vertical, 10)
        .background(theme.phoneWash)
        .accessibilityElement(children: .contain).accessibilityIdentifier("trouble")
    }
}

/// 두 손가락을 쓰기 어려울 때 크기를 바꾸는 단추.
struct Zoomer: View {
    @Binding var columns: Int
    var body: some View {
        ControlGroup {
            Button { columns = Pinch.next(columns, bigger: false) } label: { Label(t("작게", "Smaller"), systemImage: "minus.magnifyingglass") }.disabled(columns == Pinch.steps.last)
            Button { columns = Pinch.next(columns, bigger: true) } label: { Label(t("크게", "Larger"), systemImage: "plus.magnifyingglass") }.disabled(columns == Pinch.steps.first)
        }
    }
}

struct MonthPicker: View {
    let shots: [Shot]
    var up = false // 오래된 것부터
    var go: (Int) -> Void
    @Environment(\.dismiss) private var dismiss
    @Environment(\.theme) private var theme

    private struct Month: Identifiable { var id: Int; var year: Int; var month: Int; var first: Int; var count: Int }
    private var years: [(Int, [Month])] {
        var out: [Month] = []
        for (i, s) in shots.enumerated() {
            let w = Names.wall(s.taken, s.tz), k = w.year! * 12 + w.month!
            if out.last?.id == k { out[out.count - 1].count += 1 } else { out.append(Month(id: k, year: w.year!, month: w.month!, first: i, count: 1)) }
        }
        return Dictionary(grouping: out, by: \.year).sorted { up ? $0.key < $1.key : $0.key > $1.key }.map { ($0.key, $0.value) }
    }

    var body: some View {
        NavigationStack {
            List {
                ForEach(years, id: \.0) { y, list in
                    Section(t("\(String(y))년", String(y))) {
                        ForEach(list) { x in
                            Button { go(x.first); dismiss() } label: {
                                HStack { Text(t("\(x.month)월", Say.months[x.month - 1])).foregroundStyle(theme.ink); Spacer(); Text(Say.shots(x.count)).foregroundStyle(theme.dim) }
                            }
                        }
                    }
                }
            }
            .navigationTitle(t("날짜로 가기", "Go to date")).navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(t("취소", "Cancel")) { dismiss() } } }
        }
    }
}

// MARK: 앨범

struct AlbumsView: View {
    let spot: Spot
    @Environment(\.theme) private var theme
    @State private var naming = false
    @State private var name = ""
    private var m: Model { Model.shared }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 26) {
                VStack(spacing: 0) {
                    row("heart", t("즐겨찾기", "Favorites"), spot.shots.filter(\.fav))
                    row("video", t("동영상", "Videos"), spot.shots.filter { $0.kind == 1 })
                    row("livephoto", t("라이브 포토", "Live Photos"), spot.shots.filter { $0.kind == 2 })
                    NavigationLink { TrashView(spot: spot) } label: { line("trash", t("최근 삭제된 항목", "Recently Deleted"), spot.trashed.count) }.accessibilityIdentifier("trashAlbum")
                }
                HStack {
                    Text(t("내 앨범", "My albums")).font(.title3.weight(.bold)).foregroundStyle(theme.ink)
                    Spacer()
                    Button { name = ""; naming = true } label: { Label(t("새 앨범", "New album"), systemImage: "plus") }.font(.subheadline.weight(.semibold)).foregroundStyle(theme.strong)
                }
                if spot.albums.isEmpty { Text(t("아이폰의 앨범은 사진을 보관할 때 함께 만들어집니다.", "Albums on your iPhone are created here as photos are kept.")).font(.subheadline).foregroundStyle(theme.dim) }
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 150), spacing: 14)], alignment: .leading, spacing: 18) {
                    ForEach(spot.albums) { a in
                        NavigationLink { AlbumView(spot: spot, album: a) } label: {
                            VStack(alignment: .leading, spacing: 5) {
                                TilePicture(store: spot.store, note: a.cover).aspectRatio(1, contentMode: .fit).clipShape(RoundedRectangle(cornerRadius: 8))
                                Text(a.name).font(.subheadline.weight(.semibold)).foregroundStyle(theme.ink).lineLimit(1)
                                Text(Say.count(a.count)).font(.caption).foregroundStyle(theme.dim)
                            }
                        }
                    }
                }
            }.padding(18)
        }
        .refreshable { await spot.refresh() }
        .alert(t("새 앨범", "New album"), isPresented: $naming) {
            TextField(t("이름", "Name"), text: $name)
            Button(t("만들기", "Create")) { let n = name.trimmingCharacters(in: .whitespaces); if !n.isEmpty { Task { do { _ = try await spot.library.album(named: n); await spot.reload() } catch { m.say(error, spot) } } } }
            Button(t("취소", "Cancel"), role: .cancel) {}
        }
    }

    @ViewBuilder private func row(_ icon: String, _ name: String, _ list: [Shot]) -> some View {
        NavigationLink { ShotList(spot: spot, shots: list, title: name, empty: (t("비어 있습니다", "Empty"), "")) } label: { line(icon, name, list.count) }
    }

    private func line(_ icon: String, _ name: String, _ n: Int) -> some View {
        HStack(spacing: 14) {
            Image(systemName: icon).frame(width: 24).foregroundStyle(theme.strong)
            Text(name).foregroundStyle(theme.ink)
            Spacer()
            Text(Say.count(n)).foregroundStyle(theme.dim)
            Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(theme.dim)
        }
        .padding(.vertical, 13).contentShape(Rectangle())
        .overlay(alignment: .bottom) { theme.line.frame(height: 1).padding(.leading, 38) }
    }
}

struct TilePicture: View {
    let store: Store
    let note: TileNote?
    @State private var image: UIImage?
    @Environment(\.theme) private var theme
    var body: some View {
        theme.panel.overlay { if let i = image ?? note.flatMap({ Tiles.shared.cached(store.id, $0) }) { Image(uiImage: i).resizable().scaledToFill() } }.clipped()
            .task(id: note) { if let note { image = await Tiles.shared.image(store, note) } }
            .accessibilityHidden(true)
    }
}

struct AlbumView: View {
    let spot: Spot
    let album: Album
    @State private var naming = false
    @State private var name = ""
    @State private var asking = false
    @Environment(\.dismiss) private var dismiss
    private var m: Model { Model.shared }
    private var now: Album { spot.albums.first { $0.id == album.id } ?? album }

    var body: some View {
        let list = spot.library.book.shots(spot.id, album: album.id)
        ShotList(spot: spot, shots: list, title: now.name, empty: (t("비어 있는 앨범입니다", "This album is empty"), t("사진을 고른 뒤 '앨범에 넣기'를 누르세요.", "Select photos and choose Add to album.")), album: album.id)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Menu {
                        Button(t("이름 바꾸기", "Rename")) { name = now.name; naming = true }
                        Button(t("앨범 없애기", "Delete album"), role: .destructive) { asking = true }
                    } label: { Image(systemName: "square.and.pencil") }.accessibilityLabel(t("앨범 고치기", "Edit album"))
                        .confirmationDialog(t("앨범을 없앨까요?", "Delete this album?"), isPresented: $asking, titleVisibility: .visible) {
                            Button(t("앨범 없애기", "Delete album"), role: .destructive) { run { try await spot.library.erase(album: album.id) }; dismiss() }
                        } message: { Text(t("앨범만 없어지고 사진은 그대로 있습니다.", "Only the album goes away. The photos stay.")) }
                }
            }
            .alert(t("앨범 이름", "Album name"), isPresented: $naming) {
                TextField("", text: $name)
                Button(t("바꾸기", "Rename")) { let n = name.trimmingCharacters(in: .whitespaces); if !n.isEmpty { run { try await spot.library.rename(album: album.id, n) } } }
                Button(t("취소", "Cancel"), role: .cancel) {}
            }
    }

    private func run(_ f: @escaping () async throws -> Void) { Task { do { try await f(); await spot.reload() } catch { m.say(error, spot) } } }
}

struct AlbumPicker: View {
    let spot: Spot
    let ids: [String]
    var done: () -> Void = {}
    @State private var naming = false
    @State private var name = ""
    @State private var busy = false
    @Environment(\.dismiss) private var dismiss
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    var body: some View {
        NavigationStack {
            List {
                Button { name = ""; naming = true } label: { Label(t("새 앨범", "New album"), systemImage: "plus") }.foregroundStyle(theme.strong)
                ForEach(spot.albums) { a in
                    Button { put(a.id) } label: {
                        HStack(spacing: 12) {
                            TilePicture(store: spot.store, note: a.cover).frame(width: 44, height: 44).clipShape(RoundedRectangle(cornerRadius: 5))
                            Text(a.name).foregroundStyle(theme.ink); Spacer(); Text(Say.count(a.count)).foregroundStyle(theme.dim)
                        }
                    }
                }
            }
            .disabled(busy)
            .navigationTitle(t("앨범에 넣기", "Add to album")).navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(t("취소", "Cancel")) { dismiss() } } }
            .alert(t("새 앨범", "New album"), isPresented: $naming) {
                TextField(t("이름", "Name"), text: $name)
                Button(t("만들기", "Create")) { let n = name.trimmingCharacters(in: .whitespaces); if !n.isEmpty { put(nil, n) } }
                Button(t("취소", "Cancel"), role: .cancel) {}
            }
        }
    }

    private func put(_ album: String?, _ new: String = "") {
        busy = true
        Task {
            do {
                let a: String
                if let album { a = album } else { a = try await spot.library.album(named: new) }
                try await spot.library.put(ids, in: a, true)
                await spot.reload()
                dismiss(); done()
            } catch { m.say(error, spot) }
            busy = false
        }
    }
}

/// 휴지통.
struct TrashView: View {
    let spot: Spot
    @Environment(\.theme) private var theme
    @State private var chosen: Set<String> = []
    @State private var asking = false
    @State private var busy = false
    private var m: Model { Model.shared }

    var body: some View {
        Group {
            if spot.trashed.isEmpty { Text(t("비어 있습니다", "Empty")).font(.title3.weight(.semibold)).foregroundStyle(theme.dim).frame(maxWidth: .infinity, maxHeight: .infinity) } else {
                ScrollView {
                    Text(t("날짜가 다 되면 \(spot.place.name)에서 지워집니다.", "Removed from \(spot.place.name) when the days run out.")).font(.subheadline).foregroundStyle(theme.dim).padding(.vertical, 10)
                    LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 2), count: 4), spacing: 2) {
                        ForEach(spot.trashed) { s in
                            let on = chosen.contains(s.id)
                            Button { if on { chosen.remove(s.id) } else { chosen.insert(s.id) } } label: {
                                TilePicture(store: spot.store, note: s.tile).aspectRatio(1, contentMode: .fit).opacity(on ? 0.6 : 1)
                                    .overlay(alignment: .bottomLeading) { Text(left(s)).font(.caption2.weight(.semibold)).foregroundStyle(.white).shadow(radius: 2).padding(5) }
                                    .overlay(alignment: .bottomTrailing) { if on { Image(systemName: "checkmark.circle.fill").symbolRenderingMode(.palette).foregroundStyle(.white, theme.main).padding(5) } }
                            }.accessibilityLabel(s.name + ", " + left(s)).accessibilityAddTraits(on ? .isSelected : [])
                        }
                    }
                }
            }
        }
        .background(theme.page.ignoresSafeArea())
        .navigationTitle(t("최근 삭제된 항목", "Recently Deleted")).navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) { if !spot.trashed.isEmpty { Button(chosen.count == spot.trashed.count ? t("모두 풀기", "Deselect all") : t("모두 선택", "Select all")) { chosen = chosen.count == spot.trashed.count ? [] : Set(spot.trashed.map(\.id)) } } }
            ToolbarItemGroup(placement: .bottomBar) {
                if !spot.trashed.isEmpty {
                    Button(t("아주 지우기", "Delete now")) { asking = true }.tint(theme.bad).disabled(chosen.isEmpty)
                        .confirmationDialog(t("\(Say.shots(chosen.count))을 아주 지울까요?", "Delete \(Say.shots(chosen.count)) for good?"), isPresented: $asking, titleVisibility: .visible) {
                            Button(t("아주 지우기", "Delete"), role: .destructive) { let ids = Array(chosen); run { try await spot.library.erase(ids) } }
                        } message: { Text(t("\(spot.place.name)에서 파일까지 지워지고 되돌릴 수 없습니다.", "The files are removed from \(spot.place.name). This can’t be undone.")) }
                    Spacer()
                    Button(t("되살리기", "Recover")) { let ids = Array(chosen); run { try await spot.library.trash(ids, false) } }.disabled(chosen.isEmpty).accessibilityIdentifier("recover")
                }
            }
        }
        .toolbar(.hidden, for: .tabBar)
        .disabled(busy)
    }

    private func left(_ s: Shot) -> String { let d = max(0, Int((Double(s.trashed + Library.month - Date().ms) / 86_400_000).rounded(.up))); return t("\(d)일", "\(d) d") }
    private func run(_ f: @escaping () async throws -> Void) {
        busy = true
        Task { do { try await f(); chosen = []; await spot.reload() } catch { m.say(error, spot) }; busy = false }
    }
}

/// 남에게 줄 링크 만들기.
struct LinkSheet: View {
    struct Piece: Encodable { var key: String; var name: String }
    let spot: Spot
    var title: String
    var items: [Piece]
    @State private var days = 7
    @State private var link: URL?
    @State private var busy = false
    @Environment(\.dismiss) private var dismiss
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }
    private var outside: Bool { !spot.place.isPC || !(spot.info?.outside ?? spot.place.outside).isEmpty }

    var body: some View {
        NavigationStack {
            Form {
                Section { Picker(t("쓸 수 있는 기간", "Works for"), selection: $days) { ForEach(spot.place.isPC ? [1, 7, 30, 365] : [1, 3, 7], id: \.self) { Text(t("\($0)일", $0 == 1 ? "1 day" : "\($0) days")).tag($0) } } } footer: {
                    Text(outside ? t("링크를 아는 사람은 누구나 이 \(items.count)개를 보고 받을 수 있습니다. 다른 것은 볼 수 없습니다.", "Anyone with the link can view and download these \(items.count) items, and nothing else.") : t("지금은 같은 Wi-Fi에서만 열리는 링크입니다. 멀리 있는 사람에게 주려면 PC에서 '밖에서 사용'을 켜 주세요.", "Right now this link only opens on the same Wi-Fi. Turn on Use away from home on the PC to share further."))
                }
                if let link {
                    Section {
                        Text(link.absoluteString).font(.footnote.monospaced()).lineLimit(3).foregroundStyle(theme.dim)
                        ShareLink(item: link) { Label(t("링크 보내기", "Send link"), systemImage: "square.and.arrow.up") }
                        Button { UIPasteboard.general.url = link } label: { Label(t("링크 복사", "Copy link"), systemImage: "doc.on.doc") }
                    }
                } else {
                    Section { Button { make() } label: { HStack { Text(t("링크 만들기", "Create link")).fontWeight(.semibold); Spacer(); if busy { ProgressView() } } }.disabled(busy || items.isEmpty) }
                }
            }
            .navigationTitle(title).navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button(t("닫기", "Close")) { dismiss() } } }
        }
        .presentationDetents([.medium])
        .presentationBackground(theme.page)
        .onChange(of: days) { link = nil }
    }

    private func make() {
        busy = true
        Task {
            do {
                if spot.place.isPC {
                    struct Ask: Encodable { var title: String; var items: [Piece]; var days: Int }
                    struct Got: Decodable { var path: String }
                    let g: Got = try await spot.store.ask("share", try JSONEncoder().encode(Ask(title: title, items: items, days: days)))
                    let out = spot.info?.outside ?? spot.place.outside, home = (spot.info?.at?.first ?? spot.place.at.first).flatMap(Route.url)?.absoluteString // 케이블로 이어져 있어도 남에게는 공유기 안의 주소를 준다
                    guard let base = out.isEmpty ? home : out else { throw Trouble.away }
                    link = URL(string: base + g.path)
                } else if let i = items.first { link = try await spot.store.link("GET", i.key, expires: days * 86400).url }
            } catch { m.say(error, spot) }
            busy = false
        }
    }
}
