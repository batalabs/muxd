// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation
import Combine

/// Runs the Hub's device sign-in: read the address or connect code, settle
/// the Hub's certificate, begin, show the code, poll until the user
/// approves in the browser, then hand over the credential once.
@MainActor
final class HubSignInModel: ObservableObject {
    enum Phase: Equatable {
        case enterAddress
        /// Plain http:// on a private or Tailscale address: warn first.
        case confirmPlainHTTP(URL)
        /// The Hub's own CA isn't trusted yet (or changed): compare its
        /// fingerprint with the Hub's Settings → Network page.
        case confirmCertificate(HubCertificate, previousFingerprint: String?)
        case starting
        case waiting(DeviceAuthorization)
        case approved
        case expired
    }

    @Published var phase: Phase = .enterAddress
    @Published var address: String
    @Published var deviceLabel: String
    /// A problem to show under the form or the code.
    @Published var message: String?
    /// After a 429 on begin, when starting again makes sense.
    @Published var retryNotBefore: Date?
    @Published var expiresAt: Date?

    private(set) var origin: URL?
    private var expectedFingerprint: String?
    private var plainHTTPAccepted: URL?
    private var pollTask: Task<Void, Never>?
    private let makeClient: (URL) -> HubAccountClient
    private let sleep: (TimeInterval) async throws -> Void
    private let pins: PinAccess
    /// Receives the approved credential. Called at most once per sign-in.
    var onApproved: ((URL, String) async -> Void)?

    /// Reads and writes certificate pins (the Keychain in the app).
    struct PinAccess {
        var load: (URL) -> Data?
        var save: (Data, URL) -> Bool

        static let keychain = PinAccess(
            load: { HubPinStore.load(origin: $0) },
            save: { HubPinStore.save($0, origin: $1) }
        )
    }

    init(
        address: String,
        deviceLabel: String,
        makeClient: @escaping (URL) -> HubAccountClient = { HubAccountClient(origin: $0) },
        sleep: @escaping (TimeInterval) async throws -> Void = { try await Task.sleep(nanoseconds: UInt64($0 * 1_000_000_000)) },
        pins: PinAccess? = nil
    ) {
        self.address = address
        self.deviceLabel = deviceLabel
        self.makeClient = makeClient
        self.sleep = sleep
        self.pins = pins ?? .keychain
    }

    deinit {
        pollTask?.cancel()
    }

    var canStart: Bool {
        switch phase {
        case .starting, .waiting, .approved: return false
        default: break
        }
        if let retryNotBefore, retryNotBefore > Date() { return false }
        return !address.trimmingCharacters(in: .whitespaces).isEmpty
    }

    var userCode: String? {
        if case .waiting(let auth) = phase { return auth.userCode }
        return nil
    }

    /// The Hub's CA is pinned (iOS doesn't trust it), so the approval page
    /// has to open in the app's own browser, which applies the pin.
    var needsPinnedBrowser: Bool {
        guard let origin, origin.scheme == "https" else { return false }
        return pins.load(origin) != nil
    }

    /// The page where the user approves this device. Only a page on the Hub
    /// itself is opened; anything else falls back to /auth/device.
    var verificationURL: URL? {
        guard case .waiting(let auth) = phase, let origin else { return nil }
        return Self.verificationURL(auth.verificationURI, origin: origin)
    }

    nonisolated static func verificationURL(_ uri: String, origin: URL) -> URL? {
        if let url = URL(string: uri), url.scheme?.lowercased() == origin.scheme?.lowercased(),
           url.host?.lowercased() == origin.host?.lowercased(), url.port == origin.port {
            return url
        }
        return URL(string: origin.absoluteString + "/auth/device")
    }

    /// Reads the address or connect code and starts sign-in.
    func start() {
        guard canStart else { return }
        message = nil
        let target: HubTarget
        do {
            target = try HubTarget.parse(address)
        } catch {
            message = error.localizedDescription
            phase = .enterAddress
            return
        }
        if target.origin != origin { plainHTTPAccepted = nil }
        origin = target.origin
        expectedFingerprint = target.expectedFingerprint
        if !ConnectCode.isConnectCode(address) { address = target.origin.absoluteString }

        if target.isPlainHTTP && plainHTTPAccepted != target.origin {
            phase = .confirmPlainHTTP(target.origin)
            return
        }
        begin()
    }

    /// The user accepted that only their private network protects this Hub.
    func acceptPlainHTTP() {
        guard case .confirmPlainHTTP(let url) = phase else { return }
        plainHTTPAccepted = url
        begin()
    }

    /// The user compared the fingerprint with the Hub and it matches.
    func trustCertificate() {
        guard case .confirmCertificate(let cert, _) = phase else { return }
        guard pins.save(cert.der, cert.origin) else {
            message = "Couldn't save the Hub's certificate to the Keychain."
            phase = .enterAddress
            return
        }
        begin()
    }

