import SwiftUI
import UserNotifications

struct SettingsView: View {
    @State private var adding = false
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    var body: some View {
        @Bindable var m = Model.shared
        NavigationStack {
            Form {
                Section(t("보관할 곳", "Places")) {
                    ForEach(m.spots) { s in
                        NavigationLink { PlaceView(spot: s) } label: {
                            HStack(spacing: 14) {
                                Image(systemName: s.place.isPC ? "pc" : "cloud").font(.title3).frame(width: 28).foregroundStyle(theme.strong)
                                VStack(alignment: .leading, spacing: 2) { Text(s.place.name).foregroundStyle(theme.ink); Text(PlaceView.what(s.place)).font(.caption).foregroundStyle(theme.dim) }
                            }
                        }.accessibilityIdentifier("place-\(s.place.kind.rawValue)")
                    }
                    Button { adding = true } label: { Label(t("보관할 곳 더하기", "Add a place"), systemImage: "plus") }.foregroundStyle(theme.strong).accessibilityIdentifier("addPlace")
                }
                Section {
                    Toggle(t("새 사진을 저절로 보관", "Keep new photos automatically"), isOn: $m.prefs.auto)
                    Toggle(t("셀룰러 데이터도 쓰기", "Use cellular data"), isOn: $m.prefs.cellular)
                    Toggle(t("가린 사진도 보관", "Include hidden photos"), isOn: $m.prefs.hidden)
                    Toggle(t("앨범도 그대로 만들기", "Create the same albums"), isOn: $m.prefs.albums)
                } header: { Text(t("사진", "Photos")) } footer: { Text(t("앱을 열면 바로 보관하고, 닫은 뒤에도 iOS가 틈을 줄 때마다 이어서 합니다. 충전하며 Wi-Fi에 연결해 두면 가장 잘 됩니다. PC에 케이블로 꽂고 앱을 열어 두면 케이블로 보냅니다.\n\n셀룰러 데이터를 꺼 두면 사진, 연락처와 일정은 Wi-Fi나 케이블로만 갑니다. 사진을 열어 보거나 파일을 올리는 것처럼 직접 누른 일은 셀룰러로도 합니다.\n\n아이폰에서 사진을 지워도 보관한 사진은 그대로 있습니다.", "Keeping starts when you open the app and continues whenever iOS allows it afterwards. It works best while charging on Wi-Fi. With the cable in your PC and the app open, the cable is used.\n\nWith cellular data off, photos, contacts and calendars only go over Wi-Fi or the cable. Things you tap yourself, such as opening a photo or adding a file, also work over cellular.\n\nDeleting a photo on the iPhone does not touch the kept copy.")) }.tint(theme.main)
                if let s = m.spot { Section { NavigationLink(t("지운 파일", "Deleted files")) { FileTrashView(spot: s) } } }
                Section(t("모양", "Appearance")) {
                    HStack(spacing: 0) {
                        ForEach(Theme.names, id: \.self) { n in
                            let c = Theme.called(n), on = m.prefs.theme == n
                            Button { m.prefs.theme = n } label: {
                                VStack(spacing: 6) {
                                    HStack(spacing: 0) { c.deep; c.drive; c.phone }.frame(width: 44, height: 30).clipShape(RoundedRectangle(cornerRadius: 5)).padding(3).overlay { RoundedRectangle(cornerRadius: 8).strokeBorder(on ? theme.ink : .clear, lineWidth: 2) }
                                    Text(Theme.title(n)).font(.caption).foregroundStyle(on ? theme.ink : theme.dim)
                                }.frame(maxWidth: .infinity)
                            }.buttonStyle(.plain).accessibilityAddTraits(on ? .isSelected : [])
                        }
                    }.padding(.vertical, 4)
                    Picker(t("언어", "Language"), selection: $m.prefs.lang) { Text(t("아이폰과 같게", "Same as iPhone")).tag(""); Text("한국어").tag("ko"); Text("English").tag("en") }.tint(theme.strong).id(m.prefs.theme).accessibilityIdentifier("language")
                }
                Section {
                    LabeledContent(t("버전", "Version"), value: ["CFBundleShortVersionString", "CFBundleVersion"].compactMap { Bundle.main.object(forInfoDictionaryKey: $0) as? String }.joined(separator: "."))
                    if let d = m.term.until { LabeledContent(t("이 앱이 열리는 기한", "This app opens until"), value: Say.moment(d)).accessibilityIdentifier("until") }
                } footer: { if m.term.until != nil { Text(m.term.auto
                    ? t("사흘 전부터 PC의 무브박스가 알아서 연장합니다. 아이폰을 PC에 케이블로 꽂거나, 같은 Wi-Fi에서 이 앱을 열면 됩니다. 기한이 지난 뒤에 꽂아도 다시 열리고, 자료는 그대로 있습니다.", "MoveBox on your PC extends it by itself from three days before. Plug the iPhone into the PC, or open this app on the same Wi-Fi. Plugging it in after the date also works, and everything stays.")
                    : t("무료 계정으로 설치한 앱은 7일 동안 열립니다. PC의 무브박스에서 '아이폰 앱'을 누르고 '자동 연장 켜기'를 누르면 알아서 연장합니다. 앱을 지우지 않으면, 기한이 지난 뒤에 연장해도 자료는 그대로 있습니다.", "Apps installed with a free account open for 7 days. In MoveBox on your PC, open iPhone app and choose Extend automatically. As long as you do not delete the app, everything stays even if the date has passed.")) } }
            }
            .navigationTitle(t("설정", "Settings")).navigationBarTitleDisplayMode(.inline)
            .sheet(isPresented: $adding) { AddPlace() }
        }
    }
}

