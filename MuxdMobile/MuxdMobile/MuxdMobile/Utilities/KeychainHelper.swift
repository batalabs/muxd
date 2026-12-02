// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation
import Security

enum KeychainHelper {
    private static let service = "com.muxd.mobile"
    private static let connectionsKey = "saved_connections"
    private static let activeConnectionKey = "active_connection_id"
    private static let legacyConnectionKey = "connection_info"

    // MARK: - Multiple Connections

    static func saveConnections(_ connections: [ConnectionInfo]) {
        guard let data = try? JSONEncoder().encode(connections) else { return }
        saveData(data, forKey: connectionsKey)
    }

    /// The saved Hubs. Entries that aren't a Hub are skipped here and
    /// deleted by `migrateSavedConnections()`.
    static func loadConnections() -> [ConnectionInfo] {
        guard let data = loadData(forKey: connectionsKey),
              let entries = try? JSONDecoder().decode([StoredConnection].self, from: data) else {
            return []
        }
        return entries.compactMap(\.hubConnection)
    }

    /// Removes direct worker connections saved by older app versions (the
    /// retired QR pairing): their entries in the saved list, which held the
    /// worker's token, and the even older single-connection item. Saved
    /// data that can't be read is removed too. Returns how many were removed.
    @discardableResult
    static func migrateSavedConnections() -> Int {
        var removed = 0
        var hubs: [ConnectionInfo] = []
        if let data = loadData(forKey: connectionsKey) {
            if let entries = try? JSONDecoder().decode([StoredConnection].self, from: data) {
                hubs = entries.compactMap(\.hubConnection)
                removed += entries.count - hubs.count
                if entries.count != hubs.count { saveConnections(hubs) }
            } else {
                deleteData(forKey: connectionsKey)
                removed += 1
            }
        }
        if loadData(forKey: legacyConnectionKey) != nil {
            deleteData(forKey: legacyConnectionKey)
            removed += 1
        }
        if let active = loadActiveConnectionID(), !hubs.contains(where: { $0.id == active }) {
            deleteActiveConnectionID()
        }
        return removed
    }

    static func addConnection(_ connection: ConnectionInfo) {
        var connections = loadConnections()
        connections.removeAll { $0.id == connection.id }
        connections.insert(connection, at: 0)
        saveConnections(connections)
    }

    static func removeConnection(id: String) {
        var connections = loadConnections()
        connections.removeAll { $0.id == id }
        saveConnections(connections)
        HubCredentialStore.delete(connectionID: id)

        if loadActiveConnectionID() == id {
            deleteActiveConnectionID()
        }
    }

    static func updateConnectionName(id: String, name: String) {
        var connections = loadConnections()
        if let index = connections.firstIndex(where: { $0.id == id }) {
            connections[index].name = name
            saveConnections(connections)
        }
    }

    /// Replaces a saved connection in place, keeping the list order.
    static func updateConnection(_ connection: ConnectionInfo) {
        var connections = loadConnections()
        if let index = connections.firstIndex(where: { $0.id == connection.id }) {
            connections[index] = connection
            saveConnections(connections)
        }
    }

    // MARK: - Active Connection

    static func saveActiveConnectionID(_ id: String) {
        guard let data = id.data(using: .utf8) else { return }
        saveData(data, forKey: activeConnectionKey)
    }

    static func loadActiveConnectionID() -> String? {
        guard let data = loadData(forKey: activeConnectionKey),
              let id = String(data: data, encoding: .utf8) else {
            return nil
        }
        return id
    }

    static func deleteActiveConnectionID() {
        deleteData(forKey: activeConnectionKey)
    }

    // MARK: - Active Connection Helpers

    static func save(connectionInfo: ConnectionInfo) {
        addConnection(connectionInfo)
        saveActiveConnectionID(connectionInfo.id)
    }

    static func loadConnectionInfo() -> ConnectionInfo? {
        // Only restore if there's an explicit active connection ID
        guard let activeID = loadActiveConnectionID(),
              let connection = loadConnections().first(where: { $0.id == activeID }) else {
            return nil
        }
        return connection
    }

    static func deleteConnectionInfo() {
        deleteActiveConnectionID()
    }

    // MARK: - Generic Items

    @discardableResult
    static func saveData(_ data: Data, forKey key: String) -> Bool {
        let deleteQuery: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key
        ]
        SecItemDelete(deleteQuery as CFDictionary)

        let addQuery: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key,
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        ]
        return SecItemAdd(addQuery as CFDictionary, nil) == errSecSuccess
    }

    static func loadData(forKey key: String) -> Data? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne
        ]

        var result: AnyObject?
        let status = SecItemCopyMatching(query as CFDictionary, &result)

        guard status == errSecSuccess, let data = result as? Data else {
            return nil
        }
        return data
    }

    static func deleteData(forKey key: String) {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key
        ]
        SecItemDelete(query as CFDictionary)
    }
}


/// The Hub sign-in credential for each Hub connection, one Keychain item per
/// connection. It is a long-lived, password-equivalent secret: it lives only
/// in the Keychain (this device only, available while unlocked), is never
/// written to UserDefaults or the saved-connections list, and is never logged.
enum HubCredentialStore {
    private static func key(_ connectionID: String) -> String { "hub_credential.\(connectionID)" }

    @discardableResult
    static func save(_ credential: String, connectionID: String) -> Bool {
        guard let data = credential.data(using: .utf8) else { return false }
        return KeychainHelper.saveData(data, forKey: key(connectionID))
    }

    static func load(connectionID: String) -> String? {
        guard let data = KeychainHelper.loadData(forKey: key(connectionID)),
              let credential = String(data: data, encoding: .utf8),
              !credential.isEmpty else {
            return nil
        }
        return credential
    }

    static func delete(connectionID: String) {
        KeychainHelper.deleteData(forKey: key(connectionID))
    }
}
