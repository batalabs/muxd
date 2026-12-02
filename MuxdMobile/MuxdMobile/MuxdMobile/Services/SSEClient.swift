// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation

struct ImageAttachment: Codable, Sendable {
    let path: String
    let mediaType: String
    let data: String // base64-encoded

    enum CodingKeys: String, CodingKey {
        case path
        case mediaType = "media_type"
        case data
    }
}

/// Streams a session's events (SSE) through the Hub's account API.
/// Submitting a message answers with the same event stream.
///
/// A turn's stream ends after `done` (or `turn_done`/`error`). A stream that
/// ends without one of those lost its connection to the worker mid-turn and
/// is reported as `MuxdError.turnInterrupted`. The worker sends a
/// `: keepalive` comment every 15 s; once one has arrived, 60 s of silence
/// counts as a dead connection too.
final class SSEClient: NSObject, URLSessionDataDelegate, @unchecked Sendable {
    let endpoint: MuxdEndpoint
    private var task: URLSessionDataTask?
    /// The current stream's session. Callbacks from any other (replaced or
    /// cancelled) session are ignored, so cancelling never looks like a
    /// dropped connection and a stale stream can't report into a new one.
    private var session: URLSession?
    private var buffer = Data()
    /// Status and body of a non-2xx answer, collected to explain the failure.
    private var failureStatus: Int?
    private var failureRetryAfter: String?
    private var failureBody = Data()
    /// The stream carried an event after which it may end.
    private var sawTurnEnd = false
    /// A keepalive arrived, so silence now means a dead connection.
    private var keepAliveSeen = false
    private var lastActivity = Date()
    private var closedForSilence = false
    private var watchdog: DispatchSourceTimer?
    private let lock = NSLock()
    /// The same certificate pinning as every other Hub request.
    private let trust: HubTrustDelegate

    /// How long a stream that has sent keepalives may stay silent.
    var silenceLimit: TimeInterval = 60
    /// How often the silence is checked.
    var watchdogInterval: TimeInterval = 5

    var onEvent: (@Sendable (SSEEvent) -> Void)?
    var onComplete: (@Sendable () -> Void)?
    var onError: (@Sendable (Error) -> Void)?

    init?(endpoint: MuxdEndpoint, configuration: URLSessionConfiguration? = nil) {
        guard endpoint.baseURL != nil else { return nil }
        self.endpoint = endpoint
        self.configuration = configuration
        trust = HubTrustDelegate(origin: endpoint.origin)
        super.init()
    }

    private let configuration: URLSessionConfiguration?

    func submit(sessionID: String, text: String, images: [ImageAttachment] = []) {
        guard let segment = MuxdEndpoint.pathSegment(sessionID),
              let url = endpoint.url(for: "/api/sessions/\(segment)/submit") else { return }
        var request = URLRequest(url: url)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.setValue("Bearer \(endpoint.bearer)", forHTTPHeaderField: "Authorization")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")

        struct SubmitBody: Encodable {
            let text: String
            let images: [ImageAttachment]?
        }
        request.httpBody = try? JSONEncoder().encode(SubmitBody(text: text, images: images.isEmpty ? nil : images))
        start(request)
    }

    /// Subscribe to session events for reconnection after backgrounding.
    func subscribe(sessionID: String) {
        guard let segment = MuxdEndpoint.pathSegment(sessionID),
              let url = endpoint.url(for: "/api/sessions/\(segment)/events") else { return }
        var request = URLRequest(url: url)
        request.httpMethod = "GET"
        request.setValue("Bearer \(endpoint.bearer)", forHTTPHeaderField: "Authorization")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        start(request)
    }

    private func start(_ request: URLRequest) {
        let config = configuration ?? URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = 300 // idle limit; keepalives arrive every 15 s
        config.urlCache = nil
        config.httpCookieStorage = nil
        let newSession = URLSession(configuration: config, delegate: self, delegateQueue: nil)
        let newTask = newSession.dataTask(with: request)

        lock.lock()
        let old = session
        session = newSession
        task = newTask
        buffer = Data()
        failureStatus = nil
        failureRetryAfter = nil
        failureBody = Data()
        sawTurnEnd = false
        keepAliveSeen = false
        closedForSilence = false
        lastActivity = Date()
        lock.unlock()

        // Ends the previous stream; its callbacks are now ignored.
        old?.invalidateAndCancel()
        startWatchdog()
        newTask.resume()
    }

    /// Stops the stream on purpose (e.g. Stop, leaving the chat). Nothing
    /// is reported for it.
    func cancel() {
        lock.lock()
        let old = session
        session = nil
        task = nil
        lock.unlock()
        stopWatchdog()
        old?.invalidateAndCancel()
    }

    private func isCurrent(_ session: URLSession) -> Bool {
        lock.lock(); defer { lock.unlock() }
        return session === self.session
    }

    // MARK: - Silence watchdog

    private func startWatchdog() {
        stopWatchdog()
        let timer = DispatchSource.makeTimerSource(queue: DispatchQueue.global(qos: .utility))
        timer.schedule(deadline: .now() + watchdogInterval, repeating: watchdogInterval)
        timer.setEventHandler { [weak self] in self?.checkSilence() }
        lock.lock(); watchdog = timer; lock.unlock()
        timer.resume()
    }

    private func stopWatchdog() {
        lock.lock()
        let timer = watchdog
        watchdog = nil
        lock.unlock()
        timer?.cancel()
    }

    private func checkSilence() {
        lock.lock()
        let silent = keepAliveSeen && Date().timeIntervalSince(lastActivity) > silenceLimit
        let current = task
        if silent { closedForSilence = true }
        lock.unlock()
        if silent { current?.cancel() }
    }

