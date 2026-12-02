// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation
import Testing
@testable import MuxdMobile

/// Sends a response and one keepalive, then stays silent and never finishes,
/// like a worker whose connection died without closing.
final class HangingStubProtocol: URLProtocol, @unchecked Sendable {
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: "HTTP/1.1",
                                       headerFields: ["Content-Type": "text/event-stream"])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(": keepalive\n\n".utf8))
    }
    override func stopLoading() {}
}

let testEndpoint = MuxdEndpoint(origin: URL(string: "https://hub.example.com")!, workerID: "w1", credential: "cred")

/// Runs one stream and waits for how it ended.
@MainActor
func streamOutcome(_ client: SSEClient, start: (SSEClient) -> Void) async -> (events: [SSEEvent], error: Error?) {
    var events: [SSEEvent] = []
    let error: Error? = await withCheckedContinuation { continuation in
        var resumed = false
        client.onEvent = { event in Task { @MainActor in events.append(event) } }
        client.onComplete = { Task { @MainActor in if !resumed { resumed = true; continuation.resume(returning: nil) } } }
        client.onError = { error in Task { @MainActor in if !resumed { resumed = true; continuation.resume(returning: error) } } }
        start(client)
    }
    // Let queued event callbacks land.
    for _ in 0..<5 { await Task.yield() }
    return (events, error)
}

@Suite("Turn streams", .serialized)
@MainActor
struct TurnStreamTests {
    @Test func finishedTurnEndsWithDone() async {
        StubURLProtocol.install { _ in
            .init(status: 200, body: Data("event: delta\ndata: {\"text\":\"hi\"}\n\n: keepalive\n\nevent: turn_done\ndata: {}\n\nevent: done\ndata: {\"status\":\"complete\"}\n\n".utf8))
        }
        let client = SSEClient(endpoint: testEndpoint, configuration: StubURLProtocol.configuration())!
        let result = await streamOutcome(client) { $0.submit(sessionID: "s1", text: "hello") }
        #expect(result.error == nil)
        #expect(result.events.map(\.type) == [.delta, .turnDone, .done])
    }

    @Test func streamWithoutDoneIsInterrupted() async {
        StubURLProtocol.install { _ in
            .init(status: 200, body: Data("event: delta\ndata: {\"text\":\"partial\"}\n\n: keepalive\n\n".utf8))
        }
        let client = SSEClient(endpoint: testEndpoint, configuration: StubURLProtocol.configuration())!
        let result = await streamOutcome(client) { $0.subscribe(sessionID: "s1") }
        #expect(result.error as? MuxdError == .turnInterrupted)
        #expect(MuxdError.turnInterrupted.localizedDescription.contains("send your message again"))
    }

    @Test func silenceAfterKeepaliveIsADeadConnection() async {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [HangingStubProtocol.self]
        let client = SSEClient(endpoint: testEndpoint, configuration: config)!
        client.silenceLimit = 0.3
        client.watchdogInterval = 0.05
        let started = Date()
        let result = await streamOutcome(client) { $0.subscribe(sessionID: "s1") }
        #expect(result.error as? MuxdError == .turnInterrupted)
        #expect(Date().timeIntervalSince(started) < 5)
    }

