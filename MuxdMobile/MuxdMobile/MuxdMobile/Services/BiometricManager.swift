// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import LocalAuthentication
import SwiftUI
import Combine

@MainActor
class BiometricManager: ObservableObject {
    @Published var isLocked = false
    @Published var isAuthenticating = false

    @AppStorage("biometricLockEnabled") var biometricEnabled = false

    private let context = LAContext()

    init() {
        // Locked from the first frame on a cold launch, not only after a trip to the background.
        isLocked = UserDefaults.standard.bool(forKey: "biometricLockEnabled")
    }

    var biometricType: LABiometryType {
        context.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil)
        return context.biometryType
    }

    /// Without usable biometrics, authenticate() asks for the device passcode.
    var biometricTypeName: String {
        guard canUseBiometrics else { return "Passcode" }
        switch biometricType {
        case .faceID: return "Face ID"
        case .touchID: return "Touch ID"
        case .opticID: return "Optic ID"
        default: return "Passcode"
        }
    }

    var biometricIcon: String {
        guard canUseBiometrics else { return "lock.fill" }
        switch biometricType {
        case .faceID: return "faceid"
        case .touchID: return "touchid"
        case .opticID: return "opticid"
        default: return "lock.fill"
        }
    }

    var canUseBiometrics: Bool {
        context.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil)
    }

    func lockIfEnabled() {
        if biometricEnabled {
            isLocked = true
        }
    }

    func authenticate() async -> Bool {
        guard !isAuthenticating else { return false }

        // Face ID (or Touch ID) first, then the device passcode. Never unlock just because
        // biometrics aren't available: after a lockout or with Face ID turned off for the
        // app, iOS asks for the passcode instead.
        let context = LAContext()
        context.localizedFallbackTitle = "Use Passcode"
        var policyError: NSError?
        guard context.canEvaluatePolicy(.deviceOwnerAuthentication, error: &policyError) else {
            // Only a device with no passcode at all has nothing to unlock with.
            if (policyError as? LAError)?.code == .passcodeNotSet {
                isLocked = false
                return true
            }
            return false
        }

        isAuthenticating = true
        defer { isAuthenticating = false }

        do {
            let success = try await context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: "Unlock muxd")
            if success { isLocked = false }
            return success
        } catch {
            return false
        }
    }
}
