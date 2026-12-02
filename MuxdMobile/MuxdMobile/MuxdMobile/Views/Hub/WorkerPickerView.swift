// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import SwiftUI

/// The workers the signed-in Hub account may use. Owners and admins see
/// every worker; members see the ones granted to them.
struct WorkerPickerView: View {
    @EnvironmentObject var appState: AppState
    @Binding var navigationPath: NavigationPath
    @State private var renameConnection = false
    @State private var confirmSignOut = false

    var body: some View {
        Group {
            if appState.hubWorkers.isEmpty {
                if appState.isLoadingWorkers {
                    ProgressView()
                } else if let message = appState.workersError {
                    ContentUnavailableView {
                        Label("Couldn't Load Workers", systemImage: "exclamationmark.triangle")
                    } description: {
                        Text(message)
                    } actions: {
                        Button("Try Again") {
                            Task { await appState.refreshWorkers() }
                        }
                        .buttonStyle(.borderedProminent)
                    }
                } else {
                    ContentUnavailableView {
                        Label("No Workers", systemImage: "desktopcomputer")
                    } description: {
                        Text("No workers are shared with your account yet. A Hub owner or admin can pair a worker and grant it to you on the Hub's Worker access page.")
                    } actions: {
                        Button("Refresh") {
                            Task { await appState.refreshWorkers() }
                        }
                        .buttonStyle(.borderedProminent)
                    }
                }
            } else {
                List {
                    if let message = appState.workersError {
                        Section {
                            Label(message, systemImage: "exclamationmark.triangle")
                                .font(.footnote)
                                .foregroundColor(.orange)
                        }
                    }
                    Section {
                        ForEach(appState.hubWorkers) { worker in
                            Button {
                                guard worker.isAvailable else { return }
                                appState.selectWorker(worker)
                                navigationPath.append("sessions")
                            } label: {
                                WorkerRowView(worker: worker)
                            }
                            .disabled(!worker.isAvailable)
                        }
                    } footer: {
                        let online = appState.hubWorkers.filter(\.isOnline).count
                        Text("\(appState.hubWorkers.count) worker\(appState.hubWorkers.count == 1 ? "" : "s"), \(online) online")
                    }
                }
                .refreshable {
                    await appState.refreshWorkers()
                }
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                Menu {
                    if let info = appState.connectionInfo {
                        Section("Hub") {
                            Label(info.name, systemImage: "point.3.connected.trianglepath.dotted")
                            if info.name != info.addressDisplay {
                                Label(info.addressDisplay, systemImage: "network")
                            }
                        }
                        Section {
                            Button {
                                renameConnection = true
                            } label: {
                                Label("Rename", systemImage: "character.cursor.ibeam")
                            }
                            Button {
                                appState.disconnect()
                            } label: {
                                Label("Disconnect", systemImage: "xmark.circle")
                            }
                            Button(role: .destructive) {
                                confirmSignOut = true
                            } label: {
                                Label("Sign Out", systemImage: "rectangle.portrait.and.arrow.right")
                            }
                        }
                    }
                } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "point.3.connected.trianglepath.dotted")
                        Text(appState.connectionInfo?.name ?? "Hub")
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                }
            }
        }
        .sheet(isPresented: $renameConnection) {
            if let info = appState.connectionInfo {
                RenameConnectionView(connection: info) { newName in
                    appState.renameConnection(id: info.id, name: newName)
                }
            }
        }
        .confirmationDialog("Sign out of this Hub?", isPresented: $confirmSignOut, titleVisibility: .visible) {
            Button("Sign Out", role: .destructive) {
                Task { await appState.signOutOfHub() }
            }
        } message: {
            Text("This device is removed from the Hub's Signed-in devices. You can sign in again at any time.")
        }
        .onAppear {
            // Back on the list: the picked worker's session client closes.
            if appState.selectedWorker != nil {
                appState.deselectWorker()
            }
        }
        .task {
            await appState.refreshWorkers()
        }
    }
}

struct WorkerRowView: View {
    let worker: HubWorker

    /// Online but without a workspace can't take sessions yet.
    private var statusLabel: String {
        if !worker.isOnline { return "Offline" }
        return worker.isAvailable ? "Online" : "No workspace"
    }

