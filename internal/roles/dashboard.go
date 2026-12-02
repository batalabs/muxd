// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// OpenDashboard signs this OS user into the running local Hub's dashboard.
func OpenDashboard() error {
	origin, resp, err := requestLocal("/api/local/dashboard")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("local Hub did not issue a dashboard link (HTTP %d)", resp.StatusCode)
	}
	return openDashboardLink(origin, resp)
}

// OpenLocalDashboard opens the built-in Hub's dashboard, starting the Hub in
// the background first when it is not running.
func OpenLocalDashboard() error {
	return OpenLocalDashboardTo(os.Stderr)
}

// OpenLocalDashboardTo is OpenLocalDashboard reporting progress to w; the
// terminal UI passes io.Discard so nothing is written over its screen.
func OpenLocalDashboardTo(w io.Writer) error {
	err := OpenDashboard()
	if !errors.Is(err, errNoLocalHub) {
		return err
	}
	fmt.Fprintln(w, "Starting the built-in Hub...")
	if err := startLocalHub(15 * time.Second); err != nil {
		return err
	}
	return OpenDashboard()
}

// StopLocal requests a coordinated shutdown of the running local roles.
func StopLocal() error {
	_, resp, err := requestLocal("/api/local/stop")
	if errors.Is(err, errNoLocalHub) {
		return errors.New("muxd is not running for this profile")
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("local Hub rejected shutdown (HTTP %d)", resp.StatusCode)
	}
	return nil
}

func requestLocal(endpoint string) (string, *http.Response, error) {
	lock, builtIn := runningHub()
	if lock == nil {
		return "", nil, errNoLocalHub
	}
	if !builtIn {
		return "", nil, errStandaloneHub
	}
	origin := fmt.Sprintf("http://127.0.0.1:%d", lock.Port)
	req, err := http.NewRequest(http.MethodPost, origin+endpoint, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Authorization", "Bearer "+lock.Token)
	client := &http.Client{
		Timeout:       3 * time.Second,
		Transport:     &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	return origin, resp, err
}

func openDashboardLink(origin string, resp *http.Response) error {
	var reply struct{ Path string }
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 1024)).Decode(&reply); err != nil {
		return errors.New("local Hub returned an invalid dashboard link")
	}
	path, err := url.ParseRequestURI(reply.Path)
	if err != nil || path.IsAbs() || path.Host != "" || path.Path != "/local/dashboard" {
		return errors.New("local Hub returned an invalid dashboard link")
	}
	target := origin + path.RequestURI()
	return openBrowser(target)
}

// OpenURL opens target, such as a shared Hub's address, in the browser.
func OpenURL(target string) error {
	if err := openBrowser(target); err != nil {
		return errors.New("could not open your browser")
	}
	return nil
}

// openBrowser honors BROWSER, the convention xdg-open and most CLIs follow,
// before falling back to the platform opener.
func openBrowser(target string) error {
	var cmd *exec.Cmd
	switch browser := os.Getenv("BROWSER"); {
	case browser != "":
		cmd = exec.Command(browser, target)
	case runtime.GOOS == "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", target)
	case runtime.GOOS == "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return errors.New("could not open the local dashboard in your browser")
	}
	return cmd.Process.Release()
}
