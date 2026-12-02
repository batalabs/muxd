// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/charmbracelet/x/term"
	"github.com/zalando/go-keyring"
)

const workerKeyringService = "muxd Worker enrollment"
const workerKeyringRecord = "paired"

type workerEnrollment struct {
	Origin     string
	ID         string
	Credential string
	// Endpoint is the HTTPS address the Hub approved for this worker. It is
	// set when the Hub's built-in CA issued the worker a certificate for it.
	Endpoint string `json:",omitempty"`
	// workspace, when set, is the project directory, overriding
	// MUXD_WORKER_WORKSPACE and the current directory. It is not saved.
	workspace string
	// quiet skips the worker's own startup lines; the Hub that runs it on
	// the same machine prints a summary instead. It is not saved.
	quiet bool
}

// quietStart reports whether the worker runs inside a Hub that prints its
// own startup summary. It is false for a nil enrollment.
func (e *workerEnrollment) quietStart() bool { return e != nil && e.quiet }

func pairedWorker() (*workerEnrollment, error) {
	raw, err := getCredential(workerKeyringService, workerKeyringRecord)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the worker enrollment: %w", err)
	}
	var worker workerEnrollment
	if err := json.Unmarshal([]byte(raw), &worker); err != nil || !validWorkerEnrollment(worker) {
		return nil, errors.New("saved worker enrollment is invalid")
	}
	return &worker, nil
}

func validWorkerEnrollment(worker workerEnrollment) bool {
	origin, err := accountOrigin(worker.Origin)
	return err == nil && origin == worker.Origin && validWorkerID(worker.ID) && validDeviceCredential(worker.Credential)
}

func validWorkerID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, c := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

// RunConfiguredWorker starts the enrolled role, or a worker that only
// terminals on this computer can reach when it has not been paired.
func RunConfiguredWorker(version string) error {
	worker, err := pairedWorker()
	if err != nil {
		return err
	}
	if worker == nil {
		fmt.Fprintln(os.Stderr, "This worker is not paired with a Hub, so only terminals on this computer can reach it.")
		fmt.Fprintln(os.Stderr, "Pair it with muxd worker join <hub-url>, or use muxd start for a Hub and worker on this computer.")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return runWorker(ctx, version, nil, worker)
}

// JoinWorker obtains a worker credential from the Hub and saves it locally.
// args are the Hub URL and the optional --fingerprint and --repin flags. A
// Hub certificate the system's roots do not vouch for is confirmed by its
// fingerprint first, as muxd setup does.
func JoinWorker(args []string, stdin *os.File, output io.Writer) error {
	args, trust, err := parseTrustFlags(args)
	if err != nil {
		return err
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: muxd worker join <hub-url> [--fingerprint <sha256>] [--repin]")
	}
	origin, err := accountOrigin(args[0])
	if err != nil {
		return err
	}
	existing, err := pairedWorker()
	if err != nil {
		return err
	}
	if existing != nil {
		return errors.New("this installation already has an enrolled worker; revoke it in the Hub and run muxd worker forget before pairing again")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	// One reader for the fingerprint answer and the pairing code, so piped
	// input is not lost to buffering.
	input := bufio.NewReader(io.LimitReader(stdin, 4096))
	trust.in = input
	if err := confirmHubCertificate(ctx, origin, trust, output); err != nil {
		return err
	}
	fmt.Fprint(output, "Worker pairing code: ")
	var code string
	if term.IsTerminal(stdin.Fd()) {
		entered, err := term.ReadPassword(stdin.Fd())
		fmt.Fprintln(output)
		if err != nil {
			return errors.New("could not read the pairing code")
		}
		code = string(entered)
	} else {
		code, _ = input.ReadString('\n')
	}
	code = strings.TrimSpace(code)
	if !validDeviceCredential(code) {
		return errors.New("invalid worker pairing code")
	}
	client := accountHTTPClient(origin)
	defer client.CloseIdleConnections()
	return enrollWorkerClient(ctx, client, origin, code, output)
}

func enrollWorkerClient(ctx context.Context, client *http.Client, origin, code string, output io.Writer) error {
	name, _ := os.Hostname()
	if name == "" {
		name = "muxd worker"
	}
	if len(name) > 120 {
		name = name[:120]
	}
	// Ask for a certificate too: a Hub with its built-in CA issues one for
	// this worker's approved HTTPS address; other Hubs ignore the request.
	key, csr, err := newWorkerKey()
	if err != nil {
		return err
	}
	resp, err := accountPost(ctx, client, origin, "/auth/workers/enroll", map[string]string{"name": name, "code": code, "csr": csr}, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("the Hub rejected worker pairing (HTTP %d)", resp.StatusCode)
	}
	var reply struct {
		workerEnrollment
		Certificate string
	}
	reply.Origin = origin
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&reply); err != nil || !validWorkerEnrollment(reply.workerEnrollment) || reply.Origin != origin {
		return errors.New("the Hub returned an invalid worker registration")
	}
	worker := reply.workerEnrollment
	if reply.Certificate != "" {
		if err := saveWorkerCert(key, []byte(reply.Certificate)); err != nil {
			return fmt.Errorf("saving the worker certificate; revoke this enrollment in the Hub before retrying: %w", err)
		}
	} else {
		worker.Endpoint = ""
	}
	raw, err := json.Marshal(worker)
	if err != nil {
		return err
	}
	if err := setCredential(workerKeyringService, workerKeyringRecord, string(raw), output); err != nil {
		return fmt.Errorf("could not save the worker credential; revoke this enrollment in the Hub before retrying: %w", err)
	}
	fmt.Fprintln(output, "Worker paired. Run muxd worker in its project directory.")
	if worker.Endpoint != "" {
		fmt.Fprintf(output, "The Hub issued this worker a certificate for %s; muxd worker serves HTTPS there (set MUXD_WORKER_LISTEN to choose the address).\n", worker.Endpoint)
	}
	return nil
}

// ForgetWorker clears local pairing after the owner revokes the worker on the Hub.
func ForgetWorker() error {
	if err := deleteCredential(workerKeyringService, workerKeyringRecord); err != nil {
		return fmt.Errorf("could not remove the worker credential: %w", err)
	}
	return removeWorkerCert()
}