    private var statusColor: Color {
        if !worker.isOnline { return .secondary }
        return worker.isAvailable ? .green : .orange
    }

    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var body: some View {
        Group {
            if dynamicTypeSize.isAccessibilitySize {
                // Stacked, so names and details aren't squeezed at the largest sizes.
                VStack(alignment: .leading, spacing: 6) {
                    details
                    statusBadge
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                HStack(spacing: 12) {
                    Image(systemName: "desktopcomputer")
                        .font(.title3)
                        .foregroundColor(worker.isAvailable ? .accentColor : .secondary)
                        .frame(width: 28)
                    details
                    Spacer()
                    statusBadge
                    if worker.isAvailable {
                        Image(systemName: "chevron.right")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                }
            }
        }
        .padding(.vertical, 4)
        .opacity(worker.isAvailable ? 1.0 : 0.6)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityHint(accessibilityHint)
    }

    /// Why a row can't be opened, e.g. "Offline, last seen 2 hours ago".
    private var accessibilityHint: String {
        if worker.isAvailable { return "Opens this worker's sessions" }
        if worker.isOnline { return "Online, waiting for a workspace" }
        if let seen = worker.lastSeenAt {
            // Spelled out ("2 hours ago"), since VoiceOver reads it.
            let formatter = RelativeDateTimeFormatter()
            formatter.unitsStyle = .full
            return "Offline, last seen \(formatter.localizedString(for: min(seen, Date()), relativeTo: Date()))"
        }
        return "Offline"
    }

    private var details: some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(worker.displayName)
                .font(.headline)
                .foregroundColor(worker.isAvailable ? .primary : .secondary)
                .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)

            if !worker.workspaceName.isEmpty {
                Label(worker.workspaceName, systemImage: "folder")
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .lineLimit(1)
            }

            HStack(spacing: 6) {
                if !worker.platformLabel.isEmpty {
                    Text(worker.platformLabel)
                }
                if !worker.version.isEmpty {
                    Text(worker.version)
                }
                if !worker.isOnline, let seen = worker.lastSeenAt {
                    Text("seen \(seen.relativeDisplay)")
                }
            }
            .font(.caption2)
            .foregroundColor(.secondary)
            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)

            if worker.isOnline && worker.workspace.isEmpty {
                // Members can't start workers, so don't tell them to.
                Text("Waiting for a workspace on this worker")
                    .font(.caption2)
                    .foregroundColor(.secondary)
            }
        }
    }

    private var statusBadge: some View {
        Text(statusLabel)
            .font(.caption2)
            .fontWeight(.medium)
            .lineLimit(1)
            .fixedSize()
            .padding(.horizontal, 8)
            .padding(.vertical, 3)
            .background(statusColor.opacity(0.15))
            .foregroundColor(statusColor)
            .clipShape(Capsule())
    }
}

/// Picks the model a new Hub session is pinned to.
struct HubModelPickerView: View {
    @Environment(\.dismiss) private var dismiss
    // Inside a sheet the size class is compact even on iPad, so check the device instead.
    private let isPad = UIDevice.current.userInterfaceIdiom == .pad
    let workerName: String
    let models: [HubModel]
    var notice: String? = nil
    let onSelect: (HubModel) -> Void

    var body: some View {
        NavigationStack {
            List {
                if let notice {
                    Section {
                        Label(notice, systemImage: "exclamationmark.triangle")
                            .foregroundColor(.orange)
                    }
                }
                Section {
                    ForEach(models) { model in
                        Button {
                            guard model.isEnabled else { return }
                            onSelect(model)
                            dismiss()
                        } label: {
                            VStack(alignment: .leading, spacing: 2) {
                                HStack {
                                    Text(model.displayLabel)
                                        .foregroundColor(model.isEnabled ? .primary : .secondary)
                                    Spacer()
                                    Text(model.isHosted ? "Hub" : "Worker")
                                        .font(.caption2)
                                        .foregroundColor(.secondary)
                                }
                                if let reason = model.disabledReason {
                                    Text(reason)
                                        .font(.caption)
                                        .foregroundColor(.secondary)
                                }
                            }
                        }
                        .disabled(!model.isEnabled)
                    }
                } footer: {
                    Text("A session stays on \(workerName) with the model you pick. To use another worker or model, start a new session.")
                }
            }
            .navigationTitle("New Session")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
            }
        }
        // A medium detent on iPad makes a short sheet; use the full form sheet there.
        .presentationDetents(isPad ? [.large] : [.medium, .large])
    }
}
