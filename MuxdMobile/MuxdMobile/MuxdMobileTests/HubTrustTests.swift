// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation
import Security
import Testing
@testable import MuxdMobile

/// Vectors from internal/hubtrust's EncodeConnectCode (the cases in
/// connect_test.go, with a fixed fingerprint), plus the code a real LAN Hub
/// printed. Connect codes hold no secret.
@Suite("Connect codes")
struct ConnectCodeTests {
    static let fingerprint = "EB:D5:B3:B5:72:B7:41:91:7E:53:1D:B9:78:B2:70:94:E1:E9:02:AE:4D:73:80:73:BF:00:79:A7:8A:37:82:70"
    static let builtInCA = "muxd1:aHR0cHM6Ly8xOTIuMTY4LjEuMTA6NDA5NwDr1bO1crdBkX5THbl4snCU4ekCrk1zgHO_AHmnijeCcJTmWk0"

    @Test(arguments: [
        ("muxd1:aHR0cHM6Ly8xOTIuMTY4LjEuMTA6NDA5NwDr1bO1crdBkX5THbl4snCU4ekCrk1zgHO_AHmnijeCcJTmWk0", "https://192.168.1.10:4097", fingerprint),
        ("muxd1:aHR0cHM6Ly9ib3gudGFpbDEyMzQudHMubmV0AOvVs7Vyt0GRflMduXiycJTh6QKuTXOAc78AeaeKN4JwOndGyA", "https://box.tail1234.ts.net", fingerprint),
        ("muxd1:aHR0cHM6Ly9odWIuZXhhbXBsZdhZb4Q", "https://hub.example", ""),
        ("muxd1:aHR0cDovLzEwMC42NC4wLjc6NDA5Nw7RZnU", "http://100.64.0.7:4097", ""),
        ("muxd1:aHR0cHM6Ly8xOTIuMTY4LjIwNy4xODA6NDA5NwB-LWzgOTR10-qqSdcQVI2w6w0lRf3rt4Micq_I1JEeunIW0Tc", "https://192.168.207.180:4097",
         "7E:2D:6C:E0:39:34:75:D3:EA:AA:49:D7:10:54:8D:B0:EB:0D:25:45:FD:EB:B7:83:22:72:AF:C8:D4:91:1E:BA"),
    ])
    func decodesGoVectors(code: String, origin: String, fingerprint: String) throws {
        let decoded = try ConnectCode.decode("  \(code) ")
        #expect(decoded.origin == origin)
        #expect(decoded.fingerprint == (fingerprint.isEmpty ? nil : fingerprint))
        #expect(ConnectCode.isConnectCode("  \(code) "))
        // Encoding matches Go byte for byte.
        #expect(ConnectCode.encode(origin: origin, fingerprint: fingerprint.isEmpty ? nil : fingerprint) == code)
    }

    @Test(arguments: [
        ("muxd1:aHR0cHM6Ly8xOTIuMTY4LjEuMTA6NDA5NwDr1bA1crdBkX5THbl4snCU4ekCrk1zgHO_AHmnijeCcJTmWk0", ConnectCodeError.checksum),  // one character changed
        ("muxd1:aHR0cHM6Ly8xOTIuMTY4LjEuMTA6NDA5NwDr1bO1crdBkX5THbl4snCU4ekCrk1zgHO_AHmnijeCcJTmWkA", ConnectCodeError.checksum),  // last character changed
        ("muxd1:aHR0cHM6Ly8xOTIuMTY4LjEuMTA6NDA5NwDr1bO1crdBkX5THbl4snCU4ekCrk1zgHO_AHmnijeCc", ConnectCodeError.damaged),          // truncated
        // Same bytes as the valid code, but non-zero padding bits: Go's strict decoder calls it damaged.
        ("muxd1:aHR0cHM6Ly8xOTIuMTY4LjEuMTA6NDA5NwDr1bO1crdBkX5THbl4snCU4ekCrk1zgHO_AHmnijeCcJTmWk1", ConnectCodeError.damaged),
        ("muxd2:aHR0cHM6Ly8xOTIuMTY4LjEuMTA6NDA5NwDr1bO1crdBkX5THbl4snCU4ekCrk1zgHO_AHmnijeCcJTmWk0", ConnectCodeError.newerVersion),
        ("muxd1:%%%%", ConnectCodeError.damaged),
        ("muxd1:", ConnectCodeError.notACode),
        ("https://hub.example", ConnectCodeError.notACode),
    ])
    func rejectsDamagedCodes(code: String, error: ConnectCodeError) {
        #expect(throws: error) { try ConnectCode.decode(code) }
    }

