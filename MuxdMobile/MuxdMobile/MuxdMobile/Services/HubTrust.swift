// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import CryptoKit
import Foundation
import Security

// MARK: - Fingerprints

/// SHA-256 certificate fingerprints in the Hub's format: 32 uppercase hex
/// pairs separated by colons (see internal/hubtrust).
nonisolated enum HubFingerprint {
    static func format(_ digest: some Sequence<UInt8>) -> String {
        digest.map { String(format: "%02X", $0) }.joined(separator: ":")
    }

    static func of(der: Data) -> String {
        format(SHA256.hash(data: der))
    }

    /// Accepts a fingerprint as people copy it (any case, colons, spaces or
    /// dashes, an optional "SHA256:" prefix). Nil unless it's 32 bytes.
    static func normalize(_ value: String) -> String? {
        var text = value.trimmingCharacters(in: .whitespacesAndNewlines)
        if text.lowercased().hasPrefix("sha256:") { text = String(text.dropFirst(7)) }
        text = text.replacingOccurrences(of: ":", with: "")
            .replacingOccurrences(of: " ", with: "")
            .replacingOccurrences(of: "-", with: "")
        guard text.count == 64, let bytes = hexBytes(text) else { return nil }
        return format(bytes)
    }

    static func hexBytes(_ hex: String) -> [UInt8]? {
        var bytes: [UInt8] = []
        var index = hex.startIndex
        while index < hex.endIndex {
            let next = hex.index(index, offsetBy: 2, limitedBy: hex.endIndex) ?? hex.endIndex
            guard let byte = UInt8(hex[index..<next], radix: 16), hex.distance(from: index, to: next) == 2 else { return nil }
            bytes.append(byte)
            index = next
        }
        return bytes
    }
}

// MARK: - Connect codes

nonisolated enum ConnectCodeError: Error, LocalizedError, Equatable {
    case notACode
    case newerVersion
    case damaged
    case checksum
    case noAddress

    var errorDescription: String? {
        switch self {
        case .notACode: return "That isn't a muxd connect code."
        case .newerVersion: return "This connect code is from a newer muxd version. Update the app and try again."
        case .damaged: return "The connect code is damaged or incomplete. Copy it again from the Hub."
        case .checksum: return "The connect code failed its checksum, so it was mistyped. Copy it again from the Hub."
        case .noAddress: return "The connect code doesn't contain a Hub address."
        }
    }
}

