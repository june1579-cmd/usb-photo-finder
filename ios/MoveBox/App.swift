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
            }
        }
        .id(m.prefs.lang)
        .environment(\.theme, theme)
        .environment(\.locale, Lang.locale)
        .tint(theme.strong)
        .onOpenURL { open($0) }
        .onChange(of: m.spots.count) { a, b in if a == 0, b > 0 { tab = 2 } }
        .onAppear { if let x = Trial.tab { tab = x }; if let u = Trial.drop { open(u) } }
        .alert(m.notice?.title ?? "", isPresented: Binding(get: { m.notice != nil }, set: { if !$0 { m.notice = nil } })) { Button(t("확인", "OK")) {} } message: { Text(m.notice?.text ?? "") }
    }

    private func open(_ u: URL) {
        if u.isFileURL {
            guard !m.spots.isEmpty else { return m.say(t("보관할 곳을 먼저 정해 주세요", "Choose a place first"), "") }
            tab = 1
            m.arrived.append(u)
        } else if let p = Place.read(link: u.absoluteString) {
            Task { // 카메라로 찍은 QR 만 이리로 오는 것이 아니다. 웹사이트나 문자의 링크일 수도 있으므로, 사진이 남의 PC 로 가지 않게 먼저 묻는다
                guard await Ask.over(t("이 PC에 연결할까요?", "Connect to this PC?"), t("'\(p.name)'\n\n연결하면 이 아이폰의 사진, 동영상과 연락처가 그 PC로 갑니다. 내 PC 화면의 코드를 방금 직접 찍은 것이 아니면 취소하세요.", "“\(p.name)”\n\nPhotos, videos and contacts on this iPhone will go to that PC. Cancel unless you have just scanned the code on your own PC."), yes: t("연결", "Connect")) else { return }
                do { try await m.add(p); tab = 2 } catch { let x = Say.joining(error); m.say(x.title, x.text) }
            }
        }
    }
}

/// 어떤 화면이 떠 있어도 그 위에 묻는다.
@MainActor
enum Ask {
    static func over(_ title: String, _ text: String, yes: String) async -> Bool {
        var top: UIViewController?
        for _ in 0..<100 { // 이 일로 앱이 막 켜졌으면 화면이 나올 때까지 기다린다
            top = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first { $0.activationState == .foregroundActive }?.keyWindow?.rootViewController
            while let up = top?.presentedViewController, !up.isBeingDismissed { top = up }
            if let v = top, v.viewIfLoaded?.window != nil, !(v is UIAlertController), !v.isBeingPresented { break }
            top = nil
            try? await Task.sleep(for: .milliseconds(100))
        }
        guard let top else { return false }
        return await withCheckedContinuation { c in
            let a = UIAlertController(title: title, message: text, preferredStyle: .alert)
            a.addAction(UIAlertAction(title: t("취소", "Cancel"), style: .cancel) { _ in c.resume(returning: false) })
            a.addAction(UIAlertAction(title: yes, style: .default) { _ in c.resume(returning: true) })
            top.present(a, animated: true)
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
