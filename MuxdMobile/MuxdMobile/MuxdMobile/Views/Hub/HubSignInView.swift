// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import AuthenticationServices
import Combine
import SwiftUI
import UIKit
import UniformTypeIdentifiers

/// Signs in to a shared Hub with the browser-approved device flow, the
/// same one `muxd login` uses in a terminal.
struct HubSignInView: View {
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject var appState: AppState
    @StateObject private var model: HubSignInModel
    @StateObject private var browser = HubApprovalBrowser()
    @State private var copied = false
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var showScanner = false
    /// The approval page for a Hub whose CA is pinned, in the app's browser.
    @State private var pinnedPage: PinnedPage?
    /// Asks once more before trusting a certificate that changed.
    @State private var confirmTrustChanged = false

    struct PinnedPage: Identifiable {
        let id = UUID()
        let url: URL
        let origin: URL
    }

    let request: HubSignInRequest

    init(request: HubSignInRequest) {
        self.request = request
        _model = StateObject(wrappedValue: HubSignInModel(
            address: request.address,
            deviceLabel: HubSignInView.defaultDeviceLabel()
        ))
    }

    static func defaultDeviceLabel() -> String {
        // Without a special entitlement, UIDevice.name is just "iPhone" or "iPad".
        "muxd on \(UIDevice.current.name)"
    }

