import PhotosUI
import QuickLook
import SwiftUI
import UniformTypeIdentifiers

/// 파일 화면. PC 이면 드라이브의 모든 파일과, 앱에서 넣고 고칠 수 있는 파일 보관함을 오간다.
struct FilesView: View {
    @State private var path: [String] = []
    @AppStorage("filesPage") private var page = 0 // 0 드라이브 전체, 1 파일 보관함
    private var m: Model { Model.shared }

    var body: some View {
        NavigationStack(path: $path) {
            Group {
                if let s = m.spot { if s.place.isPC, page == 0 { DriveView(spot: s).id(s.id) } else { FolderView(spot: s, folder: Names.files, path: $path).id(s.id) } } else { NoPlace() }
            }
            .toolbar {
                if m.spot?.place.isPC == true {
                    ToolbarItem(placement: .principal) {
                        Picker("", selection: $page) { Text(t("드라이브", "Drive")).tag(0); Text(t("보관함", "My files")).tag(1) }.pickerStyle(.segmented).frame(width: 180).accessibilityIdentifier("filePages")
                    }
                }
                ToolbarItem(placement: .topBarLeading) { SpotPicker() }
            }
            .navigationBarTitleDisplayMode(m.spot?.place.isPC == true ? .inline : .large)
            .navigationDestination(for: String.self) { f in if let s = m.spot { FolderView(spot: s, folder: f, path: $path) } }
        }
        .onChange(of: m.viewing) { path = [] }
        .onChange(of: m.arrived, initial: true) { _, u in if !u.isEmpty { page = 1; path = [] } }
    }
}

struct FolderView: View {
    let spot: Spot
    let folder: String
    @Binding var path: [String]
    @Environment(\.theme) private var theme
    @State private var items: [Item]?
    @State private var trouble: Trouble?
    @State private var search = ""
    @AppStorage("fileOrder") private var order = "name"
    @State private var doing: String?
    @State private var work: Task<Void, Never>?
    @State private var look: URL?
    @State private var share: Sharing?
    @State private var link: Item?
    @State private var naming: Item?
    @State private var making = false
    @State private var name = ""
    @State private var picking = false
    @State private var photos = false
    @State private var picked: [PhotosPickerItem] = []
    @State private var moving: [Item] = []
    @State private var asking: [Item] = []
    @State private var choosing = EditMode.inactive
    @State private var chosen: Set<String> = []
    private var m: Model { Model.shared }
    private var top: Bool { folder == Names.files }

    private var shown: [Item] {
        let list = (items ?? []).filter { $0.name != Names.keep && (search.isEmpty || $0.name.localizedCaseInsensitiveContains(search)) }
        return list.sorted { a, b in
            if a.isFolder != b.isFolder { return a.isFolder }
            if a.isFolder || order == "name" { return a.name.localizedStandardCompare(b.name) == .orderedAscending }
            return order == "date" ? a.at > b.at : a.size > b.size
        }
    }

