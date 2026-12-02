// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCLIGrantExpiresAndCanOnlyBeClaimedOnce(t *testing.T) {
	ctx := context.Background()
	db := openIdentityTestDB(t)
	now := time.Unix(2000, 0)
	member, err := admitHubMember(ctx, db, "https://issuer.example", "member", "member")
	if err != nil {
		t.Fatal(err)
	}
	expired, err := beginCLIGrant(ctx, db, "Expired terminal", "203.0.113.1", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := approveCLIGrant(ctx, db, expired.userCode, member, now.Add(cliGrantLifetime)); !errors.Is(err, errHubCredential) {
		t.Fatalf("expired browser approval: %v", err)
	}
	if _, err := claimCLIGrant(ctx, db, expired.deviceCode, now.Add(cliGrantLifetime)); !errors.Is(err, errHubCredential) {
		t.Fatalf("expired terminal poll: %v", err)
	}
	grant, err := beginCLIGrant(ctx, db, "Concurrent terminal", "203.0.113.1", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := approveCLIGrant(ctx, db, grant.userCode, member, now); err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			secret, err := claimCLIGrant(ctx, db, grant.deviceCode, now.Add(cliPollInterval))
			if err == nil {
				device, err := authenticateHubDevice(ctx, db, secret, cliDevice, now.Add(cliPollInterval))
				if err != nil || device.memberID != member {
					t.Errorf("wrong device owner: %v", err)
					return
				}
				wins.Add(1)
			} else if !errors.Is(err, errHubCredential) {
				t.Errorf("claim failure: %v", err)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("credential issued %d times", wins.Load())
	}
}
