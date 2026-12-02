// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

import Foundation

/// Friendly names for model IDs, from the bundled mobile.json.
struct MobileConfig: Decodable {
    let models: [ModelEntry]

    struct ModelEntry: Decodable, Identifiable {
        let id: String
        let display: String
        let provider: String
    }

    static let shared: MobileConfig = {
        guard let url = Bundle.main.url(forResource: "mobile", withExtension: "json"),
              let data = try? Data(contentsOf: url),
              let config = try? JSONDecoder().decode(MobileConfig.self, from: data) else {
            return MobileConfig(models: [])
        }
        return config
    }()

    func displayName(for modelID: String) -> String {
        models.first { $0.id == modelID }?.display ?? modelID
    }
}
