import AppIntents
import SwiftUI

@main
struct MoveBoxApp: App {
    @UIApplicationDelegateAdaptor(Delegate.self) private var delegate
    @Environment(\.scenePhase) private var phase

    var body: some Scene {
        WindowGroup { Root() }
            .onChange(of: phase) { _, p in
                switch p {
                case .active: Model.shared.appear()
                case .background: Model.shared.disappear()
                default: break
                }
            }
    }
}

final class Delegate: NSObject, UIApplicationDelegate {
    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?) -> Bool {
        Night.register()
        Trial.start()
        _ = Model.shared
        return true
    }

    /// iOS 가 맡은 올리기가 끝나 앱을 깨웠다. 기록을 적고 다음 것을 맡긴다.
    func application(_ application: UIApplication, handleEventsForBackgroundURLSession identifier: String, completionHandler: @escaping () -> Void) {
        let m = Model.shared
        nonisolated(unsafe) let done = completionHandler
        m.carrier.drained = {
            m.carrier.drained = nil
            Task { @MainActor in
                let began = Date()
                await m.work { Date().timeIntervalSince(began) > 18 }
                done()
            }
        }
        m.carrier.sleep(true)
        m.carrier.wake()
        Task { try? await Task.sleep(for: .seconds(4)); m.carrier.drained?() } // 끝났다는 알림이 먼저 지나갔을 때
    }
}

struct Root: View {
    @State private var tab = 0
    private var m: Model { Model.shared }

    var body: some View {
        let theme = Theme.called(m.prefs.theme)
        Group {
            if m.spots.isEmpty { Welcome() } else {
                TabView(selection: $tab) {
                    PhotosView().tabItem { Label(t("사진", "Photos"), systemImage: "photo.on.rectangle") }.tag(0)
                    FilesView().tabItem { Label(t("파일", "Files"), systemImage: "folder") }.tag(1)
                    KeepView().tabItem { Label(t("보관", "Keep"), systemImage: "tray.and.arrow.down") }.tag(2)
                    SettingsView().tabItem { Label(t("설정", "Settings"), systemImage: "slider.horizontal.3") }.tag(3)
                }
                .overlay(alignment: .bottom) { InboxStrip().frame(maxWidth: 520).padding(.horizontal, 12).padding(.bottom, 58) } // 아래 막대 바로 위
            }
        }
        .id(m.prefs.lang)
        .environment(\.theme, theme)
        .environment(\.locale, Lang.locale)
        .tint(theme.strong)
        .onOpenURL { open($0) }
        .onChange(of: m.spots.count) { a, b in if a == 0, b > 0 { tab = 2 } }
        .onAppear { if let x = Trial.tab { tab = x }; if let u = Trial.drop { open(u) } }
    }

    private func open(_ u: URL) {
        if u.isFileURL {
            guard !m.spots.isEmpty else { return m.say(t("보관할 곳을 먼저 정해 주세요", "Choose a place first"), "") }
            Task { do { let mine = try await Handed.take(u); tab = 1; m.arrived.append(mine) } catch { m.say(error, m.spot) } }
        } else if let p = Place.read(link: u.absoluteString) {
            Task { // 카메라로 찍은 QR 만 이리로 오는 것이 아니다. 웹사이트나 문자의 링크일 수도 있으므로, 사진이 남의 PC 로 가지 않게 먼저 묻는다
                guard await Ask.over(t("이 PC에 연결할까요?", "Connect to this PC?"), t("'\(p.name)'\n\n연결하면 이 아이폰의 사진, 동영상과 연락처가 그 PC로 갑니다. 내 PC 화면의 코드를 방금 직접 찍은 것이 아니면 취소하세요.", "“\(p.name)”\n\nPhotos, videos and contacts on this iPhone will go to that PC. Cancel unless you have just scanned the code on your own PC."), yes: t("연결", "Connect")) else { return }
                do { try await m.add(p); tab = 2 } catch { let x = Say.joining(error); m.say(x.title, x.text) }
            }
        }
    }
}

/// 다른 앱이 건넨 파일을 앱 안으로 베껴 온다. 올린 뒤에 지우는 것은 언제나 이 베낀 것이고, 제자리에서 열린 남의 원본은 건드리지 않는다.
enum Handed {
    static func take(_ u: URL) async throws -> URL {
        func real(_ x: URL) -> String { x.resolvingSymlinksInPath().path }
        let at = real(u)
        if at.hasPrefix(real(URL.documentsDirectory.appending(path: "Inbox")) + "/") || at.hasPrefix(real(FileManager.default.temporaryDirectory) + "/") { return u } // iOS 가 이미 베껴 준 것
        return try await Task.detached {
            let open = u.startAccessingSecurityScopedResource()
            defer { if open { u.stopAccessingSecurityScopedResource() } }
            let dir = FileManager.default.temporaryDirectory.appending(path: "in-" + Names.random(4)), to = dir.appending(path: u.lastPathComponent)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            var first: NSError?, second: Error?
            NSFileCoordinator().coordinate(readingItemAt: u, options: [], error: &first) { x in do { try FileManager.default.copyItem(at: x, to: to) } catch { second = error } }
            if let e = second ?? first { throw e }
            return to
        }.value
    }
}

