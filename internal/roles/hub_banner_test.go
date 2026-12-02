// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/hubtrust"
)

func TestHubBanner_Print(t *testing.T) {
	const fp = "A1:55:D2:D4:06:E3:BD:B5:AD:4F:D7:74:7D:8F:55:3E:0F:03:CD:18:18:24:8F:2B:0C:FA:19:59:A5:52:BE:D3"
	base := hubBanner{
		version: "v1.2.3", address: "https://192.168.1.10:4097", listen: "https://192.168.1.10:4097",
		mode: hub.TLSBuiltin, certNames: []string{"192.168.1.10"}, certExpires: "Feb 27 2027",
		fingerprint: fp, connectCode: hubtrust.EncodeConnectCode("https://192.168.1.10:4097", fp),
		worker: "void, project /home/me/work", workerOK: true,
	}

	t.Run("shows the values people copy, without color when not a terminal", func(t *testing.T) {
		var out bytes.Buffer
		b := base
		b.setupCode = "AEZQ-O6ZP-QXGD"
		b.print(&out)
		got := out.String()
		for _, want := range []string{
			"muxd hub", "v1.2.3", "https://192.168.1.10:4097", "HTTPS, built-in certificate",
			"covers 192.168.1.10", fp, b.connectCode, "void, project /home/me/work",
			"setup code: AEZQ-O6ZP-QXGD", "Ctrl+C stops the Hub",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("banner missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "\x1b[") {
			t.Errorf("banner has escape codes on a non-terminal:\n%q", got)
		}
	})

	t.Run("under systemd says how to stop the service, not Ctrl+C", func(t *testing.T) {
		var out bytes.Buffer
		b := base
		b.service = true
		b.print(&out)
		if got := out.String(); strings.Contains(got, "Ctrl+C") || !strings.Contains(got, "muxd hub service uninstall") {
			t.Errorf("service footer wrong:\n%s", got)
		}
	})

	t.Run("omits the setup section after the owner exists", func(t *testing.T) {
		var out bytes.Buffer
		base.print(&out)
		if strings.Contains(out.String(), "setup code") {
			t.Errorf("unexpected setup section:\n%s", out.String())
		}
	})

	t.Run("plain HTTP has no fingerprint row and says it is unencrypted", func(t *testing.T) {
		var out bytes.Buffer
		b := hubBanner{version: "v1", address: "http://100.64.0.1:4097", listen: "http://100.64.0.1:4097", mode: hub.TLSHTTPPrivate}
		b.print(&out)
		got := out.String()
		if strings.Contains(got, "Fingerprint") || !strings.Contains(got, "no encryption") {
			t.Errorf("plain HTTP banner wrong:\n%s", got)
		}
	})
}
