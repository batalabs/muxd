// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import SwiftUI
import Combine

struct FlexibleMenuModifier: ViewModifier {
    func body(content: Content) -> some View {
        if #available(iOS 26.0, *) {
            content.buttonSizing(.flexible)
        } else {
            content
        }
    }
}

struct GlassModifier: ViewModifier {
    var circular: Bool = false

    func body(content: Content) -> some View {
        if circular {
            if #available(iOS 26.0, *) {
                content
                    .frame(width: 44, height: 44)
                    .glassEffect(.regular, in: .circle)
            } else {
                content
                    .frame(width: 44, height: 44)
                    .background(.ultraThinMaterial, in: Circle())
            }
        } else {
            if #available(iOS 26.0, *) {
                content
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .frame(minHeight: 44)
                    .glassEffect(.regular, in: .capsule)
            } else {
                content
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .frame(minHeight: 44)
                    .background(.ultraThinMaterial, in: Capsule())
            }
        }
    }
}



struct GlassButtonStyle: ButtonStyle {
    var circular: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .modifier(GlassModifier(circular: circular))
            .opacity(configuration.isPressed ? 0.7 : 1)
    }
}

struct SessionListView: View {
    @EnvironmentObject var appState: AppState
    @StateObject private var viewModel = SessionListViewModel()
    @State private var confirmSignOut = false

    private var menuLabel: some View {
        HStack(spacing: 6) {
            Image(systemName: "desktopcomputer")
            Text(appState.selectedWorker?.displayName ?? "Sessions")
                .lineLimit(1)
                .truncationMode(.tail)
        }
    }

    var body: some View {
        Group {
            if viewModel.sessions.isEmpty && !viewModel.isLoading {
                ContentUnavailableView {
                    Label("No Sessions", systemImage: "bubble.left.and.bubble.right")
                } description: {
                    Text("Create a new session to get started")
                } actions: {
                    Button("New Session") {
                        Task {
                            await viewModel.startNewSession(appState: appState)
                        }
                    }
                    .buttonStyle(.borderedProminent)
                }
            } else {
                List {
                    ForEach(viewModel.sessions) { session in
                        NavigationLink(value: session) {
                            SessionRowView(session: session)
                        }
                        .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
                        .listRowSeparator(.hidden)
                        .listRowBackground(Color.clear)
                        .contextMenu {
                            Button {
                                viewModel.sessionToRename = session
                            } label: {
                                Label("Rename", systemImage: "pencil")
                            }

                            Button(role: .destructive) {
                                viewModel.sessionToDelete = session
                            } label: {
                                Label("Delete", systemImage: "trash")
                            }
                        }
                        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                            Button("Delete", systemImage: "trash", role: .destructive) {
                                viewModel.sessionToDelete = session
                            }
                            .labelStyle(.iconOnly)
                        }
                    }
                }
                .listStyle(.plain)
                .scrollIndicators(.hidden)
                .refreshable {
                    await viewModel.loadSessions()
                }
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                Menu {
                    if let worker = appState.selectedWorker {
                        Section("Worker") {
                            Label(worker.displayName, systemImage: "desktopcomputer")
                            if !worker.workspace.isEmpty {
                                Label(worker.workspace, systemImage: "folder")
                            }
                            if !worker.model.isEmpty {
                                Label(worker.model, systemImage: "cpu")
                            }
                        }
                    }
                    if let info = appState.connectionInfo {
                        Section("Hub") {
                            Label(info.name, systemImage: "point.3.connected.trianglepath.dotted")
                            if info.name != info.addressDisplay {
                                Label(info.addressDisplay, systemImage: "network")
                            }
                        }
                    }
                    Section {
                        Button {
                            appState.deselectWorker()
                        } label: {
                            Label("Switch Worker", systemImage: "arrow.left.arrow.right")
                        }
                        Button(role: .destructive) {
                            confirmSignOut = true
                        } label: {
                            Label("Sign Out", systemImage: "rectangle.portrait.and.arrow.right")
                        }
                    }
                } label: {
                    menuLabel
                }
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    Task {
                        await viewModel.startNewSession(appState: appState)
                    }
                } label: {
                    Image(systemName: "plus")
                }
                .accessibilityLabel("New Session")
            }
        }
        .sheet(item: $viewModel.modelChoice) { choice in
            HubModelPickerView(workerName: choice.workerName, models: choice.models, notice: choice.notice) { model in
                Task { await viewModel.createSession(modelID: model.id) }
            }
        }
        .confirmationDialog("Sign out of this Hub?", isPresented: $confirmSignOut, titleVisibility: .visible) {
            Button("Sign Out", role: .destructive) {
                Task { await appState.signOutOfHub() }
            }
        } message: {
            Text("This device is removed from the Hub's Signed-in devices. You can sign in again at any time.")
        }
        .confirmSessionDelete(viewModel)
        .sheet(item: $viewModel.sessionToRename) { session in
            RenameSessionView(session: session) { newTitle in
                await viewModel.renameSession(session, title: newTitle)
            }
        }
        .overlay {
            if viewModel.showsProgress {
                ProgressView()
            }
        }
        .alert("Error", isPresented: Binding(
            get: { viewModel.error != nil },
            set: { if !$0 { viewModel.error = nil } }
        )) {
            Button("OK") { viewModel.error = nil }
        } message: {
            Text(viewModel.error ?? "Unknown error")
        }
        .task {
            viewModel.client = appState.getClient()
            await viewModel.loadSessions()
        }
        .reloadOnSessionChanges(viewModel)
        .onChange(of: viewModel.connectionError) { _, connectionError in
            if let connectionError {
                viewModel.connectionError = nil
                appState.handle(connectionError)
            }
        }
    }
}

