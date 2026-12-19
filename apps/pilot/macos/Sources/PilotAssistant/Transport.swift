import Foundation
import Security
import PilotCore

enum Failure: Error {
    case key, connection, protocolError, interrupted, limit, permissions
    case stalled(String)
    case server(code: String?, message: String?)
}

/// Credentials are keyed by endpoint and model so a key never follows a changed destination.
enum Vault {
    static func account(_ profile: Profile) throws -> String {
        guard let url = profile.endpoint else { throw Failure.key }
        return url.absoluteString + "#" + profile.model
    }
    static func query(_ account: String) -> Object {
        [kSecClass as String:kSecClassGenericPassword,
         kSecAttrService as String:"com.hermesh.app.pilot",
         kSecAttrAccount as String:account,
         kSecAttrSynchronizable as String:false]
    }
    static func secret(_ account: String) throws -> String {
        var q = query(account)
        q[kSecReturnData as String] = true
        var value: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &value) == errSecSuccess,
              let data = value as? Data, let key = String(data:data, encoding:.utf8) else { throw Failure.key }
        return key
    }
    static func forget(_ account: String) throws {
        let result = SecItemDelete(query(account) as CFDictionary)
        guard result == errSecSuccess || result == errSecItemNotFound else { throw Failure.key }
    }
    static func save(_ key: String, for account: String) throws {
        guard !key.isEmpty, !key.contains(where: { $0.isWhitespace }) else { throw Failure.key }
        var q = query(account)
        let data = Data(key.utf8)
        let result = SecItemUpdate(q as CFDictionary, [kSecValueData as String:data] as CFDictionary)
        if result == errSecItemNotFound {
            q[kSecValueData as String] = data
            guard SecItemAdd(q as CFDictionary,nil) == errSecSuccess else { throw Failure.key }
        } else if result != errSecSuccess { throw Failure.key }
    }
}

private final class NoRedirect: NSObject, URLSessionTaskDelegate {
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}

@MainActor protocol Conversation: AnyObject {
    var wire: Wire { get }
    func send(_ events: [Object]) async throws
    func next() async throws -> [Event]
    func setup(_ prompt: String, tools: [Object]) async throws
    func close()
}

@MainActor
final class Transport: Conversation {
    let wire: Wire
    private let session: URLSession
    private let socket: URLSessionWebSocketTask
    private var calls = Set<String>()

    init(profile: Profile, key: String) throws {
        guard let url = profile.endpoint, !key.isEmpty, !key.contains(where: { $0.isWhitespace }) else { throw Failure.key }
        var request = URLRequest(url:url, timeoutInterval: 8)
        if profile.service == .gemini { request.setValue(key, forHTTPHeaderField:"x-goog-api-key") }
        else { request.setValue("Bearer " + key, forHTTPHeaderField:"Authorization") }
        wire = Wire(profile)
        let config = URLSessionConfiguration.ephemeral
        config.urlCache = nil
        config.httpCookieStorage = nil
        config.urlCredentialStorage = nil
        session = URLSession(configuration:config, delegate:NoRedirect(), delegateQueue:nil)
        socket = session.webSocketTask(with:request)
        socket.maximumMessageSize = 2_000_000
        socket.resume()
    }

    func close() {
        socket.cancel(with:.goingAway, reason:nil)
        session.invalidateAndCancel()
    }

    func send(_ events: [Object]) async throws {
        for event in events {
            try Task.checkCancellation()
            let data = try JSONSerialization.data(withJSONObject:event)
            try await socket.send(.string(String(decoding:data, as:UTF8.self)))
        }
    }

    func next() async throws -> [Event] {
        try Task.checkCancellation()
        let data: Data
        switch try await socket.receive() {
        case .string(let text): data = Data(text.utf8)
        case .data(let bytes): data = bytes
        @unknown default: throw Failure.protocolError
        }
        guard let object = try JSONSerialization.jsonObject(with:data) as? Object else { throw Failure.protocolError }
        let events = wire.decode(object)
        for event in events {
            switch event {
            case .tools(let items):
                for item in items where !calls.insert(item.id).inserted { throw Failure.protocolError }
            case .failed(let code, let message):
                if code != nil || message != nil { throw Failure.server(code: code, message: message) }
                throw Failure.protocolError
            case .interrupted: throw Failure.interrupted
            default: break
            }
        }
        return events
    }

    func setup(_ prompt: String, tools: [Object]) async throws {
        try await send([wire.setup(instructions:prompt, functions:tools)])
        while true {
            for event in try await next() {
                if case .ready = event { return }
                throw Failure.protocolError
            }
        }
    }
}