    private var list: some View {
        List(selection: $chosen) {
            ForEach(shown) { f in row(f).tag(f.key).listRowBackground(theme.page).listRowSeparatorTint(theme.line) }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .environment(\.editMode, $choosing)
        .overlay { if items == nil, trouble == nil { ProgressView() } else if shown.isEmpty, items != nil { empty } }
        .refreshable { await load() }
    }

    private var empty: some View {
        VStack(spacing: 8) {
            Text(search.isEmpty ? t("비어 있습니다", "Empty") : t("찾는 파일이 없습니다", "Nothing found")).font(.title3.weight(.semibold)).foregroundStyle(theme.ink)
            if search.isEmpty { Text(t("오른쪽 위의 + 를 눌러 파일을 넣으세요. 다른 앱의 공유 단추에서 무브박스를 골라도 됩니다.", "Tap + to add files, or choose MoveBox from the share button in any app.")).foregroundStyle(theme.dim).multilineTextAlignment(.center) }
        }.padding(36)
    }

    private var page: some View {
        VStack(spacing: 0) {
            if let trouble { TroubleBar(trouble: trouble, spot: spot) }
            list
        }
        .background(theme.page.ignoresSafeArea())
        .navigationTitle(top ? t("파일", "Files") : String(folder.split(separator: "/").last ?? ""))
        .navigationBarTitleDisplayMode(top && !spot.place.isPC ? .large : .inline)
        .searchable(text: $search, prompt: t("이 폴더에서 찾기", "Search this folder"))
        .toolbar { bar }
        .toolbar(choosing.isEditing ? .hidden : .automatic, for: .tabBar)
        .disabled(doing != nil && work == nil)
        .overlay(alignment: .bottom) { if let doing { strip(doing) } }
        .task(id: spot.turn == 0 ? "\(spot.works)" : "\(folder)|\(spot.works)") { await load() }
    }

    private var sheets: some View {
        page
            .quickLookPreview($look)
            .sheet(item: $share) { ShareSheet(items: $0.items) }
            .sheet(item: $link) { f in LinkSheet(spot: spot, title: f.name, items: [.init(key: f.key, name: f.name)]) }
            .sheet(isPresented: on($moving)) { FolderPicker(spot: spot, moving: moving) { to in let list = moving; moving = []; move(list, to) } }
            .fileImporter(isPresented: $picking, allowedContentTypes: [.item, .folder], allowsMultipleSelection: true) { r in if case .success(let u) = r { put(u, scoped: true) } }
            .photosPicker(isPresented: $photos, selection: $picked, matching: .any(of: [.images, .videos]))
            .onChange(of: picked) { _, p in if !p.isEmpty { picked = []; put(p) } }
            .onChange(of: m.arrived, initial: true) { _, u in if top, !u.isEmpty { m.arrived = []; put(u, scoped: false) } }
    }

    var body: some View {
        sheets
            .alert(t("새 폴더", "New folder"), isPresented: $making) { TextField(t("이름", "Name"), text: $name); Button(t("만들기", "Create")) { create() }; Button(t("취소", "Cancel"), role: .cancel) {} }
            .alert(t("이름 바꾸기", "Rename"), isPresented: Binding(get: { naming != nil }, set: { if !$0 { naming = nil } })) {
                TextField(t("이름", "Name"), text: $name)
                Button(t("바꾸기", "Rename")) { if let f = naming { rename(f) } }
                Button(t("취소", "Cancel"), role: .cancel) {}
            }
    }

    /// 지우겠느냐고 묻는 창. 지우려는 줄이나 누른 단추에서 뜬다.
    private struct Doubt: ViewModifier {
        @Binding var asking: [Item]
        var here: Bool
        var go: ([Item]) -> Void
        func body(content: Content) -> some View {
            let list = asking
            let title = list.count == 1 ? t("'\(list[0].name)'을(를) 지울까요?", "Delete “\(list[0].name)”?") : t("\(list.count)개를 지울까요?", "Delete \(list.count) items?")
            content.confirmationDialog(title, isPresented: Binding(get: { here }, set: { if !$0 { asking = [] } }), titleVisibility: .visible) {
                Button(t("지우기", "Delete"), role: .destructive) { go(list) }
            } message: { Text(t("30일 동안 휴지통에 있습니다. 설정에서 되살릴 수 있습니다.", "Stays in the trash for 30 days. You can recover it in Settings.")) }
        }
    }

    private func on(_ list: Binding<[Item]>) -> Binding<Bool> { Binding(get: { !list.wrappedValue.isEmpty }, set: { if !$0 { list.wrappedValue = [] } }) }

    @ToolbarContentBuilder private var bar: some ToolbarContent {
        ToolbarItemGroup(placement: .topBarTrailing) {
            if choosing.isEditing { Button(t("완료", "Done")) { choosing = .inactive; chosen = [] }.fontWeight(.semibold) } else {
                Menu {
                    Picker("", selection: $order) { Text(t("이름 순서", "By name")).tag("name"); Text(t("새것부터", "Newest first")).tag("date"); Text(t("큰 것부터", "Largest first")).tag("size") }
                    Button { choosing = .active } label: { Label(t("선택", "Select"), systemImage: "checkmark.circle") }
                } label: { Image(systemName: "ellipsis.circle") }.accessibilityLabel(t("보기 방식", "View options"))
                Menu {
                    Button { picking = true } label: { Label(t("파일 넣기", "Add files"), systemImage: "doc.badge.plus") }
                    Button { photos = true } label: { Label(t("사진에서 넣기", "Add from Photos"), systemImage: "photo") }
                    Button { name = ""; making = true } label: { Label(t("새 폴더", "New folder"), systemImage: "folder.badge.plus") }
                } label: { Image(systemName: "plus") }.accessibilityLabel(t("넣기", "Add")).accessibilityIdentifier("addFile")
            }
        }
        if choosing.isEditing {
            ToolbarItemGroup(placement: .bottomBar) {
                let list = shown.filter { chosen.contains($0.key) }
                Button { moving = list } label: { Image(systemName: "folder") }.disabled(list.isEmpty).accessibilityLabel(t("옮기기", "Move"))
                Spacer()
                Text(list.isEmpty ? t("고르세요", "Select items") : t("\(list.count)개", "\(list.count) items")).font(.subheadline).foregroundStyle(theme.ink)
                Spacer()
                Button { asking = list } label: { Image(systemName: "trash") }.disabled(list.isEmpty).accessibilityLabel(t("지우기", "Delete")).modifier(Doubt(asking: $asking, here: !asking.isEmpty, go: trash))
            }
        }
    }

    @ViewBuilder private func row(_ f: Item) -> some View {
        let label = HStack(spacing: 14) {
            Image(systemName: FolderView.icon(f)).font(.title3).frame(width: 30).foregroundStyle(f.isFolder ? theme.drive : theme.dim)
            VStack(alignment: .leading, spacing: 2) {
                Text(f.name).foregroundStyle(theme.ink).lineLimit(1).truncationMode(.middle)
                if !f.isFolder { Text(Say.size(f.size) + ", " + Say.day(f.at)).font(.caption).foregroundStyle(theme.dim) }
            }
            Spacer(minLength: 0)
            if f.isFolder { Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(theme.dim) }
        }.padding(.vertical, 4).contentShape(Rectangle())
        if choosing.isEditing { label } else {
            Button { if f.isFolder { path.append(f.key) } else { open(f) } } label: { label }
                .contextMenu {
                    if !f.isFolder {
                        Button { send(f) } label: { Label(t("공유", "Share"), systemImage: "square.and.arrow.up") }
                        Button { link = f } label: { Label(t("링크 만들기", "Create a link"), systemImage: "link") }
                    }
                    Button { name = f.name; naming = f } label: { Label(t("이름 바꾸기", "Rename"), systemImage: "pencil") }
                    Button { moving = [f] } label: { Label(t("옮기기", "Move"), systemImage: "folder") }
                    Button(role: .destructive) { asking = [f] } label: { Label(t("지우기", "Delete"), systemImage: "trash") }
                }
                .swipeActions { Button { asking = [f] } label: { Label(t("지우기", "Delete"), systemImage: "trash") }.tint(.red) } // 아직 지우지 않았는데 줄이 먼저 사라지지 않게 한다
                .modifier(Doubt(asking: $asking, here: asking.first?.key == f.key, go: trash))
        }
    }

    static func icon(_ f: Item) -> String {
        if f.isFolder { return "folder.fill" }
        guard let u = UTType(filenameExtension: String(Names.split(f.name).ext.dropFirst())) else { return "doc" }
        if u.conforms(to: .image) { return "photo" }
        if u.conforms(to: .movie) { return "film" }
        if u.conforms(to: .audio) { return "waveform" }
        if u.conforms(to: .archive) { return "doc.zipper" }
        if u.conforms(to: .spreadsheet) || u.conforms(to: .commaSeparatedText) { return "tablecells" }
        if u.conforms(to: .presentation) { return "rectangle.on.rectangle" }
        if u.conforms(to: .pdf) || u.conforms(to: .text) { return "doc.text" }
        return "doc"
    }

    private func strip(_ text: String) -> some View {
        HStack(spacing: 12) {
            ProgressView(); Text(text).font(.subheadline).monospacedDigit().lineLimit(1)
            Spacer()
            if work != nil { Button(t("그만", "Stop")) { work?.cancel() }.font(.subheadline.weight(.semibold)).foregroundStyle(theme.strong) }
        }
        .padding(.horizontal, 16).padding(.vertical, 12).foregroundStyle(theme.ink).background(theme.panel)
    }

    // MARK: 하는 일

    private func load() async {
        do { items = try await spot.store.all(folder, folders: true).filter { $0.key != folder }; trouble = nil } catch let x as Trouble { trouble = x } catch {}
    }

    private func run(_ text: String, _ f: @escaping () async throws -> Void) {
        doing = text
        work = Task {
            do { try await f() } catch { m.say(error, spot) }
            await load()
            doing = nil; work = nil; choosing = .inactive; chosen = []
        }
    }

    private func names() -> Set<String> { Set((items ?? []).map { $0.name.lowercased() }) }
    private func ok(_ n: String) -> Bool {
        if Names.fits(n) { return true }
        m.say(t("쓸 수 없는 이름입니다", "That name can’t be used"), t("/ 와 \\ 는 넣을 수 없습니다.", "It can’t contain / or \\."))
        return false
    }

    private func create() {
        let n = name.trimmingCharacters(in: .whitespaces)
        guard ok(n) else { return }
        run(t("만드는 중", "Creating")) { try await spot.store.write(folder + Names.free(n, among: names()) + "/" + Names.keep, Data()) }
    }

    private func rename(_ f: Item) {
        let n = name.trimmingCharacters(in: .whitespaces)
        guard n != f.name, ok(n) else { return }
        run(t("이름을 바꾸는 중", "Renaming")) { try await spot.store.move(f.key, folder + n + (f.isFolder ? "/" : "")) }
    }

    private func move(_ list: [Item], _ to: String) {
        run(t("옮기는 중", "Moving")) { for f in list where !to.hasPrefix(f.key) || !f.isFolder { try await spot.store.move(f.key, to + f.name + (f.isFolder ? "/" : "")) } }
    }

    private func trash(_ list: [Item]) { run(t("지우는 중", "Deleting")) { try await Bin.put(spot.store, list) } }

    private func fetch(_ f: Item, _ then: @escaping (URL) -> Void) {
        run(t("받는 중", "Downloading") + " " + f.name) {
            let size = max(1, f.size), folder = FileManager.default.temporaryDirectory.appending(path: "open-" + Names.random(4))
            let u = try await Originals.shared.named(spot.store, FileNote(k: f.key, n: f.size, h: String(f.at.ms), r: "file"), f.name, in: folder) { n in
                Task { @MainActor in if doing != nil { doing = t("받는 중", "Downloading") + " \(Int(min(100, n * 100 / size)))% " + f.name } }
            }
            then(u)
        }
    }
    private func open(_ f: Item) { fetch(f) { look = $0 } }
    private func send(_ f: Item) { fetch(f) { share = Sharing(items: [$0]) } }

    /// 고른 파일을 올린다. 폴더를 고르면 속의 것까지 모두 올린다.
    private func put(_ list: [URL], scoped: Bool) {
        run(t("올리는 중", "Uploading")) {
            var taken = names()
            for u in list {
                let open = scoped && u.startAccessingSecurityScopedResource()
                defer { if open { u.stopAccessingSecurityScopedResource() }; if !scoped { try? FileManager.default.removeItem(at: u) } }
                let n = Names.free(tidy(u.lastPathComponent), among: taken)
                taken.insert(n.lowercased())
                if (try? u.resourceValues(forKeys: [.isDirectoryKey]))?.isDirectory == true {
                    let root = u.standardizedFileURL.path
                    let inside = (FileManager.default.enumerator(at: u, includingPropertiesForKeys: [.isRegularFileKey])?.allObjects as? [URL] ?? []).filter { (try? $0.resourceValues(forKeys: [.isRegularFileKey]))?.isRegularFile == true && $0.lastPathComponent != ".DS_Store" }
                    for x in inside {
                        let rest = x.standardizedFileURL.path.dropFirst(root.count + 1).split(separator: "/").map { tidy(String($0)) }.joined(separator: "/")
                        try await up(x, folder + n + "/" + rest)
                    }
                } else { try await up(u, folder + n) }
            }
        }
    }

    private func tidy(_ s: String) -> String {
        var n = s.precomposedStringWithCanonicalMapping.replacingOccurrences(of: "/", with: "／").replacingOccurrences(of: "\\", with: "＼").trimmingCharacters(in: .whitespaces)
        while n.hasSuffix("..") { n.removeLast() }
        return Names.fits(n) ? n : t("이름 없음", "Untitled")
    }

    private func up(_ u: URL, _ key: String) async throws {
        try Task.checkCancellation()
        let size = max(1, Int64((try? u.resourceValues(forKeys: [.fileSizeKey]))?.fileSize ?? 0)), n = u.lastPathComponent
        doing = t("올리는 중", "Uploading") + " " + n
        let rest = Rest()
        defer { rest.end() }
        try await spot.store.send(u, to: key) { d in Task { @MainActor in if doing != nil { doing = t("올리는 중", "Uploading") + " \(Int(min(100, d * 100 / size)))% " + n } } }
    }

    private func put(_ list: [PhotosPickerItem]) {
        run(t("사진을 꺼내는 중", "Reading photos")) {
            var taken = names()
            for p in list {
                guard let f = try await p.loadTransferable(type: Picked.self) else { continue }
                defer { try? FileManager.default.removeItem(at: f.url) }
                let n = Names.free(tidy(f.url.lastPathComponent), among: taken)
                taken.insert(n.lowercased())
                try await up(f.url, folder + n)
            }
        }
    }

    struct Picked: Transferable {
        var url: URL
        static var transferRepresentation: some TransferRepresentation {
            FileRepresentation(importedContentType: .item) { r in
                let to = FileManager.default.temporaryDirectory.appending(path: Names.random(4)).appending(path: r.file.lastPathComponent)
                try FileManager.default.createDirectory(at: to.deletingLastPathComponent(), withIntermediateDirectories: true)
                try FileManager.default.copyItem(at: r.file, to: to)
                return Picked(url: to)
            }
        }
    }
}

/// 파일의 휴지통: .movebox/trash/<지운 날짜>/<원래 자리>
enum Bin {
    static func put(_ s: Store, _ list: [Item], now: Date = Date()) async throws {
        let w = Names.wall(now.ms, TimeZone.current.secondsFromGMT(for: now)), day = Names.day(w) + "_" + Names.two(w.hour!) + Names.two(w.minute!) + Names.two(w.second!)
        for f in list { try await s.move(f.key, Names.trash + day + "/" + f.key.dropFirst(Names.files.count)) }
    }

