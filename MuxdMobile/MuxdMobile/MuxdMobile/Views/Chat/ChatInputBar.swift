// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import SwiftUI
import PhotosUI
import UniformTypeIdentifiers

struct ChatInputBar: View {
    let onSend: (String, [ImageAttachment]) -> Void
    let onCancel: () -> Void
    let isStreaming: Bool
    let inputTokens: Int
    let outputTokens: Int
    let activeTools: [String: ChatViewModel.ToolStatus]
    let currentModel: String
    let onModelTap: () -> Void
    /// This session's permission mode: "ask", "accept-edits" or "full-auto".
    var permissionMode: String = "ask"
    var isChangingPermissionMode = false
    var onPermissionModeTap: (() -> Void)? = nil
    /// Goes up when the last message was refused before the worker accepted it.
    var sendFailures: Int = 0
    
    // Isolated state - changes here won't trigger parent re-renders
    @StateObject private var speechRecognizer = SpeechRecognizer()
    @State private var inputText = ""
    @State private var selectedPhotos: [PhotosPickerItem] = []
    @State private var imageAttachments: [ImageAttachmentPreview] = []
    @State private var fileAttachments: [FileAttachmentPreview] = []
    @State private var pdfAttachments: [PDFAttachmentPreview] = []
    @State private var showFileImporter = false
    @State private var showPhotoPicker = false
    @State private var showCamera = false
    @FocusState private var inputFocused: Bool
    /// What was typed before dictation started, so dictation adds to it instead of replacing it.
    @State private var dictationBase = ""
    /// The last message sent, put back in the composer if it's refused.
    @State private var lastSent: Draft?

    private struct Draft {
        let text: String
        let images: [ImageAttachmentPreview]
        let files: [FileAttachmentPreview]
        let pdfs: [PDFAttachmentPreview]
    }
    
    private var permissionModeLabel: String {
        switch permissionMode {
        case "accept-edits": return "Accept edits"
        case "full-auto": return "Full auto"
        default: return "Ask"
        }
    }

    private var permissionModeIcon: String {
        switch permissionMode {
        case "accept-edits": return "pencil.circle"
        case "full-auto": return "bolt.circle"
        default: return "hand.raised.circle"
        }
    }

    private var hasAttachments: Bool {
        !inputText.isEmpty || !imageAttachments.isEmpty || !fileAttachments.isEmpty || !pdfAttachments.isEmpty
    }
    
    private var streamingPhase: StreamingStatusView.StreamingPhase {
        if let running = activeTools.values.first(where: { $0.status == "running" }) {
            return .running(tool: running.name, summary: running.inputSummary)
        }
        return .streaming
    }
    
