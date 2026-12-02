// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hubtrust

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/batalabs/muxd/internal/config"
)

// PinFile is the name of the pinned Hub certificates file in the muxd
// config directory.
const PinFile = "hub-pins.json"

// Store keeps the certificates confirmed for each Hub origin. Pins are not
// secrets, but the file is written with mode 0600 like the rest of the
// config directory. The zero value uses PinFile in the muxd config directory.
type Store struct {
	Path string
}

type pinRecord struct {
	Fingerprint string `json:"fingerprint"`
	Certificate string `json:"certificate"` // PEM
}

type pinFile struct {
	Pins map[string]pinRecord `json:"pins"`
}

func (s Store) path() string {
	if s.Path != "" {
		return s.Path
	}
	dir := config.ConfigDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, PinFile)
}

func (s Store) load() (pinFile, error) {
	file := pinFile{Pins: map[string]pinRecord{}}
	path := s.path()
	if path == "" {
		return file, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return file, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return file, fmt.Errorf("reading %s: %w", path, err)
	}
	if file.Pins == nil {
		file.Pins = map[string]pinRecord{}
	}
	return file, nil
}

// Get returns the certificate pinned for origin.
func (s Store) Get(origin string) (*x509.Certificate, bool, error) {
	file, err := s.load()
	if err != nil {
		return nil, false, err
	}
	record, found := file.Pins[CanonicalOrigin(origin)]
	if !found {
		return nil, false, nil
	}
	block, _ := pem.Decode([]byte(record.Certificate))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, false, fmt.Errorf("the pinned certificate for %s is damaged; run muxd setup %s again", origin, origin)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || Fingerprint(cert) != record.Fingerprint {
		return nil, false, fmt.Errorf("the pinned certificate for %s is damaged; run muxd setup %s again", origin, origin)
	}
	return cert, true, nil
}

// Save pins cert for origin, replacing any earlier pin.
func (s Store) Save(origin string, cert *x509.Certificate) error {
	file, err := s.load()
	if err != nil {
		return err
	}
	file.Pins[CanonicalOrigin(origin)] = pinRecord{
		Fingerprint: Fingerprint(cert),
		Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})),
	}
	return s.write(file)
}

// Remove forgets the pin for origin.
func (s Store) Remove(origin string) error {
	file, err := s.load()
	if err != nil {
		return err
	}
	if _, found := file.Pins[CanonicalOrigin(origin)]; !found {
		return nil
	}
	delete(file.Pins, CanonicalOrigin(origin))
	return s.write(file)
}

func (s Store) write(file pinFile) error {
	path := s.path()
	if path == "" {
		return errors.New("cannot determine where to save the Hub certificate")
	}
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding Hub certificates: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".hub-pins-*")
	if err != nil {
		return fmt.Errorf("saving %s: %w", path, err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		_ = tmp.Close()
		return fmt.Errorf("saving %s: %w", path, err)
	}
	_, writeErr := tmp.Write(append(raw, '\n'))
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return fmt.Errorf("saving %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("saving %s: %w", path, err)
	}
	return nil
}
