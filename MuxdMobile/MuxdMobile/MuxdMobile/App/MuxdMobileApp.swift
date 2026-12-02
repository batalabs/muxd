// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Sentry
import SwiftUI

struct AppGlassModifier: ViewModifier {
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

struct AppGlassButtonStyle: ButtonStyle {
    var circular: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .modifier(AppGlassModifier(circular: circular))
            .opacity(configuration.isPressed ? 0.7 : 1)
    }
}

@main
struct MuxdMobileApp: App {
    @StateObject private var appState = AppState()
    @StateObject private var biometricManager = BiometricManager()
    @AppStorage("appTheme") private var appTheme: AppTheme = .system
    @Environment(\.scenePhase) private var scenePhase
    /// Hides the chats in the app switcher when the app lock is on.
    @State private var showPrivacyCover = false

    init() {
        let dsn = Bundle.main.infoDictionary?["SENTRY_DSN"] as? String ?? ""
        // Off unless a real DSN is configured: empty, unexpanded, or the example's placeholder.
        guard !dsn.isEmpty, dsn != "$(SENTRY_DSN)", !dsn.contains("your_key") else {
            print("⚠️ Sentry DSN not configured — skipping initialization")
            return
        }
        SentrySDK.start { options in
            options.dsn = dsn
            options.enableAutoSessionTracking = true
            options.enableCaptureFailedRequests = true
            options.experimental.enableLogs = true
            // Hub sign-in credentials are bearer headers;
            // never send headers, cookies or request bodies to Sentry.
            options.sendDefaultPii = false
            options.beforeSend = { event in
                if let request = event.request {
                    request.headers = nil
                    request.cookies = nil
                    request.queryString = nil
                    request.bodySize = nil
                }
                return event
            }
            #if DEBUG
            options.debug = true
            options.environment = "development"
            #else
            options.environment = "production"
            #endif
        }
        SentrySDK.logger.info("App launched")
    }

    var body: some Scene {
        WindowGroup {
            ContentView()
                .environmentObject(appState)
                .environmentObject(biometricManager)
                .preferredColorScheme(appTheme.colorScheme)
                // Links in model and tool output: web links only.
                .environment(\.openURL, OpenURLAction { url in
                    LinkPolicy.isAllowed(url) ? .systemAction : .discarded
                })
                .overlay {
                    if biometricManager.isLocked {
                        LockScreenView()
                            .environmentObject(biometricManager)
                    } else if showPrivacyCover {
                        PrivacyCoverView()
                    }
                }
        }
        .onChange(of: scenePhase) { oldPhase, newPhase in
            showPrivacyCover = newPhase != .active && biometricManager.biometricEnabled
            if newPhase == .background {
                biometricManager.lockIfEnabled()
            } else if newPhase == .active && oldPhase == .background {
                NotificationCenter.default.post(name: .appDidForeground, object: nil)
            }
        }
    }
}

/// Covers the window in the app switcher: the logo on a plain background.
struct PrivacyCoverView: View {
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        ZStack {
            (colorScheme == .dark ? Color.black : Color.white)
                .ignoresSafeArea()

            Image("Logo")
                .resizable()
                .frame(width: 80, height: 80)
                .cornerRadius(16)
                .accessibilityHidden(true)
        }
    }
}

struct LockScreenView: View {
    @EnvironmentObject var biometricManager: BiometricManager
    @Environment(\.colorScheme) private var colorScheme
    @ScaledMetric(relativeTo: .largeTitle) private var titleSize: CGFloat = 32

    var body: some View {
        ZStack {
            (colorScheme == .dark ? Color.black : Color.white)
                .ignoresSafeArea()

            VStack(spacing: 24) {
                Image("Logo")
                    .resizable()
                    .frame(width: 80, height: 80)
                    .cornerRadius(16)

                Text("muxd")
                    .font(.system(size: titleSize, weight: .bold))

                Text("Locked")
                    .font(.subheadline)
                    .foregroundColor(.secondary)

                Button {
                    Task {
                        await biometricManager.authenticate()
                    }
                } label: {
                    Label("Unlock with \(biometricManager.biometricTypeName)", systemImage: biometricManager.biometricIcon)
                        .font(.headline)
                        .padding()
                        .frame(maxWidth: .infinity)
                        .background(Color.accentColor)
                        .foregroundColor(.white)
                        .cornerRadius(12)
                }
                .padding(.horizontal, 40)
                .padding(.top, 20)
            }
        }
        .task {
            _ = await biometricManager.authenticate()
        }
    }
}