/// The Hub's session list has no message counts, so there's no "new" marker.
struct SessionRowView: View {
    let session: Session
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 8) {
                Text(session.displayTitle)
                    .font(.headline)
                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? 3 : 1)

                Spacer(minLength: 8)

                // No room for the short ID at the largest text sizes.
                if !dynamicTypeSize.isAccessibilitySize {
                    Text(session.shortID)
                        .font(.caption)
                        .foregroundColor(.secondary)
                        .monospaced()
                }
            }

            Text(session.updatedDisplay)
                .font(.caption)
                .foregroundColor(.secondary)
        }
        .padding(.vertical, 4)
    }
}

@MainActor
class SessionListViewModel: ObservableObject {
    @Published var sessions: [Session] = []
    @Published var isLoading = false
    @Published var sessionToRename: Session?
    /// A session waiting for the user to confirm it should be deleted.
    @Published var sessionToDelete: Session?
    @Published var error: String?
    /// An error that changes the connection (signed out of the Hub). The
    /// view hands it to AppState.
    @Published var connectionError: MuxdError?
    @Published var modelChoice: HubModelChoice?
    /// Creating a session (or loading its model list).
    @Published var isCreating = false
    /// The session "+" just created.
    @Published var createdSession: Session?

    /// The centered spinner: not on top of pull-to-refresh's own.
    var showsProgress: Bool {
        isCreating || (isLoading && sessions.isEmpty)
    }

    var client: MuxdClient?
    private weak var appState: AppState?

    struct HubModelChoice: Identifiable {
        let id = UUID()
        let workerName: String
        let models: [HubModel]
        /// Why the list is shown again, e.g. the chosen model was removed.
        var notice: String? = nil
    }

    /// Routes an error: signing out goes to AppState, the rest is shown here.
    private func report(_ error: Error) {
        if let muxdError = error as? MuxdError, muxdError == .signedOut {
            connectionError = muxdError
        } else {
            self.error = error.localizedDescription
        }
    }

    /// "+" and "New Session": a session is pinned to a model from the
    /// worker's model list, so pick one first when there's a choice.
    func startNewSession(appState: AppState, notice: String? = nil) async {
        self.appState = appState
        guard client != nil else {
            self.error = "Not connected."
            return
        }
        isLoading = true
        isCreating = true
        do {
            let models = try await appState.modelsForSelectedWorker()
            isLoading = false
            isCreating = false
            let usable = models.filter(\.isEnabled)
            if usable.isEmpty {
                self.error = models.isEmpty
                    ? "This worker has no model set up. Choose a model on the worker, then try again."
                    : "None of this worker's models can be used right now."
            } else if usable.count == 1 && models.count == 1 {
                await createSession(modelID: usable[0].id)
            } else {
                modelChoice = HubModelChoice(workerName: appState.selectedWorker?.displayName ?? "this worker", models: models, notice: notice)
            }
        } catch {
            isLoading = false
            isCreating = false
            report(error)
        }
    }

