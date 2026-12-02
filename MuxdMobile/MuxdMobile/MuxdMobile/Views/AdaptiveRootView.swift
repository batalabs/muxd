import SwiftUI

// MARK: - Adaptive Root View

/// Root view that adapts between TabView (iPhone) and NavigationSplitView (iPad)
struct AdaptiveRootView: View {
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @EnvironmentObject var appState: AppState
    
    var body: some View {
        Group {
            if horizontalSizeClass == .regular {
                // iPad: Use NavigationSplitView for sidebar navigation
                iPadRootView()
            } else {
                // iPhone: Use existing TabView
                iPhoneTabView()
            }
        }
        .modifier(HubFlowsModifier())
    }
}

// MARK: - Hub sign-in and migration

/// Presents the Hub sign-in sheet, certificate prompts and the one-time
/// notice about removed worker connections from anywhere in the app, and
/// keeps the Hub sign-in fresh when the app returns to the foreground.
struct HubFlowsModifier: ViewModifier {
    @EnvironmentObject var appState: AppState

    func body(content: Content) -> some View {
        content
            .sheet(item: $appState.hubSignInRequest) { request in
                HubSignInView(request: request)
                    .environmentObject(appState)
            }
            .sheet(item: $appState.hubCertificatePrompt) { prompt in
                HubCertificatePromptView(prompt: prompt)
                    .environmentObject(appState)
            }
            .alert("Connect to Your Hub", isPresented: Binding(
                get: { appState.showWorkerRemovalNotice },
                set: { if !$0 { appState.dismissWorkerRemovalNotice() } }
            )) {
                Button("OK") { appState.dismissWorkerRemovalNotice() }
            } message: {
                Text("Direct worker connections were removed. Connect to your Hub instead: scan its QR code or enter its address.")
            }
            .onReceive(NotificationCenter.default.publisher(for: .appDidForeground)) { _ in
                Task { await appState.verifyHubSignIn() }
            }
    }
}

// MARK: - iPhone Tab View

/// iPhone TabView - preserves existing behavior
struct iPhoneTabView: View {
    @EnvironmentObject var appState: AppState

    /// The tab, shared with the iPad sidebar. A sidebar chat shows under Hubs.
    private var selectedTab: Binding<SidebarItem> {
        Binding(
            get: {
                switch appState.selectedSidebarItem {
                case .connections, .session: return .connections
                case .settings: return .settings
                case .home, nil: return .home
                }
            },
            set: { appState.selectedSidebarItem = $0 }
        )
    }

    var body: some View {
        TabView(selection: selectedTab) {
            HomeView()
                .tabItem {
                    Image(systemName: "house")
                    Text("Home")
                }
                .tag(SidebarItem.home)
            
            ClientsView()
                .tabItem {
                    Image(systemName: "point.3.connected.trianglepath.dotted")
                    Text("Hubs")
                }
                .tag(SidebarItem.connections)
            
            NavigationStack {
                ConfigView()
            }
            .tabItem {
                Image(systemName: "gear")
                Text("Settings")
            }
            .tag(SidebarItem.settings)
        }
        .onAppear {
            // From the iPad layout with a sidebar chat open: keep it open under Hubs.
            if case .session(let session) = appState.selectedSidebarItem {
                appState.selectedSidebarItem = .connections
                appState.showSessionList(opening: session)
            }
        }
        .onChange(of: appState.pendingDestination) { _, destination in
            // Connecting from Home: show the Connections tab, which navigates.
            if destination != nil { appState.selectedSidebarItem = .connections }
        }
    }
}

// MARK: - iPad Root View with NavigationSplitView

/// iPad root view with NavigationSplitView for split-view navigation
struct iPadRootView: View {
    @EnvironmentObject var appState: AppState
    @State private var columnVisibility: NavigationSplitViewVisibility = .all
    
    // For showing sheets from sidebar
    @State private var showScanner = false
    
