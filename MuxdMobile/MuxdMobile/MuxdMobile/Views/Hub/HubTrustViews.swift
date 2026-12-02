// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import SwiftUI
import WebKit

/// Shows a Hub's CA fingerprint to compare with the Hub's Settings →
/// Network page. With a previous fingerprint, it warns that the
/// certificate changed.
struct HubCertificateReview: View {
    let certificate: HubCertificate
    let previousFingerprint: String?

    /// Shown before trusting a certificate that changed.
    static let changedWarning = "Only trust it if the fingerprint matches what the Hub's Settings → Network page shows right now. If it doesn't, someone may be intercepting the connection and could see your sign-in and sessions."

    var body: some View {
        if let previousFingerprint {
            Section {
                Label {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("The Hub's certificate changed")
                            .font(.headline)
                        Text("This can happen when the Hub was set up again, but it can also mean someone is intercepting the connection. Only trust the new certificate if it matches what the Hub shows right now.")
                            .font(.subheadline)
                    }
                } icon: {
                    Image(systemName: "exclamationmark.shield.fill")
                        .foregroundColor(.red)
                }
                fingerprintRow(title: "Previously trusted", value: previousFingerprint)
            }
        }

        Section {
            LabeledContent("Hub", value: HubAddress.display(certificate.origin))
            fingerprintRow(title: previousFingerprint == nil ? "Certificate fingerprint (SHA-256)" : "New fingerprint (SHA-256)",
                           value: certificate.fingerprint)
        } header: {
            Text(previousFingerprint == nil ? "Check the Hub's certificate" : "New certificate")
        } footer: {
            Text("Open the Hub's Settings → Network page on a computer you trust and check that the fingerprint there is exactly the same. The app will then trust this Hub's certificate, and only this one.")
        }
    }

    private func fingerprintRow(title: String, value: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title)
                .font(.caption)
                .foregroundColor(.secondary)
            Text(Self.grouped(value))
                .font(.system(.footnote, design: .monospaced))
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityLabel(value.replacingOccurrences(of: ":", with: " "))
        }
        .padding(.vertical, 2)
    }

    /// Eight pairs per line, so it's easy to compare in chunks.
    static func grouped(_ fingerprint: String) -> String {
        let pairs = fingerprint.split(separator: ":")
        return stride(from: 0, to: pairs.count, by: 8)
            .map { pairs[$0..<min($0 + 8, pairs.count)].joined(separator: ":") }
            .joined(separator: "\n")
    }
}

/// The Hub's approval page for a Hub with its own CA. Safari doesn't trust
/// that CA, so this browser applies the pinned certificate to the Hub (and
/// normal trust to anything else, such as an identity provider). It keeps
/// no cookies or storage after it closes.
struct PinnedHubWebView: UIViewRepresentable {
    let url: URL
    let origin: URL

    func makeCoordinator() -> Coordinator { Coordinator(origin: origin) }

    func makeUIView(context: Context) -> WKWebView {
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        let webView = WKWebView(frame: .zero, configuration: configuration)
        webView.navigationDelegate = context.coordinator
        webView.load(URLRequest(url: url))
        return webView
    }

    func updateUIView(_ webView: WKWebView, context: Context) {}

    final class Coordinator: NSObject, WKNavigationDelegate {
        let origin: URL

        init(origin: URL) {
            self.origin = origin
        }

        func webView(_ webView: WKWebView, respondTo challenge: URLAuthenticationChallenge) async -> (URLSession.AuthChallengeDisposition, URLCredential?) {
            guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust,
                  let trust = challenge.protectionSpace.serverTrust,
                  challenge.protectionSpace.host.caseInsensitiveCompare(origin.host ?? "") == .orderedSame,
                  challenge.protectionSpace.port == (origin.port ?? 443) else {
                return (.performDefaultHandling, nil)
            }
            let origin = self.origin
            let error = HubTrustEvaluator.evaluate(trust, host: challenge.protectionSpace.host, origin: origin,
                                                   pinned: HubPinStore.load(origin: origin))
            return error == nil ? (.useCredential, URLCredential(trust: trust)) : (.cancelAuthenticationChallenge, nil)
        }

        func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction) async -> WKNavigationActionPolicy {
            // Web pages only: no app links, phone numbers or other schemes.
            guard let url = navigationAction.request.url, let scheme = url.scheme?.lowercased() else { return .cancel }
            if scheme == "https" || scheme == "about" { return .allow }
            if scheme == "http", url.host?.lowercased() == origin.host?.lowercased() { return .allow }
            return .cancel
        }
    }
}

/// Asks to confirm a Hub certificate the pin doesn't cover, e.g. after the
/// Hub was set up again. Nothing is sent to the Hub until it's confirmed.
struct HubCertificatePromptView: View {
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject var appState: AppState
    let prompt: HubCertificatePrompt
    @State private var confirmTrustChanged = false

    var body: some View {
        NavigationStack {
            Form {
                HubCertificateReview(certificate: prompt.certificate, previousFingerprint: prompt.previousFingerprint)
                Section {
                    if prompt.previousFingerprint == nil {
                        Button("The Fingerprints Match") { trust() }
                            .fontWeight(.semibold)
                        Button("Don't Connect", role: .cancel) { dismiss() }
                    } else {
                        // Changed: not connecting is the safe, default choice.
                        Button("Don't Connect", role: .cancel) { dismiss() }
                            .fontWeight(.semibold)
                        Button("Trust the New Certificate…", role: .destructive) { confirmTrustChanged = true }
                    }
                }
            }
            .alert("Trust the New Certificate?", isPresented: $confirmTrustChanged) {
                Button("Trust Certificate", role: .destructive) { trust() }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text(HubCertificateReview.changedWarning)
            }
            .navigationTitle(prompt.previousFingerprint == nil ? "Hub Certificate" : "Certificate Changed")
            .navigationBarTitleDisplayMode(.inline)
        }
        .interactiveDismissDisabled()
    }

    private func trust() {
        Task { await appState.trustCertificate(prompt) }
        dismiss()
    }
}
