// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import SwiftUI
import LocalAuthentication

enum AppTheme: String, CaseIterable {
    case system = "System"
    case light = "Light"
    case dark = "Dark"

    var colorScheme: ColorScheme? {
        switch self {
        case .system: return nil
        case .light: return .light
        case .dark: return .dark
        }
    }
}

enum AppFontSize: String, CaseIterable {
    case small = "Small"
    case medium = "Medium"
    case large = "Large"

    var scale: CGFloat {
        switch self {
        case .small: return 0.85
        case .medium: return 1.0
        case .large: return 1.15
        }
    }
}

struct ConfigView: View {
    @AppStorage("appTheme") private var appTheme: AppTheme = .system
    @AppStorage("fontSize") private var fontSize: AppFontSize = .medium
    @AppStorage("biometricLockEnabled") private var biometricEnabled = false
    @AppStorage("showLinkPreviews") private var showLinkPreviews = true
    @AppStorage("showCodeLanguage") private var showCodeLanguage = true
    @AppStorage("showTools") private var showTools = true
    @State private var canUseBiometrics = false
    @State private var canUsePasscode = false
    @State private var biometricType: LABiometryType = .none

    private var biometricIcon: String {
        switch biometricType {
        case .faceID: return "faceid"
        case .touchID: return "touchid"
        case .opticID: return "opticid"
        default: return "lock.fill"
        }
    }

    private var biometricName: String {
        switch biometricType {
        case .faceID: return "Face ID"
        case .touchID: return "Touch ID"
        case .opticID: return "Optic ID"
        default: return "Biometrics"
        }
    }

    var body: some View {
        List {
            Section {
                if canUseBiometrics {
                    Toggle(isOn: $biometricEnabled) {
                        Label(biometricName, systemImage: biometricIcon)
                    }
                } else if canUsePasscode {
                    Toggle(isOn: $biometricEnabled) {
                        Label("Passcode", systemImage: "lock.fill")
                    }
                } else {
                    Label("App Lock not available", systemImage: "lock.slash")
                        .foregroundColor(.secondary)
                }
            } header: {
                Text("Security")
            } footer: {
                // Matches BiometricManager: biometrics first, then the device passcode.
                if canUseBiometrics {
                    Text("Require \(biometricName) to open muxd. Your device passcode also works.")
                } else if canUsePasscode {
                    Text("Require your device passcode to open muxd.")
                } else {
                    Text("Set a device passcode in the Settings app to lock muxd.")
                }
            }

            Section("Appearance") {
                Picker("Theme", selection: $appTheme) {
                    ForEach(AppTheme.allCases, id: \.self) { theme in
                        Text(theme.rawValue).tag(theme)
                    }
                }

                Picker("Font Size", selection: $fontSize) {
                    ForEach(AppFontSize.allCases, id: \.self) { size in
                        Text(size.rawValue).tag(size)
                    }
                }

                Toggle(isOn: $showLinkPreviews) {
                    Label("Link Previews", systemImage: "link")
                }

                Toggle(isOn: $showCodeLanguage) {
                    Label("Code Language Label", systemImage: "chevron.left.forwardslash.chevron.right")
                }
            }

            Section("Chat") {
                Toggle(isOn: $showTools) {
                    Label("Show Tool Calls", systemImage: "wrench.fill")
                }
            }

            Section("About") {
                LabeledContent("Version", value: Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "1.0.0")
                Link(destination: URL(string: "https://www.muxd.sh/support")!) {
                    HStack {
                        Text("Get Help")
                        Spacer()
                        Image(systemName: "arrow.up.right")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                }
                ShareLink(item: URL(string: "https://apps.apple.com/us/app/muxd/id6759869997")!) {
                    HStack {
                        Text("Share App")
                        Spacer()
                        Image(systemName: "square.and.arrow.up")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                }
            }

            Section("Legal") {
                Link(destination: URL(string: "https://www.muxd.sh/privacy")!) {
                    HStack {
                        Text("Privacy Policy")
                        Spacer()
                        Image(systemName: "arrow.up.right")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                }

                Link(destination: URL(string: "https://www.muxd.sh/terms")!) {
                    HStack {
                        Text("Terms of Service")
                        Spacer()
                        Image(systemName: "arrow.up.right")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                }
            }
        }
        .scrollIndicators(.hidden)
        .scrollBounceBehavior(.basedOnSize)
        .navigationTitle("Settings")
        .task {
            let context = LAContext()
            canUseBiometrics = context.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil)
            canUsePasscode = context.canEvaluatePolicy(.deviceOwnerAuthentication, error: nil)
            biometricType = context.biometryType
        }
    }
}