    var body: some View {
        NavigationStack {
            Form {
                if let reason = request.reason {
                    Section {
                        Label {
                            Text(reason)
                                .font(.subheadline)
                        } icon: {
                            Image(systemName: "person.badge.key")
                                .foregroundColor(.accentColor)
                        }
                    }
                }

                switch model.phase {
                case .enterAddress, .starting:
                    addressSection
                case .confirmPlainHTTP(let origin):
                    plainHTTPSection(origin)
                case .confirmCertificate(let cert, let previous):
                    HubCertificateReview(certificate: cert, previousFingerprint: previous)
                    Section {
                        if previous == nil {
                            Button("The Fingerprints Match") { model.trustCertificate() }
                                .fontWeight(.semibold)
                            Button("Cancel", role: .cancel) { model.cancel() }
                        } else {
                            // Changed: not connecting is the safe, default choice.
                            Button("Don't Connect", role: .cancel) { model.cancel() }
                                .fontWeight(.semibold)
                            Button("Trust the New Certificate…", role: .destructive) { confirmTrustChanged = true }
                        }
                    }
                case .waiting(let auth):
                    waitingSection(auth)
                case .approved:
                    Section {
                        HStack {
                            ProgressView()
                            Text("Signed in. Loading workers…")
                                .padding(.leading, 8)
                        }
                    }
                case .expired:
                    Section {
                        Label("This sign-in code expired or was already used.", systemImage: "clock.badge.exclamationmark")
                        Button("Start Again") {
                            model.cancel()
                            model.start()
                        }
                    }
                }

                if let message = model.message {
                    Section {
                        Label {
                            Text(message)
                        } icon: {
                            Image(systemName: "exclamationmark.triangle.fill")
                                .foregroundColor(.orange)
                        }
                    }
                }
            }
            .navigationTitle("Sign In to a Hub")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        browser.cancel()
                        pinnedPage = nil
                        model.cancel()
                        dismiss()
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    switch model.phase {
                    case .enterAddress:
                        Button("Continue") { model.start() }
                            .disabled(!model.canStart)
                    case .starting, .approved:
                        ProgressView()
                    default:
                        EmptyView()
                    }
                }
            }
            .interactiveDismissDisabled(model.phase != .enterAddress)
            .alert("Trust the New Certificate?", isPresented: $confirmTrustChanged) {
                Button("Trust Certificate", role: .destructive) { model.trustCertificate() }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text(HubCertificateReview.changedWarning)
            }
        }
        .onAppear {
            if request.startImmediately && model.phase == .enterAddress { model.start() }
            model.onApproved = { origin, credential in
                browser.cancel()
                pinnedPage = nil
                await appState.completeHubSignIn(
                    origin: origin,
                    credential: credential,
                    replacingConnectionID: request.replacingConnectionID
                )
                dismiss()
            }
        }
        .onDisappear {
            browser.cancel()
            model.cancel()
        }
        .sheet(isPresented: $showScanner) {
            QRScannerView(onConnectCode: { code in
                model.address = code
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.4) { model.start() }
            })
        }
        .sheet(item: $pinnedPage) { page in
            NavigationStack {
                PinnedHubWebView(url: page.url, origin: page.origin)
                    .ignoresSafeArea(edges: .bottom)
                    .navigationTitle(HubAddress.display(page.origin))
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) {
                            Button("Done") { pinnedPage = nil }
                        }
                    }
            }
        }
    }

    private func plainHTTPSection(_ origin: URL) -> some View {
        Section {
            Label {
                VStack(alignment: .leading, spacing: 8) {
                    Text("This Hub doesn't use HTTPS")
                        .font(.headline)
                    Text("\(HubAddress.display(origin)) is a private or Tailscale address. Your password, sign-in and sessions are protected only by that network or VPN. Continue only if you trust everyone on it.")
                        .font(.subheadline)
                }
            } icon: {
                Image(systemName: "lock.open.trianglebadge.exclamationmark")
                    .foregroundColor(.orange)
            }
            Button("Continue Without HTTPS") { model.acceptPlainHTTP() }
            Button("Cancel", role: .cancel) { model.cancel() }
        }
    }

    private var addressSection: some View {
        Group {
            Section {
                HStack {
                    // Verbatim, so the example address isn't turned into a link.
                    TextField(text: $model.address, prompt: Text(verbatim: "Address or muxd1: code")) {
                        Text("Hub address or connect code")
                    }
                    .textContentType(.URL)
                    .keyboardType(.URL)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .submitLabel(.continue)
                    .onSubmit { model.start() }
                    PasteButton(payloadType: String.self) { strings in
                        guard let text = strings.first?.trimmingCharacters(in: .whitespacesAndNewlines), !text.isEmpty else { return }
                        model.address = text
                    }
                    .labelStyle(.iconOnly)
                    .buttonBorderShape(.capsule)
                    .controlSize(.small)
                }
                Button {
                    showScanner = true
                } label: {
                    Label("Scan the Hub's QR Code", systemImage: "qrcode.viewfinder")
                }
            } header: {
                Text("Hub address or connect code")
            } footer: {
                Text("Scan the QR code on the Hub's Settings → Network page, paste its connect code (muxd1:…), or type the address you open the Hub at in a browser. A connect code also tells the app which certificate to trust.")
            }

            Section {
                TextField("Device name", text: $model.deviceLabel)
                    .textInputAutocapitalization(.words)
            } header: {
                Text("This device")
            } footer: {
                Text("Shown on the Hub when you approve the sign-in, and on its Signed-in devices page.")
            }

            if let retry = model.retryNotBefore, retry > Date() {
                Section {
                    TimelineView(.periodic(from: .now, by: 1)) { context in
                        let left = max(0, Int(retry.timeIntervalSince(context.date)))
                        Text(left > 0 ? "You can try again in \(left / 60):\(String(format: "%02d", left % 60))." : "You can try again now.")
                            .font(.footnote)
                            .foregroundColor(.secondary)
                    }
                }
            }
        }
    }

    private func waitingSection(_ auth: DeviceAuthorization) -> some View {
        Group {
            Section {
                VStack(spacing: 12) {
                    Text("Your code")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                    Text(auth.userCode)
                        // Scales with Dynamic Type, but stays on one line.
                        .font(.system(.largeTitle, design: .monospaced, weight: .bold))
                        .lineLimit(1)
                        .minimumScaleFactor(0.5)
                        .textSelection(.enabled)
                        .accessibilityLabel("Code \(auth.userCode.map { String($0) }.joined(separator: " "))")
                    Button {
                        copyCode(auth)
                    } label: {
                        Label(copied ? "Copied" : "Copy Code", systemImage: copied ? "checkmark" : "doc.on.doc")
                            .labelStyle(AdaptiveLabelStyle(iconHidden: dynamicTypeSize.isAccessibilitySize))
                            .multilineTextAlignment(.center)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .buttonStyle(.bordered)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 8)
            }

            Section {
                Button {
                    copyCode(auth)
                    if let url = model.verificationURL, let origin = model.origin {
                        if model.needsPinnedBrowser {
                            // Safari doesn't trust the Hub's own CA; the app's browser applies the pin.
                            pinnedPage = PinnedPage(url: url, origin: origin)
                        } else {
                            browser.open(url)
                        }
                    }
                } label: {
                    Label("Copy Code and Open Hub", systemImage: "safari")
                        .labelStyle(AdaptiveLabelStyle(iconHidden: dynamicTypeSize.isAccessibilitySize))
                        .multilineTextAlignment(.center)
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets())
            } footer: {
                Text("On the Hub page, sign in if asked, paste the code, check that it shows “\(model.deviceLabel)”, and approve. Then come back here.")
            }

            Section {
                HStack(spacing: 10) {
                    ProgressView()
                    Text("Waiting for approval…")
                    Spacer()
                    if let expiresAt = model.expiresAt {
                        TimelineView(.periodic(from: .now, by: 1)) { context in
                            let left = max(0, Int(expiresAt.timeIntervalSince(context.date)))
                            Text("\(left / 60):\(String(format: "%02d", left % 60))")
                                .monospacedDigit()
                                .foregroundColor(.secondary)
                                .accessibilityLabel(Self.expiryLabel(seconds: left))
                        }
                    }
                }
                Button("Use a Different Hub", role: .cancel) {
                    browser.cancel()
                    pinnedPage = nil
                    model.cancel()
                }
            }
        }
    }

    /// "Code expires in 4 minutes" for VoiceOver, instead of a bare "4:32".
    static func expiryLabel(seconds: Int) -> String {
        if seconds <= 0 { return "Code expired" }
        if seconds < 60 { return "Code expires in \(seconds) second\(seconds == 1 ? "" : "s")" }
        let minutes = seconds / 60
        return "Code expires in \(minutes) minute\(minutes == 1 ? "" : "s")"
    }

    private func copyCode(_ auth: DeviceAuthorization) {
        // The code alone can't sign anyone in; still, let it expire with the sign-in.
        UIPasteboard.general.setItems(
            [[UTType.plainText.identifier: auth.userCode]],
            options: [.expirationDate: Date().addingTimeInterval(TimeInterval(max(auth.expiresIn, 60)))]
        )
        copied = true
        Task {
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            copied = false
        }
    }
}