    private func begin() {
        guard let origin else { return }
        phase = .starting
        let client = makeClient(origin)
        let label = deviceLabel
        pollTask?.cancel()
        pollTask = Task { [weak self] in
            do {
                let auth = try await client.beginSignIn(label: label)
                guard let self, !Task.isCancelled else { return }
                self.phase = .waiting(auth)
                self.expiresAt = Date().addingTimeInterval(TimeInterval(max(auth.expiresIn, 1)))
                await self.poll(client: client, auth: auth)
            } catch let trustError as HubTrustError {
                guard let self, !Task.isCancelled else { return }
                self.handle(trustError)
            } catch {
                guard let self, !Task.isCancelled else { return }
                self.phase = .enterAddress
                if case .rateLimited(let wait, _)? = error as? MuxdError {
                    self.retryNotBefore = Date().addingTimeInterval(wait ?? 300)
                    self.message = "Too many sign-ins are waiting for approval from this network. Finish one, or wait a few minutes and try again."
                } else {
                    self.message = Self.describe(error)
                }
            }
        }
    }

    /// What to do about a certificate the system doesn't trust.
    enum TrustDecision: Equatable {
        /// Pin it without asking: the connect code's fingerprint matches.
        case pin(HubCertificate)
        /// Show the fingerprint and let the user compare it with the Hub.
        case ask(HubCertificate, previousFingerprint: String?)
        /// Refuse, with this explanation.
        case refuse(String)
    }

    /// A connect code with a fingerprint pins a match without asking and
    /// refuses anything else; without one, the user compares the
    /// fingerprint themselves. A changed certificate is never accepted
    /// silently unless a fresh connect code vouches for it.
    nonisolated static func decide(_ trustError: HubTrustError, expectedFingerprint: String?) -> TrustDecision {
        switch trustError {
        case .untrusted(let cert), .changed(let cert, _):
            var previous: String?
            if case .changed(_, let pinned) = trustError { previous = pinned }
            guard let expected = expectedFingerprint else {
                return .ask(cert, previousFingerprint: previous)
            }
            return cert.fingerprint == expected
                ? .pin(cert)
                : .refuse(HubTrustError.mismatch(cert, expected: expected).localizedDescription)
        case .mismatch, .invalid:
            return .refuse(trustError.localizedDescription)
        }
    }

    private func handle(_ trustError: HubTrustError) {
        switch Self.decide(trustError, expectedFingerprint: expectedFingerprint) {
        case .pin(let cert):
            guard pins.save(cert.der, cert.origin) else {
                phase = .enterAddress
                message = "Couldn't save the Hub's certificate to the Keychain."
                return
            }
            begin()
        case .ask(let cert, let previous):
            phase = .confirmCertificate(cert, previousFingerprint: previous)
        case .refuse(let reason):
            phase = .enterAddress
            message = reason
        }
    }

    private func poll(client: HubAccountClient, auth: DeviceAuthorization) async {
        var interval = TimeInterval(max(auth.interval, 1))
        var failures = 0
        while !Task.isCancelled {
            if let expiresAt, Date() >= expiresAt {
                phase = .expired
                return
            }
            do {
                try await sleep(interval)
            } catch {
                return
            }
            guard !Task.isCancelled else { return }
            do {
                switch try await client.poll(deviceCode: auth.deviceCode) {
                case .pending:
                    // The Hub answers again: drop an earlier "couldn't reach" note.
                    if failures >= 3 { message = nil }
                    failures = 0
                case .slowDown(let wait):
                    // Polling too fast: back off as the Hub asks.
                    interval = max(interval + 1, wait)
                case .approved(let credential):
                    guard !Task.isCancelled else { return }
                    phase = .approved
                    if let origin { await onApproved?(origin, credential) }
                    return
                }
            } catch DeviceSignInError.expired {
                phase = .expired
                return
            } catch let trustError as HubTrustError {
                // The certificate changed mid-sign-in: stop and say so.
                handle(trustError)
                return
            } catch {
                if case .wrongHubAddress? = error as? MuxdError {
                    phase = .enterAddress
                    message = Self.describe(error)
                    return
                }
                // Network blips: keep trying until the code expires.
                failures += 1
                if failures >= 3 { message = Self.describe(error) }
                interval = min(interval * 2, 30)
            }
        }
    }

    func cancel() {
        pollTask?.cancel()
        pollTask = nil
        phase = .enterAddress
        expiresAt = nil
        message = nil
    }

    /// True for a request that was cancelled (e.g. a refresh dropped when
    /// the view went away): nothing to tell the user.
    nonisolated static func isCancellation(_ error: Error) -> Bool {
        if error is CancellationError { return true }
        let ns = error as NSError
        return ns.domain == NSURLErrorDomain && ns.code == NSURLErrorCancelled
    }

    nonisolated static func describe(_ error: Error) -> String {
        let ns = error as NSError
        if ns.domain == NSURLErrorDomain {
            switch ns.code {
            case NSURLErrorServerCertificateUntrusted, NSURLErrorServerCertificateHasUnknownRoot,
                 NSURLErrorServerCertificateHasBadDate, NSURLErrorServerCertificateNotYetValid,
                 NSURLErrorSecureConnectionFailed:
                return "The Hub's HTTPS certificate couldn't be verified. Check the address, or use the connect code from the Hub's Settings → Network page."
            case NSURLErrorCannotFindHost, NSURLErrorCannotConnectToHost, NSURLErrorTimedOut,
                 NSURLErrorNotConnectedToInternet, NSURLErrorNetworkConnectionLost:
                return "Couldn't reach the Hub. Check the address and that this device is on the Hub's network or VPN."
            case NSURLErrorAppTransportSecurityRequiresSecureConnection:
                return HubAddressError.insecure.localizedDescription
            default:
                break
            }
        }
        if error is DecodingError {
            return "That address answered, but not like a muxd Hub. Check the address."
        }
        return error.localizedDescription
    }
}
