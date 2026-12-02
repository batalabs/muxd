// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation
import Combine
import SwiftUI
import UIKit

/// Where the Connections screen should navigate after a connection step.
enum AppDestination: Equatable {
    case sessions
    case workerPicker
}

/// A Hub's certificate needs the user's confirmation after sign-in, e.g.
/// because it changed.
struct HubCertificatePrompt: Identifiable, Equatable {
    let id = UUID()
    let connectionID: String
    let certificate: HubCertificate
    let previousFingerprint: String?
}

/// Asks the root view to show the Hub sign-in sheet.
struct HubSignInRequest: Identifiable, Equatable {
    let id = UUID()
    /// A Hub address or connect code to fill in.
    var address: String = ""
    /// Start right away (e.g. after scanning a connect code).
    var startImmediately = false
    /// A saved Hub this sign-in replaces (e.g. after being signed out). It
    /// keeps its ID and name.
    var replacingConnectionID: String?
    /// Why sign-in is needed, shown at the top of the sheet.
    var reason: String?
}

@MainActor
class AppState: ObservableObject {
    /// A worker on the signed-in Hub is picked and its session client is ready.
    @Published var isConnected = false
    /// The Hub in use.
    @Published var connectionInfo: ConnectionInfo?
    @Published var currentSession: Session?
    @Published var error: AppError?
    @Published var savedConnections: [ConnectionInfo] = []
    @Published var pendingDestination: AppDestination?

    @Published var hubWorkers: [HubWorker] = []
    @Published var selectedWorker: HubWorker?
    @Published var isLoadingWorkers = false
    @Published var workersError: String?
    @Published var hubSignInRequest: HubSignInRequest?
    /// A Hub certificate to confirm before the app talks to that Hub again.
    @Published var hubCertificatePrompt: HubCertificatePrompt?
    /// A session to open in place of the current chat (e.g. a new session
    /// after the old one's model was removed).
    @Published var sessionToOpen: Session?
    /// Saved direct worker connections were removed; explain once.
    @Published var showWorkerRemovalNotice = false

    // Navigation shared by the iPhone and iPad layouts, so a size-class
    // change (Split View, Stage Manager) keeps the open screen.
    /// The selected tab (iPhone) or sidebar item (iPad).
    @Published var selectedSidebarItem: SidebarItem? = .home
    /// The Hubs stack: Hub grid → worker picker → sessions → chat.
    @Published var hubsPath = NavigationPath()

    private var client: MuxdClient?
    private var sseClient: SSEClient?
    private var hubClient: HubAccountClient?
    /// The signed-in Hub credential, in memory only while connected. The
    /// copy at rest is in the Keychain.
    private var hubCredential: String?

    /// Signed in to a Hub (a worker may or may not be picked yet).
    var isHubConnected: Bool {
        connectionInfo != nil && hubClient != nil && hubCredential != nil
    }

    static let workerRemovalNoticeKey = "pendingWorkerConnectionRemovalNotice"

    init() {
        migrateWorkerConnections()
        loadSavedConnections()
    }

    /// Direct worker connections (the retired QR pairing) are removed on
    /// launch, with their tokens. The notice stays pending until shown, so
    /// it appears exactly once even if the app quits first.
    private func migrateWorkerConnections() {
        if KeychainHelper.migrateSavedConnections() > 0 {
            UserDefaults.standard.set(true, forKey: Self.workerRemovalNoticeKey)
        }
        showWorkerRemovalNotice = UserDefaults.standard.bool(forKey: Self.workerRemovalNoticeKey)
    }

    func dismissWorkerRemovalNotice() {
        UserDefaults.standard.removeObject(forKey: Self.workerRemovalNoticeKey)
        showWorkerRemovalNotice = false
    }

    // MARK: - Haptics

    private func hapticSuccess() {
        UINotificationFeedbackGenerator().notificationOccurred(.success)
    }

    private func hapticError() {
        UINotificationFeedbackGenerator().notificationOccurred(.error)
    }

    private func hapticLight() {
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
    }

    // MARK: - Connection

