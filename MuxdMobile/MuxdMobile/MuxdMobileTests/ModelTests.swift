// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation
import Testing
@testable import MuxdMobile

@Suite("Connections")
struct ConnectionInfoTests {
    @Test func hubConnectionsRoundTrip() throws {
        let info = ConnectionInfo(hubOrigin: URL(string: "https://localhost:8443")!)
        #expect(info.addressDisplay == "localhost:8443")
        let encoded = String(decoding: try JSONEncoder().encode(info), as: UTF8.self)
        #expect(!encoded.contains("token"))
        #expect(!encoded.contains("credential"))
        let round = try JSONDecoder().decode(StoredConnection.self, from: Data(encoded.utf8)).hubConnection
        #expect(round?.hubOrigin?.absoluteString == "https://localhost:8443")
        #expect(round?.id == info.id)
    }

    @Test func oldSavedDataNeverFailsToDecode() throws {
        // Saved by older versions: a direct worker (QR), an old Hub-token
        // connection (also host/port/token), a Hub, and junk.
        let json = Data(json: """
        [{"id":"w1","host":"10.0.0.2","port":4096,"token":"worker-token","name":"Mac"},
         {"id":"w2","host":"hub.lan","port":4097,"token":"old-hub-token","name":"Old Hub","kind":"worker","legacy_hub":true},
         {"id":"h1","host":"192.168.1.10","port":4097,"token":"","name":"Hub","kind":"hub","hub_url":"https://192.168.1.10:4097"},
         {"unexpected":true}, {"id":5,"hub_url":42}]
        """)
        let entries = try JSONDecoder().decode([StoredConnection].self, from: json)
        #expect(entries.count == 5)
        let hubs = entries.compactMap(\.hubConnection)
        #expect(hubs.map(\.id) == ["h1"])
        #expect(hubs.first?.name == "Hub")
    }
}

@Suite("Worker connection removal", .serialized)
@MainActor
struct WorkerMigrationTests {
    /// Runs body with the app's saved-connection Keychain items set aside,
    /// then puts them back.
    func withCleanKeychain(_ body: () -> Void) {
        let keys = ["saved_connections", "connection_info", "active_connection_id"]
        let saved = keys.map { KeychainHelper.loadData(forKey: $0) }
        let notice = UserDefaults.standard.object(forKey: AppState.workerRemovalNoticeKey)
        keys.forEach { KeychainHelper.deleteData(forKey: $0) }
        defer {
            for (key, data) in zip(keys, saved) {
                KeychainHelper.deleteData(forKey: key)
                if let data { KeychainHelper.saveData(data, forKey: key) }
            }
            UserDefaults.standard.set(notice, forKey: AppState.workerRemovalNoticeKey)
        }
        UserDefaults.standard.removeObject(forKey: AppState.workerRemovalNoticeKey)
        body()
    }

