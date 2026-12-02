// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import SwiftUI

struct GroupedActiveTool {
    let tool: ChatViewModel.ToolStatus
    let count: Int

    /// Name and status: "bash running" and "bash done" are separate rows.
    var key: String { "\(tool.name)_\(tool.status)" }
}

func groupActiveTools(_ tools: [ChatViewModel.ToolStatus]) -> [GroupedActiveTool] {
    var groups: [String: GroupedActiveTool] = [:]
    var order: [String] = []

    for tool in tools.sorted(by: { $0.startedAt < $1.startedAt }) {
        let key = "\(tool.name)_\(tool.status)"
        if let existing = groups[key] {
            groups[key] = GroupedActiveTool(tool: existing.tool, count: existing.count + 1)
        } else {
            groups[key] = GroupedActiveTool(tool: tool, count: 1)
            order.append(key)
        }
    }

    return order.compactMap { groups[$0] }
}

struct ToolCallView: View {
    let tool: ChatViewModel.ToolStatus
    var count: Int = 1
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    private var hasResult: Bool {
        if let result = tool.result, !result.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return true
        }
        return false
    }

    private func size(_ points: CGFloat) -> CGFloat {
        ChatTextSize.scaled(points, for: dynamicTypeSize)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            // Tool name badge
            HStack {
                HStack(spacing: 4) {
                    if tool.status == "running" {
                        ProgressView()
                            .scaleEffect(0.6)
                    } else {
                        Image(systemName: tool.isError ? "xmark.circle.fill" : "checkmark.circle.fill")
                            .foregroundColor(tool.isError ? .red : .green)
                            .font(.system(size: size(10)))
                    }
                    Text(tool.name)
                        .font(.system(size: size(11), weight: .medium))
                    if let summary = tool.inputSummary {
                        Text(truncatePath(summary, maxLength: 30))
                            .font(.system(size: size(11)))
                            .foregroundColor(.secondary)
                            .lineLimit(1)
                    }
                    if count > 1 {
                        Text("(\(count))")
                            .font(.system(size: size(10)))
                            .foregroundColor(.secondary)
                    }
                }
                .foregroundColor(.secondary)
                .padding(.horizontal, 8)
                .padding(.vertical, 4)
                .background(Color(.systemGray5))
                .cornerRadius(6)

                Spacer()
            }

            // Result content, collapsed to two lines when long
            if hasResult, let result = tool.result {
                ToolOutputView(result: result)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// A tool's output: the first two lines when it's long, or all of it (selectable).
/// An explicit Show All / Show Less button switches, so tapping the text can select it.
struct ToolOutputView: View {
    let result: String
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var isExpanded = false

    private var trimmed: String { result.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var lineCount: Int { trimmed.components(separatedBy: .newlines).count }
    private var isLong: Bool { lineCount > 2 }
    private var monoFont: Font {
        .system(size: ChatTextSize.scaled(12, for: dynamicTypeSize), design: .monospaced)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if isLong && !isExpanded {
                let lines = Array(trimmed.components(separatedBy: .newlines).filter { !$0.trimmingCharacters(in: .whitespaces).isEmpty }.prefix(2))
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                        Text(line)
                            .font(monoFont)
                            .lineLimit(1)
                    }
                    Text("Collapsed, \(lineCount) lines")
                        .font(monoFont)
                        .foregroundColor(.secondary)
                        .padding(.top, 2)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(8)
                .background(Color(.systemGray6))
                .cornerRadius(8)
            } else {
                ScrollView(.horizontal, showsIndicators: true) {
                    Text(trimmed)
                        .font(monoFont)
                        .lineLimit(nil)
                        .fixedSize(horizontal: true, vertical: false)
                }
                .padding(8)
                .background(Color(.systemGray6))
                .cornerRadius(8)
                .textSelection(.enabled)
            }

            if isLong {
                Button {
                    withAnimation(.easeInOut(duration: 0.2)) { isExpanded.toggle() }
                } label: {
                    Text(isExpanded ? "Show Less" : "Show All")
                        .font(.caption)
                        .foregroundColor(.accentColor)
                        .frame(minHeight: 44)
                        .contentShape(Rectangle())
                }
                .padding(.vertical, -10)
                .accessibilityHint(isExpanded ? "Collapses the tool output" : "Shows all \(lineCount) lines of the tool output")
            }
        }
    }
}

/// The parallel tool's sub-tasks while it runs: one compact line each with
/// its state, what it's doing and how long it has run.
struct PipelineTasksView: View {
    let tasks: [PipelineTask]

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("\(tasks.filter(\.isFinished).count) of \(tasks.count) tasks finished")
                .font(.caption)
                .foregroundColor(.secondary)
            ForEach(tasks) { task in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    icon(for: task.status)
                        .font(.caption)
                        .frame(width: 14)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(task.description.isEmpty ? task.id : task.description)
                            .font(.caption)
                            .lineLimit(2)
                        if let detail = detail(for: task) {
                            Text(detail)
                                .font(.caption2)
                                .foregroundColor(task.error.isEmpty ? .secondary : .red)
                                .lineLimit(1)
                        }
                    }
                    Spacer(minLength: 4)
                    if task.elapsedMs > 0 {
                        Text(Self.elapsed(task.elapsedMs))
                            .font(.caption2)
                            .monospacedDigit()
                            .foregroundColor(.secondary)
                    }
                }
                .accessibilityElement(children: .combine)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(.systemGray6))
        .cornerRadius(10)
    }

    private func detail(for task: PipelineTask) -> String? {
        if !task.error.isEmpty { return task.error }
        if task.status == "running", !task.activity.isEmpty { return task.activity }
        if task.status == "pending", !task.dependsOn.isEmpty { return "Waits for \(task.dependsOn.joined(separator: ", "))" }
        switch task.status {
        case "timed_out": return "Timed out"
        case "canceled": return "Canceled"
        case "skipped": return "Skipped"
        default: return nil
        }
    }

    @ViewBuilder
    private func icon(for status: String) -> some View {
        switch status {
        case "running": ProgressView().controlSize(.mini)
        case "done": Image(systemName: "checkmark.circle.fill").foregroundColor(.green)
        case "failed", "timed_out": Image(systemName: "xmark.circle.fill").foregroundColor(.red)
        case "canceled", "skipped": Image(systemName: "minus.circle").foregroundColor(.secondary)
        default: Image(systemName: "circle").foregroundColor(.secondary)
        }
    }

    static func elapsed(_ ms: Int) -> String {
        let seconds = ms / 1000
        return seconds < 60 ? "\(seconds)s" : "\(seconds / 60)m \(String(format: "%02d", seconds % 60))s"
    }
}