    func connect(with info: ConnectionInfo, silent: Bool = false) async {
        await connectHub(info, silent: silent)
    }

    private func clearHubState() {
        hubClient = nil
        hubCredential = nil
        hubWorkers = []
        selectedWorker = nil
        workersError = nil
    }

    private func resetConnectionState() {
        hubsPath = NavigationPath()
        sseClient?.cancel()
        connectionInfo = nil
        isConnected = false
        client = nil
        sseClient = nil
        clearHubState()
    }

    func disconnect() {
        resetConnectionState()
        currentSession = nil
        KeychainHelper.deleteConnectionInfo()
        hapticLight()
    }

    func restoreConnection() async {
        if let savedInfo = KeychainHelper.loadConnectionInfo() {
            await connect(with: savedInfo, silent: true)
        }
    }

    // MARK: - Hub: connect, sign in, sign out

    private func connectHub(_ info: ConnectionInfo, silent: Bool) async {
        guard let origin = info.hubOrigin else {
            if !silent { error = .connectionFailed("This Hub connection has no address.") }
            return
        }
        guard let credential = HubCredentialStore.load(connectionID: info.id) else {
            if !silent {
                hubSignInRequest = HubSignInRequest(
                    address: origin.absoluteString,
                    replacingConnectionID: info.id,
                    reason: "Sign in to \(info.name) to continue."
                )
            }
            return
        }

        let account = HubAccountClient(origin: origin)
        do {
            // Checks the credential and renews it.
            try await account.status(credential: credential)
        } catch MuxdError.signedOut {
            handleSignedOut(info, prompt: !silent)
            return
        } catch let trustError as HubTrustError {
            if !silent { presentCertificatePrompt(trustError, connectionID: info.id) }
            return
        } catch {
            if !silent {
                self.error = .connectionFailed(describeHubError(error))
                hapticError()
            }
            return
        }

        sseClient?.cancel()
        client = nil
        sseClient = nil
        isConnected = false
        selectedWorker = nil
        hubWorkers = []
        hubClient = account
        hubCredential = credential
        connectionInfo = info
        KeychainHelper.save(connectionInfo: info)
        loadSavedConnections()
        pendingDestination = .workerPicker
        hapticSuccess()
        await refreshWorkers()
    }

    /// Stores a newly approved credential and connects. Reuses the replaced
    /// connection's ID and name, or an existing connection to the same Hub.
    func completeHubSignIn(origin: URL, credential: String, replacingConnectionID: String?) async {
        let replaced = replacingConnectionID.flatMap { id in savedConnections.first { $0.id == id } }
        let sameHub = savedConnections.first { $0.hubOrigin == origin }
        let id = replaced?.id ?? sameHub?.id ?? UUID().uuidString
        let info = ConnectionInfo(id: id, hubOrigin: origin, name: replaced?.name ?? sameHub?.name)

        guard HubCredentialStore.save(credential, connectionID: id) else {
            error = .connectionFailed("Couldn't save the sign-in to the Keychain.")
            return
        }
        if savedConnections.contains(where: { $0.id == id }) {
            KeychainHelper.updateConnection(info)
        } else {
            KeychainHelper.addConnection(info)
        }
        // Another saved connection to the same Hub would be a duplicate.
        if let sameHub, sameHub.id != id {
            KeychainHelper.removeConnection(id: sameHub.id)
        }
        loadSavedConnections()
        await connectHub(info, silent: false)
    }

    /// Signs out of the current Hub: revokes this device on the Hub (best
    /// effort) and deletes the credential. The connection stays saved so
    /// signing in again is one tap.
    func signOutOfHub() async {
        guard let info = connectionInfo else { return }
        if let hubClient, let credential = hubCredential {
            try? await hubClient.logout(credential: credential)
        }
        HubCredentialStore.delete(connectionID: info.id)
        disconnect()
    }

