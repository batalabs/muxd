// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation

/// A worker the signed-in account may use, from `GET /api/account/nodes`.
/// Decoding is lenient: only `id` is required, so new or missing server
/// fields never hide a worker.
nonisolated struct HubWorker: Decodable, Identifiable, Hashable, Sendable {
    let id: String
    let name: String
    let status: String
    let version: String
    let platform: String
    let arch: String
    let model: String
    let workspace: String
    let engines: [String]
    let lastSeenAt: Date?

    var isOnline: Bool { status == "online" }

    /// Session calls need the worker online with a reported workspace;
    /// anything else gets 503 from the Hub.
    var isAvailable: Bool { isOnline && !workspace.isEmpty }

    var displayName: String { name.isEmpty ? String(id.prefix(8)) : name }

    /// The project folder name, e.g. "muxd" for "/Users/me/code/muxd".
    var workspaceName: String {
        guard !workspace.isEmpty else { return "" }
        let trimmed = workspace.hasSuffix("/") || workspace.hasSuffix("\\") ? String(workspace.dropLast()) : workspace
        return trimmed.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init) ?? trimmed
    }

    var platformLabel: String {
        [platform, arch].filter { !$0.isEmpty }.joined(separator: "/")
    }

    enum CodingKeys: String, CodingKey {
        case id, name, status, version, platform, arch, model, workspace, engines
        case lastSeenAt = "last_seen_at"
    }

    init(id: String, name: String, status: String, version: String = "", platform: String = "",
         arch: String = "", model: String = "", workspace: String = "", engines: [String] = [],
         lastSeenAt: Date? = nil) {
        self.id = id
        self.name = name
        self.status = status
        self.version = version
        self.platform = platform
        self.arch = arch
        self.model = model
        self.workspace = workspace
        self.engines = engines
        self.lastSeenAt = lastSeenAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = (try? c.decodeIfPresent(String.self, forKey: .name)) ?? ""
        status = (try? c.decodeIfPresent(String.self, forKey: .status)) ?? "offline"
        version = (try? c.decodeIfPresent(String.self, forKey: .version)) ?? ""
        platform = (try? c.decodeIfPresent(String.self, forKey: .platform)) ?? ""
        arch = (try? c.decodeIfPresent(String.self, forKey: .arch)) ?? ""
        model = (try? c.decodeIfPresent(String.self, forKey: .model)) ?? ""
        workspace = (try? c.decodeIfPresent(String.self, forKey: .workspace)) ?? ""
        engines = (try? c.decodeIfPresent([String].self, forKey: .engines)) ?? []
        let seen = (try? c.decodeIfPresent(Date.self, forKey: .lastSeenAt)) ?? nil
        // Go's zero time means "never".
        lastSeenAt = (seen?.timeIntervalSince1970 ?? 0) > 0 ? seen : nil
    }

    /// Online first, then by name, then by ID (the Hub's own order).
    static func sorted(_ workers: [HubWorker]) -> [HubWorker] {
        workers.sorted { a, b in
            if a.isOnline != b.isOnline { return a.isOnline }
            let byName = a.displayName.localizedCaseInsensitiveCompare(b.displayName)
            if byName != .orderedSame { return byName == .orderedAscending }
            return a.id < b.id
        }
    }
}

/// A model a session on a worker can be pinned to, from
/// `GET /api/account/nodes/{id}/models`.
nonisolated struct HubModel: Decodable, Identifiable, Hashable, Sendable {
    let id: String
    let label: String
    /// "Worker" (the worker's own model) or "Hub" (a Hub-hosted model).
    let source: String
    /// Why the model can't be used on this worker, if it can't.
    let disabledReason: String?

    var isEnabled: Bool { (disabledReason ?? "").isEmpty }
    var displayLabel: String { label.isEmpty ? id : label }
    var isHosted: Bool { source == "Hub" }

    enum CodingKeys: String, CodingKey {
        case id, label, source
        case disabledReason = "disabled"
    }

    init(id: String, label: String, source: String, disabledReason: String? = nil) {
        self.id = id
        self.label = label
        self.source = source
        self.disabledReason = disabledReason
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        label = (try? c.decodeIfPresent(String.self, forKey: .label)) ?? ""
        source = (try? c.decodeIfPresent(String.self, forKey: .source)) ?? ""
        let reason = (try? c.decodeIfPresent(String.self, forKey: .disabledReason)) ?? nil
        disabledReason = (reason?.isEmpty ?? true) ? nil : reason
    }
}

/// The response to `POST /auth/device/begin`.
nonisolated struct DeviceAuthorization: Decodable, Equatable, Sendable {
    let deviceCode: String
    let userCode: String
    let verificationURI: String
    let expiresIn: Int
    let interval: Int

    enum CodingKeys: String, CodingKey {
        case deviceCode = "device_code"
        case userCode = "user_code"
        case verificationURI = "verification_uri"
        case expiresIn = "expires_in"
        case interval
    }
}

/// One answer from `POST /auth/device/poll`.
nonisolated enum DevicePollResult: Equatable, Sendable {
    /// 202: the user hasn't approved yet.
    case pending
    /// 429: polling too fast; wait at least this long.
    case slowDown(TimeInterval)
    /// 200: approved. The credential is a long-lived secret.
    case approved(credential: String)
}
