import XCTest

/// 사람이 쓰는 순서대로 앱을 처음부터 끝까지 눌러 본다. 화면마다 사진을 남긴다.
final class WalkTests: XCTestCase {
    private var app: XCUIApplication!
    private let env = ProcessInfo.processInfo.environment
    private let spring = XCUIApplication(bundleIdentifier: "com.apple.springboard")

    private func snap(_ name: String) {
        guard let dir = env["SHOTS"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appending(path: name + ".png"))
    }

    private func start(_ more: [String] = []) {
        app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(ko)", "-AppleLocale", "ko_KR"] + more
        app.launch(); clear()
    }

    /// 붐비는 맥에서는 iOS 의 물음이 늦게 떠서 다음 화면이나 다음 시험까지 남는다. 남아 있으면 허용한다.
    private func clear() {
        var n = 0
        while n < 3, spring.alerts.firstMatch.exists { n += 1; answer(["허용", "전체 접근 허용", "확인", "OK", "Allow"], 2); sleep(1) }
    }

    /// iOS 가 묻는 창이 뜨면 고른 단추를 누른다. 창은 홈 화면의 것일 때도 있고 앱 안에 뜰 때도 있다.
    @discardableResult private func answer(_ names: [String], _ seconds: TimeInterval = 4) -> Bool {
        let end = Date().addingTimeInterval(seconds)
        while Date() < end {
            for n in names { for b in [spring.alerts.buttons[n].firstMatch, app.alerts.buttons[n].firstMatch, spring.buttons[n].firstMatch, app.buttons[n].firstMatch] where b.exists { b.tap(); return true } }
            usleep(200_000)
        }
        if seconds > 20 { snap("x-answer"); print(spring.debugDescription.prefix(5000)); print(app.debugDescription.prefix(5000)) }
        return false
    }

