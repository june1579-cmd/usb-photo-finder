import Photos
import SwiftUI

/// 보관 화면: 지금 어디까지 보관했는지와, 할 수 있는 일들.
struct KeepView: View {
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(spacing: 0) {
                    if let d = m.term.until, d.timeIntervalSinceNow < 2 * 86400 { Expiring(until: d, auto: m.term.auto) }
                    if m.photos == .denied || m.photos == .restricted { Closed() }
                    if m.photos == .limited { Limited() }
                    ForEach(m.spots) { SpotPanel(spot: $0) }
                    if m.spots.isEmpty { NoPlace().padding(.top, 80) } else { jobs }
                }
            }
            .background(theme.page.ignoresSafeArea())
            .refreshable { await m.refresh() }
            .navigationTitle(t("보관", "Keep")).navigationBarTitleDisplayMode(.inline)
        }
        .onChange(of: busy, initial: true) { _, on in UIApplication.shared.isIdleTimerDisabled = on } // 이 화면을 띄워 두면 다 보관할 때까지 꺼지지 않는다
        .onDisappear { UIApplication.shared.isIdleTimerDisabled = false }
    }

    private var busy: Bool { m.spots.contains { $0.status.running && $0.status.trouble == nil && $0.status.left > 0 } }

    private var jobs: some View {
        VStack(spacing: 0) {
            NavigationLink { ClearView() } label: { row("iphone", t("아이폰 비우기", "Free up space"), t("보관을 확인한 사진만 아이폰에서 지웁니다", "Deletes only photos that are confirmed safe")) }.accessibilityIdentifier("clear")
            NavigationLink { PeopleView() } label: { row("person.2", t("연락처, 캘린더, 미리 알림", "Contacts, calendars, reminders"), people) }.accessibilityIdentifier("people")
            if m.pc != nil { NavigationLink { BackupView() } label: { row("externaldrive", t("아이폰 전체 백업", "Full iPhone backup"), backup) }.accessibilityIdentifier("backup") }
        }.padding(.horizontal, 18).padding(.top, 8).padding(.bottom, 30)
    }

    private var people: String {
        if !m.people.any { return t("켜면 날마다 보관하고 되살릴 수 있습니다", "Kept daily once you allow it") }
        return m.people.last.map { t("마지막 보관 ", "Last kept ") + Say.ago($0) } ?? t("아직 보관하지 않았습니다", "Not kept yet")
    }
    private var backup: String {
        guard let b = m.pc?.info?.backup else { return t("설정과 앱 자료까지 PC에 통째로 보관합니다", "Everything, kept on your PC") }
        if b.state == "running" || b.state == "waiting" { return t("백업하는 중", "Backing up") }
        return b.last.flatMap { $0 > 0 ? t("마지막 백업 ", "Last backup ") + Say.ago(Date(timeIntervalSince1970: Double($0))) : nil } ?? t("설정과 앱 자료까지 PC에 통째로 보관합니다", "Everything, kept on your PC")
    }

    private func row(_ icon: String, _ title: String, _ text: String) -> some View {
        HStack(spacing: 14) {
            Image(systemName: icon).font(.title3).frame(width: 28).foregroundStyle(theme.strong)
            VStack(alignment: .leading, spacing: 2) { Text(title).font(.body.weight(.medium)).foregroundStyle(theme.ink); Text(text).font(.caption).foregroundStyle(theme.dim).multilineTextAlignment(.leading) }
            Spacer(minLength: 0)
            Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(theme.dim)
        }
        .padding(.vertical, 15).contentShape(Rectangle()).overlay(alignment: .bottom) { theme.line.frame(height: 1).padding(.leading, 42) }
    }
}

private struct Expiring: View {
    var until: Date
    var auto: Bool
    @Environment(\.theme) private var theme
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(t("이 앱은 \(Say.moment(until))까지 열립니다", "This app opens until \(Say.moment(until))")).font(.subheadline.weight(.semibold))
            Text(auto ? t("아이폰을 PC에 케이블로 꽂거나, 무브박스를 켜 둔 PC와 같은 Wi-Fi에서 이 앱을 잠시 열어 두면 연장됩니다.", "Plug the iPhone into your PC, or keep this app open for a moment on the same Wi-Fi as the PC running MoveBox.")
                : t("PC의 무브박스에서 '아이폰 앱'을 누르고 '자동 연장 켜기'를 눌러 주세요. 이 앱을 지우지 마세요.", "In MoveBox on your PC, open iPhone app and choose Extend automatically. Do not delete this app.")).font(.caption).foregroundStyle(theme.dim)
        }.accessibilityElement(children: .combine).accessibilityIdentifier("expiring").foregroundStyle(theme.ink).padding(.horizontal, 18).padding(.vertical, 12).frame(maxWidth: .infinity, alignment: .leading).background(theme.phoneWash)
    }
}