/// PC 에서 받는 모습. 어느 화면에서나 아래 막대 위에 떠 있다. 화면을 밀어내지 않는다.
struct InboxStrip: View {
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    var body: some View {
        if let n = m.inbox.now {
            strip {
                VStack(alignment: .leading, spacing: 7) {
                    HStack { Text(t("PC에서 받는 중 \(Say.count(min(n.all, n.done + 1)))/\(Say.count(n.all))", "Receiving \(Say.count(min(n.all, n.done + 1))) of \(Say.count(n.all)) from your PC")).fontWeight(.semibold); Spacer(minLength: 8); Text(Say.size(min(n.size, n.got)) + " / " + Say.size(n.size)).foregroundStyle(theme.deepDim) }.monospacedDigit()
                    Tank(parts: [(Double(n.got) / Double(max(1, n.size)), theme.done)], back: theme.deepLine, height: 6)
                }
            }
        } else if let h = m.inbox.held, let s = m.spots.first(where: { $0.id == h.spot }) {
            strip {
                HStack(spacing: 12) {
                    VStack(alignment: .leading, spacing: 2) { Text(t("PC에서 보낸 것 \(Say.count(h.count))개, \(Say.size(h.size))", "\(Say.count(h.count)) from your PC, \(Say.size(h.size))")).fontWeight(.semibold); Text(t("Wi-Fi나 케이블에 연결되면 받습니다", "Received on Wi-Fi or a cable")).font(.caption).foregroundStyle(theme.deepDim) }
                    Spacer(minLength: 0)
                    Button(t("셀룰러로 받기", "Use cellular")) { m.spend(); m.inbox.open(s) }.fontWeight(.semibold).accessibilityIdentifier("receiveNow")
                }
            }
        } else if let e = m.inbox.end {
            strip {
                HStack(alignment: .firstTextBaseline, spacing: 12) {
                    VStack(alignment: .leading, spacing: 3) {
                        if e.photos + e.files > 0 { Text(Say.put(photos: e.photos, files: e.files, odd: e.odd)).fontWeight(.semibold) }
                        ForEach(e.failed.sorted { $0.key < $1.key }, id: \.key) { k, n in Text(InboxStrip.why(k, n)) }
                    }
                    Spacer(minLength: 0)
                    Button(t("닫기", "Close")) { m.inbox.close() }.fontWeight(.semibold).accessibilityIdentifier("closeInbox")
                }
            }
            .task(id: e) { if e.failed.isEmpty { try? await Task.sleep(for: .seconds(12)); if !Task.isCancelled { m.inbox.close() } } }
        }
    }

    static func why(_ k: String, _ n: Int) -> String {
        switch k {
        case "full": return t("\(Say.count(n))개는 아이폰에 자리가 모자라 넣지 못했습니다.", "\(Say.count(n)) did not fit on this iPhone.")
        case "denied": return t("\(Say.count(n))개는 사진 접근이 꺼져 있어 넣지 못했습니다. 설정 > 앱 > 무브박스에서 사진을 허용한 뒤 다시 보내 주세요.", "\(Say.count(n)) could not be added because Photos is not allowed. Allow it in Settings > Apps > MoveBox and send them again.")
        default: return t("\(Say.count(n))개를 넣지 못했습니다. PC에서 다시 보내 보세요.", "\(Say.count(n)) could not be added. Try sending them again from the PC.")
        }
    }

    private func strip<V: View>(@ViewBuilder _ inside: () -> V) -> some View {
        inside().font(.subheadline).foregroundStyle(.white).padding(.horizontal, 18).padding(.vertical, 11).frame(maxWidth: .infinity, alignment: .leading)
            .background(theme.deep, in: RoundedRectangle(cornerRadius: 14)).overlay { RoundedRectangle(cornerRadius: 14).strokeBorder(theme.deepLine) }
            .shadow(color: .black.opacity(0.22), radius: 12, y: 4)
            .accessibilityElement(children: .contain).accessibilityIdentifier("inbox")
    }
}

/// 어떤 화면이 떠 있어도 그 위에 묻는다.
@MainActor
enum Ask {
    private static var news: [(title: String, text: String)] = [] // 맨 앞의 것이 지금 떠 있다

    /// 창을 띄울 수 있는 맨 위의 화면. 다른 창이 떠 있거나 화면이 바뀌는 중이면 nil.
    private static var top: UIViewController? {
        var v = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first { $0.activationState == .foregroundActive }?.keyWindow?.rootViewController
        while let up = v?.presentedViewController, !up.isBeingDismissed { v = up }
        guard let v, v.viewIfLoaded?.window != nil, v.presentedViewController == nil, !(v is UIAlertController), !v.isBeingPresented else { return nil }
        return v
    }

