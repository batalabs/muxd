// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import SwiftUI
import Combine
import Sentry

extension Notification.Name {
    static let appDidForeground = Notification.Name("appDidForeground")
}

@MainActor
class ChatViewModel: ObservableObject {
    // All messages from server (kept in memory for tool result lookups)
    private var allMessages: [TranscriptMessage] = []

    // Windowed messages for display (last 100 by default)
    @Published var visibleMessages: [TranscriptMessage] = []
    /// Index in all messages of the first visible one, so each message keeps a stable id.
    @Published private(set) var visibleStartIndex = 0
    @Published var hasOlderMessages = false

    @Published var streamingText = ""
    @Published var isStreaming = false
    @Published var activeTools: [String: ToolStatus] = [:]
    @Published var pendingAsk: AskUserPrompt?
    @Published var error: Error?
    /// A short confirmation to show under the chat, e.g. after "don't ask
    /// again for edits in this session".
    @Published var notice: String?
    /// The session's hosted model was removed on the Hub. Sessions on a Hub
    /// keep their model, so the way forward is a new session.
    @Published var modelUnavailable = false
    @Published var inputTokens = 0
    @Published var outputTokens = 0
    @Published var currentModel = ""
    /// The parallel tool's sub-tasks while it runs (`pipeline_progress`).
    @Published var pipelineTasks: [PipelineTask] = []
    /// This session's permission override: "ask" (the worker's own mode),
    /// "accept-edits" or "full-auto".
    @Published var permissionMode = "ask"
    /// The Hub refused full-auto for this account; the switch skips it.
    @Published var fullAutoRefused = false
    @Published var isChangingPermissionMode = false

    /// How long a send keeps retrying while the previous turn is stopping.
    var busyRetryWindow: TimeInterval = 20
    var busyRetryDelay: TimeInterval = 1

    var client: MuxdClient?
    var sseClient: SSEClient?

    let sessionID: String
    private let windowSize = 100
    /// How many messages to show; grows with "Load older messages" and stays that size.
    private var windowCount = 100
    @Published var isReconnecting = false
    /// Goes up each time a message is refused before the worker accepted it, so the
    /// composer can put the text and attachments back.
    @Published private(set) var sendFailures = 0
    private var pollingTask: Task<Void, Never>?
    private var pendingUserMessage: TranscriptMessage? = nil
    /// The message being sent, kept to resend while the previous turn stops.
    private var pendingSubmission: (text: String, images: [ImageAttachment], firstTry: Date)?
    private var retryTask: Task<Void, Never>?
    private var lastCancelAt: Date?
    /// The app went to the background while the current stream was open:
    /// its end is expected, and the foreground handler reconnects.
    private var backgroundedDuringStream = false
    /// When the last stream event arrived, and the check that a quiet turn is really still running.
    private var lastEventAt = Date()
    private var turnWatchTask: Task<Void, Never>?
    /// How long a turn can be quiet before asking the worker whether it's still running.
    private let quietCheckAfter: TimeInterval = 8

    // Streaming debounce: buffer deltas and flush at ~30fps
    private var streamingBuffer = ""
    private var flushTask: Task<Void, Never>?
    private let maxBufferChars = 40

    struct ToolStatus {
        let name: String
        /// When the tool started, so tools show in the order they ran.
        var startedAt = Date()
        var inputSummary: String?
        var status: String
        var result: String?
        var isError: Bool
    }

    struct AskUserPrompt: Identifiable {
        let id: String
        let prompt: String

        /// Set when this is a tool-approval prompt.
        var permission: PermissionRequest? { PermissionRequest(prompt: prompt) }
    }

