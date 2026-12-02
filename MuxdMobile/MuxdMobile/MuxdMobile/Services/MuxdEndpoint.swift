// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation

/// Where a picked worker's session traffic goes: through the Hub's account
/// API, with every path prefixed by `/api/account/nodes/{workerID}` and the
/// account credential as the bearer. The app never talks to a worker
/// directly.
nonisolated struct MuxdEndpoint: Sendable, Equatable {
    let origin: URL
    let workerID: String
    let credential: String

    var bearer: String { credential }

    /// The URL every session path is appended to, without a trailing slash.
    var baseURL: URL? {
        guard let id = Self.pathSegment(workerID) else { return nil }
        var base = origin.absoluteString
        while base.hasSuffix("/") { base.removeLast() }
        return URL(string: base + "/api/account/nodes/" + id)
    }

    /// Builds the full URL for `path` (e.g. `/api/sessions/abc/submit`).
    /// String concatenation keeps slashes in the prefix intact.
    func url(for path: String, queryItems: [URLQueryItem]? = nil) -> URL? {
        guard let base = baseURL else { return nil }
        let cleanPath = path.hasPrefix("/") ? path : "/\(path)"
        guard var components = URLComponents(string: base.absoluteString + cleanPath) else { return nil }
        if let queryItems, !queryItems.isEmpty {
            components.queryItems = queryItems
        }
        return components.url
    }

    /// Percent-encodes one path segment so an ID can never add a "/" or "..".
    static func pathSegment(_ value: String) -> String? {
        guard !value.isEmpty, value != ".", value != ".." else { return nil }
        var allowed = CharacterSet.urlPathAllowed
        allowed.remove(charactersIn: "/?#%")
        return value.addingPercentEncoding(withAllowedCharacters: allowed)
    }
}

nonisolated enum MuxdJSON {
    /// A decoder for Go's RFC 3339 timestamps, with or without fractional
    /// seconds (the Hub reports milliseconds, Go may send nanoseconds).
    static func decoder() -> JSONDecoder {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { dateDecoder in
            let container = try dateDecoder.singleValueContainer()
            let raw = try container.decode(String.self)
            if let date = parseDate(raw) { return date }
            throw DecodingError.dataCorruptedError(in: container, debugDescription: "Invalid date: \(raw)")
        }
        return decoder
    }

    static func parseDate(_ raw: String) -> Date? {
        let plain = ISO8601DateFormatter()
        plain.formatOptions = [.withInternetDateTime]
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]

        if let date = plain.date(from: raw) { return date }
        // Trim fractional seconds to milliseconds, which the formatter handles.
        if let dot = raw.firstIndex(of: ".") {
            let afterDot = raw[raw.index(after: dot)...]
            let digits = afterDot.prefix { $0.isNumber }
            let rest = afterDot.dropFirst(digits.count)
            let millis = String(digits.prefix(3)).padding(toLength: 3, withPad: "0", startingAt: 0)
            let normalized = raw[..<dot] + "." + millis + rest
            if let date = fractional.date(from: String(normalized)) { return date }
        }
        return nil
    }
}