    var body: some View {
        NavigationSplitView(columnVisibility: $columnVisibility) {
            SidebarView(selectedSidebarItem: $appState.selectedSidebarItem)
                .toolbar {
                    ToolbarItem(placement: .topBarTrailing) {
                        Menu {
                            Button {
                                showScanner = true
                            } label: {
                                Label("Scan the Hub's QR Code", systemImage: "qrcode.viewfinder")
                            }
                            Button {
                                appState.hubSignInRequest = HubSignInRequest()
                            } label: {
                                Label("Enter Address or Code", systemImage: "keyboard")
                            }
                        } label: {
                            Image(systemName: "plus")
                        }
                        .accessibilityLabel("Add a Hub")
                    }
                }
        } detail: {
            detailView
        }
        .navigationSplitViewStyle(.balanced)
        .hubScanner(isPresented: $showScanner)
        .onChange(of: appState.isConnected) { _, connected in
            guard !connected else { return }
            if !appState.isHubConnected {
                // Reset to home when disconnected (AppState clears the Hubs path)
                appState.selectedSidebarItem = .home
            } else if case .session = appState.selectedSidebarItem {
                // The worker closed: its chats can't stay open.
                appState.selectedSidebarItem = .connections
            }
        }
        .onChange(of: appState.pendingDestination) { _, destination in
            // The Connections view navigates once it's showing.
            if destination != nil { appState.selectedSidebarItem = .connections }
        }
        .onChange(of: appState.sessionToOpen) { _, session in
            // A chat opened from the sidebar: switch it to the new session.
            guard let session, case .session = appState.selectedSidebarItem else { return }
            appState.sessionToOpen = nil
            appState.selectedSidebarItem = .session(session)
        }
        .onReceive(NotificationCenter.default.publisher(for: .sessionsDidChange)) { note in
            // The open chat was deleted: back to the session list.
            guard let deletedID = note.userInfo?[SessionListViewModel.deletedIDKey] as? String,
                  case .session(let session) = appState.selectedSidebarItem,
                  session.id == deletedID else { return }
            if appState.hubsPath.isEmpty { appState.showSessionList() }
            appState.selectedSidebarItem = .connections
        }
        .alert(item: $appState.error) { error in
            Alert(
                title: Text("Connection Error"),
                message: Text(error.localizedDescription),
                dismissButton: .default(Text("OK"))
            )
        }
    }
    
    @ViewBuilder
    private var detailView: some View {
        switch appState.selectedSidebarItem {
        case .home, nil:
            NavigationStack {
                iPadHomeView()
            }
            
        case .connections:
            // Its own path, kept while another item is showing.
            NavigationStack(path: $appState.hubsPath) {
                iPadConnectionsView()
            }
            
        case .settings:
            NavigationStack {
                ConfigView()
            }
            
        case .session(let session):
            NavigationStack {
                // A new identity per session, so picking another one builds a fresh chat.
                ChatView(session: session)
                    .id(session.id)
            }
        }
    }
}

// MARK: - iPad Home View

/// iPad Home view with quick connect options
struct iPadHomeView: View {
    @EnvironmentObject var appState: AppState
    @State private var showScanner = false
    @ScaledMetric(relativeTo: .largeTitle) private var titleSize: CGFloat = 48

    var body: some View {
        VStack(spacing: 0) {
            Spacer()

            VStack(spacing: 12) {
                Image("Logo")
                    .resizable()
                    .frame(width: 100, height: 100)
                    .cornerRadius(20)
                Text("muxd")
                    .font(.system(size: titleSize, weight: .bold))
                Text("AI Coding Agent")
                    .font(.title3)
                    .foregroundColor(.secondary)
            }

            AddHubButtons(showScanner: $showScanner, maxWidth: 400)
                .padding(.horizontal, 48)
                .padding(.top, 60)

            Spacer()
        }
        .navigationTitle("Home")
        .navigationBarTitleDisplayMode(.inline)
        .hubScanner(isPresented: $showScanner)
    }
}

// MARK: - iPad Connections View