private struct Closed: View {
    @Environment(\.theme) private var theme
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(t("사진을 볼 수 없습니다", "Photos are not allowed")).font(.headline)
            Text(t("설정에서 무브박스의 사진 접근을 '전체 접근'으로 바꿔 주세요.", "In Settings, change MoveBox’s Photos access to Full Access.")).font(.subheadline)
            Button(t("설정 열기", "Open Settings")) { if let u = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(u) } }.font(.subheadline.weight(.semibold)).foregroundStyle(theme.strong)
        }.foregroundStyle(theme.ink).padding(18).frame(maxWidth: .infinity, alignment: .leading).background(theme.phoneWash)
    }
}

private struct Limited: View {
    @Environment(\.theme) private var theme
    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(t("고른 사진만 보관하고 있습니다", "Only the photos you selected are kept")).font(.subheadline.weight(.semibold))
            Button(t("설정에서 '전체 접근'으로 바꾸기", "Change to Full Access in Settings")) { if let u = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(u) } }.font(.subheadline).foregroundStyle(theme.strong)
        }.foregroundStyle(theme.ink).padding(.horizontal, 18).padding(.vertical, 12).frame(maxWidth: .infinity, alignment: .leading).background(theme.phoneWash)
    }
}

/// 보관할 곳 하나의 진행. 막대의 왼쪽은 보관한 것, 오른쪽은 아직 아이폰에만 있는 것이다.
struct SpotPanel: View {
    let spot: Spot
    @State private var asking = false
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }
    /// PC 와 이어지지 않은 까닭이 셀룰러뿐이어서인지. 고장이 아니므로 오류로 보이지 않는다.
    private var outdoors: Bool { spot.place.isPC && spot.reach == .bad(.away) && m.network.on && m.network.cellular }

    var body: some View {
        let s = spot.status, on = spot.place.photos || spot.place.videos
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Image(systemName: spot.place.isPC ? "pc" : "cloud").foregroundStyle(theme.deepDim)
                Text(spot.place.name).font(.headline).lineLimit(1)
                Spacer()
                Text(way).font(.subheadline).foregroundStyle(theme.deepDim)
            }
            if case .bad(let x) = spot.reach, !(outdoors && on && s.looked) { trouble(x) } else if m.photos == .notDetermined, on { ask } else if on { count(s) } else { Text(t("사진은 여기에 보관하지 않습니다. 설정에서 바꿀 수 있습니다.", "Photos are not kept here. You can change this in Settings.")).font(.subheadline).foregroundStyle(theme.deepDim).padding(.top, 14) }
            if let i = spot.info, i.total > 0 {
                Text(t("드라이브에 \(Say.size(i.free)) 남음", "\(Say.size(i.free)) free on the drive")).font(.caption).foregroundStyle(theme.deepDim).padding(.top, 12)
            } else if !spot.place.isPC, spot.bytes > 0 { Text(t("보관한 사진 \(Say.size(spot.bytes))", "\(Say.size(spot.bytes)) of photos kept")).font(.caption).foregroundStyle(theme.deepDim).padding(.top, 12) }
        }
        .foregroundStyle(.white)
        .padding(.horizontal, 20).padding(.vertical, 20)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(theme.deep)
        .overlay(alignment: .bottom) { theme.deepLine.frame(height: 1) }
        .accessibilityElement(children: .contain).accessibilityIdentifier("panel")
    }

    private var way: String {
        switch spot.reach {
        case .asking: return t("찾는 중", "Looking")
        case .cable: return t("케이블", "Cable")
        case .near: return t("같은 Wi-Fi", "Same Wi-Fi")
        case .far: return t("밖에서 연결", "From outside")
        case .web: return t("연결됨", "Connected")
        case .bad: return outdoors ? t("Wi-Fi 기다리는 중", "Waiting for Wi-Fi") : t("연결 안 됨", "Not connected")
        }
    }

    private func trouble(_ x: Trouble) -> some View {
        let w = Say.trouble(x, pc: spot.place.isPC)
        return VStack(alignment: .leading, spacing: 6) {
            Text(w.title).font(.title2.weight(.bold))
            Text(w.text).font(.subheadline).foregroundStyle(theme.deepDim)
            Button(t("다시 연결", "Try again")) { Task { await spot.refresh(); await m.scan() } }.font(.subheadline.weight(.semibold)).padding(.top, 6)
        }.padding(.top, 14)
    }

    private var ask: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(t("사진을 보관할 준비가 되었습니다", "Ready to keep your photos")).font(.title2.weight(.bold))
            Text(t("다음 화면에서 '전체 접근 허용'을 누르면 모든 사진과 동영상을 원본 그대로 보관하기 시작합니다.", "Choose Allow Full Access next, and every photo and video is kept in original quality.")).font(.subheadline).foregroundStyle(theme.deepDim)
            Button(t("시작하기", "Start")) { Task { await m.askPhotos() } }.buttonStyle(Bright()).padding(.top, 6).accessibilityIdentifier("startKeeping")
        }.padding(.top, 14)
    }

    @ViewBuilder private func count(_ s: Keeper.Status) -> some View {
        let total = max(1, s.total), done = Double(s.kept) / Double(total)
        VStack(alignment: .leading, spacing: 4) {
            Text(headline(s)).font(.system(size: 30, weight: .bold)).monospacedDigit().contentTransition(.numericText()).padding(.top, 14).accessibilityIdentifier("keptCount")
            Text(line(s)).font(.subheadline).foregroundStyle(theme.deepDim).monospacedDigit()
        }
        Tank(parts: [(done, theme.done), (Double(s.left) / Double(total), theme.todo)], back: theme.deepLine).padding(.top, 14)
        if let x = spot.held ? Trouble.busy : s.trouble, !waits(s) {
            let w = Say.trouble(x, pc: spot.place.isPC)
            Text(w.title + ". " + w.text).font(.subheadline).padding(.top, 10).accessibilityIdentifier("keepTrouble")
        }
        if s.left > 0, !spot.held, !outdoors {
            let going = s.running && s.trouble == nil
            Button(going ? t("멈추기", "Pause") : t("지금 모두 보관", "Keep everything now")) {
                if going { m.prefs.auto = false; Task { await spot.keeper.stop() } } else if waits(s) { asking = true } else { begin() }
            }.buttonStyle(Bright(quiet: going)).padding(.top, 14).accessibilityIdentifier("keepNow")
                .confirmationDialog(t("셀룰러 데이터로 보관할까요?", "Keep over cellular data?"), isPresented: $asking, titleVisibility: .visible) {
                    Button(t("셀룰러로 보관", "Use cellular")) { m.spend(); begin() }
                    Button(t("Wi-Fi 기다리기", "Wait for Wi-Fi"), role: .cancel) { m.prefs.auto = true }
                } message: { Text(t("\(Say.count(s.left))장이 남았습니다. 기다리면 Wi-Fi나 케이블에 연결될 때 저절로 이어집니다.", "\(Say.count(s.left)) left. If you wait, it continues by itself on Wi-Fi or a cable.")) }
        }
    }

    private func begin() { m.prefs.auto = true; Night.carryOn(); Task { await m.scan(now: true) } }
    /// 셀룰러뿐이라 Wi-Fi 나 케이블을 기다리는지.
    private func waits(_ s: Keeper.Status) -> Bool { s.left > 0 && m.network.on && (outdoors || !m.ready(spot)) }

    private func headline(_ s: Keeper.Status) -> String {
        if !s.looked { return t("사진을 살피는 중", "Looking at your photos") }
        if s.total == 0 { return t("아이폰에 사진이 없습니다", "No photos on this iPhone") }
        return s.left == 0 ? t("모두 보관했습니다", "Everything is kept") : t("\(Say.count(s.left))장 남았습니다", "\(Say.count(s.left)) left")
    }

    private func line(_ s: Keeper.Status) -> String {
        if !s.looked || s.total == 0 { return " " }
        var out = t("이 아이폰의 \(Say.count(s.total))장 가운데 \(Say.count(s.kept))장이 여기에 있습니다", "\(Say.count(s.kept)) of the \(Say.count(s.total)) on this iPhone are here")
        if spot.given > 0 { out += t(". PC에서 받은 \(Say.count(spot.given))장은 PC에 이미 있어 다시 보내지 않습니다", ". \(Say.count(spot.given)) that came from the PC are already there and are not sent back") }
        if s.skipped > 0 { out += t(". \(Say.count(s.skipped))장은 아이폰이 내주지 않아 건너뛰었습니다", ". \(Say.count(s.skipped)) could not be read") }
        if waits(s) { out += t(". Wi-Fi나 케이블에 연결되면 이어집니다", ". Continues on Wi-Fi or a cable") }
        return out
    }
}

