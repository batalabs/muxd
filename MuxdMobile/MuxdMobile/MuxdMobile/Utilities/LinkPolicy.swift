// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation

/// Model and tool output is untrusted. Only plain web links may be opened
/// from it: no `javascript:`, `file:`, `tel:`, custom app schemes and the like.
nonisolated enum LinkPolicy {
    static func isAllowed(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https" else {
            return false
        }
        return !(url.host ?? "").isEmpty
    }

    /// Parses a link target from markdown, returning it only when allowed.
    static func allowedURL(from string: String) -> URL? {
        let trimmed = string.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let url = URL(string: trimmed), isAllowed(url) else { return nil }
        return url
    }
}
