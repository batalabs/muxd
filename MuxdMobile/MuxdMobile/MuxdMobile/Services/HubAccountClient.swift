// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation

nonisolated enum HubAddressError: Error, LocalizedError, Equatable {
    case empty
    case insecure
    case invalid

    var errorDescription: String? {
        switch self {
        case .empty: return "Enter the Hub's address or connect code."
        case .insecure: return "Plain http:// only works for a Hub on a home, office or Tailscale network address. Use the Hub's https:// address."
        case .invalid: return "That doesn't look like a Hub address. Use something like https://hub.example.com, or paste the Hub's connect code."
        }
    }
}

/// What the user typed or scanned on the sign-in screen.
nonisolated struct HubTarget: Equatable, Sendable {
    let origin: URL
    /// The CA fingerprint from a connect code, to pin without asking.
    let expectedFingerprint: String?

    var isPlainHTTP: Bool { origin.scheme == "http" }

    /// Accepts a Hub address or a `muxd1:` connect code.
    static func parse(_ input: String) throws -> HubTarget {
        let trimmed = input.trimmingCharacters(in: .whitespacesAndNewlines)
        if ConnectCode.isConnectCode(trimmed) {
            let code = try ConnectCode.decode(trimmed)
            return HubTarget(origin: try HubAddress.normalize(code.origin), expectedFingerprint: code.fingerprint)
        }
        return HubTarget(origin: try HubAddress.normalize(trimmed), expectedFingerprint: nil)
    }
}

nonisolated enum HubAddress {
    /// Turns what the user typed into the Hub's origin (scheme, host, port).
    /// A missing scheme means HTTPS. `http://` is accepted only for an IP
    /// address on a private network or Tailscale (a Hub in `http-private`
    /// mode); the Hub answers account calls only at its configured origin.
    static func normalize(_ input: String) throws -> URL {
        let trimmed = input.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { throw HubAddressError.empty }
        let lower = trimmed.lowercased()
        let withScheme: String
        if lower.hasPrefix("https://") || lower.hasPrefix("http://") {
            withScheme = trimmed
        } else if lower.contains("://") {
            throw HubAddressError.invalid
        } else {
            withScheme = "https://" + trimmed
        }
        guard let parsed = URLComponents(string: withScheme),
              let rawHost = parsed.host, !rawHost.isEmpty,
              parsed.user == nil, parsed.password == nil,
              !rawHost.contains(" ") else {
            throw HubAddressError.invalid
        }
        let scheme = (parsed.scheme ?? "https").lowercased()
        var host = rawHost.lowercased()
        if host.hasPrefix("[") && host.hasSuffix("]") { host = String(host.dropFirst().dropLast()) }
        if scheme == "http" && !isPrivateAddress(host) { throw HubAddressError.insecure }

        let defaultPort = scheme == "https" ? 443 : 80
        var origin = "\(scheme)://\(host.contains(":") ? "[\(host)]" : host)"
        if let port = parsed.port, port != defaultPort { origin += ":\(port)" }
        guard let url = URL(string: origin) else { throw HubAddressError.invalid }
        return url
    }

    /// An IP address on a private network or Tailscale: 10/8, 172.16/12,
    /// 192.168/16, 100.64/10 or fc00::/7. Host names don't count, since
    /// they could resolve anywhere.
    static func isPrivateAddress(_ host: String) -> Bool {
        let parts = host.split(separator: ".", omittingEmptySubsequences: false)
        if parts.count == 4 {
            let octets = parts.compactMap { UInt8($0) }
            guard octets.count == 4, parts.allSatisfy({ !$0.isEmpty && $0.allSatisfy(\.isNumber) }) else { return false }
            switch (octets[0], octets[1]) {
            case (10, _): return true
            case (172, 16...31): return true
            case (192, 168): return true
            case (100, 64...127): return true
            default: return false
            }
        }
        // IPv6 unique local addresses (fc00::/7).
        guard host.contains(":"), !host.hasPrefix(":"), let first = host.split(separator: ":").first,
              first.count <= 4, let segment = UInt16(first, radix: 16) else { return false }
        return segment & 0xFE00 == 0xFC00
    }

    /// A new Hub's name: its host without scheme or port, e.g. "192.168.1.10".
    static func defaultName(_ origin: URL) -> String {
        origin.host ?? display(origin)
    }

    /// The text shown for a Hub, e.g. "hub.example.com" or "192.168.1.10:4097".
    static func display(_ origin: URL) -> String {
        guard let host = origin.host else { return origin.absoluteString }
        let shown = host.contains(":") && !host.hasPrefix("[") ? "[\(host)]" : host
        let prefix = origin.scheme == "http" ? "http://" : ""
        if let port = origin.port { return "\(prefix)\(shown):\(port)" }
        return prefix + shown
    }
}

