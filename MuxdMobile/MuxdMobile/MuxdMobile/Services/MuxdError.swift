// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation

nonisolated enum MuxdError: Error, LocalizedError, Equatable, Sendable {
    case invalidResponse
    /// The Hub refused the account credential: signed out, expired or revoked.
    case signedOut
    /// The Hub refused the request because of the address (not its public
    /// HTTPS origin, or plain HTTP).
    case wrongHubAddress
    /// The worker isn't shared with this account (any more).
    case workerNotGranted
    /// The worker is offline or hasn't reported a workspace.
    case workerOffline
    case messageTooLarge(String)
    case rateLimited(retryAfter: TimeInterval?, message: String)
    case conflict(String)
    /// The session's model isn't available on the Hub any more (a hosted
    /// model was removed, or lost its provider key).
    case modelUnavailable(String)
    /// The turn's stream ended before the worker said the turn was over:
    /// the worker restarted or the connection to it was lost.
    case turnInterrupted
    case connectionFailed
    case serverError(String)
    case notFound(String)

    var errorDescription: String? {
        switch self {
        case .invalidResponse:
            return "The Hub sent an unexpected answer. Try again in a moment."
        case .signedOut:
            return "You're signed out of this Hub. Sign in again to continue."
        case .wrongHubAddress:
            return "The Hub refused this address. Open the Hub's HTTPS address (the public address it was set up with), not an IP address or an http:// link."
        case .workerNotGranted:
            return "This worker isn't shared with your account any more. Ask a Hub owner or admin to grant it again."
        case .workerOffline:
            return "This worker is offline or hasn't reported a workspace yet. Try again when it's back online."
        case .messageTooLarge(let message):
            return message.isEmpty
                ? "This message is too large (limit 20 MiB). Remove some images and try again."
                : "\(message). Remove some images and try again."
        case .rateLimited(let retryAfter, let message):
            let base = message.isEmpty ? "Too many requests." : message
            if let retryAfter, retryAfter > 0 {
                return "\(base) Try again in \(Self.describe(seconds: retryAfter))."
            }
            return base
        case .modelUnavailable:
            return "The model isn't available on the Hub any more. It may have been removed. Pick another model."
        case .turnInterrupted:
            return "The connection to the worker ended before this turn finished. Work done so far is saved; send your message again to continue."
        case .conflict(let message):
            return message.isEmpty ? "The request conflicts with the session's current state." : message
        case .connectionFailed:
            return "Couldn't connect to the Hub. Check your network and try again."
        case .serverError(let message), .notFound(let message):
            return message
        }
    }

    /// The worker is still busy with another turn in this session, e.g.
    /// one that is stopping after a cancel ("another submission is active
    /// for this session").
    var isSessionBusy: Bool {
        if case .conflict(let message) = self {
            return message.lowercased().contains("another submission is active")
        }
        return false
    }

    /// True when the account must sign in to the Hub again.
    var requiresSignIn: Bool { self == .signedOut }

    /// Maps a non-2xx answer from the Hub to an error. Returns nil for 2xx.
    ///
    /// - Parameter workerScoped: a 404 means the worker itself isn't
    ///   granted (list, create, models) rather than a missing session.
    static func from(
        status: Int,
        body: Data,
        retryAfter: String?,
        workerScoped: Bool = false,
        fallback: String = "Request failed"
    ) -> MuxdError? {
        guard !(200..<300).contains(status) else { return nil }
        let message = serverMessage(from: body)
        if (status == 409 || status == 503) && isModelUnavailable(message) {
            return .modelUnavailable(message)
        }
        switch status {
        case 401:
            return .signedOut
        case 403:
            // The Hub's refusal of a request to the wrong address or over
            // plain HTTP; other 403s (e.g. full-auto needs an admin) say why.
            if message.isEmpty || message.hasPrefix("Open the configured HTTPS Hub address") { return .wrongHubAddress }
            return .serverError(message)
        case 404:
            if workerScoped { return .workerNotGranted }
            if message.contains("Suggestions are not available") { return .notFound(message) }
            return .notFound("This session isn't available on this worker any more. It may have been deleted, or the worker is no longer shared with you.")
        case 409:
            return .conflict(message)
        case 413:
            return .messageTooLarge(message)
        case 429:
            return .rateLimited(retryAfter: parseRetryAfter(retryAfter), message: message)
        case 502:
            return .serverError(message.isEmpty ? "The worker didn't answer the Hub." : message)
        case 503:
            if message.isEmpty || message.hasPrefix("Worker is offline") { return .workerOffline }
            return .serverError(message)
        default:
            if !message.isEmpty { return .serverError(message) }
            // No reason given: say what failed, without the raw status code.
            return .serverError(status >= 500 ? "\(fallback). Try again in a moment." : "\(fallback).")
        }
    }

    /// The Hub's answers when a session's hosted model is gone: on create
    /// ("Hosted model does not exist", "Hosted model unavailable on Hub"),
    /// on submit ("Could not authorize hosted inference"), and the errors a
    /// worker relays from hosted inference during a turn.
    static func isModelUnavailable(_ message: String) -> Bool {
        let lower = message.lowercased()
        return lower.contains("hosted model does not exist")
            || lower.contains("hosted model unavailable")
            || lower.contains("could not authorize hosted inference")
            || lower.contains("hosted model needs a provider key")
            || lower.contains("hosted model provider unavailable")
            || lower.contains("that model was removed")
    }

    /// The human-readable reason in a response body: the worker sends JSON
    /// `{"error": "..."}`, the Hub sends plain text. Never returns more than
    /// a short line, so a misbehaving server can't flood an alert. An HTML
    /// page (e.g. from a reverse proxy) counts as no reason.
    static func serverMessage(from body: Data) -> String {
        guard !body.isEmpty else { return "" }
        if let json = try? JSONSerialization.jsonObject(with: body) as? [String: Any],
           let error = json["error"] as? String {
            return appWording(clip(error))
        }
        guard !looksLikeHTML(body) else { return "" }
        let text = String(decoding: body.prefix(2048), as: UTF8.self)
        return appWording(clip(text))
    }

    /// True for an HTML page rather than a plain reason.
    static func looksLikeHTML(_ body: Data) -> Bool {
        let head = String(decoding: body.prefix(512), as: UTF8.self)
            .trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return head.hasPrefix("<!doctype") || head.hasPrefix("<html") || head.hasPrefix("<head")
            || head.hasPrefix("<body") || head.hasPrefix("<?xml") || head.contains("<html")
    }

    /// The Hub's sign-in answers are written for `muxd login` in a terminal;
    /// say them the way the app does.
    static func appWording(_ message: String) -> String {
        let lower = message.lowercased()
        if lower.hasPrefix("invalid terminal name") {
            return "The Hub didn't accept this device's name. Use a shorter name and try again."
        }
        if lower.hasPrefix("too many pending terminal sign-ins from this address") {
            return "Too many sign-ins are waiting for approval from this network. Finish one, or wait a few minutes and try again."
        }
        if lower.hasPrefix("too many pending terminal sign-ins") {
            return "Too many sign-ins are waiting for approval on this Hub. Finish one, or wait a few minutes and try again."
        }
        if lower.hasPrefix("could not create terminal sign-in") {
            return "The Hub couldn't start a sign-in right now. Try again in a moment."
        }
        if lower.hasPrefix("could not verify terminal sign-in") {
            return "The Hub couldn't check the sign-in right now. Try again in a moment."
        }
        if lower.hasPrefix("invalid terminal sign-in request") {
            return "The Hub didn't accept the sign-in request. Start again."
        }
        if lower.hasPrefix("terminal sign-in expired") {
            return "This sign-in code expired or was already used. Start again."
        }
        return message.replacingOccurrences(of: "terminal sign-in", with: "sign-in", options: .caseInsensitive)
    }

    /// Seconds from a Retry-After header (delta-seconds or an HTTP date).
    static func parseRetryAfter(_ value: String?) -> TimeInterval? {
        guard let value = value?.trimmingCharacters(in: .whitespaces), !value.isEmpty else { return nil }
        if let seconds = TimeInterval(value) { return max(0, seconds) }
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = TimeZone(identifier: "GMT")
        formatter.dateFormat = "EEE, dd MMM yyyy HH:mm:ss zzz"
        if let date = formatter.date(from: value) {
            return max(0, date.timeIntervalSinceNow)
        }
        return nil
    }

    private static func clip(_ text: String) -> String {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let firstLine = trimmed.split(separator: "\n", maxSplits: 1).first.map(String.init) ?? ""
        return firstLine.count > 300 ? String(firstLine.prefix(300)) + "…" : firstLine
    }

    private static func describe(seconds: TimeInterval) -> String {
        let s = Int(seconds.rounded(.up))
        if s < 90 { return "\(s) second\(s == 1 ? "" : "s")" }
        let m = (s + 59) / 60
        return "\(m) minute\(m == 1 ? "" : "s")"
    }
}
