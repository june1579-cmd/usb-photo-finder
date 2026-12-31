import Foundation

/// 화면의 말. 한국어와 영어를 나란히 적어 둔다.
enum Lang {
    nonisolated(unsafe) static var korean = true
    static func pick(_ wish: String) { korean = wish.isEmpty ? (Locale.preferredLanguages.first ?? "ko").hasPrefix("ko") : wish == "ko" }
    static var locale: Locale { Locale(identifier: korean ? "ko_KR" : "en_US") }
}

func t(_ ko: String, _ en: String) -> String { Lang.korean ? ko : en }

enum Say {
    static func count(_ n: Int) -> String { n.formatted(.number.locale(Lang.locale)) }
    static func shots(_ n: Int) -> String { t("\(count(n))장", n == 1 ? "1 photo" : "\(count(n)) photos") }

    /// 용량. PC 의 무브박스와 같이 1000 으로 나눈다.
    static func size(_ n: Int64) -> String {
        let u = ["B", "KB", "MB", "GB", "TB"]
        var v = Double(n), i = 0
        while v >= 999.5, i < u.count - 1 { v /= 1000; i += 1 }
        return (i < 2 || v >= 100 ? String(Int(v.rounded())) : String(format: "%.1f", v)) + u[i]
    }

    /// 무엇을 아이폰의 어디에 넣었는지. odd 는 사진 앱이 받지 않아 파일로 넣은 것이다.
    static func put(photos: Int, files: Int, odd: Int) -> String {
        let l = [photos > 0 ? t("사진 앱에 \(count(photos))개", "\(count(photos)) in Photos") : nil, files > 0 ? t("'파일' 앱의 무브박스 폴더에 \(count(files))개", "\(count(files)) in the MoveBox folder of the Files app") : nil].compactMap { $0 }
        if l.isEmpty { return t("넣은 것이 없습니다.", "Nothing was added.") }
        return l.joined(separator: ", ") + t("를 넣었습니다.", ".") + (odd > 0 ? t(" 사진 앱이 받지 않는 형식 \(count(odd))개는 파일로 넣었습니다.", " \(count(odd)) in a format Photos does not accept went to Files.") : "")
    }

    static func long(_ secs: Double) -> String {
        let s = Int(secs.rounded())
        return s >= 3600 ? "\(s / 3600):\(Names.two(s / 60 % 60)):\(Names.two(s % 60))" : "\(s / 60):\(Names.two(s % 60))"
    }

    private static let lock = NSLock()
    nonisolated(unsafe) private static var made: [String: DateFormatter] = [:]
    /// 만드는 데 시간이 드는 것이라 한 번 만든 것을 다시 쓴다. zone 은 찍은 곳의 시차(초)이고, 없으면 아이폰의 시간대다.
    private static func form(_ template: String, _ zone: Int? = nil) -> DateFormatter {
        let key = "\(template)|\(Lang.korean)|\(zone.map(String.init) ?? "")"
        lock.lock(); defer { lock.unlock() }
        if let f = made[key] { return f }
        let f = DateFormatter()
        f.locale = Lang.locale
        f.timeZone = zone.flatMap { TimeZone(secondsFromGMT: $0) } ?? .autoupdatingCurrent
        f.setLocalizedDateFormatFromTemplate(template)
        made[key] = f
        return f
    }

    static func day(_ d: Date) -> String { form("yMMMMd").string(from: d) }
    static func moment(_ d: Date) -> String { form("yMMMdjmm").string(from: d) }

    /// 찍은 곳의 시각으로 적는다.
    static func taken(_ ms: Int64, _ zone: Int) -> (day: String, time: String) {
        let d = Date(timeIntervalSince1970: Double(ms) / 1000)
        return (form("yMMMMdEEEE", zone).string(from: d), form("jmm", zone).string(from: d))
    }

    static func month(_ year: Int, _ month: Int) -> String {
        if Lang.korean { return "\(year)년 \(month)월" }
        return "\(months[month - 1]) \(year)"
    }

    static let months: [String] = { var c = Calendar(identifier: .gregorian); c.locale = Locale(identifier: "en_US"); return c.monthSymbols }()

    static func ago(_ d: Date) -> String {
        let s = Date().timeIntervalSince(d)
        if s < 90 { return t("방금", "just now") }
        if s < 3600 { return t("\(Int(s / 60))분 전", "\(Int(s / 60)) min ago") }
        if s < 86400 { return t("\(Int(s / 3600))시간 전", "\(Int(s / 3600)) h ago") }
        return moment(d)
    }