    var body: some View {
        // The token count sits just above the box, so the chips get the whole row.
        VStack(alignment: .trailing, spacing: 2) {
            usageLabel
                .padding(.trailing, 32)
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
            composerBox
        }
        .alert(
            "Dictation Didn't Start",
            isPresented: Binding(
                get: { speechRecognizer.errorMessage != nil },
                set: { if !$0 { speechRecognizer.errorMessage = nil } }
            )
        ) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(speechRecognizer.errorMessage ?? "")
        }
    }

    private var hasUsage: Bool { inputTokens > 0 || outputTokens > 0 }

    private var composerBox: some View {
        // One glass box, like Slack or Claude: the message on top, the controls in a row under it.
        VStack(alignment: .leading, spacing: 8) {
            if !imageAttachments.isEmpty || !fileAttachments.isEmpty || !pdfAttachments.isEmpty {
                attachmentPreviews
            }

            TextField("Message", text: $inputText, axis: .vertical)
                .textFieldStyle(.plain)
                .font(.body)
                .lineLimit(1...6)
                .focused($inputFocused)
                // Stays editable during a turn so the next message can be typed; only sending waits.
                .disabled(speechRecognizer.isRecording)
                .onSubmit {
                    sendMessage()
                }
                // Escape (hardware keyboard) clears the draft.
                .onKeyPress(.escape) {
                    guard !inputText.isEmpty else { return .ignored }
                    inputText = ""
                    return .handled
                }
                .onChange(of: speechRecognizer.isRecording) { _, recording in
                    if recording { dictationBase = inputText }
                }
                .onChange(of: speechRecognizer.transcript) { _, newValue in
                    guard speechRecognizer.isRecording, !newValue.isEmpty else { return }
                    let separator = dictationBase.isEmpty || dictationBase.hasSuffix(" ") || dictationBase.hasSuffix("\n") ? "" : " "
                    inputText = dictationBase + separator + newValue
                }
                .onChange(of: sendFailures) { _, _ in
                    // The message was refused: put it back unless something new was typed.
                    guard let draft = lastSent, !hasAttachments else { return }
                    inputText = draft.text
                    imageAttachments = draft.images
                    fileAttachments = draft.files
                    pdfAttachments = draft.pdfs
                    lastSent = nil
                }
                .padding(.horizontal, 4)

            HStack(spacing: 8) {
                attachMenu

                // Model and permission mode: full chips when they fit, then compact
                // ones (no chip icon, permission icon only), and only at the largest
                // text sizes a row that scrolls sideways. Never cut off mid-word.
                ViewThatFits(in: .horizontal) {
                    chipRow(compact: false)
                    chipRow(compact: true)
                    // Still too wide (a long model name): the name shortens in the
                    // middle, so the permission chip always shows in full.
                    HStack(spacing: 6) {
                        modelChip(compact: true)
                        permissionChip(compact: true)
                            .fixedSize()
                            .layoutPriority(1)
                    }
                    .lineLimit(1)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)


                trailingButton
            }
        }
        .padding(.horizontal, 12)
        .padding(.top, 12)
        .padding(.bottom, 8)
        .modifier(GlassInputModifier())
        .contentShape(RoundedRectangle(cornerRadius: 24))
        .onTapGesture { inputFocused = true }
        .padding(.horizontal, 16)
        .padding(.top, hasUsage ? 2 : 10)
        .padding(.bottom, 10)
        .sheet(isPresented: $showFileImporter) {
            DocumentPickerSheet { result in
                showFileImporter = false
                handleImportedFiles(result)
            }
        }
        .fullScreenCover(isPresented: $showCamera) {
            CameraPickerSheet(isPresented: $showCamera) { image in
                processCapturedPhoto(image)
            }
            .ignoresSafeArea()
        }
        .photosPicker(isPresented: $showPhotoPicker, selection: $selectedPhotos, maxSelectionCount: 5, matching: .images)
        .onChange(of: selectedPhotos) { _, _ in
            processSelectedPhotos()
        }
    }

    private func chipRow(compact: Bool) -> some View {
        HStack(spacing: 6) {
            modelChip(compact: compact)
            permissionChip(compact: compact)
        }
        .lineLimit(1)
        .fixedSize()
    }

    private func modelChip(compact: Bool) -> some View {
        Button(action: onModelTap) {
            HStack(spacing: 4) {
                if !compact { Image(systemName: "cpu") }
                Text(MobileConfig.shared.displayName(for: currentModel))
                    .truncationMode(.middle)
                Image(systemName: "chevron.down")
                    .font(.system(size: 8, weight: .semibold))
            }
            .font(.caption)
            .foregroundColor(.secondary)
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .background(Color.primary.opacity(0.06), in: Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Model: \(MobileConfig.shared.displayName(for: currentModel))")
    }

    @ViewBuilder
    private func permissionChip(compact: Bool) -> some View {
        if let onPermissionModeTap {
            Button(action: onPermissionModeTap) {
                HStack(spacing: 4) {
                    if isChangingPermissionMode {
                        ProgressView().controlSize(.mini)
                    } else {
                        Image(systemName: permissionModeIcon)
                    }
                    if !compact { Text(permissionModeLabel) }
                }
                .font(.caption)
                .foregroundColor(permissionMode == "full-auto" ? .orange : .secondary)
                .padding(.horizontal, 8)
                .padding(.vertical, 6)
                .background(Color.primary.opacity(0.06), in: Capsule())
            }
            .buttonStyle(.plain)
            .disabled(isChangingPermissionMode)
            .accessibilityLabel("Permission mode: \(permissionModeLabel)")
            .accessibilityHint("Switches between ask, accept edits and full auto for this session")
        }
    }

    @ViewBuilder
    private var usageLabel: some View {
        // No spinner here: the Stop button and the status line show a turn is running.
        if hasUsage {
            // Short form (49K, 2.2K, 1.2M).
            // Arrows instead of "in" / "out": down is sent to the model, up is its reply.
            HStack(spacing: 2) {
                Image(systemName: "arrow.down")
                Text(Self.compact(inputTokens))
                Image(systemName: "arrow.up").padding(.leading, 4)
                Text(Self.compact(outputTokens))
            }
            .font(.caption2.monospacedDigit())
            .foregroundColor(.secondary)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("\(inputTokens) tokens in, \(outputTokens) tokens out")
        }
    }

    static func compact(_ n: Int) -> String {
        n.formatted(.number.notation(.compactName).precision(.significantDigits(1...2)))
    }

    // Stop while a turn runs, send when there is something to send, otherwise dictation.
    @ViewBuilder
    private var trailingButton: some View {
        if isStreaming {
            Button(action: onCancel) {
                Image(systemName: "stop.fill")
                    .font(.system(size: 13, weight: .bold))
                    .foregroundColor(.white)
                    .frame(width: 32, height: 32)
                    .background(Color.red, in: Circle())
            }
            .frame(minWidth: 44, minHeight: 44)
            .accessibilityLabel("Stop")
        } else if speechRecognizer.isRecording {
            // While dictating, the button stays Stop Dictation even once words arrive.
            Button {
                speechRecognizer.stopRecording()
            } label: {
                Image(systemName: "mic.fill")
                    .font(.system(size: 17))
                    .foregroundColor(.red)
                    .frame(width: 32, height: 32)
            }
            .frame(minWidth: 44, minHeight: 44)
            .accessibilityLabel("Stop Dictation")
        } else if hasAttachments || !speechRecognizer.canOffer {
            Button(action: sendMessage) {
                Image(systemName: "arrow.up")
                    .font(.system(size: 15, weight: .bold))
                    .foregroundColor(.white)
                    .frame(width: 32, height: 32)
                    .background(hasAttachments ? Color.accentColor : Color.secondary.opacity(0.4), in: Circle())
            }
            .frame(minWidth: 44, minHeight: 44)
            .disabled(!hasAttachments)
            .accessibilityLabel("Send")
        } else {
            Button {
                speechRecognizer.requestAndToggle()
            } label: {
                Image(systemName: speechRecognizer.isRecording ? "mic.fill" : "mic")
                    .font(.system(size: 17))
                    .foregroundColor(speechRecognizer.isRecording ? .red : .secondary)
                    .frame(width: 32, height: 32)
            }
            .frame(minWidth: 44, minHeight: 44)
            .accessibilityLabel(speechRecognizer.isRecording ? "Stop Dictation" : "Dictate")
        }
    }

    private var attachmentPreviews: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 12) {
                ForEach(imageAttachments) { preview in
                    Image(uiImage: preview.thumbnail)
                        .resizable()
                        .aspectRatio(contentMode: .fill)
                        .frame(width: 60, height: 60)
                        .clipShape(RoundedRectangle(cornerRadius: 8))
                        .overlay(alignment: .topTrailing) {
                            Button {
                                imageAttachments.removeAll { $0.id == preview.id }
                            } label: {
                                RemoveBadge()
                            }
                            .accessibilityLabel("Remove \(preview.attachment.path)")
                        }
                }
                ForEach(fileAttachments) { file in
                    VStack(spacing: 2) {
                        Image(systemName: "doc.text")
                            .font(.title3)
                        Text(file.filename)
                            .font(.system(size: 8))
                            .lineLimit(1)
                    }
                    .foregroundColor(.primary)
                    .frame(width: 60, height: 60)
                    .background(Color(.systemGray5))
                    .clipShape(RoundedRectangle(cornerRadius: 8))
                    .overlay(alignment: .topTrailing) {
                        Button {
                            fileAttachments.removeAll { $0.id == file.id }
                        } label: {
                            RemoveBadge()
                        }
                        .accessibilityLabel("Remove \(file.filename)")
                    }
                }
                ForEach(pdfAttachments) { pdf in
                    VStack(spacing: 2) {
                        Image(systemName: "doc.richtext")
                            .font(.title3)
                            .foregroundColor(.red)
                        Text(pdf.filename)
                            .font(.system(size: 8))
                            .lineLimit(1)
                    }
                    .foregroundColor(.primary)
                    .frame(width: 60, height: 60)
                    .background(Color(.systemGray5))
                    .clipShape(RoundedRectangle(cornerRadius: 8))
                    .overlay(alignment: .topTrailing) {
                        Button {
                            pdfAttachments.removeAll { $0.id == pdf.id }
                        } label: {
                            RemoveBadge()
                        }
                        .accessibilityLabel("Remove \(pdf.filename)")
                    }
                }
            }
            .padding(.top, 6)
        }
        .scrollClipDisabled()
    }
    
    private var attachMenu: some View {
        Menu {
            Button {
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) {
                    showPhotoPicker = true
                }
            } label: {
                Label("Photo Library", systemImage: "photo.on.rectangle")
            }
            if UIImagePickerController.isSourceTypeAvailable(.camera) {
                Button {
                    showCamera = true
                } label: {
                    Label("Camera", systemImage: "camera")
                }
            }
            Button {
                showFileImporter = true
            } label: {
                Label("Files", systemImage: "paperclip")
            }
        } label: {
            Image(systemName: "plus")
                .font(.system(size: 16, weight: .semibold))
                .foregroundColor(.primary)
                .frame(width: 32, height: 32)
                .background(Color.primary.opacity(0.08), in: Circle())
                .frame(minWidth: 44, minHeight: 44)
        }
        .accessibilityLabel("Attach")
    }
    
    private func sendMessage() {
        // Return while a turn runs keeps the draft; Stop is the button then.
        guard hasAttachments, !isStreaming else { return }
        if speechRecognizer.isRecording { speechRecognizer.stopRecording() }
        lastSent = Draft(text: inputText, images: imageAttachments, files: fileAttachments, pdfs: pdfAttachments)
        
        // Build the text: user input + file contents
        var fullText = inputText
        for file in fileAttachments {
            let fileBlock = "[\(file.filename)]\n```\n\(file.content)\n```"
            if fullText.isEmpty {
                fullText = fileBlock
            } else {
                fullText += "\n\n" + fileBlock
            }
        }
        
        let images = imageAttachments.map { $0.attachment } + pdfAttachments.map { $0.attachment }
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        onSend(fullText, images)

        // Clear local state
        inputText = ""
        imageAttachments = []
        fileAttachments = []
        pdfAttachments = []
        selectedPhotos = []
    }
    
    private func handleImportedFiles(_ result: Result<[URL], Error>) {
        guard case .success(let urls) = result else { return }

        for url in urls {
            let filename = url.lastPathComponent
            let uti = UTType(filenameExtension: url.pathExtension)

            // Image files → route through image pipeline
            if let uti, uti.conforms(to: .image) {
                if let data = try? Data(contentsOf: url),
                   let uiImage = UIImage(data: data),
                   let prepared = ImageUtils.prepareForUpload(uiImage) {
                    let base64 = prepared.data.base64EncodedString()
                    let attachment = ImageAttachment(
                        path: filename,
                        mediaType: prepared.mediaType,
                        data: base64
                    )
                    imageAttachments.append(ImageAttachmentPreview(thumbnail: uiImage, attachment: attachment))
                }
                continue
            }

            // PDF files → send as base64 document (server + Claude handle natively)
            if let uti, uti.conforms(to: .pdf) {
                if let data = try? Data(contentsOf: url) {
                    let base64 = data.base64EncodedString()
                    let attachment = ImageAttachment(
                        path: filename,
                        mediaType: "application/pdf",
                        data: base64
                    )
                    pdfAttachments.append(PDFAttachmentPreview(filename: filename, attachment: attachment))
                }
                continue
            }

            // Text-based files → UTF-8 only; no binary fallback
            if let content = try? String(contentsOf: url, encoding: .utf8) {
                fileAttachments.append(FileAttachmentPreview(filename: filename, content: content))
            }
        }
    }

    private func processCapturedPhoto(_ image: UIImage) {
        guard let prepared = ImageUtils.prepareForUpload(image) else { return }
        let base64 = prepared.data.base64EncodedString()
        let attachment = ImageAttachment(
            path: "photo_\(UUID().uuidString.prefix(8)).jpg",
            mediaType: prepared.mediaType,
            data: base64
        )
        imageAttachments.append(ImageAttachmentPreview(thumbnail: image, attachment: attachment))
    }
    
    private func processSelectedPhotos() {
        // Each pick adds to the attachments; clearing the selection keeps removed
        // photos from coming back on the next pick.
        let items = selectedPhotos
        guard !items.isEmpty else { return }
        selectedPhotos = []
        Task {
            var previews: [ImageAttachmentPreview] = []
            for item in items {
                guard let data = try? await item.loadTransferable(type: Data.self),
                      let uiImage = UIImage(data: data),
                      let prepared = ImageUtils.prepareForUpload(uiImage) else { continue }
                let base64 = prepared.data.base64EncodedString()
                let attachment = ImageAttachment(
                    path: "photo_\(UUID().uuidString.prefix(8)).jpg",
                    mediaType: prepared.mediaType,
                    data: base64
                )
                previews.append(ImageAttachmentPreview(thumbnail: uiImage, attachment: attachment))
            }
            imageAttachments.append(contentsOf: previews)
        }
    }
}