/// 짙은 바탕 위의 단추.
struct Bright: ButtonStyle {
    var quiet = false
    @Environment(\.theme) private var theme
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.font(.headline).padding(.horizontal, 20).padding(.vertical, 11)
            .foregroundStyle(quiet ? Color.white : theme.deep)
            .background(quiet ? AnyShapeStyle(Color.clear) : AnyShapeStyle(Color.white), in: RoundedRectangle(cornerRadius: 8))
            .overlay { if quiet { RoundedRectangle(cornerRadius: 8).strokeBorder(theme.deepDim, lineWidth: 1.5) } }
            .opacity(configuration.isPressed ? 0.75 : 1)
    }
}

// MARK: 아이폰 비우기

struct ClearView: View {
    enum Span: Int, CaseIterable, Identifiable { case all = 0, month = 30, half = 180, year = 365; var id: Int { rawValue } }
    @State private var span = Span.month
    @State private var spare = true
    @State private var ready: [Asset] = []
    @State private var whole = 0
    @State private var size: Int64?
    @State private var step: Int?
    @State private var ended: (gone: Int, not: Int, size: Int64)?
    @State private var job: Task<Void, Never>?
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }
    private var spots: [Spot] { m.spots.filter { ($0.place.photos || $0.place.videos) && $0.works } }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                if let ended { finished(ended) } else if let step { going(step) } else { choose }
            }.padding(20).frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(theme.page.ignoresSafeArea())
        .navigationTitle(t("아이폰 비우기", "Free up space")).navigationBarTitleDisplayMode(.inline)
        .navigationBarBackButtonHidden(step != nil)
        .task(id: "\(span.rawValue)\(spare)\(m.assets.count)\(spots.map { "\($0.id)\($0.status.kept)" })") { await count() }
        .toolbar(.hidden, for: .tabBar)
    }

    private static func title(_ s: Span) -> String {
        switch s {
        case .all: return t("모두", "All")
        case .month: return t("30일 지난 것", "Over 30 days old")
        case .half: return t("6개월 지난 것", "Over 6 months old")
        case .year: return t("1년 지난 것", "Over a year old")
        }
    }

    @ViewBuilder private var choose: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(ready.isEmpty ? t("지울 수 있는 사진이 없습니다", "Nothing to delete yet") : t("\(Say.shots(ready.count))을 지울 수 있습니다", "\(Say.shots(ready.count)) can be deleted")).font(.title2.weight(.bold)).foregroundStyle(theme.ink)
            Text(size.map { t("약 \(Say.size($0))의 자리가 생깁니다.", "Frees about \(Say.size($0)).") } ?? (spots.isEmpty ? t("보관한 곳에 연결되어야 확인하고 지울 수 있습니다.", "Connect to the place that keeps your photos first.") : t("보관이 끝난 사진만 지울 수 있습니다.", "Only photos that have been kept can be deleted."))).foregroundStyle(theme.dim)
        }
        VStack(spacing: 0) {
            ForEach(Span.allCases) { s in
                Button { span = s } label: {
                    HStack { Text(ClearView.title(s)).foregroundStyle(theme.ink); Spacer(); Image(systemName: span == s ? "largecircle.fill.circle" : "circle").foregroundStyle(span == s ? theme.main : theme.dim) }.padding(.vertical, 13).contentShape(Rectangle())
                }.overlay(alignment: .bottom) { theme.line.frame(height: 1) }.accessibilityAddTraits(span == s ? .isSelected : [])
            }
            Toggle(t("즐겨찾기는 남겨 두기", "Keep favorites on the iPhone"), isOn: $spare).tint(theme.main).foregroundStyle(theme.ink).padding(.vertical, 10)
        }
        Text(t("지우기 전에 \(spots.map(\.place.name).joined(separator: ", "))의 파일을 한 장씩 다시 확인하고, 아이폰의 원본과 같은 것만 지웁니다. 지운 사진은 아이폰의 '최근 삭제된 항목'에 30일 동안 있으며, 그것까지 비워야 자리가 생깁니다. iCloud 사진을 켜 두었다면 iCloud와 다른 기기에서도 함께 지워집니다.", "Before deleting, every file on \(spots.map(\.place.name).joined(separator: ", ")) is checked again and only photos that match the originals are removed. They stay in Recently Deleted on the iPhone for 30 days; empty it to get the space right away. If iCloud Photos is on, they are also removed from iCloud and your other devices.")).font(.footnote).foregroundStyle(theme.dim)
        Button(t("확인하고 지우기", "Check and delete")) { begin() }.buttonStyle(Main()).disabled(ready.isEmpty).accessibilityIdentifier("clearNow")
    }

    @ViewBuilder private func going(_ n: Int) -> some View {
        Text(t("보관한 파일을 다시 확인하는 중", "Checking the kept files")).font(.title2.weight(.bold)).foregroundStyle(theme.ink)
        Tank(parts: [(Double(n) / Double(max(1, whole)), theme.drive)], back: theme.line)
        Text(t("\(Say.count(n)) / \(Say.count(whole))장", "\(Say.count(n)) of \(Say.count(whole))")).monospacedDigit().foregroundStyle(theme.dim)
        Button(t("그만하기", "Stop")) { job?.cancel(); step = nil }.buttonStyle(Main(quiet: true))
    }

    @ViewBuilder private func finished(_ e: (gone: Int, not: Int, size: Int64)) -> some View {
        Text(e.gone > 0 ? t("\(Say.shots(e.gone))을 지웠습니다", "Deleted \(Say.shots(e.gone))") : t("지운 사진이 없습니다", "Nothing was deleted")).font(.title2.weight(.bold)).foregroundStyle(theme.ink).accessibilityIdentifier("cleared")
        if e.gone > 0 { Text(t("사진 앱의 '최근 삭제된 항목'을 비우면 \(Say.size(e.size))가 바로 생깁니다. 그대로 두면 30일 뒤에 비워집니다.", "Empty Recently Deleted in Photos to free \(Say.size(e.size)) now, or it happens by itself in 30 days.")).foregroundStyle(theme.dim) }
        if e.not > 0 { Text(t("\(Say.shots(e.not))은 보관한 파일이 원본과 달라 지우지 않았습니다. 다시 보관합니다.", "\(Say.shots(e.not)) did not match and were left alone. They will be kept again.")).foregroundStyle(theme.ink) }
        Button(t("확인", "OK")) { ended = nil }.buttonStyle(Main())
    }

    private func count() async {
        let list = spots, all = m.assets, b = m.book, days = Int64(span.rawValue), skip = spare
        guard !list.isEmpty else { ready = []; size = nil; return }
        let ids = list.map(\.id)
        let (r, n) = await Task.detached(priority: .userInitiated) { () -> ([Asset], Int64) in
            let edge = Date().ms - days * 86_400_000
            var some = all.filter { (days == 0 || $0.taken < edge) && !(skip && $0.fav) }, sum: Int64 = 0
            var safe: [String: String] = [:] // 어디에 있는 것으로 확인할지
            for id in ids { for a in Clear.candidates(some, b, id) where safe[a.id] == nil { safe[a.id] = id } }
            some = some.filter { safe[$0.id] != nil }
            for a in some { sum += b.kept(safe[a.id]!, a.id)?.files.reduce(0) { $0 + $1.n } ?? 0 }
            return (some, sum)
        }.value
        ready = r; size = r.isEmpty ? nil : n
    }

    private func begin() {
        whole = ready.count; step = 0
        UIApplication.shared.isIdleTimerDisabled = true
        job = Task {
            defer { UIApplication.shared.isIdleTimerDisabled = false; step = nil }
            var left = ready, safe: [String] = [], bad: [(Spot, String)] = [], done = 0
            do {
                for s in spots where !left.isEmpty { // 앞의 곳에서 확인된 것은 다음 곳에서 다시 보지 않는다
                    let mine = Clear.candidates(left, m.book, s.id), base = done
                    guard !mine.isEmpty else { continue }
                    let r = try await Clear(library: s.library, source: m.source).check(mine) { n in Task { @MainActor in if step != nil { step = min(whole, base + n) } } }
                    done += r.safe.count
                    safe += r.safe
                    bad += r.not.map { (s, $0) }
                    let ok = Set(r.safe)
                    left.removeAll { ok.contains($0.id) }
                }
                try Task.checkCancellation()
                let gone = Set(safe), sum = ready.filter { gone.contains($0.id) }.reduce(Int64(0)) { n, a in n + (m.spots.compactMap { m.book.kept($0.id, a.id) }.first?.files.reduce(0) { $0 + $1.n } ?? 0) }
                for (s, id) in bad { try? m.book.unkeep(s.id, id) } // 상한 파일은 다시 보관하게 한다
                if !safe.isEmpty { try await PhotoSource.remove(safe) }
                ended = (safe.count, left.count, sum)
                await m.scan()
            } catch is CancellationError {} catch let e as PHPhotosError where e.code == .userCancelled {} catch { m.say(error, spots.first) }
        }
    }
}