    /// 묻는 창의 빈칸에 적고 단추를 누른다.
    private func write(_ text: String, _ button: String, clear: Bool = false) {
        let f = app.textFields.firstMatch
        wait(f, 10, "field")
        f.coordinate(withNormalizedOffset: CGVector(dx: 0.95, dy: 0.5)).tap()
        if clear { f.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 24)) }
        f.typeText(text)
        app.buttons[button].firstMatch.tap()
    }

    /// 이름이 같은 다른 단추(예: 막대의 휴지통)와 헷갈리지 않게, 표가 붙지 않은 것을 누른다.
    private func press(_ label: String, not id: String = "-") {
        let b = app.buttons.matching(NSPredicate(format: "label == %@ AND identifier != %@", label, id)).firstMatch
        wait(b, 10, label); b.tap()
    }

    private func back() { app.navigationBars.buttons.firstMatch.tap(); sleep(1) }
    private var tiles: XCUIElementQuery { app.descendants(matching: .any).matching(identifier: "tile") }

    private func wait(_ e: XCUIElement, _ seconds: TimeInterval = 15, _ what: String = "", file: StaticString = #filePath, line: UInt = #line) {
        if !e.waitForExistence(timeout: seconds) { snap("x-" + (what.isEmpty ? "missing" : what)); print(app.debugDescription.prefix(6000)); XCTFail("없음: \(what) \(e)", file: file, line: line) }
    }

    private func until(_ seconds: TimeInterval, _ what: String, _ ok: () -> Bool) {
        let end = Date().addingTimeInterval(seconds)
        while Date() < end { if ok() { return }; usleep(300_000) }
        snap("x-" + what); print(app.debugDescription.prefix(6000)); XCTFail("기다려도 안 됨: \(what)")
    }

    private func tab(_ n: String) { app.tabBars.buttons[n].tap() }

    /// 카메라로 QR 을 찍은 것처럼 연결 글을 연다. 앱은 먼저 물어야 한다.
    private func scan(_ link: String, _ button: String, _ shot: String = "", live: Bool = false) {
        clear()
        if live { // 켜져 있는 앱에 그대로 건넨다. app.open 은 앱을 새로 켠 뒤에 건넨다
            XCUIDevice.shared.system.open(URL(string: link)!)
            let go = spring.alerts.buttons.matching(NSPredicate(format: "label == '열기' OR label == 'Open'")).firstMatch
            if go.waitForExistence(timeout: 4) { go.tap() }
        } else { app.open(URL(string: link)!) }
        let b = app.alerts["이 PC에 연결할까요?"].buttons[button]
        wait(b, 30, "이 PC에 연결할까요"); if !shot.isEmpty { sleep(1); snap(shot) }
        b.tap()
    }

    /// 처음 설치한 사람처럼: 연결하고, 사진 접근을 허용하고, 모두 보관될 때까지.
    func test0First() throws {
        guard let link = env["MB_LINK"] else { throw XCTSkip("PC 서버가 없음") }
        start(["-mbFresh", "YES"])
        wait(app.buttons["begin"], 60, "begin")
        scan(link, "취소", "00-연결할까요"); sleep(2); XCTAssertTrue(app.buttons["begin"].exists, "묻기만 했는데 연결됨")
        app.terminate(); scan(link, "취소"); wait(app.buttons["begin"], 20, "begin") // 앱이 꺼져 있을 때 링크로 열어도 묻는다
        scan(link, "연결")
        wait(app.buttons["startKeeping"], 40, "startKeeping"); snap("00-시작하기")
        app.buttons["startKeeping"].tap()
        let all = spring.buttons.matching(NSPredicate(format: "label CONTAINS '전체 접근' OR label CONTAINS 'Full Access' OR label CONTAINS '모든 사진'")).firstMatch
        if !all.waitForExistence(timeout: 30), app.buttons["startKeeping"].exists { app.buttons["startKeeping"].tap() } // 붐비는 맥에서는 iOS 가 늦게 묻는다
        wait(all, 90, "photos"); snap("00-사진 접근"); all.tap()
        let count = app.staticTexts["keptCount"]
        wait(count, 30, "keptCount"); snap("00-보관 시작")
        until(300, "모두 보관") { count.label == "모두 보관했습니다" }
        snap("00-모두 보관")
    }

    func test1Everything() throws {
        continueAfterFailure = false
        guard let link = env["MB_LINK"] else { throw XCTSkip("PC 서버가 없음") }
        start(["-mbFresh", "YES"])
        wait(app.buttons["begin"], 40, "begin"); snap("01-처음")
        app.buttons["begin"].tap(); wait(app.buttons["addPC"]); snap("02-보관할 곳 더하기")
        app.buttons["addPC"].tap(); answer(["허용", "확인", "OK", "Allow"], 20); sleep(1); snap("03-내 PC")
        scan(link, "취소", "03-다른 화면 위에서 묻기", live: true); sleep(1) // 다른 화면이 떠 있어도 그 위에 묻고, 보던 화면은 그대로 둔다
        back()
        wait(app.buttons["addHub"]); app.buttons["addHub"].tap(); wait(app.textFields["hubPath"]); app.textFields["hubPath"].tap(); app.textFields["hubPath"].typeText("hong/movebox"); snap("04-허깅페이스")
        back()
        app.buttons["취소"].firstMatch.tap()

        scan(link, "연결")
        let count = app.staticTexts["keptCount"]
        wait(count, 40, "keptCount"); snap("05-보관하는 중")
        until(240, "모두 보관") { count.label == "모두 보관했습니다" }
        snap("06-모두 보관")
    }

    /// 사진 화면: 크게 보기, 고르기, 앨범, 휴지통.
    func test2Photos() throws {
        continueAfterFailure = false
        guard env["MB_LINK"] != nil else { throw XCTSkip("PC 서버가 없음") }
        start(["-mbTab", "0"]); wait(tiles.firstMatch, 40, "tiles"); sleep(3); snap("10-사진")
        tiles.element(boundBy: 0).tap(); wait(app.buttons["close"], 10, "viewer"); sleep(3); snap("11-크게 보기")
        app.buttons["info"].tap(); sleep(1); snap("12-자세히"); app.buttons["완료"].firstMatch.tap(); sleep(1)
        app.swipeLeft(); sleep(2); app.swipeLeft(); sleep(2); snap("13-넘기기")
        app.buttons.matching(NSPredicate(format: "label BEGINSWITH '즐겨찾기'")).firstMatch.tap(); sleep(2); app.buttons["close"].firstMatch.tap(); sleep(1)
        app.buttons["viewMenu"].firstMatch.tap(); press("날짜로 가기"); sleep(1); snap("14-날짜로 가기"); app.buttons["취소"].firstMatch.tap(); sleep(1)
        // 두 손가락으로 크기 바꾸기, 종류와 정렬
        let grid = app.collectionViews["grid"], four = tiles.firstMatch.frame.width
        grid.pinch(withScale: 2.2, velocity: 2); sleep(2); let wide = tiles.firstMatch.frame.width; snap("14-벌려서 크게"); XCTAssertGreaterThan(wide, four * 1.2, "벌려도 커지지 않음")
        grid.pinch(withScale: 0.35, velocity: -2); sleep(1); grid.pinch(withScale: 0.35, velocity: -2); sleep(2); snap("14-모아서 작게"); XCTAssertLessThan(tiles.firstMatch.frame.width, wide * 0.7, "모아도 작아지지 않음")
        for _ in 0..<8 where tiles.firstMatch.frame.width < four * 0.95 { app.buttons["viewMenu"].firstMatch.tap(); press("크게") }
        app.buttons["viewMenu"].firstMatch.tap(); sleep(1); snap("14-보기 방식"); press("큰 것부터"); wait(app.buttons["resetOrder"], 10, "resetOrder"); sleep(2); snap("14-큰 것부터"); XCTAssertTrue(tiles.firstMatch.label.hasPrefix("동영상"), "가장 큰 것은 동영상이다")
        app.buttons["resetOrder"].firstMatch.tap(); sleep(1); XCTAssertFalse(app.buttons["resetOrder"].exists)

        app.buttons["choose"].firstMatch.tap(); sleep(1)
        for i in 3...5 { tiles.element(boundBy: i).tap() }
        snap("15-고르기")
        app.buttons["chosenMenu"].firstMatch.tap(); sleep(1); snap("16-고른 뒤"); press("앨범에 넣기")
        wait(app.buttons["새 앨범"], 10, "albumPicker"); app.buttons["새 앨범"].firstMatch.tap(); write("여름 바다", "만들기")
        until(20, "앨범에 넣음") { !app.buttons["새 앨범"].exists }
        sleep(1)
        app.buttons["choose"].firstMatch.tap(); sleep(1); tiles.element(boundBy: 0).tap(); app.buttons["trashChosen"].firstMatch.tap(); sleep(1); snap("17-휴지통 묻기"); press("휴지통으로 옮기기", not: "trashChosen"); sleep(3)

        app.segmentedControls["photoPages"].buttons["앨범"].tap(); sleep(2); snap("18-앨범")
        app.staticTexts["여름 바다"].firstMatch.tap(); wait(tiles.firstMatch, 10, "album"); sleep(1); XCTAssertEqual(tiles.count, 3); snap("19-앨범 속"); back()
        app.staticTexts["동영상"].firstMatch.tap(); wait(tiles.firstMatch, 10, "videos"); tiles.firstMatch.tap(); sleep(6); snap("20-동영상"); app.buttons["close"].firstMatch.tap(); sleep(1); back()
        app.staticTexts["최근 삭제된 항목"].firstMatch.tap(); sleep(2); snap("21-최근 삭제된 항목"); app.buttons["모두 선택"].firstMatch.tap(); app.buttons["recover"].firstMatch.tap(); sleep(3); snap("22-되살린 뒤"); back()
    }

    /// 파일 화면.
    func test3Files() throws {
        continueAfterFailure = false
        guard env["MB_LINK"] != nil else { throw XCTSkip("PC 서버가 없음") }
        start(["-mbTab", "1", "-mbDrop", env["MB_DROP"] ?? ""])
        wait(app.staticTexts["넘겨받은 파일.txt"], 40, "drop"); wait(app.staticTexts["계약서.txt"], 15, "files"); snap("30-파일")
        app.buttons["addFile"].firstMatch.tap(); press("새 폴더"); write("새로 만든 폴더", "만들기"); wait(app.staticTexts["새로 만든 폴더"], 15, "folder")
        app.staticTexts["계약서.txt"].press(forDuration: 1.2); sleep(1); snap("32-파일 메뉴"); press("이름 바꾸기"); write("바꾼 이름.txt", "바꾸기", clear: true)
        until(15, "이름 바꾸기") { app.staticTexts["바꾼 이름.txt"].exists }
        snap("33-파일 이름 바꿈")
        // 링크, 지우기와 되살리기
        app.staticTexts["해변 안내도.jpg"].press(forDuration: 1.2); press("링크 만들기"); sleep(1); press("링크 만들기")
        wait(app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'https://'")).firstMatch, 15, "link"); snap("34-링크"); app.buttons["닫기"].firstMatch.tap(); sleep(1)
        app.staticTexts["해변 안내도.jpg"].press(forDuration: 1.2); press("지우기"); sleep(1); snap("35-지우기 묻기"); press("지우기")
        until(15, "파일 지우기") { !app.staticTexts["해변 안내도.jpg"].exists }
        tab("설정"); wait(app.buttons["지운 파일"], 10, "trashFiles"); app.buttons["지운 파일"].firstMatch.tap(); wait(app.buttons["되살리기"], 15, "recoverFile"); snap("36-지운 파일"); app.buttons["되살리기"].firstMatch.tap()
        until(15, "파일 되살리기") { !app.buttons["되살리기"].exists }
        tab("파일"); app.swipeDown(); wait(app.staticTexts["해변 안내도.jpg"], 30, "recovered")
        app.staticTexts["바꾼 이름.txt"].tap(); sleep(6); snap("31-파일 열기")
    }

    /// 연락처와 일정, 전체 백업, 두 번째 보관할 곳, 아이폰 비우기.
    func test4Keep() throws {
        continueAfterFailure = false
        guard env["MB_LINK"] != nil else { throw XCTSkip("PC 서버가 없음") }
        start(["-mbTab", "2"]); wait(app.buttons["people"], 40, "keep")
        app.buttons["people"].firstMatch.tap(); wait(app.buttons["keepPeople"], 10, "people"); sleep(3); snap("40-연락처와 일정")
        let day = app.staticTexts.matching(NSPredicate(format: "label CONTAINS 'iPhone'")).firstMatch
        app.buttons["keepPeople"].firstMatch.tap(); until(30, "연락처 보관") { day.exists }
        snap("41-보관한 날"); day.tap(); sleep(4); snap("42-그날의 모습"); back(); back()

        app.buttons["backup"].firstMatch.tap(); wait(app.buttons["backupNow"], 10, "backup"); snap("43-전체 백업"); app.buttons["backupNow"].firstMatch.tap(); sleep(2); snap("44-암호 기다림"); sleep(5); snap("45-백업하는 중")
        until(30, "백업 끝") { app.staticTexts["backupState"].label == "백업을 마쳤습니다" }
        snap("46-백업 끝"); back()

        if let s3 = env["MB_S3"] {
            tab("설정"); wait(app.buttons["addPlace"], 10, "settings"); snap("50-설정"); app.buttons["addPlace"].firstMatch.tap(); wait(app.buttons["addS3"]); app.buttons["addS3"].firstMatch.tap()
            for (id, text) in [("s3Name", "NAS"), ("s3Address", s3), ("s3Bucket", "movebox"), ("s3Key", "TESTKEY")] { let e = app.textFields[id]; wait(e, 5, id); if !e.isHittable { app.swipeUp() }; e.tap(); e.typeText(text) }
            let p = app.textFields["s3Secret"]; if !p.isHittable { app.swipeUp() }; p.tap(); p.typeText("TESTSECRET"); app.textFields["s3Key"].tap(); sleep(1); snap("51-S3 저장소")
            let go = app.buttons["s3Connect"].firstMatch; if !go.isHittable { app.swipeUp() }; go.tap()
            until(25, "S3 연결") { !app.buttons["s3Connect"].exists }
            sleep(2); XCTAssertFalse(spring.staticTexts["암호를 저장하겠습니까?"].exists || app.staticTexts["암호를 저장하겠습니까?"].exists, "열쇠를 웹사이트 암호로 저장하겠느냐고 물음")
            tab("보관"); until(300, "두 곳에 보관") { app.staticTexts.matching(identifier: "keptCount").allElementsBoundByIndex.filter { $0.label == "모두 보관했습니다" }.count == 2 }
            snap("52-두 곳에 보관")
        }
        tab("설정"); wait(app.buttons["place-pc"], 10, "place"); app.buttons["place-pc"].firstMatch.tap(); sleep(1); snap("53-보관할 곳"); back()

        tab("보관"); if !app.buttons["clear"].firstMatch.isHittable { app.swipeUp() }
        app.buttons["clear"].firstMatch.tap(); wait(app.buttons["clearNow"], 10, "clear"); app.buttons["모두"].firstMatch.tap(); sleep(2); snap("60-아이폰 비우기")
        app.buttons["clearNow"].firstMatch.tap()
        XCTAssertTrue(answer(["삭제", "Delete", "허용", "Allow"], 90), "iOS 가 묻지 않음"); wait(app.staticTexts["cleared"], 30, "cleared"); snap("61-비운 뒤"); app.buttons["확인"].firstMatch.tap(); back(); sleep(2); snap("62-비운 뒤 보관")
        tab("사진"); wait(tiles.firstMatch, 15, "still"); sleep(2); XCTAssertGreaterThan(tiles.count, 5); snap("63-지운 뒤에도 보임")

        // 보관한 사진을 아이폰에 다시 넣기
        app.buttons["choose"].firstMatch.tap(); sleep(1); tiles.element(boundBy: 2).tap(); app.buttons["chosenMenu"].firstMatch.tap(); press("아이폰에 저장"); wait(app.alerts.firstMatch, 40, "saved"); snap("64-아이폰에 저장"); app.alerts.buttons["확인"].firstMatch.tap()
    }

    /// 색상과 영어, PC 가 꺼졌을 때.
    func test5Looks() throws {
        continueAfterFailure = false
        guard env["MB_LINK"] != nil else { throw XCTSkip("PC 서버가 없음") }
        start(["-mbTab", "3"]); wait(app.buttons["addPlace"], 40, "settings")
        app.swipeUp(); wait(app.buttons["밤하늘"], 5, "theme"); app.buttons["밤하늘"].firstMatch.tap(); sleep(1); snap("71-밤하늘")
        tab("보관"); sleep(1); snap("72-밤하늘 보관"); tab("설정")
        app.buttons["숲"].firstMatch.tap(); tab("보관"); sleep(1); snap("73-숲"); tab("설정"); app.buttons["바다"].firstMatch.tap(); sleep(1)
        app.descendants(matching: .any)["language"].firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.5)).tap(); sleep(1); app.buttons["English"].firstMatch.tap(); sleep(2); snap("74-영어 설정")
        app.tabBars.buttons["Keep"].tap(); sleep(2); snap("75-영어 보관"); app.tabBars.buttons["Photos"].tap(); sleep(3); snap("76-영어 사진")
        guard let stop = env["MB_STOP"] else { return }
        FileManager.default.createFile(atPath: stop, contents: nil) // 맥 쪽에서 이 표를 보고 PC 를 끈다
        sleep(4); app.tabBars.buttons["Keep"].tap(); sleep(1); app.swipeDown()
        until(60, "꺼진 PC") { app.staticTexts["Can’t reach your PC"].exists }
        snap("77-PC 가 꺼짐"); app.tabBars.buttons["Photos"].tap(); sleep(2); snap("78-꺼졌을 때 사진")
    }

    private var files: XCUIElementQuery { app.descendants(matching: .any).matching(identifier: "file") }
    private func ctl(_ name: String, _ text: String? = "") { // PC 에서 할 일을 시킨다. nil 이면 거둔다
        guard let dir = env["MB_CTL"] else { return }
        let u = URL(fileURLWithPath: dir).appending(path: name)
        if let text { try? Data(text.utf8).write(to: u, options: .atomic) } else { try? FileManager.default.removeItem(at: u) }
    }
    private func pick(_ menu: String, _ item: String) { app.buttons[menu].firstMatch.tap(); press(item); sleep(1) }

    /// 드라이브의 모든 파일: 종류, 두 손가락으로 크기 바꾸기, 크게 보기, 목록, 정렬, 폴더, 찾기, 아이폰에 저장.
    func test7Drive() throws {
        continueAfterFailure = false
        guard env["MB_LINK"] != nil else { throw XCTSkip("PC 서버가 없음") }
        start(["-mbTab", "1"])
        let pages = app.segmentedControls["filePages"]; wait(pages, 40, "filePages"); pages.buttons["드라이브"].tap()
        let sum = app.staticTexts["driveSum"]; wait(sum, 30, "driveSum"); until(60, "드라이브 살피기") { !sum.label.contains("살피는") && files.count > 3 }
        sleep(3); snap("90-드라이브")
        app.buttons["kind-photo"].tap(); sleep(3); snap("91-사진만")
        let grid = app.collectionViews["drive"]; wait(grid, 10, "grid")
        let first = files.firstMatch.frame.width
        grid.pinch(withScale: 2.2, velocity: 2); sleep(2); let big = files.firstMatch.frame.width; snap("92-벌려서 크게"); XCTAssertGreaterThan(big, first * 1.2, "벌려도 커지지 않음")
        grid.pinch(withScale: 0.35, velocity: -2); sleep(1); grid.pinch(withScale: 0.35, velocity: -2); sleep(2); let small = files.firstMatch.frame.width; snap("93-모아서 작게"); XCTAssertLessThan(small, big * 0.7, "모아도 작아지지 않음")
        grid.pinch(withScale: 2.2, velocity: 2); sleep(1)
        files.firstMatch.tap(); wait(app.buttons["close"], 10, "driveViewer"); sleep(3); snap("94-드라이브 사진 크게"); app.swipeLeft(); sleep(2); app.swipeLeft(); sleep(2); snap("95-넘기기")
        app.buttons["saveFile"].firstMatch.tap(); wait(app.alerts.firstMatch, 40, "savedFile"); snap("96-아이폰에 저장"); XCTAssertTrue(app.alerts.firstMatch.staticTexts.matching(NSPredicate(format: "label CONTAINS '사진 앱에 1개'")).firstMatch.exists); app.alerts.buttons["확인"].firstMatch.tap(); sleep(1); app.buttons["close"].firstMatch.tap(); sleep(1)

        app.buttons["kind-audio"].firstMatch.tap(); sleep(1); app.buttons["driveMenu"].firstMatch.tap(); sleep(1); snap("97-보기 방식"); press("목록"); sleep(1)
        pick("driveMenu", "이름"); until(15, "이름순") { files.count == 3 && files.element(boundBy: 0).label.hasPrefix("노래 2.mp3") && files.element(boundBy: 1).label.hasPrefix("노래 10.mp3") }
        snap("98-이름순 목록")
        app.buttons["kind-all"].firstMatch.tap(); pick("driveMenu", "폴더별로")
        let folders = app.descendants(matching: .any).matching(identifier: "folder"); until(15, "폴더") { folders.count >= 3 }
        snap("99-폴더별로"); folders.matching(NSPredicate(format: "label BEGINSWITH '여행'")).firstMatch.tap(); sleep(1); folders.matching(NSPredicate(format: "label BEGINSWITH '제주'")).firstMatch.tap(); until(15, "폴더 속") { files.count >= 6 }; sleep(2); snap("99-폴더 속")
        pick("driveMenu", "폴더별로"); pick("driveMenu", "바둑판")

        let search = app.searchFields.firstMatch; if !search.exists { app.swipeDown() }; wait(search, 10, "search"); search.tap(); search.typeText("노래"); until(15, "찾기") { files.count == 2 }
        snap("99-찾기"); files.firstMatch.tap(); sleep(4); snap("99-음악 열기")
    }

    /// PC 에서 보낸 것 받기. 사진은 사진 앱에, 나머지는 '파일' 앱의 무브박스 폴더에 들어가고, 받은 사진은 PC 로 다시 가지 않는다.
    func test8Receive() throws {
        continueAfterFailure = false
        guard env["MB_LINK"] != nil, let dir = env["MB_GIFTS"], env["MB_CTL"] != nil else { throw XCTSkip("PC 서버가 없음") }
        let count = { self.app.staticTexts["keptCount"].firstMatch.label }
        start(["-mbTab", "2"]); wait(app.staticTexts["keptCount"], 40, "keep"); until(60, "앞의 것 보관") { count() == "모두 보관했습니다" }
        ctl("send", dir + "\n")
        let strip = app.descendants(matching: .any).matching(identifier: "inbox").firstMatch
        wait(strip, 30, "inbox"); snap("a0-받는 중")
        let done = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '사진 앱에'")).firstMatch
        wait(done, 90, "received"); snap("a1-받음"); XCTAssertEqual(done.label, "사진 앱에 4개, '파일' 앱의 무브박스 폴더에 2개를 넣었습니다. 사진 앱이 받지 않는 형식 1개는 파일로 넣었습니다.")
        app.buttons["closeInbox"].firstMatch.tap(); sleep(8); XCTAssertEqual(count(), "모두 보관했습니다"); snap("a2-받은 뒤")
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS 'PC에서 받은'")).firstMatch.exists, "받은 사진을 PC 로 다시 보냄")

        // 셀룰러뿐이면 묻기 전에는 받지도 보내지도 않는다
        start(["-mbTab", "2", "-mbCell", "YES"]); wait(app.staticTexts["keptCount"], 40, "keep")
        ctl("send", dir + "/가격표.txt\n"); wait(app.buttons["receiveNow"], 40, "receiveNow"); snap("a3-셀룰러라 기다림"); app.buttons["receiveNow"].firstMatch.tap(); wait(app.buttons["closeInbox"], 30, "receivedCell"); snap("a4-셀룰러로 받음")
    }

    /// 케이블로 보관하기, PC 가 옮기는 동안 기다리기, 케이블을 뺀 뒤 Wi-Fi 로 이어 가기.
    func test9Cable() throws {
        continueAfterFailure = false
        guard let link = env["MB_LINK"], env["MB_CTL"] != nil else { throw XCTSkip("PC 서버가 없음") }
        ctl("plug"); ctl("hold")
        start(["-mbFresh", "YES"]); wait(app.buttons["begin"], 40, "begin"); scan(link, "연결")
        let count = app.staticTexts["keptCount"], busy = app.staticTexts["keepTrouble"]
        wait(count, 40, "keptCount"); wait(app.staticTexts["케이블"], 30, "cable")
        wait(busy, 30, "busy"); XCTAssertTrue(busy.label.hasPrefix("PC가 사진을 옮기는 중입니다")); XCTAssertNotEqual(count.label, "모두 보관했습니다"); snap("b0-옮기는 동안 기다림")
        ctl("hold", nil); until(240, "케이블로 모두 보관") { count.label == "모두 보관했습니다" }
        snap("b1-케이블로 보관"); XCTAssertTrue(app.staticTexts["케이블"].exists)
        ctl("plug", nil); wait(app.staticTexts["같은 Wi-Fi"], 30, "wifi"); snap("b2-케이블을 뺌")
        ctl("plug"); wait(app.staticTexts["케이블"], 30, "again"); ctl("plug", nil)
    }

    /// 아무것도 누르지 않는 동안 앱이 쉬는지 본다. 화면이 끝없이 다시 그려지면 배터리를 쓰고 누름에 늦게 답한다. CPU 는 ci.sh 가 밖에서 잰다.
    func testCalm() throws {
        guard env["MB_LINK"] != nil, let dir = env["MB_CTL"] else { throw XCTSkip("PC 서버가 없음") }
        for (n, name) in ["사진", "파일", "보관", "설정"].enumerated() {
            start(["-mbTab", "\(n)"]); sleep(12)
            try? FileManager.default.removeItem(atPath: dir + "/calmed"); ctl("calm")
            var used: Double?
            until(60, "재기") { used = (try? String(contentsOfFile: dir + "/calmed", encoding: .utf8)).flatMap { Double($0.trimmingCharacters(in: .whitespacesAndNewlines)) }; return used != nil }
            print("[측정] \(name) 화면을 열어 두고 가만히 있는 8초 동안 쓴 CPU \(used ?? -1)초")
            XCTAssertLessThan(used ?? 99, 3, "\(name) 화면이 쉬지 않음")
        }
    }

    /// PC 가 앱의 사용 허가를 연장하면, 켜져 있는 앱의 기한이 몇 초 안에 바뀐다.
    func testSigned() throws {
        continueAfterFailure = false
        guard env["MB_LINK"] != nil, env["MB_CTL"] != nil else { throw XCTSkip("PC 서버가 없음") }
        func day(_ n: Double) -> String { let f = DateFormatter(); f.locale = Locale(identifier: "ko_KR"); f.dateFormat = "M월 d일"; return f.string(from: Date().addingTimeInterval(n * 86400)) }
        func tell(_ n: Double, _ who: String) { ctl("signed", "\(who) \(Int(Date().timeIntervalSince1970 + n * 86400))\n") }
        func called(_ id: String) -> XCUIElement { app.descendants(matching: .any).matching(identifier: id).firstMatch }
        func down() { sleep(1); app.swipeUp(); app.swipeUp(); sleep(1) }
        tell(1.5, "app.movebox.someone") // 다른 앱의 것은 믿지 않는다
        start(["-mbTab", "2"]); wait(app.staticTexts["keptCount"], 40, "keep"); sleep(9); XCTAssertFalse(called("expiring").exists, "다른 앱의 기한을 믿음")
        tab("설정"); down(); XCTAssertFalse(called("until").exists, "다른 앱의 기한을 믿음"); tab("보관")
        tell(1.5, "app.movebox.personal"); wait(called("expiring"), 30, "expiring"); snap("c0-기한이 다가옴")
        let said = called("expiring").label; XCTAssertTrue(said.contains(day(1.5)) && said.contains("같은 Wi-Fi에서"), said)
        tell(7, "app.movebox.personal"); until(30, "연장한 뒤") { !called("expiring").exists }; snap("c1-연장함")
        tab("설정"); down(); wait(called("until"), 10, "until"); snap("c2-설정의 기한")
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@ OR value CONTAINS %@", day(7), day(7))).firstMatch.exists, "\(called("until").label) \(day(7))")
        app.terminate(); ctl("signed", nil); start(["-mbTab", "3"]); down(); wait(called("until"), 10, "again") // 껐다 켜도 기억한다
    }

    /// 어두운 화면, 가로 화면, 큰 글자. ci.sh 가 아이폰의 설정을 바꿔 놓고 부른다.
    func test6Around() throws {
        guard env["MB_LINK"] != nil, let kind = env["MB_KIND"] else { throw XCTSkip("따로 부른다") }
        start(["-mbTab", "2"]); wait(app.buttons["people"], 40, "keep"); sleep(3); snap("80-\(kind)-보관")
        tab("사진"); sleep(3); snap("81-\(kind)-사진"); tab("파일"); sleep(3); snap("82-\(kind)-파일"); app.segmentedControls["filePages"].buttons["드라이브"].tap(); sleep(3); snap("82-\(kind)-드라이브"); app.segmentedControls["filePages"].buttons["보관함"].tap(); tab("설정"); sleep(2); snap("83-\(kind)-설정")
        if kind == "어두움" {
            XCUIDevice.shared.orientation = .landscapeLeft; sleep(2); tab("사진"); sleep(2); snap("84-가로-사진")
            tiles.element(boundBy: 0).tap(); sleep(3); snap("85-가로-크게"); app.buttons["close"].firstMatch.tap(); sleep(1); tab("보관"); sleep(1); snap("86-가로-보관")
            XCUIDevice.shared.orientation = .portrait
        }
    }
}