    /// 알린다. 다른 창이 떠 있으면 닫힌 뒤에 띄운다. 크게 보는 화면 위에서도 그 화면을 닫지 않는다(SwiftUI 의 것은 iOS 27 에서 위의 화면을 닫아 버렸다).
    static func tell(_ title: String, _ text: String) {
        guard !news.contains(where: { $0.title == title && $0.text == text }) else { return }
        news.append((title, text))
        guard news.count == 1 else { return }
        Task {
            while let n = news.first {
                if let top {
                    let a = UIAlertController(title: n.title, message: n.text.isEmpty ? nil : n.text, preferredStyle: .alert)
                    a.addAction(UIAlertAction(title: t("확인", "OK"), style: .default))
                    top.present(a, animated: true)
                    let up = a.presentingViewController != nil
                    while a.presentingViewController != nil { try? await Task.sleep(for: .milliseconds(120)) }
                    if up { news.removeFirst(); continue }
                }
                try? await Task.sleep(for: .milliseconds(120))
            }
        }
    }

    static func over(_ title: String, _ text: String, yes: String) async -> Bool {
        var place: UIViewController?
        for _ in 0..<100 { // 이 일로 앱이 막 켜졌으면 화면이 나올 때까지 기다린다
            place = top
            if place != nil { break }
            try? await Task.sleep(for: .milliseconds(100))
        }
        guard let place else { return false }
        return await withCheckedContinuation { c in
            let a = UIAlertController(title: title, message: text, preferredStyle: .alert)
            a.addAction(UIAlertAction(title: t("취소", "Cancel"), style: .cancel) { _ in c.resume(returning: false) })
            a.addAction(UIAlertAction(title: yes, style: .default) { _ in c.resume(returning: true) })
            place.present(a, animated: true)
        }
    }
}

/// 처음 열었을 때.
struct Welcome: View {
    @State private var adding = false
    @Environment(\.theme) private var theme

    var body: some View {
        ZStack {
            theme.deep.ignoresSafeArea()
            VStack(alignment: .leading, spacing: 0) {
                Spacer()
                Image("Box").resizable().scaledToFit().frame(width: 132).padding(.bottom, 26).accessibilityHidden(true)
                Text(t("사진과 파일을\n내 드라이브에", "Your photos and files,\non your own drive")).font(.system(size: 34, weight: .bold)).foregroundStyle(.white)
                Text(t("아이폰의 사진, 동영상, 파일, 연락처와 일정을 집의 PC나 웹하드에 보관하고 언제든 다시 꺼내 봅니다.", "Keep photos, videos, files, contacts and calendars on your PC or web storage, and open them again any time.")).font(.body).foregroundStyle(theme.deepDim).padding(.top, 14)
                Spacer()
                Button(t("보관할 곳 정하기", "Choose where to keep them")) { adding = true }.buttonStyle(Wide()).accessibilityIdentifier("begin")
            }.padding(28)
        }
        .sheet(isPresented: $adding) { AddPlace() }
    }

    private struct Wide: ButtonStyle {
        @Environment(\.theme) private var theme
        func makeBody(configuration: Configuration) -> some View { configuration.label.font(.headline).frame(maxWidth: .infinity).padding(.vertical, 16).foregroundStyle(theme.deep).background(.white, in: RoundedRectangle(cornerRadius: 10)).opacity(configuration.isPressed ? 0.8 : 1) }
    }
}

/// 단축어 앱에서 쓰는 일. '충전기를 꽂으면' 같은 자동화에 걸어 두면 앱을 열지 않아도 보관한다.
struct KeepNow: AppIntent {
    static let title: LocalizedStringResource = "지금 보관"
    static let description = IntentDescription("새 사진과 연락처를 보관할 곳에 보냅니다.")
    static let openAppWhenRun = false

    @MainActor func perform() async throws -> some IntentResult & ProvidesDialog {
        let m = Model.shared, began = Date()
        if !m.front { m.carrier.sleep(true) }
        await m.work { Date().timeIntervalSince(began) > 20 }
        let left = m.spots.reduce(0) { $0 + $1.status.left }
        return .result(dialog: IntentDialog(stringLiteral: left == 0 ? t("모두 보관했습니다", "Everything is kept") : t("\(left)장이 남아 이어서 보냅니다", "\(left) left, still sending")))
    }
}

struct Shortcuts: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] { AppShortcut(intent: KeepNow(), phrases: ["\(.applicationName)에 지금 보관", "Keep now with \(.applicationName)"], shortTitle: "지금 보관", systemImageName: "tray.and.arrow.down") }
}

/// 화면을 나가도 iOS 가 주는 잠깐 동안 하던 일을 이어서 한다. 시간이 다 되면 스스로 놓는다.
@MainActor final class Rest {
    private var id = UIBackgroundTaskIdentifier.invalid
    init() { id = UIApplication.shared.beginBackgroundTask { [weak self] in MainActor.assumeIsolated { self?.end() } } }
    func end() {
        guard id != .invalid else { return }
        UIApplication.shared.endBackgroundTask(id)
        id = .invalid
    }
}