    init(sessionID: String) {
        self.sessionID = sessionID

        NotificationCenter.default.addObserver(
            forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main
        ) { [weak self] _ in
            Task { @MainActor [weak self] in self?.backgroundedDuringStream = true }
        }

        // Reconnect when app returns from background
        NotificationCenter.default.addObserver(
            forName: .appDidForeground, object: nil, queue: .main
        ) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                await self.loadMessages()
                self.reconnectIfNeeded()
            }
        }
    }

    deinit {
        NotificationCenter.default.removeObserver(self)
    }
    
    // Access to all messages for tool result lookups
    var messages: [TranscriptMessage] {
        allMessages
    }

    /// Loads the saved messages. Only a load the user started shows an alert when it
    /// fails; background refreshes and polling stay quiet (except when signed out).
    func loadMessages(userInitiated: Bool = false) async {
        guard let client = client else { return }

        do {
            let serverMessages = try await client.getMessages(sessionID: sessionID)
            allMessages = serverMessages
            // Re-append the optimistic user message if the server hasn't confirmed it yet
            if let pending = pendingUserMessage {
                let confirmed = serverMessages.contains { $0.role == "user" && $0.content == pending.content }
                if confirmed {
                    pendingUserMessage = nil
                } else {
                    allMessages.append(pending)
                }
            }
            updateVisibleMessages()
        } catch {
            if userInitiated || (error as? MuxdError) == .signedOut || error is HubTrustError {
                self.error = error
            }
        }
    }
    
    func loadOlderMessages() {
        // Expand window by another 100 messages
        guard visibleMessages.count < allMessages.count else { return }
        windowCount = min(visibleMessages.count + windowSize, allMessages.count)
        updateVisibleMessages()
    }
    
    /// Called on view appear and on foreground. Safe to call repeatedly — guarded against double-connect.
    func reconnectIfNeeded() {
        guard !isReconnecting else { return }
        reconnectToEvents()
    }

    /// Reconnect to the event stream after returning from background or navigating back.
    /// Skips replayed deltas (already in loaded messages) and uses polling for progress.
    private func reconnectToEvents() {
        guard let sseClient = sseClient, !isReconnecting else { return }
        pollingTask?.cancel()
        isStreaming = false
        streamingText = ""
        streamingBuffer = ""
        activeTools = [:]
        isReconnecting = true

        setupSSEHandlers()
        backgroundedDuringStream = false
        sseClient.subscribe(sessionID: sessionID)
        watchTurn()
    }

    // MARK: - Making sure a turn ends

    /// While a turn shows as running, asks the worker whenever the stream has been quiet
    /// for a few seconds. If the end of the turn was missed (a dropped stream, a replay
    /// that stopped early, a "not running" status), this finishes it, so the chat never
    /// stays on Thinking or generating after the agent is done.
    private func watchTurn() {
        lastEventAt = Date()
        guard turnWatchTask == nil else { return }
        turnWatchTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 3_000_000_000)
                guard let self, !Task.isCancelled else { return }
                guard self.isStreaming || self.isReconnecting else { break }
                // A send waiting to retry while the previous turn stops isn't stuck.
                guard self.retryTask == nil else { continue }
                guard Date().timeIntervalSince(self.lastEventAt) >= self.quietCheckAfter else { continue }
                await self.checkTurnStillRunning()
            }
            self?.turnWatchTask = nil
        }
    }

    private func checkTurnStillRunning() async {
        guard let client else { return }
        let running: Bool
        do {
            running = try await client.isRunning(sessionID: sessionID)
        } catch {
            return // Offline for now: ask again on the next quiet check.
        }
        guard isStreaming || isReconnecting else { return }
        if running {
            // Still working (a long tool call, or waiting for an answer). Show its
            // progress from the saved messages if the live stream is gone.
            lastEventAt = Date()
            if isReconnecting && pollingTask == nil {
                isStreaming = true
                startPolling()
            }
        } else {
            sseClient?.cancel()
            finishTurn()
        }
    }

    /// The turn is over: clear every running state, then show the saved messages.
    private func finishTurn() {
        finalFlush()
        stopPolling()
        isReconnecting = false
        activeTools = [:]
        pipelineTasks = []
        pendingUserMessage = nil
        pendingSubmission = nil
        Task {
            await loadMessages()
            isStreaming = false
            streamingText = ""
        }
    }

    private func startPolling() {
        pollingTask?.cancel()
        pollingTask = Task {
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 1_000_000_000)
                guard !Task.isCancelled else { return }
                await loadMessages()
            }
        }
    }

    private func stopPolling() {
        pollingTask?.cancel()
        pollingTask = nil
    }

    private func updateVisibleMessages() {
        let startIndex = max(0, allMessages.count - windowCount)
        visibleMessages = Array(allMessages[startIndex...])
        visibleStartIndex = startIndex
        hasOlderMessages = startIndex > 0
    }

    func submit(text: String, images: [ImageAttachment] = []) {
        guard sseClient != nil else {
            sendFailures += 1
            return
        }

        // Build blocks for the user message preview
        var blocks: [ContentBlock] = []
        if !text.isEmpty {
            blocks.append(ContentBlock(type: "text", text: text))
        }
        for img in images {
            blocks.append(ContentBlock(
                type: "image",
                mediaType: img.mediaType,
                base64Data: img.data,
                imagePath: img.path
            ))
        }

        let userMessage = TranscriptMessage(
            role: "user",
            content: text,
            blocks: blocks.isEmpty ? nil : blocks
        )
        pendingUserMessage = userMessage
        allMessages.append(userMessage)
        updateVisibleMessages()

        streamingText = ""
        isStreaming = true
        activeTools = [:]
        pipelineTasks = []

        pendingSubmission = (text, images, Date())
        sendPendingSubmission()
        watchTurn()
    }

    private func sendPendingSubmission() {
        guard let sseClient, let pending = pendingSubmission else { return }
        setupSSEHandlers()
        backgroundedDuringStream = false
        sseClient.submit(sessionID: sessionID, text: pending.text, images: pending.images)
    }

    /// The worker still has the previous turn (it's stopping after a
    /// cancel): send again shortly, for up to `busyRetryWindow`.
    private func retryWhileBusy() -> Bool {
        guard let pending = pendingSubmission,
              Date().timeIntervalSince(pending.firstTry) < busyRetryWindow else { return false }
        retryTask?.cancel()
        let delay = busyRetryDelay
        retryTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: UInt64(delay * 1_000_000_000))
            guard let self, !Task.isCancelled, self.pendingSubmission != nil else { return }
            self.sendPendingSubmission()
        }
        return true
    }

    private func dropOptimisticMessage() {
        if pendingUserMessage != nil { sendFailures += 1 }
        if let pending = pendingUserMessage,
           let last = allMessages.last, last.role == "user", last.content == pending.content {
            allMessages.removeLast()
            updateVisibleMessages()
        }
        pendingUserMessage = nil
    }

    func cancel() {
        guard let client = client else { return }

        finalFlush()
        retryTask?.cancel()
        retryTask = nil
        pendingSubmission = nil
        sseClient?.cancel()
        isStreaming = false
        // Stopping a turn we were reconnecting to: no done event will come now.
        isReconnecting = false
        stopPolling()
        activeTools = [:]
        pipelineTasks = []
        lastCancelAt = Date()

        Task {
            // The worker answers once the turn stopped (up to 8 s).
            do {
                if try await client.cancel(sessionID: sessionID) == .stopping {
                    notice = "Still stopping: a tool is taking a moment to finish. Your next message waits for the turn to stop."
                }
                await loadMessages()
            } catch {
                if case .signedOut? = error as? MuxdError { self.error = error }
            }
        }
    }

    /// Switches this session's permission mode like the terminal's
    /// Shift+Tab: ask, accept-edits, full-auto, ask. Full-auto is skipped
    /// once the Hub refused it. "ask" clears the override, so the worker's
    /// own mode applies again.
    func cyclePermissionMode() {
        setPermissionMode(Self.nextPermissionMode(permissionMode, skipFullAuto: fullAutoRefused))
    }

    nonisolated static func nextPermissionMode(_ current: String, skipFullAuto: Bool) -> String {
        switch current {
        case "ask": return "accept-edits"
        case "accept-edits": return skipFullAuto ? "ask" : "full-auto"
        default: return "ask"
        }
    }

    func setPermissionMode(_ mode: String) {
        guard let client, !isChangingPermissionMode else { return }
        isChangingPermissionMode = true
        let sessionID = self.sessionID
        Task {
            defer { isChangingPermissionMode = false }
            do {
                try await client.setSessionPermissions(sessionID: sessionID, mode: mode == "ask" ? "" : mode)
                permissionMode = mode
            } catch {
                if mode == "full-auto", case .serverError(let message)? = error as? MuxdError {
                    // Members can't turn on full-auto on a shared worker: show the Hub's reason.
                    fullAutoRefused = true
                    notice = message
                } else {
                    self.error = error
                }
            }
        }
    }

    func answerAsk(answer: String) {
        guard let client = client, let ask = pendingAsk else { return }
        pendingAsk = nil

        Task {
            do {
                try await client.sendAskResponse(sessionID: sessionID, askID: ask.id, answer: answer)
            } catch {
                self.error = error
            }
        }
    }

    /// Answers a tool-approval prompt. For "don't ask again for edits in
    /// this session" it first turns on the session-only accept-edits
    /// override, then approves, in that order, so the next edit in the turn
    /// already sees it (as the terminal does). The saved permission mode on
    /// the worker is left alone.
    func answerPermission(_ choice: PermissionChoice) {
        guard let client = client, let ask = pendingAsk else { return }
        pendingAsk = nil
        let sessionID = self.sessionID

        Task {
            var overrideError: Error?
            if choice == .allowEditsForSession {
                do {
                    try await client.setSessionPermissions(sessionID: sessionID, mode: "accept-edits")
                } catch {
                    overrideError = error
                }
            }
            do {
                try await client.sendAskResponse(sessionID: sessionID, askID: ask.id, answer: choice.answer)
            } catch {
                self.error = error
                return
            }
            guard choice == .allowEditsForSession else { return }
            if let overrideError {
                if case .signedOut? = overrideError as? MuxdError {
                    self.error = overrideError
                } else {
                    notice = "Approved this edit only: the worker couldn't skip edit approvals for this session (\(overrideError.localizedDescription))."
                }
            } else {
                if permissionMode == "ask" { permissionMode = "accept-edits" }
                notice = "Edits are approved without asking for the rest of this session."
            }
        }
    }

    private func setupSSEHandlers() {
        sseClient?.onEvent = { [weak self] event in
            Task { @MainActor [weak self] in
                self?.handleEvent(event)
            }
        }

        sseClient?.onComplete = { [weak self] in
            Task { @MainActor [weak self] in
                // The stream ended after done/turn_done/error; those handlers
                // already updated the state.
                guard let self else { return }
                self.finalFlush()
                self.pendingSubmission = nil
                // The stream closed after an end event, but if the turn still shows as
                // running, ask the worker now instead of waiting for the quiet check.
                if self.isStreaming || self.isReconnecting {
                    self.lastEventAt = .distantPast
                    await self.checkTurnStillRunning()
                }
            }
        }

        sseClient?.onError = { [weak self] error in
            Task { @MainActor [weak self] in
                self?.handleStreamError(error)
            }
        }
    }

    private func handleStreamError(_ error: Error) {
        finalFlush()
        let muxdError = error as? MuxdError

        if muxdError == .turnInterrupted {
            if backgroundedDuringStream {
                // Expected when the app was in the background; keep
                // isStreaming so the foreground handler reconnects.
                return
            }
            // The worker restarted or the connection dropped mid-turn. What
            // the turn did is saved; the user can send again.
            pendingSubmission = nil
            pendingUserMessage = nil
            isReconnecting = false
            isStreaming = false
            stopPolling()
            activeTools = [:]
            pipelineTasks = []
            self.error = error
            Task { await loadMessages() }
            return
        }

        if let muxdError, muxdError.isSessionBusy {
            if retryWhileBusy() { return }
            let recentlyCanceled = lastCancelAt.map { Date().timeIntervalSince($0) < 60 } ?? false
            pendingSubmission = nil
            dropOptimisticMessage()
            isStreaming = false
            self.error = MuxdError.conflict(recentlyCanceled
                ? "The previous turn is still stopping. Send your message again in a moment."
                : "Another turn is running in this session. Wait for it to finish, then send again.")
            return
        }

        pendingSubmission = nil
        if case .modelUnavailable? = muxdError {
            modelUnavailable = true
        }
        if muxdError != nil || error is HubTrustError {
            // The worker or Hub refused the request (e.g. 413 message too
            // large): the message was never accepted, so drop the copy.
            dropOptimisticMessage()
            isReconnecting = false
        } else {
            SentrySDK.logger.error("SSE streaming error", attributes: ["error": error.localizedDescription])
        }
        if !modelUnavailable { self.error = error }
        isStreaming = false
        activeTools = [:]
        pipelineTasks = []
    }

    private func scheduleFlush() {
        // Flush immediately if buffer is large enough for responsive feel
        if streamingBuffer.count >= maxBufferChars {
            flushTask?.cancel()
            flushTask = nil
            flushStreamingBuffer()
            return
        }
        guard flushTask == nil else { return }
        flushTask = Task {
            try? await Task.sleep(nanoseconds: 33_000_000) // ~33ms ≈ 30fps
            flushStreamingBuffer()
        }
    }

    private func flushStreamingBuffer() {
        guard !streamingBuffer.isEmpty else { return }
        streamingText += streamingBuffer
        streamingBuffer = ""
        flushTask = nil
    }

    private func finalFlush() {
        flushTask?.cancel()
        flushTask = nil
        flushStreamingBuffer()
    }

    private func handleEvent(_ event: SSEEvent) {
        lastEventAt = Date()
        // During reconnection, only process status/done — everything else is
        // replay noise (old deltas, tool events, errors) that would interfere
        // with the reconnection flow. We poll messages for progress instead.
        if isReconnecting {
            switch event.type {
            case .status:
                if event.running ?? false {
                    isStreaming = true
                    startPolling()
                } else {
                    // The worker says nothing is running: finish now. Waiting for the
                    // replay's done and a status check left the chat on Thinking
                    // whenever that check failed.
                    sseClient?.cancel()
                    finishTurn()
                }
            case .done, .turnDone:
                // The replay can stop at an older turn's done, so ask the worker whether
                // the agent is really idle before finishing; if it's still working, keep
                // showing progress from the saved messages.
                lastEventAt = .distantPast
                Task { await checkTurnStillRunning() }
            default:
                break
            }
            return
        }

        switch event.type {
        case .delta:
            if let text = event.deltaText {
                streamingBuffer += text
                scheduleFlush()
            }

        case .pipelineProgress:
            pipelineTasks = event.pipelineTasks ?? []

        case .toolStart:
            if let id = event.toolUseID, let name = event.toolName {
                activeTools[id] = ToolStatus(name: name, inputSummary: event.toolInputSummary, status: "running", result: nil, isError: false)
            }

        case .toolDone:
            if let id = event.toolUseID {
                activeTools[id]?.status = "done"
                activeTools[id]?.result = event.toolResult
                activeTools[id]?.isError = event.toolIsError ?? false
                UIImpactFeedbackGenerator(style: .soft).impactOccurred()
            }

        case .streamDone:
            inputTokens += event.inputTokens ?? 0
            outputTokens += event.outputTokens ?? 0

        case .askUser:
            if let id = event.askID, let prompt = event.askPrompt {
                pendingAsk = AskUserPrompt(id: id, prompt: prompt)
            }

        case .turnDone:
            finalFlush()
            activeTools = [:]
            pipelineTasks = []
            pendingUserMessage = nil
            UINotificationFeedbackGenerator().notificationOccurred(.success)
            Task {
                await loadMessages()
                isStreaming = false
            }

        case .error:
            if let msg = event.errorMsg {
                if msg.contains("canceled during retry") || msg.contains("context canceled") {
                    return // Expected during backgrounding — ignore
                }
                if msg.contains("already running") {
                    // Remove the optimistic user message we just added and reconnect
                    // to pick up whatever is actually running
                    pendingUserMessage = nil
                    if allMessages.last?.role == "user" {
                        allMessages.removeLast()
                        updateVisibleMessages()
                    }
                    isStreaming = false
                    reconnectIfNeeded()
                    return
                }
                if MuxdError.isModelUnavailable(msg) {
                    // Relayed by the worker from the Hub's hosted inference.
                    modelUnavailable = true
                    isStreaming = false
                    return
                }
                SentrySDK.logger.error("Server error", attributes: ["message": msg])
                error = MuxdError.serverError(msg)
            }
            isStreaming = false

        case .done:
            stopPolling()
            activeTools = [:]
            pipelineTasks = []
            pendingUserMessage = nil
            Task {
                await loadMessages()
                isStreaming = false
            }

        default:
            break
        }
    }
}