/// 이 앱이 열리는 기한. 앱에 든 허가에 적혀 있다. PC 의 무브박스가 허가만 새로 넣었으면 PC 가 알려 준 것이 더 늦다.
enum Signed {
    struct Term: Equatable { var until: Date?; var auto = false }

    private static let inside: Date? = {
        guard let u = Bundle.main.url(forResource: "embedded", withExtension: "mobileprovision"), let d = try? Data(contentsOf: u) else { return nil }
        let s = String(decoding: d, as: UTF8.self)
        guard let k = s.range(of: "<key>ExpirationDate</key>"), let a = s.range(of: "<date>", range: k.upperBound..<s.endIndex), let b = s.range(of: "</date>", range: a.upperBound..<s.endIndex) else { return nil }
        return ISO8601DateFormatter().date(from: String(s[a.upperBound..<b.lowerBound]))
    }()

    static var now: Term {
        let told = UserDefaults.standard.double(forKey: "signedUntil")
        return Term(until: [inside, told > 0 ? Date(timeIntervalSince1970: told) : nil].compactMap { $0 }.max(), auto: UserDefaults.standard.bool(forKey: "signedAuto"))
    }

    /// PC 가 알려 준 것을 적어 둔다. 다른 앱의 것이면 믿지 않는다.
    static func heard(_ x: PCInfo.Signed) {
        guard x.app == Bundle.main.bundleIdentifier, x.until > 0 else { return }
        UserDefaults.standard.set(x.until, forKey: "signedUntil"); UserDefaults.standard.set(x.auto ?? false, forKey: "signedAuto")
    }

    /// 기한 하루 전에 알려 준다. 알림 센터에만 조용히 놓는 알림이라 iOS 가 따로 묻지 않는다. 기한이 늦춰지면 다시 맞춘다.
    static func remind() async {
        let term = now
        guard let until = term.until else { return }
        let at = until.addingTimeInterval(-86400)
        guard at > Date() else { return } // 하루도 남지 않았으면 보관 화면이 알려 준다
        let c = UNUserNotificationCenter.current()
        guard (try? await c.requestAuthorization(options: [.alert, .sound, .provisional])) == true else { return }
        let n = UNMutableNotificationContent()
        n.title = t("앱의 기한이 다가옵니다", "This app is about to stop opening")
        n.body = term.auto ? t("\(Say.moment(until))까지 열립니다. 아이폰을 PC에 케이블로 꽂거나, 같은 Wi-Fi에서 앱을 한 번 열면 연장됩니다.", "It opens until \(Say.moment(until)). Plug the iPhone into your PC, or open the app once on the same Wi-Fi, to extend it.")
            : t("\(Say.moment(until))까지 열립니다. PC의 무브박스에서 '자동 연장 켜기'를 눌러 주세요.", "It opens until \(Say.moment(until)). Choose Extend automatically in MoveBox on your PC.")
        c.removeAllPendingNotificationRequests()
        try? await c.add(UNNotificationRequest(identifier: "until", content: n, trigger: UNCalendarNotificationTrigger(dateMatching: Calendar.current.dateComponents([.year, .month, .day, .hour, .minute], from: at), repeats: false)))
    }
}