    /// Removes a saved connection. For a Hub, also revokes this device on
    /// the Hub when it still has a credential.
    func removeConnection(id: String) {
        let removed = savedConnections.first(where: { $0.id == id })
        if let info = removed,
           let origin = info.hubOrigin, let credential = HubCredentialStore.load(connectionID: id) {
            let account = HubAccountClient(origin: origin)
            Task { try? await account.logout(credential: credential) }
        }
        if connectionInfo?.id == id {
            disconnect()
        }
        KeychainHelper.removeConnection(id: id)
        loadSavedConnections()
        // Forget the Hub's pinned certificate once no saved connection uses it.
        if let origin = removed?.hubOrigin, !savedConnections.contains(where: { $0.hubOrigin == origin }) {
            HubPinStore.delete(origin: origin)
        }
    }

    // MARK: - Hub: certificates

    /// After sign-in, a certificate the pin doesn't vouch for is never
    /// accepted silently: the user reviews the fingerprint first.
    func presentCertificatePrompt(_ trustError: HubTrustError, connectionID: String) {
        switch trustError {
        case .untrusted(let cert):
            hubCertificatePrompt = HubCertificatePrompt(connectionID: connectionID, certificate: cert, previousFingerprint: nil)
        case .changed(let cert, let pinned):
            hubCertificatePrompt = HubCertificatePrompt(connectionID: connectionID, certificate: cert, previousFingerprint: pinned)
        case .mismatch, .invalid:
            error = .connectionFailed(trustError.localizedDescription)
        }
    }

    /// The user confirmed the fingerprint: pin it and connect again.
    func trustCertificate(_ prompt: HubCertificatePrompt) async {
        hubCertificatePrompt = nil
        guard HubPinStore.save(prompt.certificate.der, origin: prompt.certificate.origin) else {
            error = .connectionFailed("Couldn't save the Hub's certificate to the Keychain.")
            return
        }
        if let info = savedConnections.first(where: { $0.id == prompt.connectionID }) {
            await connectHub(info, silent: false)
        }
    }

    /// Any 401 from the Hub: the device was signed out or revoked. Forget
    /// the credential and go back to sign-in.
    func handleSignedOut(_ info: ConnectionInfo? = nil, prompt: Bool = true) {
        guard let info = info ?? connectionInfo else { return }
        HubCredentialStore.delete(connectionID: info.id)
        if connectionInfo?.id == info.id {
            resetConnectionState()
            currentSession = nil
            KeychainHelper.deleteConnectionInfo()
        }
        if prompt {
            hubSignInRequest = HubSignInRequest(
                address: info.hubURL,
                replacingConnectionID: info.id,
                reason: "You were signed out of \(info.name). This happens when the device is revoked on the Hub's Signed-in devices page or the sign-in expires."
            )
        }
    }

    /// Lets a view hand over an error it can't handle locally. Returns true
    /// when the error changed the connection (signed out, certificate changed).
    @discardableResult
    func handle(_ error: Error) -> Bool {
        if let trustError = error as? HubTrustError, let info = connectionInfo {
            resetConnectionState()
            currentSession = nil
            presentCertificatePrompt(trustError, connectionID: info.id)
            return true
        }
        switch error as? MuxdError {
        case .signedOut?:
            handleSignedOut()
            return true
        default:
            return false
        }
    }

    /// Re-checks (and renews) the Hub sign-in, e.g. when the app returns to
    /// the foreground.
    func verifyHubSignIn() async {
        guard let info = connectionInfo, let hubClient, let credential = hubCredential else { return }
        do {
            try await hubClient.status(credential: credential)
        } catch MuxdError.signedOut {
            handleSignedOut(info)
        } catch let trustError as HubTrustError {
            handle(trustError)
        } catch {
            // Offline or Hub unreachable: keep the sign-in and try later.
        }
    }

