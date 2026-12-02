// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import SwiftUI

struct ChatView: View {
    @EnvironmentObject var appState: AppState
    @Environment(\.dismiss) private var dismiss
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @StateObject private var viewModel: ChatViewModel
    @State private var showRenameSheet = false
    @State private var showDeleteConfirmation = false
    @State private var showPinnedModelInfo = false
    @State private var replacementModels: [HubModel]?
    /// The Hub's label for this session's model, once the model list has loaded.
    @State private var modelLabel: String?
    @State private var sessionTitle: String
    @State private var isReady = false
    @State private var userHasScrolledUp = false
    @State private var contentOverflows = false
    /// The end of the transcript is well below the screen (shows the scroll-to-bottom button).
    @State private var farFromBottom = false
    /// A finger is on the transcript: never scroll it from code while that's true.
    @State private var isInteracting = false
    /// Sizes measured while scrolling. A plain object, so updating them every frame
    /// doesn't rebuild the view; only the flags above do, and only when they flip.
    @State private var metrics = ScrollMetrics()
    @AppStorage("showTools") private var showTools = true

    let session: Session
    
    /// Whether we're on iPad (regular horizontal size class)
    private var isIPad: Bool {
        horizontalSizeClass == .regular
    }
    
    /// Maximum width for content on iPad
    private var maxContentWidth: CGFloat {
        isIPad ? 900 : .infinity
    }

