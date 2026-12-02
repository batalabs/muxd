// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import SwiftUI
import OSLog

struct ChatRenameView: View {
    @Environment(\.dismiss) private var dismiss
    let title: String
    let onRename: (String) -> Void

    @State private var newTitle: String = ""

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Title", text: $newTitle)
                        .autocapitalization(.sentences)
                } footer: {
                    Text("Enter a new title for this session")
                }
            }
            .navigationTitle("Rename Session")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        onRename(newTitle)
                        dismiss()
                    }
                    .disabled(newTitle.isEmpty)
                }
            }
            .onAppear {
                newTitle = title
            }
        }
    }
}

struct AskUserView: View {
    @Environment(\.dismiss) private var dismiss
    let prompt: String
    let onAnswer: (String) -> Void

    @State private var answer = ""

    var body: some View {
        NavigationStack {
            VStack(spacing: 16) {
                Text(prompt)
                    .padding()

                TextField("Your response", text: $answer, axis: .vertical)
                    .textFieldStyle(.roundedBorder)
                    .lineLimit(3...6)
                    .padding(.horizontal)

                Spacer()
            }
            .navigationTitle("Input Needed")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Skip") {
                        onAnswer("")
                        dismiss()
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Send") {
                        onAnswer(answer)
                        dismiss()
                    }
                    .disabled(answer.isEmpty)
                }
            }
        }
        // The agent waits for an answer, so swiping the sheet away would leave it stuck.
        // Skip sends an empty answer instead.
        .interactiveDismissDisabled()
    }
}

/// The approval dialog for a gated tool call, with the same answers as the
/// terminal: Yes, Yes for the rest of this session's edits, and No.
struct PermissionRequestView: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    // Inside a sheet the size class is compact even on iPad, so check the device instead.
    private let isPad = UIDevice.current.userInterfaceIdiom == .pad
    let request: PermissionRequest
    let onChoose: (PermissionChoice) -> Void

    var body: some View {
        NavigationStack {
            List {
                if !request.fields.isEmpty || !request.notes.isEmpty {
                    Section {
                        ForEach(Array(request.fields.enumerated()), id: \.offset) { _, field in
                            VStack(alignment: .leading, spacing: 4) {
                                Text(field.key.replacingOccurrences(of: "_", with: " ").capitalized)
                                    .font(.caption)
                                    .foregroundColor(.secondary)
                                PermissionFieldValue(value: field.value)
                            }
                            .padding(.vertical, 2)
                        }
                        ForEach(request.notes, id: \.self) { note in
                            Text(note)
                                .font(.footnote)
                                .foregroundColor(.secondary)
                        }
                    } header: {
                        Text(PermissionRequest.displayName(request.tool))
                    }
                }

                Section {
                    ForEach(request.choices, id: \.label) { choice in
                        Button(role: choice == .deny ? .destructive : nil) {
                            onChoose(choice)
                            dismiss()
                        } label: {
                            Text(choice.label)
                                .fontWeight(choice == .allow ? .semibold : .regular)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                } footer: {
                    if request.isEdit {
                        Text("“Don't ask again” covers file edits in this session only. Commands still ask, and other sessions keep their settings.")
                    }
                }
            }
            .navigationTitle(request.title)
            .navigationBarTitleDisplayMode(.inline)
        }
        // Full height on iPad and at the largest text sizes, so the answers aren't below the fold.
        // (On iPad a medium detent makes a short sheet that hides the last answers.)
        .presentationDetents(dynamicTypeSize.isAccessibilitySize || isPad ? [.large] : [.medium, .large])
        .interactiveDismissDisabled()
    }
}

/// A command or edit on the approval sheet: the first 12 lines, with Show All for the
/// rest, so nothing is approved unseen and the answers stay close.
private struct PermissionFieldValue: View {
    let value: String
    @State private var expanded = false

    private var isLong: Bool {
        value.count > 700 || value.split(separator: "\n", omittingEmptySubsequences: false).count > 12
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(value)
                .font(.system(.callout, design: .monospaced))
                .textSelection(.enabled)
                .lineLimit(expanded ? nil : 12)
            if isLong {
                Button(expanded ? "Show Less" : "Show All") { expanded.toggle() }
                    .font(.footnote.weight(.semibold))
                    .buttonStyle(.borderless)
            }
        }
    }
}