/// iPad Connections view with grid layout
struct iPadConnectionsView: View {
    @EnvironmentObject var appState: AppState
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var showScanner = false
    @State private var showAddOptions = false
    @State private var connectionToRename: ConnectionInfo?
    @State private var connectingToID: String? = nil
    
    var body: some View {
        Group {
            if appState.savedConnections.isEmpty {
                ContentUnavailableView {
                    Label("No Hubs", systemImage: "point.3.connected.trianglepath.dotted")
                } description: {
                    Text("Add your Hub to use its workers.")
                } actions: {
                    Button("Scan the Hub's QR Code") { showScanner = true }
                        .buttonStyle(.borderedProminent)
                    Button("Enter Address or Code") { appState.hubSignInRequest = HubSignInRequest() }
                }
            } else {
                ScrollView {
                    LazyVGrid(columns: HubGrid.columns(spacing: 16, dynamicTypeSize: dynamicTypeSize), spacing: 16) {
                        ForEach(appState.savedConnections) { connection in
                            HubConnectionCard(
                                connection: connection,
                                isConnecting: connectingToID == connection.id,
                                isDisabled: connectingToID != nil && connectingToID != connection.id,
                                onConnect: { connectTo(connection) },
                                onRename: { connectionToRename = connection },
                                onRemove: {
                                    withAnimation { appState.removeConnection(id: connection.id) }
                                }
                            )
                            .id(connection.id)
                        }
                    }
                    .padding(.horizontal, 32)
                    .padding(.top, 16)
                }
                .scrollIndicators(.hidden)
            }
        }
        .navigationTitle("Hubs")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    showAddOptions = true
                } label: {
                    Image(systemName: "plus")
                }
                .accessibilityLabel("Add a Hub")
            }
        }
        .navigationDestination(for: String.self) { destination in
            switch destination {
            case "workerPicker":
                WorkerPickerView(navigationPath: $appState.hubsPath)
            default:
                iPadSessionListView()
            }
        }
        .onChange(of: appState.pendingDestination) { _, _ in consumePendingDestination() }
        .onAppear { consumePendingDestination() }
        .onChange(of: appState.sessionToOpen) { _, session in
            guard let session else { return }
            appState.sessionToOpen = nil
            if !appState.hubsPath.isEmpty { appState.hubsPath.removeLast() }
            appState.hubsPath.append(session)
        }
        .navigationDestination(for: Session.self) { session in
            ChatView(session: session)
        }
        .confirmationDialog("Add a Hub", isPresented: $showAddOptions, titleVisibility: .visible) {
            Button("Scan the Hub's QR Code") { showScanner = true }
            Button("Enter Address or Code") { appState.hubSignInRequest = HubSignInRequest() }
            Button("Cancel", role: .cancel) {}
        }
        .hubScanner(isPresented: $showScanner)
        .sheet(item: $connectionToRename) { connection in
            RenameConnectionView(connection: connection) { newName in
                appState.renameConnection(id: connection.id, name: newName)
            }
        }
    }
    
    private func connectTo(_ connection: ConnectionInfo) {
        guard connectingToID == nil else { return }
        connectingToID = connection.id
        Task { @MainActor in
            async let connect: () = appState.connect(with: connection)
            async let delay: () = Task.sleep(nanoseconds: 1_000_000_000)
            _ = await (connect, try? delay)
            connectingToID = nil
        }
    }

    private func consumePendingDestination() {
        guard let destination = appState.pendingDestination else { return }
        appState.pendingDestination = nil
        var path = NavigationPath()
        path.append(destination == .workerPicker ? "workerPicker" : "sessions")
        appState.hubsPath = path
    }
}

// MARK: - iPad Session List View

/// iPad Session list view with wider layout
struct iPadSessionListView: View {
    @EnvironmentObject var appState: AppState
    @StateObject private var viewModel = SessionListViewModel()
    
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
        .navigationTitle("Sessions")
        .navigationBarTitleDisplayMode(.inline)
        .navigationDestination(for: Session.self) { session in
            ChatView(session: session)
        }
        .toolbar {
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