    struct Thrown: Identifiable { var key: String; var name: String; var from: String; var left: Int; var size: Int64; var id: String { key } }

    static func list(_ s: Store, now: Date = Date()) async throws -> [Thrown] {
        var out: [Thrown] = []
        for f in try await s.all(Names.trash) {
            let p = f.key.dropFirst(Names.trash.count).split(separator: "/", maxSplits: 1).map(String.init)
            guard p.count == 2, let at = day(p[0]), !p[1].hasSuffix(Names.keep) else { continue }
            out.append(Thrown(key: f.key, name: p[1], from: Names.files + p[1], left: max(0, 30 - Int(now.timeIntervalSince(at) / 86400)), size: f.size))
        }
        return out.sorted { $0.key > $1.key }
    }

    private static func day(_ s: String) -> Date? {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX"); f.dateFormat = "yyyyMMdd_HHmmss"
        return f.date(from: s)
    }

    /// 30일이 지난 것을 치운다.
    static func sweep(_ s: Store, now: Date = Date()) async throws {
        for d in try await s.all(Names.trash, folders: true) where d.isFolder { if let at = day(d.name), now.timeIntervalSince(at) > 30 * 86400 { try await s.drop(d.key) } }
    }
}

struct FolderPicker: View {
    let spot: Spot
    let moving: [Item]
    var go: (String) -> Void
    @State private var path: [String] = []
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack(path: $path) { Level(spot: spot, folder: Names.files, moving: moving, go: go).navigationDestination(for: String.self) { Level(spot: spot, folder: $0, moving: moving, go: go) }.toolbar { ToolbarItem(placement: .cancellationAction) { Button(t("취소", "Cancel")) { dismiss() } } } }
    }

