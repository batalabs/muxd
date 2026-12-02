// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation
import Testing
@testable import MuxdMobile

@Suite("Hub address")
struct HubAddressTests {
    @Test func addsHTTPSAndStripsPath() throws {
        #expect(try HubAddress.normalize("hub.example.com").absoluteString == "https://hub.example.com")
        #expect(try HubAddress.normalize(" https://Hub.Example.com/auth/device?x=1 ").absoluteString == "https://hub.example.com")
        #expect(try HubAddress.normalize("localhost:8443").absoluteString == "https://localhost:8443")
        #expect(try HubAddress.normalize("https://hub.example.com:443").absoluteString == "https://hub.example.com")
    }

    @Test func refusesHTTPAndOtherSchemes() {
        #expect(throws: HubAddressError.insecure) { try HubAddress.normalize("http://hub.example.com") }
        #expect(throws: HubAddressError.invalid) { try HubAddress.normalize("ftp://hub.example.com") }
        #expect(throws: HubAddressError.empty) { try HubAddress.normalize("   ") }
        #expect(throws: HubAddressError.invalid) { try HubAddress.normalize("https://user:pw@hub.example.com") }
    }

    @Test func verificationPageMustBeOnTheHub() {
        let origin = URL(string: "https://hub.example.com")!
        #expect(HubSignInModel.verificationURL("https://hub.example.com/auth/device", origin: origin)?.absoluteString
                == "https://hub.example.com/auth/device")
        // Another host, or plain HTTP, falls back to the Hub's own page.
        #expect(HubSignInModel.verificationURL("https://evil.example/auth/device", origin: origin)?.absoluteString
                == "https://hub.example.com/auth/device")
        #expect(HubSignInModel.verificationURL("http://hub.example.com/auth/device", origin: origin)?.absoluteString
                == "https://hub.example.com/auth/device")
    }

    @Test func deviceLabelFitsTheHubLimit() {
        #expect(HubAccountClient.deviceLabel("  ") == "muxd for iOS")
        #expect(HubAccountClient.deviceLabel(String(repeating: "é", count: 100)).utf8.count <= 120)
    }
}

@Suite("Endpoints")
struct EndpointTests {
    @Test func hubPathsArePrefixedWithTheWorker() {
        let endpoint = MuxdEndpoint(origin: URL(string: "https://hub.example.com")!, workerID: "w-1", credential: "secret")
        #expect(endpoint.url(for: "/api/sessions/abc/events")?.absoluteString
                == "https://hub.example.com/api/account/nodes/w-1/api/sessions/abc/events")
        #expect(endpoint.url(for: "/api/sessions", queryItems: [URLQueryItem(name: "limit", value: "50")])?.absoluteString
                == "https://hub.example.com/api/account/nodes/w-1/api/sessions?limit=50")
        #expect(endpoint.bearer == "secret")
    }

    @Test func idsCannotEscapeTheirSegment() {
        #expect(MuxdEndpoint.pathSegment("../x") == "..%2Fx")
        #expect(MuxdEndpoint.pathSegment("..") == nil)
        #expect(MuxdEndpoint.pathSegment("a?b#c") == "a%3Fb%23c")
    }
}