    @Test func newerVersionSaysUpdate() {
        #expect(ConnectCodeError.newerVersion.localizedDescription.contains("Update the app"))
        #expect(ConnectCodeError.checksum.localizedDescription.contains("mistyped"))
    }

    @Test func targetFromCodeOrAddress() throws {
        let fromCode = try HubTarget.parse(Self.builtInCA)
        #expect(fromCode.origin.absoluteString == "https://192.168.1.10:4097")
        #expect(fromCode.expectedFingerprint == Self.fingerprint)
        let plain = try HubTarget.parse("muxd1:aHR0cDovLzEwMC42NC4wLjc6NDA5Nw7RZnU")
        #expect(plain.isPlainHTTP)
        #expect(try HubTarget.parse("hub.example.com").expectedFingerprint == nil)
    }

    @Test func fingerprintFormats() {
        let lower = Self.fingerprint.lowercased().replacingOccurrences(of: ":", with: "")
        #expect(HubFingerprint.normalize("SHA256:" + lower) == Self.fingerprint)
        #expect(HubFingerprint.normalize("abc") == nil)
        #expect(HubCertificateReview.grouped(Self.fingerprint).split(separator: "\n").count == 4)
    }
}

@Suite("Plain HTTP on a private network")
struct PlainHTTPTests {
    @Test(arguments: ["http://10.0.0.5:4097", "http://172.16.0.1", "http://172.31.255.1", "http://192.168.1.10:4097",
                      "http://100.64.0.7:4097", "http://100.127.1.1", "http://[fd12::1]:4097", "http://[fc00::1]"])
    func allowsPrivateAddresses(address: String) throws {
        #expect(try HubAddress.normalize(address).scheme == "http")
    }

    @Test(arguments: ["http://8.8.8.8", "http://172.32.0.1", "http://100.128.0.1", "http://hub.example.com",
                      "http://box.tail1234.ts.net", "http://[2001:db8::1]", "http://[fd::1]", "http://192.168.1"])
    func refusesEverythingElse(address: String) {
        #expect(throws: HubAddressError.insecure) { try HubAddress.normalize(address) }
    }

    @Test func keepsIPv6Brackets() throws {
        let url = try HubAddress.normalize("http://[FD12::1]:4097")
        #expect(url.absoluteString == "http://[fd12::1]:4097")
        #expect(HubAddress.display(url) == "http://[fd12::1]:4097")
    }
}

