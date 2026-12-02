import SwiftUI

// MARK: - Navigation Items for iPad Split View

/// Represents items that can be selected in the iPad sidebar
enum SidebarItem: Identifiable, Hashable {
    case home
    case connections
    case settings
    case session(Session)
    
    var id: String {
        switch self {
        case .home: return "home"
        case .connections: return "connections"
        case .settings: return "settings"
        case .session(let session): return "session_\(session.id)"
        }
    }
}

// MARK: - iPad Sidebar View

/// Sidebar for iPad split-view navigation showing navigation options and session list
struct SidebarView: View {
    @EnvironmentObject var appState: AppState
    @StateObject private var sessionViewModel = SessionListViewModel()
    @Binding var selectedSidebarItem: SidebarItem?
    
    var body: some View {
        List(selection: $selectedSidebarItem) {
            // Navigation Section
            Section {
                Label("Home", systemImage: "house")
                    .tag(SidebarItem.home)
                
                Label("Hubs", systemImage: "point.3.connected.trianglepath.dotted")
                    .tag(SidebarItem.connections)
                
                Label("Settings", systemImage: "gear")
                    .tag(SidebarItem.settings)
            }
            
            // Connection Status
            if appState.isConnected {
                Section {
                    connectionStatusView
                } header: {
                    Text("Connected to")
                }
                
                // Sessions Section
                Section {
                    if sessionViewModel.isLoading && sessionViewModel.sessions.isEmpty {
                        HStack {
                            Spacer()
                            ProgressView()
                            Spacer()
                        }
                    } else if sessionViewModel.sessions.isEmpty {
                        Text("No Sessions")
                            .foregroundColor(.secondary)
                            .font(.subheadline)
                    } else {
                        ForEach(sessionViewModel.sessions) { session in
                            SessionSidebarRow(session: session)
                                .tag(SidebarItem.session(session))
                                .contextMenu {
                                    
                                    Button {
                                        sessionViewModel.sessionToRename = session
                                    } label: {
                                        Label("Rename", systemImage: "pencil")
                                    }
                                    
                                    Button(role: .destructive) {
                                        sessionViewModel.sessionToDelete = session
                                    } label: {
                                        Label("Delete", systemImage: "trash")
                                    }
                                }
                        }
                    }
                } header: {
                    HStack {
                        Text("Sessions")
                        Spacer()
                        Button {
                            Task {
                                await sessionViewModel.startNewSession(appState: appState)
                            }
                        } label: {
                            Image(systemName: "plus.circle")
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("New Session")
                    }
                }
            }
        }
        .listStyle(.sidebar)
        .navigationTitle("muxd")
        .sheet(item: $sessionViewModel.modelChoice) { choice in
            HubModelPickerView(workerName: choice.workerName, models: choice.models, notice: choice.notice) { model in
                Task { await sessionViewModel.createSession(modelID: model.id) }
            }
        }
        .confirmSessionDelete(sessionViewModel)
        .sheet(item: $sessionViewModel.sessionToRename) { session in
            RenameSessionView(session: session) { newTitle in
                await sessionViewModel.renameSession(session, title: newTitle)
            }
        }
        .alert("Error", isPresented: Binding(
            get: { sessionViewModel.error != nil },
            set: { if !$0 { sessionViewModel.error = nil } }
        )) {
            Button("OK") { sessionViewModel.error = nil }
        } message: {
            Text(sessionViewModel.error ?? "Unknown error")
        }
        .task {
            sessionViewModel.client = appState.getClient()
            await sessionViewModel.loadSessions()
        }
        .onChange(of: appState.isConnected) { _, connected in
            sessionViewModel.client = appState.getClient()
            if connected {
                Task {
                    await sessionViewModel.loadSessions()
                }
            } else {
                sessionViewModel.sessions = []
            }
        }
        .reloadOnSessionChanges(sessionViewModel)
        .onChange(of: sessionViewModel.createdSession) { _, session in
            // "+" opens the new session.
            guard let session else { return }
            sessionViewModel.createdSession = nil
            selectedSidebarItem = .session(session)
        }
        .onChange(of: sessionViewModel.connectionError) { _, connectionError in
            if let connectionError {
                sessionViewModel.connectionError = nil
                appState.handle(connectionError)
            }
        }
    }
    
    @ViewBuilder
    private var connectionStatusView: some View {
        if let worker = appState.selectedWorker {
            VStack(alignment: .leading, spacing: 4) {
                HStack {
                    Image(systemName: "desktopcomputer")
                        .foregroundColor(.accentColor)
                    Text(worker.displayName)
                        .font(.headline)
                        .lineLimit(1)
                }
                Text("via \(appState.connectionInfo?.name ?? "Hub")")
                    .font(.caption)
                    .foregroundColor(.secondary)
            }
        }
    }
}

// MARK: - Session Sidebar Row

/// Compact row view for session list in sidebar
struct SessionSidebarRow: View {
    let session: Session

    var body: some View {
        HStack(spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(session.displayTitle)
                    .font(.subheadline)
                    .lineLimit(1)
                
                Text(session.updatedDisplay)
                    .font(.caption2)
                    .foregroundColor(.secondary)
            }
        }
        .padding(.vertical, 2)
    }
}