/// Opens the Hub's approval page in an `ASWebAuthenticationSession`, which
/// shares Safari's cookies (so an existing Hub login is reused) and keeps
/// the page out of the app. The page has no redirect back to the app;
/// polling notices the approval and closes the browser.
@MainActor
final class HubApprovalBrowser: NSObject, ObservableObject, ASWebAuthenticationPresentationContextProviding {
    private var session: ASWebAuthenticationSession?

    func open(_ url: URL) {
        guard let scheme = url.scheme?.lowercased(), scheme == "https" || scheme == "http" else { return }
        session?.cancel()
        let completion: ASWebAuthenticationSession.CompletionHandler = { [weak self] _, _ in
            // Closed by the user, or cancelled after approval: polling decides.
            Task { @MainActor in self?.session = nil }
        }
        let newSession: ASWebAuthenticationSession
        if #available(iOS 17.4, *) {
            newSession = ASWebAuthenticationSession(url: url, callback: .customScheme("muxd-signin"), completionHandler: completion)
        } else {
            newSession = ASWebAuthenticationSession(url: url, callbackURLScheme: "muxd-signin", completionHandler: completion)
        }
        newSession.presentationContextProvider = self
        newSession.prefersEphemeralWebBrowserSession = false
        session = newSession
        newSession.start()
    }

    func cancel() {
        session?.cancel()
        session = nil
    }

    nonisolated func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
        MainActor.assumeIsolated {
            let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
            let windows = scenes.flatMap(\.windows)
            return windows.first(where: \.isKeyWindow) ?? windows.first ?? ASPresentationAnchor()
        }
    }
}

/// Icon and title, or just the title at the largest text sizes, where a big
/// icon would squeeze the title into fragments.
struct AdaptiveLabelStyle: LabelStyle {
    var iconHidden: Bool

    func makeBody(configuration: Configuration) -> some View {
        if iconHidden {
            configuration.title
        } else {
            HStack(spacing: 6) {
                configuration.icon
                configuration.title
            }
        }
    }
}