// MARK: 연락처, 캘린더, 미리 알림

struct PeopleView: View {
    @State private var days: [People.Day]?
    @State private var busy = false
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }
    private var p: People { m.people }

    var body: some View {
        List {
            Section {
                ForEach(People.Kind.allCases) { k in
                    HStack {
                        Label(People.title(k), systemImage: k == .cards ? "person.crop.circle" : k == .events ? "calendar" : "checklist").foregroundStyle(theme.ink)
                        Spacer()
                        if p.allowed[k] == true { Text(p.counts[k].map { t("\(Say.count($0))개", Say.count($0)) } ?? t("켜짐", "On")).foregroundStyle(theme.dim) } else { Button(t("허용하기", "Allow")) { Task { await p.ask(k); if p.allowed[k] == true { _ = try? await p.snapshot() } } }.buttonStyle(.borderless).foregroundStyle(theme.strong).accessibilityIdentifier("allow-\(k.rawValue)") }
                    }
                }
            } footer: { Text(t("달라진 것이 있으면 하루에 한 번 보관합니다. 연락처의 메모 칸은 Apple이 다른 앱에 내주지 않아 빠집니다.", "Kept once a day when something has changed. Apple does not give other apps the notes field of contacts, so it is left out.")) }
            Section {
                Button { keep() } label: { HStack { Text(t("지금 보관", "Keep now")).fontWeight(.semibold); Spacer(); if busy { ProgressView() } } }.disabled(!p.any || busy).foregroundStyle(p.any ? theme.strong : theme.dim).accessibilityIdentifier("keepPeople")
            } footer: { if let l = p.last { Text(t("마지막 보관 ", "Last kept ") + Say.ago(l)) } }
            Section(t("보관한 날", "Kept days")) {
                if let days {
                    if days.isEmpty { Text(t("아직 없습니다", "None yet")).foregroundStyle(theme.dim) }
                    ForEach(days) { d in
                        NavigationLink { if let s = m.spot { DayView(spot: s, day: d) } } label: { VStack(alignment: .leading, spacing: 2) { Text(PeopleView.date(d.name)).foregroundStyle(theme.ink); Text(d.device).font(.caption).foregroundStyle(theme.dim) } }
                    }
                } else { ProgressView() }
            }
        }
        .navigationTitle(t("연락처, 캘린더, 미리 알림", "Contacts and calendars")).navigationBarTitleDisplayMode(.inline)
        .toolbar { ToolbarItem(placement: .topBarTrailing) { SpotPicker() } }
        .task(id: m.viewing) { p.look(); await load(); if p.any { _ = try? await p.snapshot() } }
        .refreshable { await load() }
    }

    static func date(_ s: String) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX"); f.dateFormat = "yyyy-MM-dd HHmm"
        return f.date(from: s).map(Say.moment) ?? s
    }

    private func load() async { guard let s = m.spot else { days = []; return }; do { days = try await p.days(s) } catch { days = []; m.say(error, s) } }
    private func keep() { busy = true; Task { do { try await p.keep(force: true) } catch { m.say(error, m.spot) }; await load(); busy = false } }
}