@Suite("Error mapping")
struct ErrorMappingTests {
    @Test func hubStatusCodes() {
        #expect(MuxdError.from(status: 401, body: Data(), retryAfter: nil) == .signedOut)
        #expect(MuxdError.from(status: 403, body: Data(json: "Open the configured HTTPS Hub address"), retryAfter: nil) == .wrongHubAddress)
        #expect(MuxdError.from(status: 403, body: Data(json: "Only the owner and admins can turn on full-auto"), retryAfter: nil)
                == .serverError("Only the owner and admins can turn on full-auto"))
        #expect(MuxdError.from(status: 404, body: Data(json: "404 page not found\n"), retryAfter: nil, workerScoped: true) == .workerNotGranted)
        #expect(MuxdError.from(status: 503, body: Data(json: "Worker is offline or has not reported a workspace\n"), retryAfter: nil) == .workerOffline)
        #expect(MuxdError.from(status: 413, body: Data(json: "Message too large for the Hub (limit 20 MiB)\n"), retryAfter: nil)
                == .messageTooLarge("Message too large for the Hub (limit 20 MiB)"))
        #expect(MuxdError.from(status: 429, body: Data(json: "Too many"), retryAfter: "300")
                == .rateLimited(retryAfter: 300, message: "Too many"))
        #expect(MuxdError.from(status: 204, body: Data(), retryAfter: nil) == nil)
    }

    @Test func jsonReasonsAreRead() {
        // A worker's own JSON error, relayed by the Hub.
        let body = Data(json: #"{"error":"message too large (limit 20 MiB)"}"#)
        #expect(MuxdError.from(status: 413, body: body, retryAfter: nil) == .messageTooLarge("message too large (limit 20 MiB)"))
    }

    @Test func messagesUseProductWords() {
        let errors: [MuxdError] = [.signedOut, .wrongHubAddress, .workerNotGranted, .workerOffline, .messageTooLarge("")]
        for error in errors {
            let text = (error.errorDescription ?? "").lowercased()
            #expect(!text.contains("node"))
            #expect(!text.contains("daemon"))
        }
    }

    @Test func signInAnswersUseAppWording() {
        let hubAnswers = ["Invalid terminal name", "Could not verify terminal sign-in", "Could not create terminal sign-in",
                          "Too many pending terminal sign-ins from this address. Finish one or wait a few minutes."]
        for answer in hubAnswers {
            let text = MuxdError.serverMessage(from: Data(answer.utf8)).lowercased()
            #expect(!text.contains("terminal"))
            #expect(!text.isEmpty)
        }
    }

    @Test func htmlBodiesAreDropped() {
        let page = Data("<!DOCTYPE html>\n<html><body><h1>500 Internal Server Error</h1></body></html>".utf8)
        #expect(MuxdError.serverMessage(from: page) == "")
        #expect(MuxdError.from(status: 500, body: page, retryAfter: nil, fallback: "Couldn't load workers")
                == .serverError("Couldn't load workers. Try again in a moment."))
    }

    @Test func retryAfterParsing() {
        #expect(MuxdError.parseRetryAfter("5") == 5)
        #expect(MuxdError.parseRetryAfter(nil) == nil)
        #expect(MuxdError.parseRetryAfter("soon") == nil)
    }
}

@Suite("Hub account client", .serialized)
struct HubAccountClientTests {
    let origin = URL(string: "https://hub.example.com")!

