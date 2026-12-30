import AVFoundation
import SwiftUI

/// 보관할 곳 더하기.
struct AddPlace: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(\.theme) private var theme

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    Text(t("어디에 보관할까요?", "Where should things be kept?")).font(.title2.weight(.bold)).foregroundStyle(theme.ink).padding(.bottom, 6)
                    Text(t("여러 곳을 함께 쓸 수 있고, 나중에 더하거나 뺄 수 있습니다.", "You can use more than one, and add or remove them later.")).foregroundStyle(theme.dim).padding(.bottom, 18)
                    NavigationLink { ScanView { dismiss() } } label: { row("pc", t("내 PC", "My PC"), t("PC에 꽂은 외장하드나 PC의 하드디스크. 무브박스로 엽니다.", "An external drive or a disk in your PC, opened by MoveBox.")) }.accessibilityIdentifier("addPC")
                    NavigationLink { HubForm { dismiss() } } label: { row("cloud", "Hugging Face", t("무료 비공개 저장 공간 100GB. PC를 켜 두지 않아도 됩니다.", "100GB of free private storage. No PC needs to be on.")) }.accessibilityIdentifier("addHub")
                    NavigationLink { S3Form { dismiss() } } label: { row("externaldrive.connected.to.line.below", t("S3 방식 저장소", "S3 storage"), t("NAS나 다른 회사의 저장소. 주소와 열쇠를 넣어 엽니다.", "A NAS or another provider, opened with its address and key.")) }.accessibilityIdentifier("addS3")
                }.padding(20)
            }
            .background(theme.page.ignoresSafeArea())
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(t("취소", "Cancel")) { dismiss() } } }
            .navigationBarTitleDisplayMode(.inline)
        }
    }

    private func row(_ icon: String, _ title: String, _ text: String) -> some View {
        HStack(alignment: .top, spacing: 16) {
            Image(systemName: icon).font(.title2).frame(width: 34).foregroundStyle(theme.strong)
            VStack(alignment: .leading, spacing: 4) { Text(title).font(.headline).foregroundStyle(theme.ink); Text(text).font(.subheadline).foregroundStyle(theme.dim).multilineTextAlignment(.leading) }
            Spacer(minLength: 0)
            Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(theme.dim).padding(.top, 5)
        }.padding(.vertical, 18).contentShape(Rectangle()).overlay(alignment: .top) { theme.line.frame(height: 1) }
    }
}

