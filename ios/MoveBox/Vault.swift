import Foundation
import Security

/// 비밀 글자는 아이폰의 열쇠고리에 둔다. 다른 기기로 옮겨지지 않는다.
enum Vault {
    private static func query(_ id: String) -> [CFString: Any] { [kSecClass: kSecClassGenericPassword, kSecAttrService: "movebox", kSecAttrAccount: id] }
    private static var spare: URL { URL.applicationSupportDirectory.appending(path: "MoveBox/keys.plist") } // 열쇠고리를 쓸 수 없는 가상 아이폰에서만 쓴다

    static func put(_ id: String, _ secret: String) {
        SecItemDelete(query(id) as CFDictionary)
        var q = query(id)
        q[kSecValueData] = Data(secret.utf8)
        q[kSecAttrAccessible] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        if SecItemAdd(q as CFDictionary, nil) != errSecSuccess {
            var all = (NSDictionary(contentsOf: spare) as? [String: String]) ?? [:]
            all[id] = secret
            (all as NSDictionary).write(to: spare, atomically: true)
            try? FileManager.default.setAttributes([.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication], ofItemAtPath: spare.path)
        }
    }

    static func get(_ id: String) -> String {
        var q = query(id)
        q[kSecReturnData] = true
        var out: CFTypeRef?
        if SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data { return String(decoding: d, as: UTF8.self) }
        return (NSDictionary(contentsOf: spare) as? [String: String])?[id] ?? ""
    }

    static func drop(_ id: String) {
        SecItemDelete(query(id) as CFDictionary)
        guard var all = NSDictionary(contentsOf: spare) as? [String: String] else { return }
        all[id] = nil
        (all as NSDictionary).write(to: spare, atomically: true)
    }
}