    @Test func beginSendsLabelAndDecodes() async throws {
        StubURLProtocol.install { _ in
            .init(status: 201, body: Data(json: #"{"device_code":"dc","user_code":"ABCD-EFGH","verification_uri":"https://hub.example.com/auth/device","expires_in":300,"interval":5}"#))
        }
        let client = HubAccountClient(origin: origin, configuration: StubURLProtocol.configuration())
        let auth = try await client.beginSignIn(label: "muxd on iPhone")
        #expect(auth.userCode == "ABCD-EFGH")
        #expect(auth.interval == 5)
        let request = try #require(StubURLProtocol.requests.first)
        #expect(request.url?.absoluteString == "https://hub.example.com/auth/device/begin")
        #expect(request.httpMethod == "POST")
        #expect(request.value(forHTTPHeaderField: "Authorization") == nil)
        let body = try JSONDecoder().decode([String: String].self, from: request.httpBody ?? Data())
        #expect(body["label"] == "muxd on iPhone")
    }

    @Test func beginRateLimited() async {
        StubURLProtocol.install { _ in .init(status: 429, body: Data(json: "Too many pending terminal sign-ins"), headers: ["Retry-After": "300"]) }
        let client = HubAccountClient(origin: origin, configuration: StubURLProtocol.configuration())
        await #expect(throws: MuxdError.rateLimited(retryAfter: 300, message: "Too many sign-ins are waiting for approval on this Hub. Finish one, or wait a few minutes and try again.")) {
            _ = try await client.beginSignIn(label: "x")
        }
    }

    @Test func pollOutcomes() async throws {
        let client = HubAccountClient(origin: origin, configuration: StubURLProtocol.configuration())
        StubURLProtocol.install { _ in .init(status: 202) }
        #expect(try await client.poll(deviceCode: "dc") == .pending)
        StubURLProtocol.install { _ in .init(status: 429, headers: ["Retry-After": "10"]) }
        #expect(try await client.poll(deviceCode: "dc") == .slowDown(10))
        StubURLProtocol.install { _ in .init(status: 200, body: Data(json: #"{"credential":"long-secret"}"#)) }
        #expect(try await client.poll(deviceCode: "dc") == .approved(credential: "long-secret"))
        StubURLProtocol.install { _ in .init(status: 401) }
        await #expect(throws: DeviceSignInError.expired) { _ = try await client.poll(deviceCode: "dc") }
    }

    @Test func statusLogoutAndWorkersUseTheBearer() async throws {
        StubURLProtocol.install { request in
            switch request.url?.path {
            case "/auth/device/status", "/auth/device/logout":
                return .init(status: 204)
            case "/api/account/nodes":
                return .init(status: 200, body: Data(json: """
                [{"id":"b","name":"beta","host":"","port":0,"version":"1.2.0","status":"offline","registered_at":"2026-11-29T10:00:00.123Z","last_seen_at":"0001-01-01T00:00:00Z"},
                 {"id":"a","name":"alpha","host":"","port":0,"version":"1.2.0","status":"online","registered_at":"2026-11-29T10:00:00.123456789Z","last_seen_at":"2026-11-29T10:05:00Z","platform":"darwin","arch":"arm64","model":"claude-opus-5-5","workspace":"/Users/me/muxd","engines":["native"]}]
                """))
            default:
                return .init(status: 404)
            }
        }
        let client = HubAccountClient(origin: origin, configuration: StubURLProtocol.configuration())
        try await client.status(credential: "cred")
        try await client.logout(credential: "cred")
        let workers = HubWorker.sorted(try await client.listWorkers(credential: "cred"))
        #expect(workers.map(\.id) == ["a", "b"])
        #expect(workers[0].isAvailable)
        #expect(workers[0].workspaceName == "muxd")
        #expect(!workers[1].isAvailable)
        #expect(workers[1].lastSeenAt == nil)
        for request in StubURLProtocol.requests {
            #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer cred")
        }
    }

    @Test func signedOutAndRevoked() async {
        StubURLProtocol.install { _ in .init(status: 401) }
        let client = HubAccountClient(origin: origin, configuration: StubURLProtocol.configuration())
        await #expect(throws: MuxdError.signedOut) { try await client.status(credential: "cred") }
        await #expect(throws: MuxdError.signedOut) { _ = try await client.listWorkers(credential: "cred") }
        // Logging out an already revoked device is fine.
        await #expect(throws: Never.self) { try await client.logout(credential: "cred") }
    }

    @Test func modelsNotGranted() async throws {
        StubURLProtocol.install { request in
            if request.url?.path == "/api/account/nodes/w1/models" {
                return .init(status: 200, body: Data(json: #"[{"id":"m","label":"m","source":"Worker"},{"id":"h","label":"Hosted","source":"Hub","disabled":"Worker needs hosted inference support"}]"#))
            }
            return .init(status: 404, body: Data(json: "404 page not found"))
        }
        let client = HubAccountClient(origin: origin, configuration: StubURLProtocol.configuration())
        let models = try await client.listModels(workerID: "w1", credential: "c")
        #expect(models.map(\.isEnabled) == [true, false])
        await #expect(throws: MuxdError.workerNotGranted) { _ = try await client.listModels(workerID: "w2", credential: "c") }
    }
}

@Suite("Session client through a Hub", .serialized)
struct HubSessionClientTests {
    func client() -> MuxdClient {
        MuxdClient(
            endpoint: MuxdEndpoint(origin: URL(string: "https://hub.example.com")!, workerID: "w1", credential: "cred"),
            configuration: StubURLProtocol.configuration()
        )!
    }

    @Test func createSendsOnlyTheModel() async throws {
        StubURLProtocol.install { _ in .init(status: 200, body: Data(json: #"{"session_id":"11111111-2222-3333-4444-555555555555"}"#)) }
        let id = try await client().createSession(modelID: "claude-opus-5-5")
        #expect(id == "11111111-2222-3333-4444-555555555555")
        let request = try #require(StubURLProtocol.requests.first)
        #expect(request.url?.absoluteString == "https://hub.example.com/api/account/nodes/w1/api/sessions")
        let body = try JSONSerialization.jsonObject(with: request.httpBody ?? Data()) as? [String: String]
        #expect(body == ["model_id": "claude-opus-5-5"])
    }

    @Test func listDecodesHubSessions() async throws {
        StubURLProtocol.install { _ in
            .init(status: 200, body: Data(json: #"[{"id":"s1","project_path":"/w","title":"Dispatched from mac: fix","model":"m","total_tokens":0,"input_tokens":0,"output_tokens":0,"message_count":0,"starred":false,"created_at":"2026-11-29T10:00:00.5Z","updated_at":"2026-11-29T10:01:00.25Z"}]"#))
        }
        let sessions = try await client().listSessions(limit: 50)
        #expect(sessions.first?.title == "Dispatched from mac: fix")
        #expect(StubURLProtocol.requests.first?.url?.query == "limit=50")
    }

    @Test func permissionsBody() async throws {
        StubURLProtocol.install { _ in .init(status: 200, body: Data(json: #"{"status":"ok","mode":"accept-edits"}"#)) }
        try await client().setSessionPermissions(sessionID: "s1", mode: "accept-edits")
        let request = try #require(StubURLProtocol.requests.first)
        #expect(request.url?.path == "/api/account/nodes/w1/api/sessions/s1/permissions")
        #expect(try JSONDecoder().decode([String: String].self, from: request.httpBody ?? Data()) == ["mode": "accept-edits"])
    }

    @Test func offlineAndGone() async {
        StubURLProtocol.install { _ in .init(status: 503, body: Data(json: "Worker is offline or has not reported a workspace")) }
        await #expect(throws: MuxdError.workerOffline) { _ = try await client().getMessages(sessionID: "s1") }
        StubURLProtocol.install { _ in .init(status: 404, body: Data(json: "404 page not found")) }
        await #expect(throws: MuxdError.workerNotGranted) { _ = try await client().listSessions() }
    }

}

@Suite("Device sign-in flow", .serialized)
@MainActor
struct HubSignInModelTests {
    @Test func pollsUntilApprovedAndSlowsDown() async throws {
        var polls = 0
        StubURLProtocol.install { request in
            if request.url?.path == "/auth/device/begin" {
                return .init(status: 201, body: Data(json: #"{"device_code":"dc","user_code":"ABCD-EFGH","verification_uri":"https://localhost:8443/auth/device","expires_in":300,"interval":5}"#))
            }
            polls += 1
            switch polls {
            case 1: return .init(status: 202)
            case 2: return .init(status: 429, headers: ["Retry-After": "9"])
            default: return .init(status: 200, body: Data(json: #"{"credential":"secret"}"#))
            }
        }
        var waits: [TimeInterval] = []
        let model = HubSignInModel(
            address: "localhost:8443",
            deviceLabel: "test",
            makeClient: { HubAccountClient(origin: $0, configuration: StubURLProtocol.configuration()) },
            sleep: { waits.append($0) }
        )
        var approved: (URL, String)?
        model.onApproved = { origin, credential in approved = (origin, credential) }
        model.start()
        for _ in 0..<200 where approved == nil { await Task.yield(); try await Task.sleep(nanoseconds: 5_000_000) }
        #expect(approved?.0.absoluteString == "https://localhost:8443")
        #expect(approved?.1 == "secret")
        #expect(model.phase == .approved)
        #expect(waits == [5, 5, 9])
    }

    @Test func expiredCode() async throws {
        StubURLProtocol.install { request in
            if request.url?.path == "/auth/device/begin" {
                return .init(status: 201, body: Data(json: #"{"device_code":"dc","user_code":"X","verification_uri":"","expires_in":300,"interval":1}"#))
            }
            return .init(status: 401)
        }
        let model = HubSignInModel(
            address: "hub.example.com", deviceLabel: "t",
            makeClient: { HubAccountClient(origin: $0, configuration: StubURLProtocol.configuration()) },
            sleep: { _ in }
        )
        model.start()
        for _ in 0..<200 where model.phase != .expired { try await Task.sleep(nanoseconds: 5_000_000) }
        #expect(model.phase == .expired)
    }

    @Test func refusesHTTP() {
        let model = HubSignInModel(address: "http://hub.example.com", deviceLabel: "t")
        model.start()
        #expect(model.phase == .enterAddress)
        #expect(model.message == HubAddressError.insecure.localizedDescription)
    }
}
