// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation
import os

/// Talks to one worker's sessions through the Hub's account API
/// (`/api/account/nodes/{id}/api/sessions/...`). Only the routes the Hub
/// forwards are here; a worker's settings are managed on that worker.
actor MuxdClient {
    nonisolated let endpoint: MuxdEndpoint
    private let session: URLSession
    /// Certificate pinning and redirect refusal for every request.
    private let trust: HubTrustDelegate
    private let logger = Logger(subsystem: "com.muxd.mobile", category: "MuxdClient")

    init?(endpoint: MuxdEndpoint, configuration: URLSessionConfiguration? = nil) {
        guard endpoint.baseURL != nil else { return nil }
        self.endpoint = endpoint
        let config = configuration ?? .ephemeral
        config.timeoutIntervalForRequest = 30
        config.urlCache = nil
        config.httpCookieStorage = nil
        let trust = HubTrustDelegate(origin: endpoint.origin)
        self.trust = trust
        self.session = URLSession(configuration: config, delegate: trust, delegateQueue: nil)
    }

    deinit {
        session.finishTasksAndInvalidate()
    }

    // MARK: - Requests

    private func makeRequest(
        method: String,
        path: String,
        body: Data? = nil,
        queryItems: [URLQueryItem]? = nil
    ) throws -> URLRequest {
        guard let url = endpoint.url(for: path, queryItems: queryItems) else {
            throw MuxdError.invalidResponse
        }
        // Path only; the credential is a header and never logged.
        logger.debug("\(method, privacy: .public) \(url.path, privacy: .private)")

        var request = URLRequest(url: url)
        request.httpMethod = method
        request.setValue("Bearer \(endpoint.bearer)", forHTTPHeaderField: "Authorization")
        if let body {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = body
        }
        return request
    }

    /// Sends a request and throws a mapped `MuxdError` for any non-2xx answer.
    private func perform(
        _ request: URLRequest,
        workerScoped: Bool = false,
        fallback: String
    ) async throws -> Data {
        let (data, response) = try await trust.data(session, for: request)
        guard let http = response as? HTTPURLResponse else {
            throw MuxdError.invalidResponse
        }
        if let error = MuxdError.from(
            status: http.statusCode,
            body: data,
            retryAfter: http.value(forHTTPHeaderField: "Retry-After"),
            workerScoped: workerScoped,
            fallback: fallback
        ) {
            throw error
        }
        return data
    }

    private func sessionPath(_ id: String, _ action: String? = nil) throws -> String {
        guard let segment = MuxdEndpoint.pathSegment(id) else { throw MuxdError.invalidResponse }
        if let action { return "/api/sessions/\(segment)/\(action)" }
        return "/api/sessions/\(segment)"
    }

    // MARK: - Sessions

    /// Creates a session pinned to the worker's workspace and `modelID`
    /// (from the worker's model list).
    func createSession(modelID: String) async throws -> String {
        let jsonData = try JSONEncoder().encode(["model_id": modelID])
        let request = try makeRequest(method: "POST", path: "/api/sessions", body: jsonData)
        let data = try await perform(request, workerScoped: true, fallback: "Couldn't create a session")

        struct Created: Decodable { let session_id: String }
        guard let created = try? JSONDecoder().decode(Created.self, from: data), !created.session_id.isEmpty else {
            throw MuxdError.invalidResponse
        }
        return created.session_id
    }

    func listSessions(limit: Int = 50) async throws -> [Session] {
        let request = try makeRequest(method: "GET", path: "/api/sessions",
                                      queryItems: [URLQueryItem(name: "limit", value: "\(limit)")])
        let data = try await perform(request, workerScoped: true, fallback: "Couldn't load sessions")
        return try MuxdJSON.decoder().decode([Session].self, from: data)
    }

    func deleteSession(id: String) async throws {
        let request = try makeRequest(method: "DELETE", path: try sessionPath(id))
        _ = try await perform(request, fallback: "Couldn't delete the session")
    }

    func getSession(id: String) async throws -> Session {
        let request = try makeRequest(method: "GET", path: try sessionPath(id))
        let data = try await perform(request, fallback: "Couldn't load the session")
        return try MuxdJSON.decoder().decode(Session.self, from: data)
    }

    func getMessages(sessionID: String) async throws -> [TranscriptMessage] {
        let request = try makeRequest(method: "GET", path: try sessionPath(sessionID, "messages"))
        let data = try await perform(request, fallback: "Couldn't load messages")

        if data.isEmpty { return [] }
        if let text = String(data: data, encoding: .utf8),
           text.trimmingCharacters(in: .whitespacesAndNewlines) == "null" {
            return []
        }
        do {
            return try MuxdJSON.decoder().decode([TranscriptMessage].self, from: data)
        } catch {
            return []
        }
    }

    /// Whether the agent is still working on a turn in this session.
    func isRunning(sessionID: String) async throws -> Bool {
        var request = try makeRequest(method: "GET", path: try sessionPath(sessionID, "status"))
        request.timeoutInterval = 15
        let data = try await perform(request, fallback: "Couldn't check the session")
        struct Status: Decodable {
            let agentRunning: Bool?
            enum CodingKeys: String, CodingKey { case agentRunning = "agent_running" }
        }
        return (try? JSONDecoder().decode(Status.self, from: data))?.agentRunning ?? false
    }

    // MARK: - Session Actions

    /// Stops the session's turn. The worker waits up to 8 s for it to stop
    /// and answers "canceled", or "stopping" when a tool is slow to stop.
    @discardableResult
    func cancel(sessionID: String) async throws -> CancelStatus {
        var request = try makeRequest(method: "POST", path: try sessionPath(sessionID, "cancel"))
        request.timeoutInterval = 20
        let data = try await perform(request, fallback: "Couldn't stop the turn")
        struct Answer: Decodable { let status: String? }
        let status = (try? JSONDecoder().decode(Answer.self, from: data))?.status
        return status == "stopping" ? .stopping : .canceled
    }

    enum CancelStatus: Sendable {
        case canceled
        case stopping
    }

    func sendAskResponse(sessionID: String, askID: String, answer: String) async throws {
        let body = try JSONEncoder().encode(["ask_id": askID, "answer": answer])
        let request = try makeRequest(method: "POST", path: try sessionPath(sessionID, "ask-response"), body: body)
        _ = try await perform(request, fallback: "Couldn't send the answer")
    }

    /// Sets this session's permission override: `"accept-edits"` lets the
    /// rest of the session's file edits through without asking, `""`
    /// clears it. The worker's saved permission mode is left alone.
    func setSessionPermissions(sessionID: String, mode: String) async throws {
        let body = try JSONEncoder().encode(["mode": mode])
        let request = try makeRequest(method: "POST", path: try sessionPath(sessionID, "permissions"), body: body)
        _ = try await perform(request, fallback: "Couldn't change the session's permissions")
    }

    func renameSession(sessionID: String, title: String) async throws {
        let body = try JSONEncoder().encode(["title": title])
        let request = try makeRequest(method: "POST", path: try sessionPath(sessionID, "title"), body: body)
        _ = try await perform(request, fallback: "Couldn't rename the session")
    }
}