    func loadSessions() async {
        guard let client = client else { return }

        isLoading = true
        defer { isLoading = false }

        // Retry a few times: the Hub or worker may be restarting.
        var lastError: Error?
        for attempt in 1...3 {
            do {
                let fetchedSessions = try await client.listSessions(limit: 50)
                sessions = fetchedSessions.sorted { $0.updatedAt > $1.updatedAt }
                return
            } catch let muxdError as MuxdError where muxdError != .connectionFailed && muxdError != .invalidResponse {
                // The Hub answered: retrying won't change it.
                report(muxdError)
                return
            } catch {
                lastError = error
                if attempt < 3 {
                    try? await Task.sleep(nanoseconds: 500_000_000)
                }
            }
        }
        if let lastError, sessions.isEmpty {
            report(lastError)
        }
    }

    func createSession(modelID: String) async {
        guard let client = client else {
            self.error = "Not connected."
            return
        }

        isLoading = true
        isCreating = true
        defer {
            isLoading = false
            isCreating = false
        }

        do {
            let id = try await client.createSession(modelID: modelID)
            await loadSessions()
            if let created = sessions.first(where: { $0.id == id }) {
                createdSession = created
            } else {
                createdSession = try? await client.getSession(id: id)
            }
            postChange()
        } catch MuxdError.modelUnavailable {
            // The model was removed on the Hub since the list was loaded: pick again.
            isLoading = false
            isCreating = false
            if let appState {
                await startNewSession(appState: appState, notice: "That model isn't available on the Hub any more. Pick another one.")
            } else {
                self.error = MuxdError.modelUnavailable("").localizedDescription
            }
        } catch {
            report(error)
        }
    }

    func deleteSessionByID(_ id: String) async {
        guard let client = client else {
            self.error = "Not connected."
            return
        }

        do {
            try await client.deleteSession(id: id)
            sessions.removeAll { $0.id == id }
            postChange(deletedID: id)
        } catch {
            report(error)
        }
    }

    func renameSession(_ session: Session, title: String) async {
        guard let client = client else {
            self.error = "Not connected."
            return
        }

        do {
            try await client.renameSession(sessionID: session.id, title: title)
            await loadSessions()
            sessionToRename = nil
            postChange()
        } catch {
            report(error)
        }
    }

    /// Other session lists (the iPad sidebar and detail list) reload.
    private func postChange(deletedID: String? = nil) {
        NotificationCenter.default.post(
            name: .sessionsDidChange,
            object: self,
            userInfo: deletedID.map { [SessionListViewModel.deletedIDKey: $0] }
        )
    }

    static let deletedIDKey = "deletedID"
}

extension Notification.Name {
    /// A session was created, renamed or deleted.
    static let sessionsDidChange = Notification.Name("sessionsDidChange")
}

struct RenameSessionView: View {
    @Environment(\.dismiss) private var dismiss
    let session: Session
    let onRename: (String) async -> Void

    @State private var title: String = ""

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Title", text: $title)
                        .autocapitalization(.sentences)
                } footer: {
                    Text("Enter a new title for this session")
                }
            }
            .navigationTitle("Rename Session")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        Task {
                            await onRename(title)
                            dismiss()
                        }
                    }
                    .disabled(title.isEmpty)
                }
            }
            .onAppear {
                title = session.title
            }
        }
    }
}

/// Asks before deleting a session: it removes the whole conversation on the worker.
private struct ConfirmSessionDelete: ViewModifier {
    @ObservedObject var viewModel: SessionListViewModel

    func body(content: Content) -> some View {
        content.confirmationDialog(
            "Delete \u{201C}\(viewModel.sessionToDelete?.displayTitle ?? "this session")\u{201D}?",
            isPresented: Binding(
                get: { viewModel.sessionToDelete != nil },
                set: { if !$0 { viewModel.sessionToDelete = nil } }
            ),
            titleVisibility: .visible,
            presenting: viewModel.sessionToDelete
        ) { session in
            Button("Delete Session", role: .destructive) {
                Task { await viewModel.deleteSessionByID(session.id) }
            }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("The conversation is removed from the worker. This can't be undone.")
        }
    }
}

extension View {
    func confirmSessionDelete(_ viewModel: SessionListViewModel) -> some View {
        modifier(ConfirmSessionDelete(viewModel: viewModel))
    }

    /// Reloads when another list changed the sessions.
    func reloadOnSessionChanges(_ viewModel: SessionListViewModel) -> some View {
        onReceive(NotificationCenter.default.publisher(for: .sessionsDidChange)) { note in
            guard note.object as AnyObject? !== viewModel else { return }
            Task { await viewModel.loadSessions() }
        }
    }
}