/// The shared Hub's account API: browser-approved device sign-in and the
/// worker and model lists. Session traffic goes through `MuxdClient` with a
/// `.hubWorker` endpoint.
///
/// The credential is a password-equivalent secret: it is passed in per call,
/// never stored here and never logged.
actor HubAccountClient {
    let origin: URL
    private let session: URLSession
    private let trust: HubTrustDelegate

    init(origin: URL, configuration: URLSessionConfiguration? = nil) {
        self.origin = origin
        let config = configuration ?? .ephemeral
        config.timeoutIntervalForRequest = 30
        config.urlCache = nil
        config.httpCookieStorage = nil
        config.requestCachePolicy = .reloadIgnoringLocalCacheData
        let trust = HubTrustDelegate(origin: origin)
        self.trust = trust
        self.session = URLSession(configuration: config, delegate: trust, delegateQueue: nil)
    }

    deinit {
        session.finishTasksAndInvalidate()
    }

    // MARK: - Sign in

    func beginSignIn(label: String) async throws -> DeviceAuthorization {
        let cleaned = Self.deviceLabel(label)
        let body = try JSONEncoder().encode(["label": cleaned])
        let (data, response) = try await send("POST", "/auth/device/begin", body: body)
        if response.statusCode == 404 || response.statusCode == 405 {
            // Not a shared Hub (or a Hub without accounts, like the built-in local Hub).
            throw MuxdError.serverError("This address doesn't offer Hub sign-in. Check that it's the address of a shared Hub.")
        }
        if response.statusCode != 201 && response.statusCode != 200 {
            throw error(for: response, data: data, fallback: "Couldn't start sign-in")
        }
        let auth = try MuxdJSON.decoder().decode(DeviceAuthorization.self, from: data)
        guard !auth.deviceCode.isEmpty, !auth.userCode.isEmpty else { throw MuxdError.invalidResponse }
        return auth
    }

    func poll(deviceCode: String) async throws -> DevicePollResult {
        let body = try JSONEncoder().encode(["device_code": deviceCode])
        let (data, response) = try await send("POST", "/auth/device/poll", body: body)
        switch response.statusCode {
        case 200:
            struct Approved: Decodable { let credential: String }
            let approved = try JSONDecoder().decode(Approved.self, from: data)
            guard !approved.credential.isEmpty else { throw MuxdError.invalidResponse }
            return .approved(credential: approved.credential)
        case 202:
            return .pending
        case 429:
            let wait = MuxdError.parseRetryAfter(response.value(forHTTPHeaderField: "Retry-After")) ?? 5
            return .slowDown(wait)
        case 401:
            throw DeviceSignInError.expired
        default:
            throw error(for: response, data: data, fallback: "Couldn't check sign-in")
        }
    }

    /// Checks the credential and renews it. Throws `MuxdError.signedOut`
    /// when the Hub no longer accepts it.
    func status(credential: String) async throws {
        let (data, response) = try await send("POST", "/auth/device/status", credential: credential)
        guard response.statusCode == 204 || response.statusCode == 200 else {
            throw error(for: response, data: data, fallback: "Couldn't check sign-in")
        }
    }

    /// Revokes this device's credential on the Hub. A 401 means it was
    /// already revoked, which is the outcome we wanted anyway.
    func logout(credential: String) async throws {
        let (data, response) = try await send("POST", "/auth/device/logout", credential: credential)
        if response.statusCode == 204 || response.statusCode == 200 || response.statusCode == 401 { return }
        throw error(for: response, data: data, fallback: "Couldn't sign out")
    }

    // MARK: - Workers and models

    func listWorkers(credential: String) async throws -> [HubWorker] {
        let (data, response) = try await send("GET", "/api/account/nodes", credential: credential)
        guard response.statusCode == 200 else {
            throw error(for: response, data: data, fallback: "Couldn't load workers")
        }
        return try MuxdJSON.decoder().decode([HubWorker].self, from: data)
    }

    func listModels(workerID: String, credential: String) async throws -> [HubModel] {
        guard let id = MuxdEndpoint.pathSegment(workerID) else { throw MuxdError.invalidResponse }
        let (data, response) = try await send("GET", "/api/account/nodes/\(id)/models", credential: credential)
        guard response.statusCode == 200 else {
            throw error(for: response, data: data, workerScoped: true, fallback: "Couldn't load models")
        }
        return try MuxdJSON.decoder().decode([HubModel].self, from: data)
    }

    // MARK: - Helpers

    /// The label the Hub shows on its approval page and Signed-in devices
    /// list: 1–120 characters.
    static func deviceLabel(_ label: String) -> String {
        let trimmed = label.trimmingCharacters(in: .whitespacesAndNewlines)
        let base = trimmed.isEmpty ? "muxd for iOS" : trimmed
        // The Hub counts bytes, so trim by UTF-8 length.
        var result = ""
        for ch in base {
            if (result + String(ch)).utf8.count > 120 { break }
            result.append(ch)
        }
        return result
    }

    private func send(_ method: String, _ path: String, body: Data? = nil, credential: String? = nil) async throws -> (Data, HTTPURLResponse) {
        var base = origin.absoluteString
        while base.hasSuffix("/") { base.removeLast() }
        guard let url = URL(string: base + path) else { throw MuxdError.invalidResponse }
        var request = URLRequest(url: url)
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let credential {
            request.setValue("Bearer \(credential)", forHTTPHeaderField: "Authorization")
        }
        if let body {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = body
        }
        let (data, response) = try await trust.data(session, for: request)
        guard let http = response as? HTTPURLResponse else { throw MuxdError.invalidResponse }
        return (data, http)
    }

    private func error(for response: HTTPURLResponse, data: Data, workerScoped: Bool = false, fallback: String) -> MuxdError {
        // A proxy's error page in front of the Hub: the Hub itself isn't answering.
        if response.statusCode >= 500 && MuxdError.looksLikeHTML(data) {
            return .serverError("\(fallback). The Hub isn't answering right now; try again in a moment.")
        }
        return MuxdError.from(
            status: response.statusCode,
            body: data,
            retryAfter: response.value(forHTTPHeaderField: "Retry-After"),
            workerScoped: workerScoped,
            fallback: fallback
        ) ?? .invalidResponse
    }
}

nonisolated enum DeviceSignInError: Error, LocalizedError, Equatable {
    /// The sign-in code expired or was already used; start again.
    case expired

    var errorDescription: String? {
        switch self {
        case .expired: return "This sign-in code expired or was already used. Start again."
        }
    }
}