/// A Hub connect code, `muxd1:<base64url>`: the Hub's origin, optionally a
/// zero byte and the 32-byte SHA-256 fingerprint of its CA, then the first
/// 4 bytes of SHA-256 of everything before. It holds no secret.
/// Mirrors internal/hubtrust/connect.go.
nonisolated struct ConnectCode: Equatable, Sendable {
    static let prefix = "muxd1:"
    private static let checksumLength = 4

    let origin: String
    /// Canonical fingerprint, or nil for a Hub the system already trusts.
    let fingerprint: String?

    /// Looks like a connect code of any version (so it's decoded, not
    /// treated as an address).
    static func isConnectCode(_ value: String) -> Bool {
        let lower = value.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard lower.hasPrefix("muxd"), lower.contains(":"), !lower.contains("://"),
              lower.count > prefix.count else { return false }
        let fifth = lower[lower.index(lower.startIndex, offsetBy: 4)]
        return fifth.isASCII && fifth.isNumber
    }

    static func decode(_ input: String) throws -> ConnectCode {
        let code = input.trimmingCharacters(in: .whitespacesAndNewlines)
        guard isConnectCode(code) else { throw ConnectCodeError.notACode }
        guard code.lowercased().hasPrefix(prefix) else { throw ConnectCodeError.newerVersion }

        let body64 = String(code.dropFirst(prefix.count))
        guard let payload = base64URLDecode(body64), payload.count > checksumLength else {
            throw ConnectCodeError.damaged
        }
        var body = payload.prefix(payload.count - checksumLength)
        let check = payload.suffix(checksumLength)
        guard Data(SHA256.hash(data: body).prefix(checksumLength)) == Data(check) else {
            throw ConnectCodeError.checksum
        }

        var fingerprint: String?
        if let zero = body.firstIndex(of: 0) {
            let digest = body[body.index(after: zero)...]
            guard digest.count == 32 else { throw ConnectCodeError.damaged }
            fingerprint = HubFingerprint.format(digest)
            body = body[..<zero]
        }
        guard let origin = String(data: Data(body), encoding: .utf8),
              let url = URL(string: origin),
              let scheme = url.scheme?.lowercased(), scheme == "https" || scheme == "http",
              !(url.host ?? "").isEmpty else {
            throw ConnectCodeError.noAddress
        }
        return ConnectCode(origin: origin, fingerprint: fingerprint)
    }

    /// The same encoding as the Hub's, for tests and previews.
    static func encode(origin: String, fingerprint: String?) -> String {
        var payload = Data(origin.utf8)
        if let fingerprint, let normalized = HubFingerprint.normalize(fingerprint),
           let bytes = HubFingerprint.hexBytes(normalized.replacingOccurrences(of: ":", with: "")) {
            payload.append(0)
            payload.append(contentsOf: bytes)
        }
        payload.append(contentsOf: SHA256.hash(data: payload).prefix(checksumLength))
        return prefix + payload.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    /// Unpadded base64url, strict like Go's RawURLEncoding.Strict(): no
    /// "=", "+" or "/", and the unused bits of the last character must be
    /// zero, so only the canonical spelling of a code is accepted.
    private static func base64URLDecode(_ text: String) -> Data? {
        guard !text.isEmpty, text.count % 4 != 1,
              text.allSatisfy({ $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-" || $0 == "_") }) else {
            return nil
        }
        var standard = text.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        standard += String(repeating: "=", count: (4 - standard.count % 4) % 4)
        guard let data = Data(base64Encoded: standard), data.base64EncodedString() == standard else { return nil }
        return data
    }
}

// MARK: - Pins

/// The CA certificate pinned for each Hub origin, stored as DER data in the
/// Keychain next to the account credential. Keyed by scheme, host and port.
nonisolated enum HubPinStore {
    private static let service = "com.muxd.mobile"

    static func key(_ origin: URL) -> String {
        "hub_pin.\(canonical(origin))"
    }

    /// scheme://host[:port], lowercased, without a path.
    static func canonical(_ origin: URL) -> String {
        let scheme = (origin.scheme ?? "https").lowercased()
        var host = (origin.host ?? "").lowercased()
        if host.contains(":") && !host.hasPrefix("[") { host = "[\(host)]" }
        if let port = origin.port { return "\(scheme)://\(host):\(port)" }
        return "\(scheme)://\(host)"
    }

    static func load(origin: URL) -> Data? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key(origin),
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var result: AnyObject?
        guard SecItemCopyMatching(query as CFDictionary, &result) == errSecSuccess, let data = result as? Data,
              !data.isEmpty else { return nil }
        return data
    }

    @discardableResult
    static func save(_ der: Data, origin: URL) -> Bool {
        delete(origin: origin)
        let add: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key(origin),
            kSecValueData as String: der,
            kSecAttrAccessible as String: kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
        ]
        return SecItemAdd(add as CFDictionary, nil) == errSecSuccess
    }

    static func delete(origin: URL) {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key(origin),
        ]
        SecItemDelete(query as CFDictionary)
    }

    static func fingerprint(origin: URL) -> String? {
        load(origin: origin).map(HubFingerprint.of(der:))
    }
}

// MARK: - Evaluation

/// The certificate to pin: the top of the chain the Hub presented (its CA,
/// sent after its own certificate).
nonisolated struct HubCertificate: Equatable, Sendable {
    let origin: URL
    let der: Data
    let fingerprint: String
}

nonisolated enum HubTrustError: Error, LocalizedError, Equatable {
    /// Neither the system nor a pin trusts the Hub; nothing is pinned yet.
    case untrusted(HubCertificate)
    /// A pin exists but the Hub now presents a certificate it doesn't vouch for.
    case changed(HubCertificate, pinnedFingerprint: String)
    /// The connect code's fingerprint doesn't match what the Hub presented.
    case mismatch(HubCertificate, expected: String)
    /// Wrong host name, expired, or otherwise invalid.
    case invalid(String)

    var errorDescription: String? {
        switch self {
        case .untrusted(let cert):
            return "This device doesn't trust the certificate of \(HubAddress.display(cert.origin)) yet. Confirm its fingerprint to continue."
        case .changed(let cert, _):
            return "The certificate of \(HubAddress.display(cert.origin)) has changed. The app won't connect until you confirm the new fingerprint against the Hub's Settings → Network page."
        case .mismatch(let cert, _):
            return "The certificate of \(HubAddress.display(cert.origin)) doesn't match the connect code. Don't continue: someone may be intercepting the connection, or the code is from another Hub."
        case .invalid(let message):
            return message
        }
    }

    var certificate: HubCertificate? {
        switch self {
        case .untrusted(let c), .changed(let c, _), .mismatch(let c, _): return c
        case .invalid: return nil
        }
    }
}

