// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import SwiftUI
import UIKit

/// Presents the connect-code scanner and, once a code is read, the Hub
/// sign-in sheet with it filled in and started.
struct HubScannerSheet: ViewModifier {
    @EnvironmentObject var appState: AppState
    @Binding var isPresented: Bool
    @State private var scannedCode: String?
    @State private var enterAddress = false

    func body(content: Content) -> some View {
        content
            .sheet(isPresented: $isPresented, onDismiss: {
                if enterAddress {
                    enterAddress = false
                    appState.hubSignInRequest = HubSignInRequest()
                    return
                }
                guard let code = scannedCode else { return }
                scannedCode = nil
                appState.hubSignInRequest = HubSignInRequest(address: code, startImmediately: true)
            }) {
                QRScannerView(onConnectCode: { code in scannedCode = code },
                              onEnterAddress: { enterAddress = true })
            }
    }
}

extension View {
    /// Adds the "scan the Hub's QR code" flow.
    func hubScanner(isPresented: Binding<Bool>) -> some View {
        modifier(HubScannerSheet(isPresented: isPresented))
    }
}

/// The ways to add a Hub: scan its QR code, or enter (type or paste) its
/// address or connect code.
struct AddHubButtons: View {
    @EnvironmentObject var appState: AppState
    @Binding var showScanner: Bool
    var maxWidth: CGFloat = .infinity

    var body: some View {
        VStack(spacing: 12) {
            Button {
                showScanner = true
            } label: {
                Label("Scan the Hub's QR Code", systemImage: "qrcode.viewfinder")
                    .font(.headline)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: maxWidth)
                    .padding()
                    .background(Color.accentColor)
                    .foregroundColor(.white)
                    .cornerRadius(12)
            }

            Button {
                appState.hubSignInRequest = HubSignInRequest()
            } label: {
                Label("Enter Address or Code", systemImage: "keyboard")
                    .font(.headline)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: maxWidth)
                    .padding()
                    .background(Color(.systemGray5))
                    .foregroundColor(.primary)
                    .cornerRadius(12)
            }

            Text("The QR code and connect code are on the Hub's Settings → Network page. Then sign in with your Hub account.")
                .font(.caption)
                .foregroundColor(.secondary)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, 4)
        }
    }
}

/// A saved Hub on the Connections screen.
struct HubConnectionCard: View {
    let connection: ConnectionInfo
    let isConnecting: Bool
    let isDisabled: Bool
    let onConnect: () -> Void
    let onRename: () -> Void
    let onRemove: () -> Void

    @State private var showSpinner = false
    @State private var spinnerTask: Task<Void, Never>?
    @State private var signedIn: Bool?
    @State private var confirmRemove = false
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var body: some View {
        // A real button, so a scroll that starts on the card doesn't connect.
        Button {
            if !isDisabled { onConnect() }
        } label: {
            cardContent
        }
        .buttonStyle(HubCardButtonStyle())
        .disabled(isDisabled)
        .opacity(isDisabled ? 0.5 : 1.0)
        .overlay(alignment: .topTrailing) {
            menuButton
        }
        .confirmationDialog("Remove \(connection.name)?", isPresented: $confirmRemove, titleVisibility: .visible) {
            Button("Remove Hub", role: .destructive, action: onRemove)
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("This device is signed out of the Hub. To use it again, you'll need to sign in again.")
        }
        .task(id: connection.id) {
            // Whether this device is signed in is in the Keychain; no network needed.
            signedIn = HubCredentialStore.load(connectionID: connection.id) != nil
        }
        .onChange(of: isConnecting) { _, connecting in
            spinnerTask?.cancel()
            if connecting {
                spinnerTask = Task { @MainActor in
                    try? await Task.sleep(nanoseconds: 300_000_000)
                    guard !Task.isCancelled else { return }
                    withAnimation(.easeIn(duration: 0.15)) { showSpinner = true }
                }
            } else {
                withAnimation { showSpinner = false }
                signedIn = HubCredentialStore.load(connectionID: connection.id) != nil
            }
        }
        .onDisappear {
            spinnerTask?.cancel()
            showSpinner = false
        }
    }

    private var cardContent: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Image(systemName: "point.3.connected.trianglepath.dotted")
                    .font(.title2)
                    .foregroundColor(.accentColor)
                Spacer()
                if showSpinner {
                    ProgressView()
                        .scaleEffect(0.8)
                }
            }

            VStack(alignment: .leading, spacing: 2) {
                Text(connection.name)
                    .font(.headline)
                    .foregroundColor(.primary)
                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                Text(connection.addressDisplay)
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
            }

            Spacer(minLength: 4)

            Text(signedIn == false ? "Signed out" : "Signed in")
                .font(.caption)
                .foregroundColor(signedIn == false ? .orange : .secondary)
        }
        .padding()
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private var menuButton: some View {
        if !showSpinner {
            Menu {
                Section("Hub") {
                    Label(connection.addressDisplay, systemImage: "network")
                }
                Section {
                    Button(action: onRename) {
                        Label("Rename", systemImage: "character.cursor.ibeam")
                    }
                    Button(role: .destructive) { confirmRemove = true } label: {
                        Label("Remove", systemImage: "trash")
                    }
                }
            } label: {
                Image(systemName: "ellipsis")
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundColor(.secondary)
                    .frame(width: 28, height: 28)
                    .background(Color(.systemGray5))
                    .clipShape(Circle())
                    // A 44pt target around the small circle.
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .accessibilityLabel("Options for \(connection.name)")
            .padding(4)
        }
    }
}

/// The Hub card's look: a gray tile that darkens and shrinks a little while pressed.
private struct HubCardButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(configuration.isPressed ? Color(.systemGray5) : Color(.systemGray6))
            .cornerRadius(12)
            .contentShape(RoundedRectangle(cornerRadius: 12))
            .scaleEffect(configuration.isPressed ? 0.98 : 1.0)
            .animation(.easeInOut(duration: 0.1), value: configuration.isPressed)
    }
}

struct RenameConnectionView: View {
    @Environment(\.dismiss) private var dismiss
    let connection: ConnectionInfo
    let onRename: (String) -> Void

    @State private var name: String = ""

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Hub name", text: $name)
                        .autocapitalization(.words)
                } header: {
                    Text("Name")
                } footer: {
                    Text("A name for this Hub on this device.")
                }

                Section {
                    LabeledContent("Address", value: connection.addressDisplay)
                }
            }
            .navigationTitle("Rename Hub")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        onRename(name)
                        dismiss()
                    }
                    .disabled(name.trimmingCharacters(in: .whitespaces).isEmpty)
                }
            }
            .onAppear {
                name = connection.name
            }
        }
    }
}
