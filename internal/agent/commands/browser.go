package commands

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// errNoBrowser means this session has no browser to open, e.g. over SSH.
var errNoBrowser = errors.New("no browser")

// openBrowser opens a page in the user's browser.
func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		if os.Getenv("SSH_CONNECTION") != "" {
			return errNoBrowser
		}
		cmd = exec.Command("open", url)
	default:
		switch {
		case isWSL():
			if p, err := exec.LookPath("wslview"); err == nil {
				cmd = exec.Command(p, url)
			} else {
				cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)
			}
		case os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "":
			cmd = exec.Command("xdg-open", url)
		default:
			return errNoBrowser
		}
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func isWSL() bool {
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && strings.Contains(strings.ToLower(string(data)), "microsoft")
}