    /// 안 되는 까닭과, 어떻게 하면 되는지.
    static func trouble(_ x: Trouble, pc: Bool) -> (title: String, text: String) {
        switch x {
        case .away where pc: return (t("PC에 연결할 수 없습니다", "Can’t reach your PC"), t("PC가 켜져 있고 무브박스의 '아이폰 앱'이 켜져 있는지 확인해 주세요. 밖에 있을 때는 PC에서 '밖에서 사용'을 켜 두어야 합니다.", "Check that the PC is on and that iPhone app is turned on in MoveBox. Away from home, Use away from home has to be on as well."))
        case .away: return (t("인터넷에 연결할 수 없습니다", "No internet connection"), t("연결되면 저절로 이어집니다.", "It continues by itself once you are connected."))
        case .local: return (t("'로컬 네트워크'가 꺼져 있습니다", "Local Network is off"), t("아이폰의 설정 > 앱 > 무브박스에서 '로컬 네트워크'를 켜야 PC에 연결할 수 있습니다.", "Turn on Settings > Apps > MoveBox > Local Network to reach your PC."))
        case .busy: return (t("PC가 사진을 옮기는 중입니다", "The PC is moving photos"), t("같은 사진이 두 벌이 되지 않게 기다립니다. 다 옮기면 남은 것만 저절로 이어서 보관합니다.", "Waiting, so nothing is kept twice. When it is finished, only what is left continues by itself."))
        case .unplugged: return (t("PC에 드라이브가 없습니다", "The drive is not connected"), t("보관하던 드라이브를 PC에 꽂으면 저절로 이어집니다.", "Plug the drive into the PC and it continues by itself."))
        case .denied where pc: return (t("PC가 이 아이폰을 모릅니다", "The PC no longer knows this iPhone"), t("PC의 무브박스에서 '아이폰 추가'를 눌러 QR 코드를 다시 찍어 주세요.", "In MoveBox on the PC, choose Add an iPhone and scan the code again."))
        case .denied: return (t("열쇠가 맞지 않습니다", "The key was not accepted"), t("설정에서 이 보관할 곳을 열고 열쇠를 다시 넣어 주세요.", "Open this place in Settings and enter the key again."))
        case .full where pc: return (t("드라이브에 자리가 없습니다", "The drive is full"), t("PC에서 자리를 비우거나 다른 드라이브로 바꿔 주세요.", "Free some space on the PC or choose another drive."))
        case .full: return (t("웹하드에 자리가 없습니다", "The storage is full"), t("자리를 비우거나, 설정에서 동영상을 빼고 보관해 주세요.", "Free some space, or keep photos without videos in Settings."))
        case .missing: return (t("파일이 없습니다", "The file is gone"), t("다른 곳에서 지웠거나 옮겼을 수 있습니다.", "It may have been moved or deleted elsewhere."))
        case .present: return (t("같은 이름이 이미 있습니다", "That name is already used"), t("다른 이름으로 해 주세요.", "Please choose another name."))
        case .open: return (t("이 보관함은 누구나 볼 수 있습니다", "This storage is public"), t("Hugging Face에서 비공개(private)로 바꾼 뒤 다시 켜 주세요. 그 전에는 아무것도 올리지 않습니다.", "Make it private on Hugging Face and turn it on again. Nothing is uploaded until then."))
        case .odd(let code, let text): return (t("지금은 할 수 없습니다", "That didn’t work"), t("잠시 뒤에 다시 해 주세요.", "Please try again in a moment.") + (text.isEmpty && code == 0 ? "" : " (\(code) \(text))"))
        }
    }

    /// QR 로 연결하다가 안 되었을 때.
    static func joining(_ e: Error) -> (title: String, text: String) {
        e as? Trouble == .denied ? (t("이미 썼거나 기한이 지난 코드입니다", "This code was already used or has expired"), t("PC에서 '아이폰 추가'를 눌러 새 코드를 띄워 주세요.", "Choose Add an iPhone on the PC for a new one.")) : problem(e, pc: true)
    }

    static func problem(_ e: Error, pc: Bool) -> (title: String, text: String) {
        if let x = e as? Trouble { return trouble(x, pc: pc) }
        return (t("지금은 할 수 없습니다", "That didn’t work"), e.localizedDescription)
    }
}
