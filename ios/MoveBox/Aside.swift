import Foundation

/// iOS 의 다른 프로그램(사진, 연락처, 캘린더)에 묻고 대답을 기다리는 일은 여기서 한다.
/// async 함수 안에서 그대로 기다리면, 대답이 늦을 때 앱의 다른 일까지 모두 멈춰 선다. 그 일들이 함께 쓰는 자리가 몇 개뿐이라 기다리는 쪽이 다 차지하기 때문이다.
final class Aside: @unchecked Sendable {
    static let photos = Aside(3)     // 사진 한 장 한 장
    static let lists = Aside(1)      // 사진 보관함 전체를 훑는 일
    static let people = Aside(1)     // 연락처와 일정
    static let files = Aside(2)      // 다른 앱이 건넨 파일

    private let line = OperationQueue()
    private init(_ most: Int) { line.maxConcurrentOperationCount = most; line.qualityOfService = .userInitiated }

    func add(_ f: @escaping @Sendable () -> Void) { line.addOperation { autoreleasepool { f() } } }
    func get<T>(_ f: @escaping @Sendable () -> T) async -> T { await withCheckedContinuation { c in add { c.resume(returning: f()) } } }
    func ask<T>(_ f: @escaping @Sendable () throws -> T) async throws -> T { try await withCheckedThrowingContinuation { c in add { c.resume(with: Result { try f() }) } } }
}