    // MARK: - URLSessionDataDelegate

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        let (disposition, credential) = trust.handle(challenge)
        completionHandler(disposition, credential)
    }

    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest,
        completionHandler: @escaping (URLRequest?) -> Void
    ) {
        completionHandler(nil)
    }

    func urlSession(
        _ session: URLSession,
        dataTask: URLSessionDataTask,
        didReceive response: URLResponse,
        completionHandler: @escaping (URLSession.ResponseDisposition) -> Void
    ) {
        if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
            lock.lock()
            failureStatus = http.statusCode
            failureRetryAfter = http.value(forHTTPHeaderField: "Retry-After")
            lock.unlock()
        }
        completionHandler(.allow)
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        guard isCurrent(session) else { return }
        lock.lock()
        lastActivity = Date()
        if failureStatus != nil {
            // An error answer, not an event stream: keep a little for the message.
            if failureBody.count < 4096 { failureBody.append(data.prefix(4096 - failureBody.count)) }
            lock.unlock()
            return
        }
        buffer.append(data)
        let currentBuffer = buffer
        lock.unlock()

        processBuffer(currentBuffer)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        guard isCurrent(session) else { return }
        lock.lock()
        let status = failureStatus
        let retryAfter = failureRetryAfter
        let body = failureBody
        let ended = sawTurnEnd
        let silence = closedForSilence
        self.session = nil
        self.task = nil
        lock.unlock()
        stopWatchdog()
        session.finishTasksAndInvalidate()

        let outcome = Self.outcome(trustError: trust.takeFailure(), status: status, body: body, retryAfter: retryAfter,
                                   error: error, sawTurnEnd: ended, closedForSilence: silence)
        switch outcome {
        case .finished:
            let callback = onComplete
            DispatchQueue.main.async { callback?() }
        case .failed(let failure):
            let callback = onError
            DispatchQueue.main.async { callback?(failure) }
        }
    }

    enum Outcome {
        case finished
        case failed(Error)
    }

    /// How a stream ended. A refused request reports the refusal; a stream
    /// that ends before the turn did (closed, dropped, silent, timed out)
    /// reports `turnInterrupted`; one that ended after `done` finished.
    static func outcome(trustError: HubTrustError?, status: Int?, body: Data, retryAfter: String?,
                        error: Error?, sawTurnEnd: Bool, closedForSilence: Bool) -> Outcome {
        if let trustError { return .failed(trustError) }
        if let status, let mapped = MuxdError.from(status: status, body: body, retryAfter: retryAfter,
                                                   fallback: "The worker refused the request") {
            return .failed(mapped)
        }
        if closedForSilence { return .failed(MuxdError.turnInterrupted) }
        if sawTurnEnd { return .finished }
        if let error {
            let code = (error as NSError).code
            // Lost network (e.g. the app went to the background) and timeouts
            // also mean the turn wasn't seen to finish.
            if code == NSURLErrorNetworkConnectionLost || code == NSURLErrorTimedOut
                || code == NSURLErrorCancelled || code == NSURLErrorNotConnectedToInternet {
                return .failed(MuxdError.turnInterrupted)
            }
            return .failed(error)
        }
        return .failed(MuxdError.turnInterrupted)
    }

    private func processBuffer(_ currentBuffer: Data) {
        guard let string = String(data: currentBuffer, encoding: .utf8) else { return }

        // Split by double newlines (SSE event delimiter)
        let eventBlocks = string.components(separatedBy: "\n\n")

        // Keep incomplete event in buffer
        lock.lock()
        if !string.hasSuffix("\n\n") && eventBlocks.count > 1 {
            buffer = (eventBlocks.last ?? "").data(using: .utf8) ?? Data()
        } else if string.hasSuffix("\n\n") {
            buffer = Data()
        }
        lock.unlock()

        // Process complete events
        let completeBlocks = string.hasSuffix("\n\n") ? eventBlocks : Array(eventBlocks.dropLast())

        for block in completeBlocks {
            if Self.isKeepAlive(block) {
                lock.lock(); keepAliveSeen = true; lock.unlock()
                continue
            }
            if let event = Self.parseEventBlock(block) {
                if event.endsTurn {
                    lock.lock(); sawTurnEnd = true; lock.unlock()
                }
                let callback = onEvent
                DispatchQueue.main.async { callback?(event) }
            }
        }
    }

    /// A block made only of comment lines (": keepalive").
    static func isKeepAlive(_ block: String) -> Bool {
        let lines = block.split(whereSeparator: \.isNewline).filter { !$0.isEmpty }
        return !lines.isEmpty && lines.allSatisfy { $0.hasPrefix(":") }
    }

    static func parseEventBlock(_ block: String) -> SSEEvent? {
        var eventType: String?
        var dataLines: [String] = []

        for rawLine in block.components(separatedBy: "\n") {
            let line = rawLine.hasSuffix("\r") ? String(rawLine.dropLast()) : rawLine
            if line.hasPrefix(":") {
                continue // a comment, e.g. ": keepalive"
            } else if line.hasPrefix("event:") {
                eventType = String(line.dropFirst(6)).trimmingCharacters(in: .whitespaces)
            } else if line.hasPrefix("data:") {
                var value = String(line.dropFirst(5))
                if value.hasPrefix(" ") { value.removeFirst() }
                dataLines.append(value)
            }
        }

        guard let type = eventType, !dataLines.isEmpty,
              let data = dataLines.joined(separator: "\n").data(using: .utf8) else {
            return nil
        }

        return SSEEvent.parse(eventType: type, data: data)
    }
}