    private var chatMenuLabel: some View {
        HStack(spacing: 6) {
            Text(sessionTitle)
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .frame(maxWidth: 200)
    }

    private var streamingPhase: StreamingStatusView.StreamingPhase {
        if let running = viewModel.activeTools.values.first(where: { $0.status == "running" }) {
            return .running(tool: running.name, summary: running.inputSummary)
        }
        if !viewModel.streamingText.isEmpty {
            return .streaming
        }
        return .thinking
    }

    init(session: Session) {
        self.session = session
        _viewModel = StateObject(wrappedValue: ChatViewModel(sessionID: session.id))
        _sessionTitle = State(initialValue: session.title.isEmpty ? "New Chat" : session.title)
    }

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    // Load older messages button at top
                    if viewModel.hasOlderMessages {
                        Button {
                            viewModel.loadOlderMessages()
                        } label: {
                            HStack {
                                Spacer()
                                HStack(spacing: 6) {
                                    Image(systemName: "arrow.up.circle")
                                    Text("Load older messages")
                                }
                                .font(.subheadline)
                                .foregroundColor(.secondary)
                                .padding(.horizontal, 16)
                                .padding(.vertical, 10)
                                .background(Color(.systemGray6))
                                .cornerRadius(20)
                                Spacer()
                            }
                        }
                        .padding(.bottom, 8)
                    }
                    
                    // Windowed messages. Equatable, so streamed text and scrolling don't
                    // rebuild every bubble, only a change to the messages themselves.
                    MessageListSection(
                        visible: viewModel.visibleMessages,
                        startIndex: viewModel.visibleStartIndex,
                        all: viewModel.messages,
                        maxWidth: maxContentWidth
                    )
                    .equatable()

                    // Streaming response
                    if viewModel.isStreaming && !viewModel.streamingText.isEmpty {
                        StreamingTextView(text: viewModel.streamingText)
                            .id("streaming")
                            .transition(.opacity.combined(with: .move(edge: .bottom)))
                            .frame(maxWidth: maxContentWidth)
                    }

                    // Active tools (grouped by name+status)
                    if showTools {
                        ForEach(groupActiveTools(Array(viewModel.activeTools.values)), id: \.key) { group in
                            ToolCallView(tool: group.tool, count: group.count)
                                .transition(.opacity.combined(with: .scale(scale: 0.95)))
                                .frame(maxWidth: maxContentWidth)
                        }
                        if !viewModel.pipelineTasks.isEmpty {
                            PipelineTasksView(tasks: viewModel.pipelineTasks)
                                .transition(.opacity)
                                .frame(maxWidth: maxContentWidth)
                        }
                    }

                    // CLI-style status indicator — also shown while reconnecting so
                    // the user knows something is happening before deltas arrive
                    if viewModel.isStreaming || viewModel.isReconnecting {
                        StreamingStatusView(status: streamingPhase)
                            .transition(.opacity)
                            .frame(maxWidth: maxContentWidth)
                    }


                    // Invisible anchor at the very bottom
                    Color.clear.frame(height: 1).id("bottom")
                        .background(
                            GeometryReader { geo in
                                Color.clear.preference(key: BottomAnchorKey.self,
                                                       value: geo.frame(in: .named("chatScroll")).maxY)
                            }
                        )
                }
                .animation(.easeOut(duration: 0.25), value: viewModel.visibleMessages.count)
                .animation(.easeOut(duration: 0.2), value: viewModel.isStreaming)
                .padding()
                .frame(maxWidth: .infinity)
                .background(
                    GeometryReader { geo in
                        Color.clear.preference(key: ContentHeightKey.self, value: geo.size.height)
                    }
                )
            }
            .coordinateSpace(name: "chatScroll")
            .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
            .scrollIndicators(.hidden)
            .scrollDismissesKeyboard(.interactively)
            .defaultScrollAnchor(.bottom)
            .opacity(isReady ? 1 : 0)
            .background(
                GeometryReader { geo in
                    Color.clear.preference(key: FrameHeightKey.self, value: geo.size.height)
                }
            )
            .onPreferenceChange(ContentHeightKey.self) { value in
                metrics.contentHeight = value
                updateOverflow()
            }
            .onPreferenceChange(FrameHeightKey.self) { value in
                metrics.frameHeight = value
                updateOverflow()
            }
            .onPreferenceChange(BottomAnchorKey.self) { anchorY in
                // How far the end of the transcript is below the visible area.
                let distance = anchorY - metrics.frameHeight
                let far = distance > 120
                if far != farFromBottom { farFromBottom = far }
                // Back at the end: resume following the conversation and hide the button.
                if userHasScrolledUp && distance < 40 && !isInteracting {
                    withAnimation(.easeOut(duration: 0.2)) { userHasScrolledUp = false }
                } else if !userHasScrolledUp && !isInteracting && distance > 1
                            && (viewModel.isStreaming || viewModel.isReconnecting) {
                    // Tool rows and task lists grow without new text; keep following them.
                    proxy.scrollTo("bottom", anchor: .bottom)
                }
            }
            .onChange(of: viewModel.visibleMessages.count) { oldCount, newCount in
                if oldCount > 0 && newCount > oldCount && !userHasScrolledUp {
                    withAnimation(.easeOut(duration: 0.2)) {
                        proxy.scrollTo("bottom", anchor: .bottom)
                    }
                }
            }
            .onChange(of: viewModel.streamingText) { _, _ in
                if viewModel.isStreaming && !userHasScrolledUp && !isInteracting {
                    proxy.scrollTo("bottom", anchor: .bottom)
                }
            }
            .onChange(of: viewModel.isStreaming) { _, isStreaming in
                if !userHasScrolledUp {
                    proxy.scrollTo("bottom", anchor: .bottom)
                }
            }
            // Stop following the stream the moment the user drags back through the
            // transcript, so the auto-scroll never fights their finger.
            .simultaneousGesture(
                DragGesture(minimumDistance: 4)
                    .onChanged { value in
                        // iOS 18+ gets this from the scroll phase, which also covers a fling.
                        if #unavailable(iOS 18.0), !isInteracting { isInteracting = true }
                        if value.translation.height > 4 && !userHasScrolledUp {
                            userHasScrolledUp = true
                        }
                    }
                    .onEnded { _ in
                        if #unavailable(iOS 18.0) { isInteracting = false }
                    }
            )
            .modifier(ScrollInteractionTracker(isInteracting: $isInteracting))
            // Back to the latest message: centered over the transcript, just above the input bar.
            .overlay(alignment: .bottom) {
                if userHasScrolledUp && contentOverflows && farFromBottom {
                    Button {
                        isInteracting = false
                        withAnimation(.easeOut(duration: 0.3)) {
                            userHasScrolledUp = false
                            proxy.scrollTo("bottom", anchor: .bottom)
                        }
                    } label: {
                        Image(systemName: "arrow.down")
                            .font(.body.weight(.semibold))
                            .foregroundColor(.primary)
                            .frame(width: 40, height: 40)
                            .background {
                                if #available(iOS 26.0, *) {
                                    Circle().fill(.clear)
                                        .glassEffect(.regular, in: .circle)
                                } else {
                                    Circle().fill(.ultraThinMaterial)
                                }
                            }
                    }
                    .frame(minWidth: 44, minHeight: 44)
                    .accessibilityLabel("Scroll to Bottom")
                    .padding(.bottom, 8)
                    .transition(.opacity.combined(with: .scale(scale: 0.8)))
                }
            }
            .safeAreaInset(edge: .bottom) {
                // ISOLATED INPUT BAR - typing here won't re-render messages
                ChatInputBar(
                    onSend: { text, images in
                        userHasScrolledUp = false
                        isInteracting = false
                        viewModel.submit(text: text, images: images)
                    },
                    onCancel: { viewModel.cancel() },
                    isStreaming: viewModel.isStreaming || viewModel.isReconnecting,
                    inputTokens: viewModel.inputTokens,
                    outputTokens: viewModel.outputTokens,
                    activeTools: viewModel.activeTools,
                    currentModel: modelName,
                    onModelTap: { showPinnedModelInfo = true },
                    permissionMode: viewModel.permissionMode,
                    isChangingPermissionMode: viewModel.isChangingPermissionMode,
                    onPermissionModeTap: { viewModel.cyclePermissionMode() },
                    sendFailures: viewModel.sendFailures
                )
                .frame(maxWidth: maxContentWidth)
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                Menu {
                    Button {
                        showRenameSheet = true
                    } label: {
                        Label("Rename", systemImage: "pencil")
                    }

                    Divider()

                    Button(role: .destructive) {
                        showDeleteConfirmation = true
                    } label: {
                        Label("Delete", systemImage: "trash")
                    }
                } label: {
                    chatMenuLabel
                }
            }
        }
        .sheet(isPresented: $showRenameSheet) {
            ChatRenameView(title: sessionTitle) { newTitle in
                Task {
                    await renameSession(newTitle)
                }
            }
        }
        .sheet(item: $viewModel.pendingAsk) { ask in
            if let permission = ask.permission {
                PermissionRequestView(request: permission) { choice in
                    viewModel.answerPermission(choice)
                }
            } else {
                AskUserView(prompt: ask.prompt) { answer in
                    viewModel.answerAsk(answer: answer)
                }
            }
        }
        .alert("Model Not Available", isPresented: $viewModel.modelUnavailable) {
            Button("Choose Another Model") {
                Task { await loadReplacementModels() }
            }
            Button("Not Now", role: .cancel) {}
        } message: {
            Text("This session's model isn't available on the Hub any more. It may have been removed. Sessions on a Hub keep their model, so start a new session on \(appState.selectedWorker?.displayName ?? "this worker") with another model.")
        }
        .sheet(isPresented: Binding(
            get: { replacementModels != nil },
            set: { if !$0 { replacementModels = nil } }
        )) {
            HubModelPickerView(
                workerName: appState.selectedWorker?.displayName ?? "this worker",
                models: replacementModels ?? [],
                notice: "Pick a model for the new session."
            ) { model in
                Task { await startReplacementSession(modelID: model.id) }
            }
        }
        .alert(modelName, isPresented: $showPinnedModelInfo) {
            Button("New Session with Another Model") {
                Task { await loadReplacementModels() }
            }
            Button("Keep This Model", role: .cancel) {}
        } message: {
            Text("A session on a Hub keeps the model it started with. To use another model, start a new session on \(appState.selectedWorker?.displayName ?? "this worker").")
        }
        .overlay(alignment: .top) {
            if let notice = viewModel.notice {
                Text(notice)
                    .font(.footnote)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                    .background(.ultraThinMaterial, in: RoundedRectangle(cornerRadius: 12))
                    .padding(.horizontal)
                    .padding(.top, 8)
                    .transition(.move(edge: .top).combined(with: .opacity))
                    .task(id: notice) {
                        try? await Task.sleep(nanoseconds: 4_000_000_000)
                        withAnimation { viewModel.notice = nil }
                    }
                    .onTapGesture { withAnimation { viewModel.notice = nil } }
            }
        }
        .animation(.easeOut(duration: 0.2), value: viewModel.notice)
        .alert("Delete Session?", isPresented: $showDeleteConfirmation) {
            Button("Cancel", role: .cancel) {}
            Button("Delete", role: .destructive) {
                Task {
                    await deleteSession()
                }
            }
        } message: {
            Text("This will permanently delete this session and all its messages.")
        }
        .alert(Self.alertTitle(for: viewModel.error), isPresented: Binding(
            get: { viewModel.error != nil },
            set: { if !$0 { viewModel.error = nil } }
        )) {
            Button("OK") { viewModel.error = nil }
        } message: {
            Text(viewModel.error?.localizedDescription ?? "Unknown error")
        }
        .onChange(of: viewModel.error.flatMap { $0 as? MuxdError }) { _, muxdError in
            // Signed out of the Hub: leave the chat.
            if let muxdError, muxdError == .signedOut {
                viewModel.error = nil
                appState.handle(muxdError)
            }
        }
        .onChange(of: viewModel.error.flatMap { $0 as? HubTrustError }) { _, trustError in
            // The Hub's certificate changed: stop and ask before talking to it again.
            if let trustError {
                viewModel.error = nil
                appState.handle(trustError)
            }
        }
        .task {
            viewModel.client = appState.getClient()
            viewModel.sseClient = appState.getSSEClient()
            viewModel.currentModel = session.model
            Task { await loadModelLabel() }
            await viewModel.loadMessages(userInitiated: true)
            viewModel.reconnectIfNeeded()
            try? await Task.sleep(nanoseconds: 50_000_000)
            withAnimation(.easeIn(duration: 0.15)) {
                isReady = true
            }
        }
    }

    /// What the model chip and alert call this session's model.
    private var modelName: String {
        if let modelLabel { return modelLabel }
        let id = viewModel.currentModel
        if id.isEmpty { return "Model" }
        // Hub-hosted models have opaque IDs ("hub:<uuid>"); never show those.
        if id.hasPrefix("hub:") { return "Hub model" }
        return MobileConfig.shared.displayName(for: id)
    }

    private func loadModelLabel() async {
        guard let models = try? await appState.modelsForSelectedWorker(),
              let model = models.first(where: { Self.isModel($0, id: viewModel.currentModel) }) else { return }
        modelLabel = model.displayLabel
    }

    /// Sessions name a Hub-hosted model "hub:<id>"; the worker's model list uses the bare id.
    nonisolated static func isModel(_ model: HubModel, id sessionModel: String) -> Bool {
        model.id == sessionModel || (model.isHosted && "hub:" + model.id == sessionModel)
    }

    private func loadReplacementModels() async {
        do {
            let models = try await appState.modelsForSelectedWorker()
            if models.contains(where: \.isEnabled) {
                replacementModels = models
            } else {
                viewModel.error = MuxdError.serverError("This worker has no other model available right now.")
            }
        } catch {
            if !appState.handle(error) { viewModel.error = error }
        }
    }

    /// Starts a new session with another model and opens it in place of this one.
    private func startReplacementSession(modelID: String) async {
        guard let client = appState.getClient() else { return }
        do {
            let id = try await client.createSession(modelID: modelID)
            let session = try await client.getSession(id: id)
            appState.sessionToOpen = session
        } catch {
            if !appState.handle(error) { viewModel.error = error }
        }
    }

    static func alertTitle(for error: Error?) -> String {
        switch error as? MuxdError {
        case .turnInterrupted?: return "Turn Interrupted"
        case .conflict?: return "Couldn't Send"
        case .messageTooLarge?: return "Message Too Large"
        case .workerOffline?: return "Worker Offline"
        default: return "Something Went Wrong"
        }
    }

    private func renameSession(_ newTitle: String) async {
        guard let client = appState.getClient() else { return }
        do {
            try await client.renameSession(sessionID: session.id, title: newTitle)
            sessionTitle = newTitle
        } catch {
            viewModel.error = error
        }
    }

    private func deleteSession() async {
        guard let client = appState.getClient() else { return }
        do {
            try await client.deleteSession(id: session.id)
            dismiss()
        } catch {
            viewModel.error = error
        }
    }
}