/// The small remove badge on an attachment, with a 44pt tap area around it.
private struct RemoveBadge: View {
    var body: some View {
        Image(systemName: "xmark.circle.fill")
            .font(.system(size: 18))
            .foregroundStyle(.white, Color.black.opacity(0.6))
            .frame(width: 44, height: 44)
            .contentShape(Rectangle())
            // Keeps the badge where it was, on the thumbnail's corner.
            .offset(x: 13, y: -13)
    }
}

private struct DocumentPickerSheet: UIViewControllerRepresentable {
    let completion: (Result<[URL], Error>) -> Void

    func makeUIViewController(context: Context) -> UIDocumentPickerViewController {
        // asCopy: true — picker copies the file into the app sandbox so we can
        // read it directly without security-scoped resource access.
        let picker = UIDocumentPickerViewController(forOpeningContentTypes: [.item], asCopy: true)
        picker.allowsMultipleSelection = true
        picker.delegate = context.coordinator
        return picker
    }

    func updateUIViewController(_ uiViewController: UIDocumentPickerViewController, context: Context) {}

    func makeCoordinator() -> Coordinator { Coordinator(completion: completion) }

    class Coordinator: NSObject, UIDocumentPickerDelegate {
        let completion: (Result<[URL], Error>) -> Void
        init(completion: @escaping (Result<[URL], Error>) -> Void) { self.completion = completion }

        func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
            completion(.success(urls))
        }

        func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) {
            completion(.failure(CancellationError()))
        }
    }
}

private struct CameraPickerSheet: UIViewControllerRepresentable {
    @Binding var isPresented: Bool
    let onCapture: (UIImage) -> Void

    func makeUIViewController(context: Context) -> UIImagePickerController {
        let picker = UIImagePickerController()
        picker.sourceType = .camera
        picker.delegate = context.coordinator
        return picker
    }

    func updateUIViewController(_ uiViewController: UIImagePickerController, context: Context) {}

    func makeCoordinator() -> Coordinator { Coordinator(parent: self) }

    class Coordinator: NSObject, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
        var parent: CameraPickerSheet
        init(parent: CameraPickerSheet) { self.parent = parent }

        func imagePickerController(_ picker: UIImagePickerController, didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) {
            parent.isPresented = false
            if let image = info[.editedImage] as? UIImage ?? info[.originalImage] as? UIImage {
                parent.onCapture(image)
            }
        }

        func imagePickerControllerDidCancel(_ picker: UIImagePickerController) {
            parent.isPresented = false
        }
    }
}