    struct Level: View {
        let spot: Spot
        let folder: String
        let moving: [Item]
        var go: (String) -> Void
        @State private var inside: [Item]?
        @Environment(\.theme) private var theme
        private var title: String { folder == Names.files ? t("파일", "Files") : String(folder.split(separator: "/").last ?? "") }
        private var here: Bool { moving.allSatisfy { f in f.key.dropLast(f.name.count + (f.isFolder ? 1 : 0)) == folder[...] } } // 이미 모두 이 폴더에 있다
        private func load() async {
            let all = (try? await spot.store.all(folder, folders: true)) ?? []
            inside = all.filter { $0.isFolder && $0.key != folder }.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
        }
        var body: some View {
            List {
                ForEach(inside ?? []) { f in NavigationLink(value: f.key) { Label(f.name, systemImage: "folder.fill").foregroundStyle(theme.ink) }.disabled(moving.contains { $0.key == f.key }) }
            }
            .overlay { if inside == nil { ProgressView() } else if inside!.isEmpty { Text(t("폴더가 없습니다", "No folders")).foregroundStyle(theme.dim) } }
            .navigationTitle(title).navigationBarTitleDisplayMode(.inline)
            .safeAreaInset(edge: .bottom) { Button(t("여기로 옮기기", "Move here")) { go(folder) }.buttonStyle(Main()).padding(16).disabled(here) }
            .task { await load() }
        }
    }
}