private struct ContentHeightKey: PreferenceKey {
    static var defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) {
        value = max(value, nextValue())
    }
}

private struct BottomAnchorKey: PreferenceKey {
    static var defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) { value = nextValue() }
}

private struct FrameHeightKey: PreferenceKey {
    static var defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) {
        value = max(value, nextValue())
    }
}

/// Content and frame heights from the scroll view, kept out of SwiftUI state.
private final class ScrollMetrics {
    var contentHeight: CGFloat = 0
    var frameHeight: CGFloat = 0
}

extension ChatView {
    fileprivate func updateOverflow() {
        let overflows = metrics.contentHeight > metrics.frameHeight
        if overflows != contentOverflows { contentOverflows = overflows }
    }
}

/// On iOS 18 and later, the scroll view itself says when the user is touching or
/// flinging it (the drag gesture misses the deceleration after a flick).
private struct ScrollInteractionTracker: ViewModifier {
    @Binding var isInteracting: Bool

    func body(content: Content) -> some View {
        if #available(iOS 18.0, *) {
            content.onScrollPhaseChange { _, phase in
                let active = phase == .interacting || phase == .decelerating
                if active != isInteracting { isInteracting = active }
            }
        } else {
            content
        }
    }
}

/// The transcript's messages. Rebuilt only when the messages change, not on every
/// streamed word or scroll frame.
private struct MessageListSection: View, Equatable {
    let visible: [TranscriptMessage]
    /// Index in `all` of the first visible message.
    let startIndex: Int
    let all: [TranscriptMessage]
    let maxWidth: CGFloat

    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.maxWidth == rhs.maxWidth && lhs.startIndex == rhs.startIndex && lhs.signature == rhs.signature
    }

    /// Message ids include a hash of their content, so this changes whenever a
    /// message is added, removed or its text changes.
    private var signature: [String] {
        visible.map { "\($0.id)#\($0.blocks?.count ?? 0)" } + ["\(all.count)"]
    }

    var body: some View {
        // Keyed by position in the whole transcript (append-only), so a message keeps
        // its expanded state when older ones leave the window. Content ids can repeat.
        ForEach(startIndex..<(startIndex + visible.count), id: \.self) { index in
            MessageBubbleView(message: visible[index - startIndex], allMessages: all, maxWidth: maxWidth)
                .transition(.asymmetric(
                    insertion: .opacity.combined(with: .move(edge: .bottom)),
                    removal: .opacity
                ))
                .frame(maxWidth: maxWidth)
        }
    }
}