    private func describeHubError(_ error: Error) -> String {
        if let trustError = error as? HubTrustError { return trustError.localizedDescription }
        let ns = error as NSError
        if ns.domain == NSURLErrorDomain {
            switch ns.code {
            case NSURLErrorServerCertificateUntrusted, NSURLErrorServerCertificateHasUnknownRoot,
                 NSURLErrorServerCertificateHasBadDate, NSURLErrorServerCertificateNotYetValid,
                 NSURLErrorSecureConnectionFailed:
                return "The Hub's HTTPS certificate couldn't be verified. Sign in again with the connect code from the Hub's Settings → Network page."
            case NSURLErrorCannotFindHost, NSURLErrorCannotConnectToHost, NSURLErrorTimedOut,
                 NSURLErrorNotConnectedToInternet, NSURLErrorNetworkConnectionLost:
                return "Couldn't reach the Hub. Check the address and your network."
            default:
                break
            }
        }
        if error is DecodingError {
            return "The Hub's answer couldn't be read. Check that the app and the Hub are up to date."
        }
        return HubSignInModel.describe(error)
    }

    // MARK: - Hub: workers

    func refreshWorkers() async {
        guard let hubClient, let credential = hubCredential else { return }
        isLoadingWorkers = true
        defer { isLoadingWorkers = false }
        do {
            let workers = try await hubClient.listWorkers(credential: credential)
            hubWorkers = HubWorker.sorted(workers)
            workersError = nil
            // Keep the picked worker's details current.
            if let selected = selectedWorker, let fresh = hubWorkers.first(where: { $0.id == selected.id }) {
                selectedWorker = fresh
            }
        } catch MuxdError.signedOut {
            handleSignedOut()
        } catch let trustError as HubTrustError {
            workersError = trustError.localizedDescription
            handle(trustError)
        } catch let error where HubSignInModel.isCancellation(error) {
            // Dropped refresh (e.g. a worker was opened): nothing to report.
        } catch {
            workersError = describeHubError(error)
        }
    }

    func selectWorker(_ worker: HubWorker) {
        guard let info = connectionInfo, let origin = info.hubOrigin, let credential = hubCredential else { return }
        let endpoint = MuxdEndpoint(origin: origin, workerID: worker.id, credential: credential)
        guard let workerClient = MuxdClient(endpoint: endpoint), let workerSSE = SSEClient(endpoint: endpoint) else {
            error = .connectionFailed("Couldn't open \(worker.displayName).")
            return
        }
        sseClient?.cancel()
        client = workerClient
        sseClient = workerSSE
        selectedWorker = worker
        isConnected = true
        hapticSuccess()
    }

    func deselectWorker() {
        // Back to the worker list.
        while hubsPath.count > 1 { hubsPath.removeLast() }
        sseClient?.cancel()
        client = nil
        sseClient = nil
        selectedWorker = nil
        currentSession = nil
        isConnected = false
    }

    /// The models a new session on the picked worker can use.
    func modelsForSelectedWorker() async throws -> [HubModel] {
        guard let hubClient, let credential = hubCredential, let worker = selectedWorker else {
            throw MuxdError.serverError("Pick a worker first.")
        }
        return try await hubClient.listModels(workerID: worker.id, credential: credential)
    }

    /// The Hubs stack down to the worker's session list, optionally with a chat on top.
    func showSessionList(opening session: Session? = nil) {
        guard isConnected else { return }
        var path = NavigationPath()
        path.append("workerPicker")
        path.append("sessions")
        if let session { path.append(session) }
        hubsPath = path
    }

    // MARK: - Saved Connections

    func loadSavedConnections() {
        savedConnections = KeychainHelper.loadConnections()
    }

    func renameConnection(id: String, name: String) {
        KeychainHelper.updateConnectionName(id: id, name: name)
        loadSavedConnections()
        if connectionInfo?.id == id {
            connectionInfo?.name = name
        }
    }

    // MARK: - Accessors

    func getClient() -> MuxdClient? {
        return client
    }

    func getSSEClient() -> SSEClient? {
        return sseClient
    }
}

enum AppError: LocalizedError, Identifiable {
    case connectionFailed(String)
    case serverError(String)

    var id: String {
        switch self {
        case .connectionFailed(let msg): return "connection_\(msg)"
        case .serverError(let msg): return "server_\(msg)"
        }
    }

    var errorDescription: String? {
        switch self {
        case .connectionFailed(let msg): return msg
        case .serverError(let msg): return msg
        }
    }
}