/// 어느 날에 보관한 것. 지금과 견주어 없어진 것과 바뀐 것을 되살린다.
struct DayView: View {
    let spot: Spot
    let day: People.Day
    @State private var then: Snapshot?
    @State private var lost: (cards: ([Card], [Card]), events: ([Plan], [Plan]), chores: ([Plan], [Plan]))?
    @State private var chosen: Set<String> = []
    @State private var busy = false
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    var body: some View {
        List {
            if let then, let lost {
                Section { Text(t("연락처 \(Say.count(then.cards.count))개, 일정 \(Say.count(then.events.count))개, 미리 알림 \(Say.count(then.chores.count))개", "\(Say.count(then.cards.count)) contacts, \(Say.count(then.events.count)) events, \(Say.count(then.chores.count)) reminders")).foregroundStyle(theme.ink) } footer: { if nothing { Text(t("지금 아이폰에 있는 것과 같습니다. 되살릴 것이 없습니다.", "The same as on this iPhone now. There is nothing to bring back.")) } }
                part(t("없어진 연락처", "Missing contacts"), lost.cards.0.map { ("c" + $0.id, $0.name, "") })
                part(t("바뀐 연락처", "Changed contacts"), lost.cards.1.map { ("c" + $0.id, $0.name, t("그때 내용으로 되돌립니다", "Goes back to how it was")) })
                part(t("없어진 일정", "Missing events"), lost.events.0.map { ("e" + $0.id, $0.title, when($0)) })
                part(t("바뀐 일정", "Changed events"), lost.events.1.map { ("e" + $0.id, $0.title, when($0)) })
                part(t("없어진 미리 알림", "Missing reminders"), lost.chores.0.map { ("r" + $0.id, $0.title, $0.box) })
                part(t("바뀐 미리 알림", "Changed reminders"), lost.chores.1.map { ("r" + $0.id, $0.title, $0.box) })
            } else { HStack { Spacer(); ProgressView(); Spacer() }.listRowBackground(Color.clear) }
        }
        .navigationTitle(PeopleView.date(day.name)).navigationBarTitleDisplayMode(.inline)
        .safeAreaInset(edge: .bottom) {
            if !nothing, lost != nil { Button(chosen.isEmpty ? t("되살릴 것을 고르세요", "Select what to bring back") : t("\(chosen.count)개 되살리기", "Bring back \(chosen.count)")) { restore() }.buttonStyle(Main()).disabled(chosen.isEmpty || busy).padding(16).background(theme.page.opacity(0.94)).accessibilityIdentifier("restorePeople") }
        }
        .toolbar(.hidden, for: .tabBar)
        .task { await load() }
    }