/// A Hub-style chain made with openssl: a private CA, a server certificate
/// for 192.168.1.10 signed by it, and an unrelated second CA.
@Suite("Certificate pinning", .serialized)
struct HubTrustEvaluatorTests {
    static let caDER = Data(base64Encoded: "MIIBejCCASCgAwIBAgIUTlyic7ZlfLxiUh0zjncZz1B2AccwCgYIKoZIzj0EAwIwGzEZMBcGA1UEAwwQbXV4ZCB0ZXN0IEh1YiBDQTAeFw0yNjExMzAwMTM3MzNaFw0zNjExMjcwMTM3MzNaMBsxGTAXBgNVBAMMEG11eGQgdGVzdCBIdWIgQ0EwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAAQXITRMBjV4RcQy4imzcpZ76gypOb81Tx34vAicSaFvjeMa3HeR8SzyEZvFOwj8Y3K4wSGABaqit26VeLSmfFBRo0IwQDAdBgNVHQ4EFgQUgSmaJ8tYrKDaQkLkI1W1/HBnR8gwDwYDVR0TAQH/BAUwAwEB/zAOBgNVHQ8BAf8EBAMCAQYwCgYIKoZIzj0EAwIDSAAwRQIhAJCR6uHn8V0nelgZ+D7aIuIUEM0nEnYN4eDiUcLyqY5jAiACpJPanZBqUxZB48c1WNhn2dFSfN9K9Z+ptBSFRm+WKw==")!
    static let otherCADER = Data(base64Encoded: "MIIBdTCCARqgAwIBAgIUWcc/TDJhKEneKxJ3tQtnlYfZQGowCgYIKoZIzj0EAwIwGDEWMBQGA1UEAwwNbXV4ZCBvdGhlciBDQTAeFw0yNjExMzAwMTM3MzNaFw0zNjExMjcwMTM3MzNaMBgxFjAUBgNVBAMMDW11eGQgb3RoZXIgQ0EwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAATS5qSgr18LxaWU1LUrP+ezx5EqUEMczvYB840wJb6fICmTOY8znsMyH1Jg1it1eJgzvaSNdvmEqNrlc52U+BY+o0IwQDAdBgNVHQ4EFgQU/lcy1bWHucVbuPR192jmMqPwu6YwDwYDVR0TAQH/BAUwAwEB/zAOBgNVHQ8BAf8EBAMCAQYwCgYIKoZIzj0EAwIDSQAwRgIhAMyl6v8D63WyIhUl13x8hXZYANq7cEycRgUFIQ5EwuPYAiEAn6n6ORgZvDbgh9LjR8oDDcTzrAsq8rxqrr4DmzxF3WU=")!
    static let leafDER = Data(base64Encoded: "MIIBdzCCAR2gAwIBAgIUCjpMWTUEsjza/m7QOjLFiku3miMwCgYIKoZIzj0EAwIwGzEZMBcGA1UEAwwQbXV4ZCB0ZXN0IEh1YiBDQTAeFw0yNjExMzAwMTM3MzNaFw0yODAxMDEwMTM3MzNaMBcxFTATBgNVBAMMDDE5Mi4xNjguMS4xMDBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABCMYuDwr1yQT6DqWexTpyN86aG+Ab90Hi8xorjNCrB8IYRvd4nIoIXsjg99mnmdjQgYGJOEau+VCdV2auMBG4q2jQzBBMA8GA1UdEQQIMAaHBMCoAQowCQYDVR0TBAIwADAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYBBQUHAwEwCgYIKoZIzj0EAwIDSAAwRQIhAMfKtrl2T6Kdjq77Mz7h1EjiQn1Lg9+Vd6bjRPFaWeIhAiAvINZNmCoxY/BRvmRseyTa4JpMCeur+mTkGmUwqnYdUg==")!
    static let origin = URL(string: "https://192.168.1.10:4097")!

    func trust() -> SecTrust {
        let certs = [Self.leafDER, Self.caDER].map { SecCertificateCreateWithData(nil, $0 as CFData)! }
        var trust: SecTrust?
        SecTrustCreateWithCertificates(certs as CFArray, SecPolicyCreateSSL(true, nil), &trust)
        // Inside the certificates' validity window.
        SecTrustSetVerifyDate(trust!, ISO8601DateFormatter().date(from: "2027-06-01T00:00:00Z")! as CFDate)
        SecTrustSetNetworkFetchAllowed(trust!, false)
        return trust!
    }