/// PC 화면의 QR 코드를 찍는다.
struct ScanView: View {
    var done: () -> Void
    @State private var camera = AVCaptureDevice.authorizationStatus(for: .video)
    @State private var busy = false
    @State private var wrong: (String, String)?
    @State private var last = ""
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                ZStack {
                    theme.deep
                    if camera == .authorized { Camera { take($0) } } else {
                        VStack(spacing: 12) {
                            Text(t("QR 코드를 찍으려면 카메라가 필요합니다", "The camera is needed to scan the code")).multilineTextAlignment(.center)
                            Button(camera == .notDetermined ? t("카메라 허용하기", "Allow camera") : t("설정 열기", "Open Settings")) {
                                if camera == .notDetermined { Task { _ = await AVCaptureDevice.requestAccess(for: .video); camera = AVCaptureDevice.authorizationStatus(for: .video) } } else if let u = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(u) }
                            }.buttonStyle(Bright())
                        }.foregroundStyle(.white).padding(24)
                    }
                    if busy { Color.black.opacity(0.55); VStack(spacing: 12) { ProgressView().tint(.white); Text(t("PC에 연결하는 중", "Connecting to your PC")).foregroundStyle(.white); Text(t("'로컬 네트워크'를 물으면 '허용'을 누르세요", "If asked about the local network, choose Allow")).font(.footnote).foregroundStyle(.white.opacity(0.8)) } }
                }.frame(height: 300).clipShape(RoundedRectangle(cornerRadius: 12))
                if let wrong { VStack(alignment: .leading, spacing: 4) { Text(wrong.0).font(.headline).foregroundStyle(theme.bad); Text(wrong.1).font(.subheadline).foregroundStyle(theme.ink) }.accessibilityIdentifier("scanError") }
                VStack(alignment: .leading, spacing: 8) {
                    Text(t("PC에서 할 일", "On your PC")).font(.headline)
                    Text(t("1. 무브박스를 열고 위쪽의 '아이폰 앱'을 누릅니다.", "1. Open MoveBox and choose iPhone app at the top."))
                    Text(t("2. 보관할 드라이브를 고르고 '켜기'를 누릅니다.", "2. Pick the drive and choose Turn on."))
                    Text(t("3. 나오는 QR 코드를 이 화면으로 찍습니다.", "3. Point this screen at the code."))
                    Text(t("아이폰과 PC가 같은 공유기에 연결되어 있어야 합니다. '로컬 네트워크'를 허용할지 물으면 '허용'을 누르세요.", "The iPhone and the PC have to be on the same router. If asked about the local network, choose Allow.")).font(.footnote).foregroundStyle(theme.dim).padding(.top, 2)
                }.foregroundStyle(theme.ink)
                PasteButton(payloadType: String.self) { s in if let x = s.first { Task { @MainActor in take(x) } } }.labelStyle(.titleAndIcon).tint(theme.main).accessibilityIdentifier("pasteLink")
            }.padding(20)
        }
        .background(theme.page.ignoresSafeArea())
        .navigationTitle(t("내 PC", "My PC")).navigationBarTitleDisplayMode(.inline)
        .task { if camera == .notDetermined { _ = await AVCaptureDevice.requestAccess(for: .video); camera = AVCaptureDevice.authorizationStatus(for: .video) } }
    }

    private func take(_ text: String) {
        guard !busy, text != last else { return }
        last = text
        guard let p = Place.read(link: text) else { wrong = (t("무브박스의 코드가 아닙니다", "Not a MoveBox code"), t("PC의 무브박스 '아이폰 앱' 화면에 있는 코드를 찍어 주세요.", "Scan the code shown on the iPhone app page of MoveBox.")); return }
        busy = true; wrong = nil
        Task {
            do { try await m.add(p); UINotificationFeedbackGenerator().notificationOccurred(.success); done() } catch {
                wrong = error as? Trouble == .denied ? (t("기한이 지난 코드입니다", "This code has expired"), t("PC에서 '아이폰 추가'를 눌러 새 코드를 띄워 주세요.", "Choose Add an iPhone on the PC for a new one.")) : Say.problem(error, pc: true)
                last = ""
            }
            busy = false
        }
    }
}

struct Camera: UIViewRepresentable {
    var found: (String) -> Void
    final class Eye: UIView, AVCaptureMetadataOutputObjectsDelegate {
        let session = AVCaptureSession()
        var found: ((String) -> Void)?
        override class var layerClass: AnyClass { AVCaptureVideoPreviewLayer.self }
        func open() {
            guard let d = AVCaptureDevice.default(for: .video), let i = try? AVCaptureDeviceInput(device: d), session.canAddInput(i) else { return }
            session.addInput(i)
            let o = AVCaptureMetadataOutput()
            guard session.canAddOutput(o) else { return }
            session.addOutput(o)
            o.setMetadataObjectsDelegate(self, queue: .main)
            if o.availableMetadataObjectTypes.contains(.qr) { o.metadataObjectTypes = [.qr] }
            let l = layer as! AVCaptureVideoPreviewLayer
            l.session = session; l.videoGravity = .resizeAspectFill
            let s = session
            DispatchQueue.global(qos: .userInitiated).async { s.startRunning() }
        }
        func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput objects: [AVMetadataObject], from connection: AVCaptureConnection) { if let s = (objects.first as? AVMetadataMachineReadableCodeObject)?.stringValue { found?(s) } }
        func close() { let s = session; DispatchQueue.global(qos: .userInitiated).async { s.stopRunning() } }
    }
    func makeUIView(context: Context) -> Eye { let e = Eye(); e.found = found; e.open(); return e }
    func updateUIView(_ e: Eye, context: Context) { e.found = found }
    static func dismantleUIView(_ e: Eye, coordinator: ()) { e.close() }
}