    private var nothing: Bool { guard let l = lost else { return true }; return l.cards.0.isEmpty && l.cards.1.isEmpty && l.events.0.isEmpty && l.events.1.isEmpty && l.chores.0.isEmpty && l.chores.1.isEmpty }
    private func when(_ p: Plan) -> String { p.start.map { let d = Date(timeIntervalSince1970: Double($0) / 1000); return p.allDay ? Say.day(d) : Say.moment(d) } ?? "" }

    @ViewBuilder private func part(_ title: String, _ list: [(String, String, String)]) -> some View {
        if !list.isEmpty {
            Section {
                ForEach(list, id: \.0) { id, name, more in
                    Button { if chosen.contains(id) { chosen.remove(id) } else { chosen.insert(id) } } label: {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) { Text(name.isEmpty ? t("이름 없음", "No name") : name).foregroundStyle(theme.ink); if !more.isEmpty { Text(more).font(.caption).foregroundStyle(theme.dim) } }
                            Spacer()
                            Image(systemName: chosen.contains(id) ? "checkmark.circle.fill" : "circle").foregroundStyle(chosen.contains(id) ? theme.main : theme.dim)
                        }
                    }.accessibilityAddTraits(chosen.contains(id) ? .isSelected : [])
                }
            } header: {
                HStack { Text(title + " " + Say.count(list.count)); Spacer(); Button(t("모두", "All")) { let ids = Set(list.map(\.0)); if ids.isSubset(of: chosen) { chosen.subtract(ids) } else { chosen.formUnion(ids) } }.font(.caption.weight(.semibold)) }
            }
        }
    }

    private func load() async {
        do {
            let s = try await m.people.open(spot, day), now = try await m.people.snapshot(), p = m.people!
            then = s
            func compare<T: Identifiable>(_ k: People.Kind, _ a: [T], _ b: [T], _ sum: @escaping (T) -> String) -> ([T], [T]) where T.ID == String { p.allowed[k] == true ? Snapshot.lost(a, b, sum) : ([], []) }
            lost = (compare(.cards, s.cards, now.cards, \.sum), compare(.events, s.events, now.events, \.sum), compare(.chores, s.chores, now.chores, \.sum))
        } catch { m.say(error, spot) }
    }

    private func restore() {
        guard let l = lost else { return }
        busy = true
        Task {
            do {
                let n = try await m.people.restore(cards: (l.cards.0 + l.cards.1).filter { chosen.contains("c" + $0.id) }, events: (l.events.0 + l.events.1).filter { chosen.contains("e" + $0.id) }, chores: (l.chores.0 + l.chores.1).filter { chosen.contains("r" + $0.id) })
                chosen = []
                m.say(t("되살렸습니다", "Brought back"), t("\(n)개를 아이폰에 넣었습니다.", "\(n) items are back on this iPhone."))
                await load()
            } catch { m.say(error, spot) }
            busy = false
        }
    }
}

