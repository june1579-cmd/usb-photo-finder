// swift-tools-version:5.9
// 앱의 핵심(서명, 저장소와 이야기하기, 기록장, 이름 짓기). 화면이 없어 맥이 아니어도 시험할 수 있다.
// 아이폰 앱은 이 폴더의 파일을 그대로 함께 넣어 만든다(ios/project.yml).
import PackageDescription

let package = Package(
    name: "Core",
    platforms: [.iOS(.v17), .macOS(.v13)],
    products: [.library(name: "Core", targets: ["Core"])],
    dependencies: [.package(url: "https://github.com/apple/swift-crypto.git", from: "3.0.0")],
    targets: [
        .systemLibrary(name: "CSQLite"),
        .target(name: "Core", dependencies: [.product(name: "Crypto", package: "swift-crypto", condition: .when(platforms: [.linux])), .target(name: "CSQLite", condition: .when(platforms: [.linux]))]),
        .testTarget(name: "CoreTests", dependencies: ["Core"]),
    ]
)