/// 비밀 열쇠를 적는 칸. 적는 동안만 보이고 벗어나면 가린다. SecureField 를 쓰면 iOS 가 웹사이트 암호로 알고 저장하겠느냐고 묻는다.
private struct SecretField: View {
    var title: String
    @Binding var text: String
    @FocusState private var on: Bool

    var body: some View {
        TextField(title, text: $text).focused($on)
            .textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.asciiCapable)
            .foregroundStyle(on || text.isEmpty ? Color.primary : Color.clear)
            .overlay(alignment: .leading) { if !on, !text.isEmpty { Text(String(repeating: "•", count: min(24, text.count))).allowsHitTesting(false).accessibilityHidden(true) } }
    }
}

/// Hugging Face 의 비공개 버킷.
struct HubForm: View {
    var done: () -> Void
    var old: Place?
    @State private var path = ""
    @State private var key = ""
    @State private var secret = ""
    @State private var busy = false
    @State private var wrong: (String, String)?
    @Environment(\.theme) private var theme
    @Environment(\.openURL) private var openURL
    private var m: Model { Model.shared }

    var body: some View {
        Form {
            Section {
                TextField(t("계정 이름/버킷 이름", "account/bucket"), text: $path).textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.asciiCapable).accessibilityIdentifier("hubPath")
            } header: { Text(t("버킷", "Bucket")) } footer: { Text(t("비공개(private)로 만든 버킷이어야 합니다. 누구나 볼 수 있는 버킷이면 아무것도 올리지 않습니다.", "It has to be a private bucket. Nothing is uploaded to a public one.")) }
            Section {
                Button { if let u = page { openURL(u) } } label: { Label(t("1. 열쇠 만드는 화면 열기", "1. Open the key page"), systemImage: "safari") }.disabled(page == nil)
                Text(t("2. 로그인한 뒤 아래쪽의 'Create token'을 누릅니다.", "2. Sign in and choose Create token at the bottom."))
                Text(t("3. 토큰 목록에서 방금 만든 것의 메뉴를 열고 'Generate S3 credentials'를 누릅니다.", "3. In the token list, open its menu and choose Generate S3 credentials."))
                Text(t("4. 나온 두 가지를 하나씩 복사해 아래에 붙여 넣습니다. 비밀 열쇠는 그때 한 번만 보입니다.", "4. Copy both values and paste them below. The secret is shown only once."))
            } header: { Text(t("열쇠 만드는 법", "How to get a key")) }.font(.subheadline)
            Section(t("열쇠", "Key")) {
                TextField("HFAK…", text: $key).textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.asciiCapable).accessibilityIdentifier("hubKey")
                SecretField(title: t("비밀 열쇠", "Secret key"), text: $secret).accessibilityIdentifier("hubSecret")
            }
            if let wrong { Section { Text(wrong.0).font(.headline).foregroundStyle(theme.bad); Text(wrong.1).font(.subheadline) } }
            Section { Button { save() } label: { HStack { Text(t("연결하기", "Connect")).fontWeight(.semibold); Spacer(); if busy { ProgressView() } } }.disabled(waiting) } footer: { Text(t("열쇠는 이 아이폰의 열쇠고리에만 보관합니다.", "The key is stored only in this iPhone’s keychain.")) }
        }
        .navigationTitle("Hugging Face").navigationBarTitleDisplayMode(.inline)
        .onAppear { if let old, path.isEmpty { path = (old.at.first.flatMap { URL(string: $0)?.host?.split(separator: ".").first }.map(String.init) ?? "") + "/" + old.bucket; key = old.key } }
    }

    private var waiting: Bool { busy || path.isEmpty || key.isEmpty || secret.isEmpty }

    /// 이 버킷 하나에만 쓸 수 있는 토큰을 만드는 화면
    private var page: URL? {
        guard let p = Place.hub(path, key: "x", secret: "x") else { return nil }
        let space = path.trimmingCharacters(in: .whitespaces).split(separator: "/").dropLast().last.map(String.init) ?? ""
        return URL(string: "https://huggingface.co/settings/tokens/new?tokenType=fineGrained&displayName=MoveBox&repos=bucket:\(space)/\(p.bucket)&repoPermissions=repo.write")
    }

    private func save() {
        guard let p = Place.hub(path, key: key, secret: secret) else { wrong = (t("버킷을 '계정 이름/버킷 이름'으로 적어 주세요", "Enter the bucket as account/bucket"), t("예: hong/movebox", "For example: hong/movebox")); return }
        busy = true; wrong = nil
        Task { do { try await m.add(p); done() } catch { wrong = Say.problem(error, pc: false) }; busy = false }
    }
}