nonisolated enum HubTrustEvaluator {
    /// Evaluates a Hub's server trust: the system's roots first, then the
    /// pinned CA (if any) as an extra anchor, with the SSL policy for `host`.
    /// Returns nil when trusted.
    static func evaluate(_ trust: SecTrust, host: String, origin: URL, pinned: Data?) -> HubTrustError? {
        SecTrustSetPolicies(trust, SecPolicyCreateSSL(true, host as CFString))
        var error: CFError?
        if SecTrustEvaluateWithError(trust, &error) { return nil }
        if isHostnameError(error) {
            return .invalid("The certificate of \(HubAddress.display(origin)) isn't valid for \(host). Use the address the Hub was set up with.")
        }

        guard let chain = SecTrustCopyCertificateChain(trust) as? [SecCertificate], let top = chain.last else {
            return .invalid("\(HubAddress.display(origin)) presented no certificate.")
        }
        let topDER = SecCertificateCopyData(top) as Data
        let presented = HubCertificate(origin: origin, der: topDER, fingerprint: HubFingerprint.of(der: topDER))

        guard let pinned, let pinnedCert = SecCertificateCreateWithData(nil, pinned as CFData) else {
            return .untrusted(presented)
        }
        SecTrustSetAnchorCertificates(trust, [pinnedCert] as CFArray)
        SecTrustSetAnchorCertificatesOnly(trust, false)
        error = nil
        if SecTrustEvaluateWithError(trust, &error) { return nil }
        if isHostnameError(error) {
            return .invalid("The certificate of \(HubAddress.display(origin)) isn't valid for \(host). Use the address the Hub was set up with.")
        }
        let pinnedFingerprint = HubFingerprint.of(der: pinned)
        if presented.fingerprint == pinnedFingerprint {
            // Same CA, but its certificate for this Hub doesn't check out (expired, wrong use).
            let reason = (error as Error?)?.localizedDescription ?? "unknown reason"
            return .invalid("The certificate of \(HubAddress.display(origin)) isn't valid: \(reason)")
        }
        return .changed(presented, pinnedFingerprint: pinnedFingerprint)
    }

    private static func isHostnameError(_ error: CFError?) -> Bool {
        guard let error else { return false }
        return CFErrorGetCode(error) == Int(errSecHostNameMismatch)
    }
}

// MARK: - URLSession delegate

/// Applies the Hub's trust rules to every request on a session: sign-in,
/// worker and model lists, sessions and the SSE stream. Also refuses
/// redirects, so a bearer credential is never replayed elsewhere.
nonisolated final class HubTrustDelegate: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    let origin: URL
    private let lock = NSLock()
    private var failure: HubTrustError?

    init(origin: URL) {
        self.origin = origin
    }

    /// The trust failure behind the last cancelled request, if any.
    func takeFailure() -> HubTrustError? {
        lock.lock(); defer { lock.unlock() }
        let value = failure
        failure = nil
        return value
    }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        let (disposition, credential) = handle(challenge)
        completionHandler(disposition, credential)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        let (disposition, credential) = handle(challenge)
        completionHandler(disposition, credential)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }

    func handle(_ challenge: URLAuthenticationChallenge) -> (URLSession.AuthChallengeDisposition, URLCredential?) {
        guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust,
              let trust = challenge.protectionSpace.serverTrust else {
            return (.performDefaultHandling, nil)
        }
        let host = challenge.protectionSpace.host
        guard host.caseInsensitiveCompare(origin.host ?? "") == .orderedSame else {
            // Not the Hub (shouldn't happen: redirects are refused).
            return (.performDefaultHandling, nil)
        }
        if let error = HubTrustEvaluator.evaluate(trust, host: host, origin: origin, pinned: HubPinStore.load(origin: origin)) {
            lock.lock(); failure = error; lock.unlock()
            return (.cancelAuthenticationChallenge, nil)
        }
        return (.useCredential, URLCredential(trust: trust))
    }

    /// Runs a request, turning a refused certificate into a `HubTrustError`.
    func data(_ session: URLSession, for request: URLRequest) async throws -> (Data, URLResponse) {
        do {
            return try await session.data(for: request)
        } catch {
            if let trustError = takeFailure() { throw trustError }
            throw error
        }
    }
}