// MARK: 전체 백업

struct BackupView: View {
    @State private var state: PCInfo.Backup?
    @State private var trouble: Trouble?
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                if let trouble { let w = Say.trouble(trouble, pc: true); Text(w.title).font(.title2.weight(.bold)); Text(w.text).foregroundStyle(theme.dim) } else if let b = state { show(b) } else { ProgressView().frame(maxWidth: .infinity).padding(40) }
                VStack(alignment: .leading, spacing: 10) {
                    note(t("설정, 앱 자료, 메시지, 홈 화면까지 PC의 드라이브에 보관합니다.", "Settings, app data, messages and your Home Screen are kept on the PC’s drive."))
                    note(t("처음 한 번은 아이폰을 케이블로 PC에 꽂아야 합니다. 그다음부터는 같은 Wi-Fi에서도 됩니다.", "The first time, plug the iPhone into the PC. After that the same Wi-Fi is enough."))
                    note(t("되돌릴 때는 PC의 무브박스에서 '복원하기'를 누릅니다.", "To restore, choose Restore in MoveBox on the PC."))
                    note(t("건강 자료와 저장된 암호까지 담으려면 PC의 'Apple 기기' 앱에서 '로컬 백업 암호화'를 켜 두세요.", "To include Health data and saved passwords, turn on Encrypt local backup in Apple Devices on the PC."))
                }.padding(.top, 6)
            }.padding(20).frame(maxWidth: .infinity, alignment: .leading).foregroundStyle(theme.ink)
        }
        .background(theme.page.ignoresSafeArea())
        .navigationTitle(t("아이폰 전체 백업", "Full iPhone backup")).navigationBarTitleDisplayMode(.inline)
        .toolbar(.hidden, for: .tabBar)
        .task { while !Task.isCancelled { await ask(nil); try? await Task.sleep(for: .seconds(state?.state == "running" || state?.state == "waiting" ? 1 : 4)) } }
    }

    private func note(_ s: String) -> some View { Text(s).font(.subheadline).foregroundStyle(theme.dim).padding(.vertical, 9).frame(maxWidth: .infinity, alignment: .leading).overlay(alignment: .top) { theme.line.frame(height: 1) } }

    @ViewBuilder private func show(_ b: PCInfo.Backup) -> some View {
        let w = words(b), on = b.state == "running" || b.state == "waiting"
        VStack(alignment: .leading, spacing: 6) { Text(w.0).font(.title2.weight(.bold)).monospacedDigit().accessibilityIdentifier("backupState"); Text(w.1).foregroundStyle(theme.dim).monospacedDigit() }
        if on { Tank(parts: [(b.done ?? 0, theme.drive)], back: theme.line) }
        Button(on ? t("멈추기", "Stop") : t("지금 백업", "Back up now")) { Task { await ask(on ? "stop" : "start") } }.buttonStyle(Main(quiet: on)).accessibilityIdentifier("backupNow")
    }

    private func words(_ b: PCInfo.Backup) -> (String, String) {
        let last = (b.last ?? 0) > 0 ? t("마지막 백업 ", "Last backup ") + Say.moment(Date(timeIntervalSince1970: Double(b.last!))) + ", " + Say.size(b.size ?? 0) : ""
        switch b.state {
        case "waiting": return (t("암호를 입력해 주세요", "Enter your passcode"), t("아이폰 화면에 암호를 묻는 창이 나오면 입력해 주세요. 입력하면 백업이 시작됩니다.", "The iPhone asks for its passcode. The backup starts once you enter it."))
        case "running": return (t("백업하는 중 \(Int((b.done ?? 0) * 100))%", "Backing up \(Int((b.done ?? 0) * 100))%"), t("파일 \(Say.count(b.files ?? 0))개, \(Say.size(b.bytes ?? 0)). 아이폰을 써도 괜찮습니다.", "\(Say.count(b.files ?? 0)) files, \(Say.size(b.bytes ?? 0)). You can keep using the iPhone."))
        case "failed":
            switch b.problem {
            case "cable": return (t("케이블로 꽂아 주세요", "Plug in the cable"), t("PC가 이 아이폰을 찾지 못했습니다. 케이블로 꽂고 잠금을 푼 뒤 다시 눌러 주세요.", "The PC could not find this iPhone. Plug it in, unlock it and try again."))
            case "trust": return (t("'신뢰'를 눌러 주세요", "Choose Trust"), t("케이블을 다시 꽂으면 이 컴퓨터를 신뢰할지 묻습니다.", "Plug the cable in again and the question appears."))
            case "locked": return (t("암호를 받지 못했습니다", "The passcode was not entered"), t("다시 시작한 뒤, 아이폰이 물으면 암호를 입력해 주세요.", "Start again and enter the passcode when asked."))
            case "full": return (t("드라이브에 자리가 모자랍니다", "Not enough space on the drive"), t("PC에서 자리를 비워 주세요.", "Free some space on the PC."))
            case "drive": return (t("드라이브가 빠졌습니다", "The drive was disconnected"), t("다시 꽂고 시작하면 이어서 합니다.", "Plug it in and start again to continue."))
            case "busy": return (t("PC가 사진을 옮기는 중입니다", "The PC is moving photos"), t("다 옮긴 뒤에 시작해 주세요.", "Start when that is finished."))
            case "apple": return (t("PC에서 'Apple 기기' 앱을 열어 주세요", "Open Apple Devices on the PC"), t("아이폰과 통하려면 이 앱이 열려 있어야 합니다.", "It has to be open to talk to the iPhone."))
            case "lost": return (t("연결이 끊겼습니다", "The connection was lost"), t("다시 시작하면 나머지만 받습니다.", "Start again to receive only what is left."))
            default: return (t("백업하지 못했습니다", "The backup did not finish"), last.isEmpty ? t("아이폰을 다시 켠 뒤 한 번 더 해 보세요.", "Restart the iPhone and try once more.") : last)
            }
        case "done": return (t("백업을 마쳤습니다", "Backup finished"), last)
        default: return last.isEmpty ? (t("아직 백업하지 않았습니다", "No backup yet"), t("PC의 무브박스가 이 아이폰을 통째로 보관합니다.", "MoveBox on the PC keeps a complete copy of this iPhone.")) : (t("백업이 있습니다", "You have a backup"), last)
        }
    }

    private func ask(_ what: String?) async {
        guard let s = m.pc else { trouble = .away; return }
        do {
            let b: PCInfo.Backup = try await s.store.ask("backup", what.map { try! JSONEncoder().encode(["do": $0]) }, seconds: 20)
            state = b; trouble = nil; s.info?.backup = b
        } catch let x as Trouble { trouble = x } catch {}
    }
}