/// S3 방식으로 여는 다른 저장소.
struct S3Form: View {
    var done: () -> Void
    @State private var name = ""
    @State private var address = ""
    @State private var bucket = ""
    @State private var region = ""
    @State private var folder = "MoveBox"
    @State private var key = ""
    @State private var secret = ""
    @State private var busy = false
    @State private var wrong: (String, String)?
    @Environment(\.theme) private var theme
    private var m: Model { Model.shared }

    var body: some View {
        Form {
            Section { field(t("이름 (예: 회사 NAS)", "Name (for example Office NAS)"), $name, "s3Name"); field(t("주소 (https://…)", "Address (https://…)"), $address, "s3Address"); field(t("버킷", "Bucket"), $bucket, "s3Bucket"); field(t("지역 (비우면 us-east-1)", "Region (us-east-1 if empty)"), $region, "s3Region"); field(t("폴더", "Folder"), $folder, "s3Folder") } header: { Text(t("저장소", "Storage")) } footer: { Text(t("저장소의 버킷이 비공개인지 먼저 확인해 주세요.", "Please make sure the bucket is private.")) }
            Section(t("열쇠", "Key")) { field("Access key", $key, "s3Key"); SecretField(title: "Secret key", text: $secret).accessibilityIdentifier("s3Secret") }
            if let wrong { Section { Text(wrong.0).font(.headline).foregroundStyle(theme.bad); Text(wrong.1).font(.subheadline) } }
            Section { Button { save() } label: { HStack { Text(t("연결하기", "Connect")).fontWeight(.semibold); Spacer(); if busy { ProgressView() } } }.disabled(busy || address.isEmpty || bucket.isEmpty || key.isEmpty || secret.isEmpty).accessibilityIdentifier("s3Connect") }
        }
        .navigationTitle(t("S3 방식 저장소", "S3 storage")).navigationBarTitleDisplayMode(.inline)
    }

    private func field(_ title: String, _ text: Binding<String>, _ id: String) -> some View { TextField(title, text: text).textInputAutocapitalization(.never).autocorrectionDisabled().accessibilityIdentifier(id) }

    private func save() {
        guard let p = Place.s3(name: name, address: address, bucket: bucket.trimmingCharacters(in: .whitespaces), region: region.trimmingCharacters(in: .whitespaces), folder: folder, key: key, secret: secret) else { wrong = (t("주소나 버킷이 맞지 않습니다", "Check the address and bucket"), ""); return }
        busy = true; wrong = nil
        Task { do { try await m.add(p); done() } catch { wrong = Say.problem(error, pc: false) }; busy = false }
    }
}