struct PlaceView: View {
    let spot: Spot
    @State private var asking = false
    @State private var keys = false
    @Environment(\.dismiss) private var dismiss
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    static func what(_ p: Place) -> String {
        let l = [p.photos ? t("사진", "photos") : nil, p.videos ? t("동영상", "videos") : nil, p.people ? t("연락처와 일정", "contacts and calendars") : nil].compactMap { $0 }
        return l.isEmpty ? t("파일만", "Files only") : l.joined(separator: ", ")
    }

    private func bind(_ k: WritableKeyPath<Place, Bool>) -> Binding<Bool> { Binding(get: { spot.place[keyPath: k] }, set: { var p = spot.place; p[keyPath: k] = $0; m.change(p) }) }

    var body: some View {
        Form {
            Section {
                LabeledContent(t("이름", "Name")) { TextField("", text: Binding(get: { spot.place.name }, set: { let n = $0; if !n.isEmpty { var p = spot.place; p.name = n; m.rename(p) } })).multilineTextAlignment(.trailing).submitLabel(.done) }
                LabeledContent(t("상태", "Status")) { Text(state) }
                if let i = spot.info { LabeledContent(t("남은 자리", "Free space"), value: Say.size(i.free) + " / " + Say.size(i.total)); if let v = i.version { LabeledContent(t("PC의 무브박스", "MoveBox on the PC"), value: v) } }
                LabeledContent(t("보관한 사진", "Photos kept"), value: Say.shots(spot.shots.count) + ", " + Say.size(spot.bytes))
                if spot.place.isPC { LabeledContent(t("밖에서 사용", "Away from home"), value: (spot.info?.outside ?? spot.place.outside).isEmpty ? t("꺼짐 (PC에서 켭니다)", "Off (turn on at the PC)") : t("켜짐", "On")) }
            }
            Section { Toggle(t("사진", "Photos"), isOn: bind(\.photos)); Toggle(t("동영상", "Videos"), isOn: bind(\.videos)); Toggle(t("연락처, 캘린더, 미리 알림", "Contacts, calendars, reminders"), isOn: bind(\.people)) } header: { Text(t("여기에 보관할 것", "What to keep here")) } footer: { if spot.place.kind == .hub { Text(t("Hugging Face는 쓰지 않는 자료를 지나치게 쌓아 두는 것을 막고 있습니다. PC를 으뜸으로 두고, 이곳은 꼭 필요한 것의 두 번째 보관 장소로 쓰는 편이 안전합니다.", "Hugging Face limits storing large amounts of unrelated data. It is safer to use your PC as the main place and this as a second copy of what matters most.")) } }.tint(theme.main)
            if !spot.place.isPC { Section { Button(t("열쇠 다시 넣기", "Enter the key again")) { keys = true } } }
            Section { Button(t("이곳 빼기", "Remove this place"), role: .destructive) { asking = true }.accessibilityIdentifier("removePlace")
                .confirmationDialog(t("\(spot.place.name)을(를) 뺄까요?", "Remove \(spot.place.name)?"), isPresented: $asking, titleVisibility: .visible) { Button(t("빼기", "Remove"), role: .destructive) { Task { await m.forget(spot); dismiss() } } }
            } footer: { Text(t("이 아이폰의 앱에서만 빠집니다. 보관한 것은 그대로 있습니다.", "Only removed from the app on this iPhone. Everything already kept stays.")) }
        }
        .navigationTitle(spot.place.name).navigationBarTitleDisplayMode(.inline)
        .sheet(isPresented: $keys) { NavigationStack { if spot.place.kind == .hub { HubForm(done: { keys = false }, old: spot.place) } else { S3Form { keys = false } } } }
        .task { await spot.refresh() }
    }

    private var state: String {
        switch spot.reach {
        case .asking: return t("찾는 중", "Looking")
        case .cable: return t("케이블로 연결", "On the cable")
        case .near: return t("같은 Wi-Fi로 연결", "On the same Wi-Fi")
        case .far: return t("밖에서 연결", "From outside")
        case .web: return t("연결됨", "Connected")
        case .bad(let x): return Say.trouble(x, pc: spot.place.isPC).title
        }
    }
}