struct FileTrashView: View {
    let spot: Spot
    @State private var list: [Bin.Thrown]?
    @State private var busy = false
    @State private var asking = false
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    var body: some View {
        List {
            ForEach(list ?? []) { f in
                HStack {
                    VStack(alignment: .leading, spacing: 2) { Text(f.name).lineLimit(1).truncationMode(.middle).foregroundStyle(theme.ink); Text(Say.size(f.size) + ", " + t("\(f.left)일 남음", "\(f.left) days left")).font(.caption).foregroundStyle(theme.dim) }
                    Spacer()
                    Button(t("되살리기", "Recover")) { back(f) }.buttonStyle(.borderless).foregroundStyle(theme.strong)
                }
            }
        }
        .overlay { if list == nil { ProgressView() } else if list!.isEmpty { Text(t("비어 있습니다", "Empty")).foregroundStyle(theme.dim) } }
        .disabled(busy)
        .navigationTitle(t("지운 파일", "Deleted files")).navigationBarTitleDisplayMode(.inline)
        .toolbar { if list?.isEmpty == false { ToolbarItem(placement: .topBarTrailing) { empty } } }
        .task { await load() }
    }

    private var empty: some View {
        Button(t("비우기", "Empty")) { asking = true }.tint(theme.bad)
            .confirmationDialog(t("지운 파일을 모두 아주 지울까요?", "Delete everything here for good?"), isPresented: $asking, titleVisibility: .visible) {
                Button(t("아주 지우기", "Delete"), role: .destructive) { run { try await spot.store.drop(Names.trash) } }
            } message: { Text(t("되돌릴 수 없습니다.", "This can’t be undone.")) }
    }

    private func load() async { do { list = try await Bin.list(spot.store) } catch { list = []; m.say(error, spot) } }
    private func run(_ f: @escaping () async throws -> Void) { busy = true; Task { do { try await f() } catch { m.say(error, spot) }; await load(); busy = false } }
    private func back(_ f: Bin.Thrown) {
        run {
            let parts = f.from.split(separator: "/").map(String.init), dir = parts.dropLast().joined(separator: "/") + "/"
            let have = Set(try await spot.store.all(dir, folders: true).map { $0.name.lowercased() })
            try await spot.store.move(f.key, dir + Names.free(parts.last!, among: have))
        }
    }
}