    @Test func unpinnedHubAsksWithTheCAFingerprint() throws {
        let result = HubTrustEvaluator.evaluate(trust(), host: "192.168.1.10", origin: Self.origin, pinned: nil)
        guard case .untrusted(let cert)? = result else { Issue.record("expected untrusted, got \(String(describing: result))"); return }
        // The last certificate of the chain: the CA, not the server certificate.
        #expect(cert.der == Self.caDER)
        #expect(cert.fingerprint == HubFingerprint.of(der: Self.caDER))
    }

    @Test func pinnedCAIsTrusted() {
        #expect(HubTrustEvaluator.evaluate(trust(), host: "192.168.1.10", origin: Self.origin, pinned: Self.caDER) == nil)
    }

    @Test func changedCertificateIsRefused() {
        let result = HubTrustEvaluator.evaluate(trust(), host: "192.168.1.10", origin: Self.origin, pinned: Self.otherCADER)
        guard case .changed(let cert, let pinned)? = result else { Issue.record("expected changed, got \(String(describing: result))"); return }
        #expect(cert.der == Self.caDER)
        #expect(pinned == HubFingerprint.of(der: Self.otherCADER))
        #expect(result?.localizedDescription.contains("changed") == true)
    }

    @Test func wrongHostIsRefusedEvenWhenPinned() {
        let result = HubTrustEvaluator.evaluate(trust(), host: "192.168.1.11", origin: Self.origin, pinned: Self.caDER)
        guard case .invalid? = result else { Issue.record("expected invalid, got \(String(describing: result))"); return }
    }

    @Test func pinStoreRoundTrip() {
        let origin = URL(string: "https://pin-test-\(UUID().uuidString.prefix(8).lowercased()).example:4097")!
        #expect(HubPinStore.save(Self.caDER, origin: origin))
        #expect(HubPinStore.load(origin: origin) == Self.caDER)
        #expect(HubPinStore.load(origin: URL(string: origin.absoluteString.replacingOccurrences(of: ":4097", with: ":4098"))!) == nil)
        HubPinStore.delete(origin: origin)
        #expect(HubPinStore.load(origin: origin) == nil)
        #expect(HubPinStore.canonical(URL(string: "HTTPS://Hub.Example:4097/x")!) == "https://hub.example:4097")
    }
}

@Suite("Trust decisions")
struct TrustDecisionTests {
    let cert = HubCertificate(origin: URL(string: "https://192.168.1.10:4097")!, der: Data([1, 2, 3]), fingerprint: ConnectCodeTests.fingerprint)

    @Test func connectCodeMatchPinsWithoutAsking() {
        #expect(HubSignInModel.decide(.untrusted(cert), expectedFingerprint: ConnectCodeTests.fingerprint) == .pin(cert))
    }

    @Test func connectCodeMismatchIsRefused() {
        let other = "00:" + ConnectCodeTests.fingerprint.dropFirst(3)
        guard case .refuse(let reason) = HubSignInModel.decide(.untrusted(cert), expectedFingerprint: other) else {
            Issue.record("expected refuse"); return
        }
        #expect(reason.contains("doesn't match the connect code"))
    }

    @Test func withoutACodeTheUserCompares() {
        #expect(HubSignInModel.decide(.untrusted(cert), expectedFingerprint: nil) == .ask(cert, previousFingerprint: nil))
        #expect(HubSignInModel.decide(.changed(cert, pinnedFingerprint: "AA"), expectedFingerprint: nil) == .ask(cert, previousFingerprint: "AA"))
    }

    @Test func modelUnavailableAnswers() {
        for (status, body) in [(409, "Hosted model does not exist"), (503, "Hosted model unavailable on Hub"), (503, "Could not authorize hosted inference")] {
            #expect(MuxdError.from(status: status, body: Data(body.utf8), retryAfter: nil) == .modelUnavailable(body))
        }
        #expect(MuxdError.from(status: 503, body: Data("Worker is offline or has not reported a workspace".utf8), retryAfter: nil) == .workerOffline)
    }
}
