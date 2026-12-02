// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation

/// A tool-approval prompt from the worker (an `ask_user` event whose text
/// starts with "[Permission required] Allow "), parsed the same way the
/// terminal's approval dialog parses it.
nonisolated struct PermissionRequest: Equatable, Sendable {
    static let prefix = "[Permission required] Allow "

    let tool: String
    /// Key/value detail lines, in order (e.g. "path", "command").
    let fields: [(key: String, value: String)]
    /// Detail lines that aren't key/value pairs.
    let notes: [String]

    static func == (lhs: PermissionRequest, rhs: PermissionRequest) -> Bool {
        lhs.tool == rhs.tool && lhs.notes == rhs.notes
            && lhs.fields.map(\.key) == rhs.fields.map(\.key)
            && lhs.fields.map(\.value) == rhs.fields.map(\.value)
    }

    init?(prompt: String) {
        guard prompt.hasPrefix(Self.prefix) else { return nil }
        let lines = prompt.components(separatedBy: "\n")
        var tool = String(lines[0].dropFirst(Self.prefix.count))
        if tool.hasSuffix("?") { tool.removeLast() }
        guard !tool.isEmpty else { return nil }
        self.tool = tool

        var fields: [(key: String, value: String)] = []
        var notes: [String] = []
        for line in lines.dropFirst() where line.hasPrefix("  ") {
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if let range = trimmed.range(of: ": ") {
                fields.append((String(trimmed[..<range.lowerBound]), String(trimmed[range.upperBound...])))
            } else if !trimmed.isEmpty {
                notes.append(trimmed)
            }
        }
        self.fields = fields
        self.notes = notes
    }

    func field(_ key: String) -> String? {
        fields.first { $0.key == key }?.value
    }

    /// File edits can be approved for the rest of the session.
    var isEdit: Bool {
        ["file_write", "file_edit", "patch_apply"].contains(tool)
    }

    var title: String {
        switch tool {
        case "bash", "bash_background": return "Run command?"
        case "file_write": return "Write file?"
        case "file_edit", "patch_apply": return "Edit file?"
        case "hub_dispatch": return "Send work to another worker?"
        default:
            // MCP tools (mcp__<server>__<tool>) carry server and tool lines.
            if let server = field("server"), let name = field("tool") {
                return "Allow \(name) from \(server)?"
            }
            return "Allow \(Self.displayName(tool))?"
        }
    }

    /// A readable tool name: "mcp__github__create_issue" → "github: create issue".
    static func displayName(_ tool: String) -> String {
        if tool.hasPrefix("mcp__") {
            let parts = tool.dropFirst(5).components(separatedBy: "__")
            if parts.count >= 2 {
                return "\(parts[0]): \(parts.dropFirst().joined(separator: "__").replacingOccurrences(of: "_", with: " "))"
            }
        }
        return tool.replacingOccurrences(of: "_", with: " ")
    }

    /// The answers, "No" last, matching the terminal.
    var choices: [PermissionChoice] {
        var out: [PermissionChoice] = [.allow]
        if isEdit { out.append(.allowEditsForSession) }
        out.append(.deny)
        return out
    }
}

nonisolated enum PermissionChoice: Equatable, Sendable {
    case allow
    /// Allow, and stop asking about file edits for the rest of this session
    /// (`POST .../sessions/{id}/permissions {"mode": "accept-edits"}`).
    case allowEditsForSession
    case deny

    var label: String {
        switch self {
        case .allow: return "Yes"
        case .allowEditsForSession: return "Yes, and don't ask again for edits in this session"
        case .deny: return "No, tell muxd what to do differently"
        }
    }

    /// The text sent to `ask-response`.
    var answer: String {
        switch self {
        case .allow, .allowEditsForSession: return "allow"
        case .deny: return "deny"
        }
    }
}
