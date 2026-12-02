// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import SwiftUI
@preconcurrency import AVFoundation
import Combine

/// Scans a Hub's connect code (`muxd1:…`), shown as a QR code on the
/// Hub's Settings → Network page and in its startup summary. The code holds
/// only the Hub's address and certificate fingerprint, no secret.
struct QRScannerView: View {
    @Environment(\.dismiss) private var dismiss
    @StateObject private var viewModel = QRScannerViewModel()
    let onConnectCode: (String) -> Void
    /// Called before closing when the user picks typing the address instead.
    var onEnterAddress: (() -> Void)? = nil

    var body: some View {
        NavigationStack {
            ZStack {
                // Camera preview
                CameraPreviewView(session: viewModel.captureSession)
                    .ignoresSafeArea()

                // Overlay
                VStack {
                    Spacer()

                    // Scanning frame
                    RoundedRectangle(cornerRadius: 16)
                        .stroke(Color.white, lineWidth: 3)
                        .frame(width: 250, height: 250)
                        .background(
                            RoundedRectangle(cornerRadius: 16)
                                .fill(Color.white.opacity(0.1))
                        )

                    Spacer()

                    // Instructions
                    Text(viewModel.notConnectCode
                         ? "That QR code isn't a Hub connect code. Scan the code on the Hub's Settings → Network page."
                         : "Point the camera at the QR code on the Hub's Settings → Network page")
                        .multilineTextAlignment(.center)
                        .foregroundColor(.white)
                        .padding()
                        .background(.ultraThinMaterial)
                        .cornerRadius(8)
                        .padding(.horizontal, 24)

                    Spacer().frame(height: 80)
                }

                // Permission denied overlay
                if viewModel.permissionDenied {
                    VStack(spacing: 16) {
                        Image(systemName: "camera.fill")
                            .font(.system(size: 48))
                            .foregroundColor(.secondary)

                        Text("Camera Access Required")
                            .font(.headline)

                        Text("Please enable camera access in Settings to scan QR codes.")
                            .font(.subheadline)
                            .foregroundColor(.secondary)
                            .multilineTextAlignment(.center)
                            .padding(.horizontal)

                        Button("Open Settings") {
                            if let url = URL(string: UIApplication.openSettingsURLString) {
                                UIApplication.shared.open(url)
                            }
                        }
                        .buttonStyle(.borderedProminent)

                        enterAddressButton
                            .buttonStyle(.bordered)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(Color(.systemBackground))
                } else if viewModel.cameraUnavailable {
                    // No camera, or it couldn't be started: don't leave a black screen.
                    VStack(spacing: 16) {
                        Image(systemName: "video.slash.fill")
                            .font(.system(size: 48))
                            .foregroundColor(.secondary)

                        Text("Camera Isn't Available")
                            .font(.headline)

                        Text("The camera couldn't be started. Enter the Hub's address or connect code instead.")
                            .font(.subheadline)
                            .foregroundColor(.secondary)
                            .multilineTextAlignment(.center)
                            .padding(.horizontal)

                        enterAddressButton
                            .buttonStyle(.borderedProminent)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(Color(.systemBackground))
                }
            }
            .navigationTitle("Scan QR Code")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
            }
            .onAppear {
                viewModel.startScanning()
            }
            .onDisappear {
                viewModel.stopScanning()
            }
            .onChange(of: viewModel.scannedConnectCode) { _, code in
                guard let code else { return }
                onConnectCode(code)
                dismiss()
            }
        }
    }

    private var enterAddressButton: some View {
        Button("Enter Address or Code") {
            onEnterAddress?()
            dismiss()
        }
    }
}

@MainActor
class QRScannerViewModel: NSObject, ObservableObject {
    @Published var scannedConnectCode: String?
    /// The last QR code seen wasn't a connect code (e.g. an old worker /qr code).
    @Published var notConnectCode = false
    @Published var permissionDenied = false
    /// No camera, or it couldn't be set up.
    @Published var cameraUnavailable = false

    let captureSession = AVCaptureSession()
    private var isScanning = false

    func startScanning() {
        guard !isScanning else { return }

        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized:
            setupCamera()
        case .notDetermined:
            AVCaptureDevice.requestAccess(for: .video) { [weak self] granted in
                Task { @MainActor [weak self] in
                    if granted {
                        self?.setupCamera()
                    } else {
                        self?.permissionDenied = true
                    }
                }
            }
        default:
            permissionDenied = true
        }
    }

    func stopScanning() {
        let session = captureSession
        if session.isRunning {
            DispatchQueue.global(qos: .userInitiated).async {
                session.stopRunning()
            }
        }
        isScanning = false
    }

    private func setupCamera() {
        let session = captureSession
        guard let device = AVCaptureDevice.default(for: .video),
              let input = try? AVCaptureDeviceInput(device: device),
              session.canAddInput(input) || session.inputs.contains(where: { ($0 as? AVCaptureDeviceInput)?.device == device }) else {
            cameraUnavailable = true
            return
        }

        if session.canAddInput(input) {
            session.addInput(input)
        }

        let output = AVCaptureMetadataOutput()
        if session.canAddOutput(output) {
            session.addOutput(output)
            output.setMetadataObjectsDelegate(self, queue: .main)
            output.metadataObjectTypes = [.qr]
        }

        isScanning = true
        DispatchQueue.global(qos: .userInitiated).async {
            session.startRunning()
        }
    }

    func handleScannedCode(_ value: String) {
        // Only process once
        guard scannedConnectCode == nil else { return }

        // A damaged connect code still counts, so sign-in can explain it.
        guard ConnectCode.isConnectCode(value) else {
            notConnectCode = true
            return
        }
        stopScanning()
        UINotificationFeedbackGenerator().notificationOccurred(.success)
        scannedConnectCode = value.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

extension QRScannerViewModel: AVCaptureMetadataOutputObjectsDelegate {
    nonisolated func metadataOutput(
        _ output: AVCaptureMetadataOutput,
        didOutput metadataObjects: [AVMetadataObject],
        from connection: AVCaptureConnection
    ) {
        guard let object = metadataObjects.first as? AVMetadataMachineReadableCodeObject,
              object.type == .qr,
              let value = object.stringValue else {
            return
        }

        Task { @MainActor in
            self.handleScannedCode(value)
        }
    }
}

struct CameraPreviewView: UIViewRepresentable {
    let session: AVCaptureSession

    func makeUIView(context: Context) -> PreviewView {
        let view = PreviewView()
        view.previewLayer.session = session
        view.previewLayer.videoGravity = .resizeAspectFill
        return view
    }

    func updateUIView(_ uiView: PreviewView, context: Context) {
        // Frame is handled by PreviewView's layoutSubviews
    }

    class PreviewView: UIView {
        override class var layerClass: AnyClass {
            AVCaptureVideoPreviewLayer.self
        }

        var previewLayer: AVCaptureVideoPreviewLayer {
            layer as! AVCaptureVideoPreviewLayer
        }
    }
}
