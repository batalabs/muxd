// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation

/// A saved Hub, signed in with a user account. The sign-in credential is in
/// its own Keychain item (`HubCredentialStore`), never in this struct.
nonisolated struct ConnectionInfo: Codable, Equatable, Sendable, Identifiable, Hashable {
    let id: String
    var name: String
    /// The Hub's origin (scheme, host, port).
    let hubURL: String

    init(id: String = UUID().uuidString, hubOrigin: URL, name: String? = nil) {
        self.id = id
        self.hubURL = hubOrigin.absoluteString
        // Older versions named a Hub after its full address; those names become the plain host.
        if let name, !name.isEmpty, name != HubAddress.display(hubOrigin) {
            self.name = name
        } else {
            self.name = HubAddress.defaultName(hubOrigin)
        }
    }

    var hubOrigin: URL? { URL(string: hubURL) }

    /// The Hub's address as shown, e.g. "192.168.1.10:4097".
    var addressDisplay: String {
        hubOrigin.map(HubAddress.display) ?? hubURL
    }

    enum CodingKeys: String, CodingKey {
        case id, name
        case hubURL = "hub_url"
    }

    func hash(into hasher: inout Hasher) {
        hasher.combine(id)
    }

    static func == (lhs: ConnectionInfo, rhs: ConnectionInfo) -> Bool {
        lhs.id == rhs.id
    }
}

/// One entry of the saved-connections list as older app versions may have
/// written it. Every field is optional so no saved data can fail to decode:
/// entries that aren't a Hub (direct worker connections from the retired
/// QR pairing, including old Hub-token ones) are dropped by
/// `KeychainHelper.migrateSavedConnections()`.
nonisolated struct StoredConnection: Decodable {
    let id: String?
    let name: String?
    let kind: String?
    let hubURL: String?

    enum CodingKeys: String, CodingKey {
        case id, name, kind
        case hubURL = "hub_url"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try? c.decodeIfPresent(String.self, forKey: .id)
        name = try? c.decodeIfPresent(String.self, forKey: .name)
        kind = try? c.decodeIfPresent(String.self, forKey: .kind)
        hubURL = try? c.decodeIfPresent(String.self, forKey: .hubURL)
    }

    /// The Hub connection this entry describes, or nil for anything else.
    var hubConnection: ConnectionInfo? {
        guard kind == nil || kind == "hub", let id, !id.isEmpty,
              let hubURL, let origin = try? HubAddress.normalize(hubURL) else { return nil }
        return ConnectionInfo(id: id, hubOrigin: origin, name: name)
    }
}
