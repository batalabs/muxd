// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"sync/atomic"
	"time"

	"github.com/zalando/go-keyring"
)

// keyringTimeout bounds one call to the OS credential store. On a headless
// Linux server the Secret Service call can wait forever for a keyring that
// never answers; muxd must start anyway, using the credentials file.
const keyringTimeout = 3 * time.Second

var errKeyringUnresponsive = errors.New("the operating system credential store did not answer")

// keyringStore is the OS credential store with a time limit. Once a call
// times out, the store counts as unavailable for the rest of the process,
// so muxd never waits on it again.
type keyringStore struct {
	timeout time.Duration
	hung    atomic.Bool
	get     func(service, user string) (string, error)
	set     func(service, user, value string) error
	del     func(service, user string) error
}

// osKeyring is the process's OS credential store. Tests replace it.
var osKeyring = newKeyringStore(keyringTimeout, keyring.Get, keyring.Set, keyring.Delete)

func newKeyringStore(timeout time.Duration, get func(string, string) (string, error),
	set func(string, string, string) error, del func(string, string) error) *keyringStore {
	return &keyringStore{timeout: timeout, get: get, set: set, del: del}
}

// run calls fn unless the store has hung before, and gives up after the
// timeout. A call that times out keeps running in the background; it holds
// no lock and its result is ignored.
func (k *keyringStore) run(fn func() error) error {
	if k.hung.Load() {
		return errKeyringUnresponsive
	}
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(k.timeout):
		k.hung.Store(true)
		return errKeyringUnresponsive
	}
}

func (k *keyringStore) Get(service, user string) (string, error) {
	var value string
	err := k.run(func() error {
		var err error
		value, err = k.get(service, user)
		return err
	})
	if err != nil {
		return "", err
	}
	return value, nil
}

func (k *keyringStore) Set(service, user, value string) error {
	return k.run(func() error { return k.set(service, user, value) })
}

func (k *keyringStore) Delete(service, user string) error {
	return k.run(func() error { return k.del(service, user) })
}