struct ContentView: View {
    @EnvironmentObject var appState: AppState

    var body: some View {
        AdaptiveRootView()
    }
}

struct HomeView: View {
    @EnvironmentObject var appState: AppState
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var showScanner = false
    @ScaledMetric(relativeTo: .largeTitle) private var titleSize: CGFloat = 36

    var body: some View {
        NavigationStack {
            GeometryReader { geometry in
                // Scrolls at large text sizes; centered otherwise.
                ScrollView {
                    VStack(spacing: 0) {
                        VStack(spacing: 8) {
                            // Same logo as on iPad; no room for it at the largest text sizes.
                            if !dynamicTypeSize.isAccessibilitySize {
                                Image("Logo")
                                    .resizable()
                                    .frame(width: 80, height: 80)
                                    .cornerRadius(16)
                                    .padding(.bottom, 4)
                                    .accessibilityHidden(true)
                            }
                            Text("muxd")
                                .font(.system(size: titleSize, weight: .bold))
                            Text("AI Coding Agent")
                                .font(.subheadline)
                                .foregroundColor(.secondary)
                        }

                        AddHubButtons(showScanner: $showScanner)
                            .padding(.horizontal, 24)
                            .padding(.top, 40)
                    }
                    .padding(.vertical, 24)
                    .frame(maxWidth: .infinity, minHeight: geometry.size.height)
                }
                .scrollBounceBehavior(.basedOnSize)
            }
            .navigationBarTitleDisplayMode(.inline)
        }
        .hubScanner(isPresented: $showScanner)
        .alert(item: $appState.error) { error in
            Alert(
                title: Text("Connection Error"),
                message: Text(error.localizedDescription),
                dismissButton: .default(Text("OK"))
            )
        }
    }
}

/// Hub cards: as many ~220pt columns as fit, one at accessibility text sizes.
enum HubGrid {
    static func columns(spacing: CGFloat, dynamicTypeSize: DynamicTypeSize) -> [GridItem] {
        dynamicTypeSize.isAccessibilitySize
            ? [GridItem(.flexible(), spacing: spacing)]
            : [GridItem(.adaptive(minimum: 220), spacing: spacing)]
    }
}

struct ClientsView: View {
    @EnvironmentObject var appState: AppState
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var showScanner = false
    @State private var showAddOptions = false
    @State private var connectionToRename: ConnectionInfo?
    @State private var connectingToID: String? = nil

    var body: some View {
        NavigationStack(path: $appState.hubsPath) {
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
                        LazyVGrid(columns: HubGrid.columns(spacing: 12, dynamicTypeSize: dynamicTypeSize), spacing: 12) {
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
                        .padding(.horizontal, 16)
                        .padding(.top, 8)
                    }
                    .scrollIndicators(.hidden)
                }
            }
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .principal) {
                    HStack(spacing: 8) {
                        Image(systemName: "point.3.connected.trianglepath.dotted")
                        Text("Hubs")
                    }
                    .padding(.horizontal, 8)
                    .modifier(AppGlassModifier())
                }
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
                    SessionListView()
                }
            }
            .navigationDestination(for: Session.self) { session in
                ChatView(session: session)
            }
        }
        // AppState trims the path when the worker closes or the Hub signs out.
        .onChange(of: appState.pendingDestination) { _, _ in consumePendingDestination() }
        .onAppear { consumePendingDestination() }
        .onChange(of: appState.sessionToOpen) { _, session in
            // Replace the open chat with the new session.
            guard let session else { return }
            appState.sessionToOpen = nil
            if !appState.hubsPath.isEmpty { appState.hubsPath.removeLast() }
            appState.hubsPath.append(session)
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
        .alert(item: $appState.error) { error in
            Alert(
                title: Text("Connection Error"),
                message: Text(error.localizedDescription),
                dismissButton: .default(Text("OK"))
            )
        }
    }

    private func connectTo(_ connection: ConnectionInfo) {
        guard connectingToID == nil else { return }
        connectingToID = connection.id
        Task { @MainActor in
            // appState.connect sets pendingDestination, which navigates.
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
