package egressproxy

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/jakubdyszkiewicz/isodev/internal/paths"
	"github.com/jakubdyszkiewicz/isodev/internal/shell"
)

// The proxy runs as a per-user service that starts at login: a launchd agent
// on macOS and a systemd user unit on Linux.

const (
	launchdLabel = "me.dyszkiewicz.isodev.egress-proxy"
	systemdUnit  = "isodev-egress-proxy.service"
)

// Daemon describes the proxy's service on this system.
type Daemon struct {
	// File is the service definition.
	File string
	// Log is where the proxy's output goes, or how to read it.
	Log string

	content string
	// stop stops the service; it fails harmlessly when the service isn't loaded.
	stop []string
	// stopFirst stops a running service before it is installed again.
	stopFirst bool
	// start loads the definition and starts the service.
	start [][]string
	// cleanup runs after the definition is removed.
	cleanup [][]string
}

// NewDaemon plans the service that runs `exe egress-proxy serve`.
func NewDaemon(exe string) (Daemon, error) {
	switch runtime.GOOS {
	case "darwin":
		logFile := filepath.Join(paths.Home, "Library", "Logs", "isodev", "egress-proxy.log")
		file := filepath.Join(paths.Home, "Library", "LaunchAgents", launchdLabel+".plist")
		domain := "gui/" + strconv.Itoa(os.Getuid())
		return Daemon{
			File:      file,
			Log:       logFile,
			content:   launchdPlist(exe, logFile),
			stop:      []string{"launchctl", "bootout", domain + "/" + launchdLabel},
			stopFirst: true,
			start:     [][]string{{"launchctl", "bootstrap", domain, file}},
		}, nil
	case "linux":
		return Daemon{
			File:    filepath.Join(paths.Home, ".config", "systemd", "user", systemdUnit),
			Log:     "journalctl --user -u " + systemdUnit,
			content: systemdService(exe),
			stop:    []string{"systemctl", "--user", "disable", "--now", systemdUnit},
			start:   [][]string{{"systemctl", "--user", "daemon-reload"}, {"systemctl", "--user", "enable", systemdUnit}, {"systemctl", "--user", "restart", systemdUnit}},
			cleanup: [][]string{{"systemctl", "--user", "daemon-reload"}},
		}, nil
	}
	return Daemon{}, fmt.Errorf("installing the egress proxy as a service is not supported on %s; run `isodev egress-proxy serve` yourself", runtime.GOOS)
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func launchdPlist(exe, logFile string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>egress-proxy</string>
		<string>serve</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, launchdLabel, xmlEscape(exe), xmlEscape(logFile), xmlEscape(logFile))
}

func systemdService(exe string) string {
	// systemd splits ExecStart on spaces unless the path is quoted.
	return fmt.Sprintf(`[Unit]
Description=Isodev egress proxy
After=network-online.target docker.service

[Service]
ExecStart=%s egress-proxy serve
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`, strconv.Quote(exe))
}

// Install writes the service definition and starts the service, replacing a
// running one.
func (d Daemon) Install() error {
	if err := os.MkdirAll(filepath.Dir(d.File), 0755); err != nil { //nolint:gosec // Standard directories that other tools read.
		return err
	}
	if filepath.IsAbs(d.Log) {
		if err := os.MkdirAll(filepath.Dir(d.Log), 0755); err != nil { //nolint:gosec // The user's log directory.
			return err
		}
	}
	if d.stopFirst {
		_, _ = shell.Run(d.stop[0], d.stop[1:]...)
	}
	if err := os.WriteFile(d.File, []byte(d.content), 0644); err != nil { //nolint:gosec // Service definitions hold no secrets.
		return err
	}
	return run(d.start)
}

// Uninstall stops the service and removes its definition. It reports false
// if the service wasn't installed.
func (d Daemon) Uninstall() (bool, error) {
	if _, err := os.Stat(d.File); os.IsNotExist(err) {
		return false, nil
	}
	_, _ = shell.Run(d.stop[0], d.stop[1:]...)
	if err := os.Remove(d.File); err != nil {
		return false, err
	}
	return true, run(d.cleanup)
}

func run(commands [][]string) error {
	for _, c := range commands {
		if _, err := shell.Run(c[0], c[1:]...); err != nil {
			return err
		}
	}
	return nil
}

// PreviewInstall describes Install.
func (d Daemon) PreviewInstall(w io.Writer) {
	if d.stopFirst {
		fmt.Fprintln(w, "# Stop the proxy if it is running:")
		shell.Print(w, d.stop...)
	}
	fmt.Fprintf(w, "# Write %s:\n", d.File)
	for _, line := range strings.Split(strings.TrimRight(d.content, "\n"), "\n") {
		fmt.Fprintf(w, "#   %s\n", line)
	}
	fmt.Fprintln(w, "# Start the proxy:")
	for _, c := range d.start {
		shell.Print(w, c...)
	}
}

// PreviewUninstall describes Uninstall.
func (d Daemon) PreviewUninstall(w io.Writer) {
	fmt.Fprintf(w, "# If %s exists, stop the proxy and remove the file:\n", d.File)
	shell.Print(w, d.stop...)
	for _, c := range d.cleanup {
		shell.Print(w, c...)
	}
}

// ErrNoBrowser reports that no command to open a browser was found.
var ErrNoBrowser = errors.New("no browser command found")

// OpenBrowser opens url in the user's browser.
func OpenBrowser(url string) error {
	command := "xdg-open"
	if runtime.GOOS == "darwin" {
		command = "open"
	}
	if _, err := shell.Run(command, url); err != nil {
		return ErrNoBrowser
	}
	return nil
}