    @Test func busySubmitIsRecognised() async {
        StubURLProtocol.install { _ in
            .init(status: 409, body: Data(#"{"error":"another submission is active for this session"}"#.utf8))
        }
        let client = SSEClient(endpoint: testEndpoint, configuration: StubURLProtocol.configuration())!
        let result = await streamOutcome(client) { $0.submit(sessionID: "s1", text: "again") }
        #expect((result.error as? MuxdError)?.isSessionBusy == true)
    }

    @Test func outcomeRules() {
        let lost = NSError(domain: NSURLErrorDomain, code: NSURLErrorNetworkConnectionLost)
        func isInterrupted(_ outcome: SSEClient.Outcome) -> Bool {
            if case .failed(let error) = outcome { return error as? MuxdError == .turnInterrupted }
            return false
        }
        #expect(isInterrupted(SSEClient.outcome(trustError: nil, status: nil, body: Data(), retryAfter: nil, error: nil, sawTurnEnd: false, closedForSilence: false)))
        #expect(isInterrupted(SSEClient.outcome(trustError: nil, status: nil, body: Data(), retryAfter: nil, error: lost, sawTurnEnd: false, closedForSilence: false)))
        #expect(isInterrupted(SSEClient.outcome(trustError: nil, status: nil, body: Data(), retryAfter: nil, error: nil, sawTurnEnd: true, closedForSilence: true)))
        if case .finished = SSEClient.outcome(trustError: nil, status: nil, body: Data(), retryAfter: nil, error: nil, sawTurnEnd: true, closedForSilence: false) {} else {
            Issue.record("a stream that ended after done should finish")
        }
    }

    @Test func commentsAreIgnored() {
        #expect(SSEClient.isKeepAlive(": keepalive"))
        #expect(!SSEClient.isKeepAlive("event: delta\ndata: {}"))
        #expect(SSEClient.parseEventBlock(": keepalive") == nil)
        #expect(SSEClient.parseEventBlock(": note\nevent: delta\ndata: {\"text\":\"x\"}")?.deltaText == "x")
    }

    @Test func pipelineProgressParses() {
        let block = #"event: pipeline_progress"# + "\n" + #"data: {"tasks":[{"id":"t1","description":"Read the docs","status":"running","activity":"file_read README.md","elapsed_ms":4200},{"id":"t2","description":"Write tests","status":"pending","elapsed_ms":0,"depends_on":["t1"]},{"id":"t3","description":"Lint","status":"timed_out","elapsed_ms":60000,"error":"took too long"}]}"#
        let event = SSEClient.parseEventBlock(block)
        #expect(event?.type == .pipelineProgress)
        let tasks = event?.pipelineTasks ?? []
        #expect(tasks.map(\.id) == ["t1", "t2", "t3"])
        #expect(tasks[0].activity == "file_read README.md")
        #expect(tasks[1].dependsOn == ["t1"])
        #expect(tasks[2].isFinished && tasks[2].error == "took too long")
        #expect(PipelineTasksView.elapsed(4200) == "4s")
        #expect(PipelineTasksView.elapsed(61000) == "1m 01s")
        // Unknown events are skipped safely.
        #expect(SSEClient.parseEventBlock("event: something_new\ndata: {}") == nil)
    }
}

@Suite("Cancel and resend", .serialized)
@MainActor
struct CancelResendTests {
    @Test func cancelReportsStopping() async throws {
        let client = MuxdClient(endpoint: testEndpoint, configuration: StubURLProtocol.configuration())!
        StubURLProtocol.install { _ in .init(status: 200, body: Data(#"{"status":"stopping"}"#.utf8)) }
        #expect(try await client.cancel(sessionID: "s1") == .stopping)
        StubURLProtocol.install { _ in .init(status: 200, body: Data(#"{"status":"canceled"}"#.utf8)) }
        #expect(try await client.cancel(sessionID: "s1") == .canceled)
        #expect(StubURLProtocol.requests.last?.url?.path == "/api/account/nodes/w1/api/sessions/s1/cancel")
    }

    @Test func sendRetriesWhileThePreviousTurnStops() async throws {
        var submits = 0
        StubURLProtocol.install { _ in
            submits += 1
            if submits < 3 {
                return .init(status: 409, body: Data(#"{"error":"another submission is active for this session"}"#.utf8))
            }
            return .init(status: 200, body: Data("event: turn_done\ndata: {}\n\nevent: done\ndata: {\"status\":\"complete\"}\n\n".utf8))
        }
        let model = ChatViewModel(sessionID: "s1")
        model.sseClient = SSEClient(endpoint: testEndpoint, configuration: StubURLProtocol.configuration())
        model.busyRetryDelay = 0.05
        model.submit(text: "after cancel")
        for _ in 0..<200 where model.isStreaming { try await Task.sleep(nanoseconds: 10_000_000) }
        #expect(submits == 3)
        #expect(model.error == nil)
        #expect(!model.isStreaming)
    }

    @Test func sendGivesUpAfterTheRetryWindow() async throws {
        StubURLProtocol.install { _ in
            .init(status: 409, body: Data(#"{"error":"another submission is active for this session"}"#.utf8))
        }
        let model = ChatViewModel(sessionID: "s1")
        model.sseClient = SSEClient(endpoint: testEndpoint, configuration: StubURLProtocol.configuration())
        model.busyRetryDelay = 0.05
        model.busyRetryWindow = 0.3
        model.submit(text: "too soon")
        for _ in 0..<300 where model.isStreaming { try await Task.sleep(nanoseconds: 10_000_000) }
        #expect(!model.isStreaming)
        #expect(model.error?.localizedDescription.contains("send again") == true)
        // The message wasn't accepted, so it isn't left in the transcript.
        #expect(model.visibleMessages.isEmpty)
    }

    @Test func interruptedTurnShowsTheMessage() async throws {
        StubURLProtocol.install { _ in .init(status: 200, body: Data("event: delta\ndata: {\"text\":\"half\"}\n\n".utf8)) }
        let model = ChatViewModel(sessionID: "s1")
        model.sseClient = SSEClient(endpoint: testEndpoint, configuration: StubURLProtocol.configuration())
        model.submit(text: "long job")
        for _ in 0..<200 where model.isStreaming { try await Task.sleep(nanoseconds: 10_000_000) }
        #expect(!model.isStreaming)
        #expect(model.error as? MuxdError == .turnInterrupted)
    }
}

@Suite("Approvals and permission modes")
struct ApprovalTests {
    @Test func mcpPromptRendersGenerically() throws {
        let prompt = "[Permission required] Allow mcp__github__create_issue?\n  server: github\n  tool: create_issue\n  input: {\"body\":\"see: logs\",\"title\":\"Crash\"}…\n\nReply allow/deny. Shortcuts: a = allow, d = deny."
        let request = try #require(PermissionRequest(prompt: prompt))
        #expect(request.title == "Allow create_issue from github?")
        #expect(request.fields.map(\.key) == ["server", "tool", "input"])
        #expect(request.field("input") == "{\"body\":\"see: logs\",\"title\":\"Crash\"}…")
        #expect(request.choices == [.allow, .deny])
        #expect(PermissionRequest.displayName("mcp__github__create_issue") == "github: create issue")
    }

    @Test func customToolPromptKeepsUnknownKeys() throws {
        let request = try #require(PermissionRequest(prompt: "[Permission required] Allow deploy_site?\n  target: staging\n  input: {\"x\":1}\n\nReply allow/deny."))
        #expect(request.title == "Allow deploy site?")
        #expect(request.fields.map(\.key) == ["target", "input"])
    }

    @Test func modeCycleSkipsFullAutoAfterRefusal() {
        #expect(ChatViewModel.nextPermissionMode("ask", skipFullAuto: false) == "accept-edits")
        #expect(ChatViewModel.nextPermissionMode("accept-edits", skipFullAuto: false) == "full-auto")
        #expect(ChatViewModel.nextPermissionMode("full-auto", skipFullAuto: false) == "ask")
        #expect(ChatViewModel.nextPermissionMode("accept-edits", skipFullAuto: true) == "ask")
    }

    @Test func hubMessagesForModesAndExpiredGrants() {
        let refused = "Only the Hub owner or an admin can turn on full auto on a shared worker. Use accept-edits, or ask an admin."
        #expect(MuxdError.from(status: 403, body: Data(refused.utf8), retryAfter: nil) == .serverError(refused))
        let expired = "the Hub refused this hosted model call: the turn's permission to use the model expired or was withdrawn; send the message again"
        // A normal turn error, not "model removed".
        #expect(!MuxdError.isModelUnavailable(expired))
    }
}

@Suite("Session model name")
struct SessionModelNameTests {
    @Test func hostedSessionModelMatchesTheListedModel() {
        let hosted = HubModel(id: "ec014d0a-7801-4e79-b860-1bfa44bb9bbb", label: "GLM 4.6", source: "Hub")
        let own = HubModel(id: "claude-sonnet-4-6", label: "Claude Sonnet 4.6", source: "Worker")
        #expect(ChatView.isModel(hosted, id: "hub:ec014d0a-7801-4e79-b860-1bfa44bb9bbb"))
        #expect(ChatView.isModel(own, id: "claude-sonnet-4-6"))
        #expect(!ChatView.isModel(own, id: "hub:claude-sonnet-4-6"))
    }
}

@Suite("Hub names")
struct HubNameTests {
    @Test func newHubIsNamedAfterItsHostWithoutPort() throws {
        let origin = try HubAddress.normalize("https://192.168.207.180:4097")
        #expect(ConnectionInfo(hubOrigin: origin).name == "192.168.207.180")
        #expect(ConnectionInfo(hubOrigin: origin).addressDisplay == "192.168.207.180:4097")
        // An old default name (the full address) becomes the host; a name the user chose stays.
        #expect(ConnectionInfo(hubOrigin: origin, name: "192.168.207.180:4097").name == "192.168.207.180")
        #expect(ConnectionInfo(hubOrigin: origin, name: "Home Hub").name == "Home Hub")
    }
}