    @Test func removesWorkerEntriesAndTheirTokens() throws {
        withCleanKeychain {
            let list = Data(json: """
            [{"id":"w1","host":"10.0.0.2","port":4096,"token":"worker-token-1","name":"Mac"},
             {"id":"h1","name":"Hub","kind":"hub","hub_url":"https://192.168.1.10:4097"}]
            """)
            KeychainHelper.saveData(list, forKey: "saved_connections")
            KeychainHelper.saveData(Data(json: #"{"host":"10.0.0.3","port":4096,"token":"worker-token-2"}"#), forKey: "connection_info")
            KeychainHelper.saveData(Data("w1".utf8), forKey: "active_connection_id")

            #expect(KeychainHelper.migrateSavedConnections() == 2)

            let stored = String(decoding: KeychainHelper.loadData(forKey: "saved_connections") ?? Data(), as: UTF8.self)
            #expect(!stored.contains("worker-token"))
            #expect(!stored.contains("10.0.0.2"))
            #expect(KeychainHelper.loadData(forKey: "connection_info") == nil)
            #expect(KeychainHelper.loadActiveConnectionID() == nil)
            #expect(KeychainHelper.loadConnections().map(\.id) == ["h1"])
            // Nothing left to migrate.
            #expect(KeychainHelper.migrateSavedConnections() == 0)
        }
    }

    @Test func unreadableSavedDataIsRemoved() throws {
        withCleanKeychain {
            KeychainHelper.saveData(Data("not json".utf8), forKey: "saved_connections")
            #expect(KeychainHelper.migrateSavedConnections() == 1)
            #expect(KeychainHelper.loadData(forKey: "saved_connections") == nil)
            #expect(KeychainHelper.loadConnections().isEmpty)
        }
    }

    @Test func noticeShowsOnceAfterMigration() throws {
        withCleanKeychain {
            KeychainHelper.saveData(Data(json: #"[{"id":"w1","host":"h","port":1,"token":"t"}]"#), forKey: "saved_connections")
            let first = AppState()
            #expect(first.showWorkerRemovalNotice)
            #expect(first.savedConnections.isEmpty)
            // Not dismissed yet (e.g. the app quit): still pending on the next launch.
            #expect(AppState().showWorkerRemovalNotice)
            first.dismissWorkerRemovalNotice()
            #expect(!AppState().showWorkerRemovalNotice)
        }
    }

    @Test func freshInstallShowsNoNotice() throws {
        withCleanKeychain {
            let state = AppState()
            #expect(!state.showWorkerRemovalNotice)
            #expect(state.savedConnections.isEmpty)
        }
    }
}

@Suite("Keychain", .serialized)
@MainActor
struct KeychainTests {
    @Test func credentialRoundTripAndRemoval() {
        let id = "test-\(UUID().uuidString)"
        #expect(HubCredentialStore.save("secret", connectionID: id))
        #expect(HubCredentialStore.load(connectionID: id) == "secret")
        HubCredentialStore.delete(connectionID: id)
        #expect(HubCredentialStore.load(connectionID: id) == nil)
    }

    @Test func removingAConnectionDeletesItsCredential() {
        let info = ConnectionInfo(hubOrigin: URL(string: "https://hub.test")!)
        KeychainHelper.addConnection(info)
        HubCredentialStore.save("secret", connectionID: info.id)
        KeychainHelper.removeConnection(id: info.id)
        #expect(HubCredentialStore.load(connectionID: info.id) == nil)
        #expect(!KeychainHelper.loadConnections().contains(info))
    }

    @Test func credentialIsNotInUserDefaults() {
        let id = "test-\(UUID().uuidString)"
        HubCredentialStore.save("very-secret-value", connectionID: id)
        defer { HubCredentialStore.delete(connectionID: id) }
        let dump = UserDefaults.standard.dictionaryRepresentation().description
        #expect(!dump.contains("very-secret-value"))
    }
}

@Suite("Approval prompts")
struct PermissionRequestTests {
    @Test func editPromptOffersSessionApproval() throws {
        let prompt = "[Permission required] Allow file_edit?\n  path: main.go\n  old_string: foo: bar\n\nReply allow/deny. Shortcuts: a = allow, d = deny."
        let request = try #require(PermissionRequest(prompt: prompt))
        #expect(request.tool == "file_edit")
        #expect(request.title == "Edit file?")
        #expect(request.field("path") == "main.go")
        #expect(request.field("old_string") == "foo: bar")
        #expect(request.choices == [.allow, .allowEditsForSession, .deny])
        #expect(PermissionChoice.allowEditsForSession.label == "Yes, and don't ask again for edits in this session")
        #expect(PermissionChoice.allowEditsForSession.answer == "allow")
    }

    @Test func commandPromptHasNoSessionApproval() throws {
        let request = try #require(PermissionRequest(prompt: "[Permission required] Allow bash?\n  command: ls -la\n\nReply allow/deny."))
        #expect(request.title == "Run command?")
        #expect(request.choices == [.allow, .deny])
    }

    @Test func plainQuestionsAreNotApprovals() {
        #expect(PermissionRequest(prompt: "Which branch should I use?") == nil)
    }
}

@Suite("Links and parsing")
struct ParsingTests {
    @Test func onlyWebLinks() {
        #expect(LinkPolicy.allowedURL(from: "https://muxd.sh/docs") != nil)
        #expect(LinkPolicy.allowedURL(from: "http://example.com") != nil)
        for bad in ["javascript:alert(1)", "file:///etc/passwd", "tel:123", "muxd://x", "data:text/html,hi", "https://"] {
            #expect(LinkPolicy.allowedURL(from: bad) == nil, "\(bad)")
        }
    }

    @Test func goTimestamps() {
        #expect(MuxdJSON.parseDate("2026-11-29T10:00:00Z") != nil)
        #expect(MuxdJSON.parseDate("2026-11-29T10:00:00.123Z") != nil)
        #expect(MuxdJSON.parseDate("2026-11-29T10:00:00.123456789+01:00") != nil)
        #expect(MuxdJSON.parseDate("yesterday") == nil)
    }

    @Test func sseBlocks() {
        let event = SSEClient.parseEventBlock("event: delta\ndata: {\"text\":\"hi\"}")
        #expect(event?.type == .delta)
        #expect(event?.deltaText == "hi")
        let crlf = SSEClient.parseEventBlock("event:ask_user\r\ndata:{\"ask_id\":\"a\",\"prompt\":\"p\"}\r")
        #expect(crlf?.askID == "a")
    }
}
