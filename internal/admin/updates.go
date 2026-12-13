package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/version"
)

// The admin Updates page. Phoenix runs without root, so it cannot replace
// its own binary: it writes the version to install to
// <UpdateDir>/update-request/request, where the installer's
// phoenix-update.path unit picks it up, runs the installer as root and
// reports to <UpdateDir>/update-status.

// UpdateState is the updater's status.json.
type UpdateState struct {
	State      string `json:"state"` // running, succeeded, failed
	Version    string `json:"version"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at"`
	ExitCode   *int   `json:"exit_code"`
}

var updateVersionRe = regexp.MustCompile(`^(latest|v?[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.]+)?)$`)

const logTail = 64 << 10

func (h *Handler) updateDirs() (request, status string) {
	base := "/var/lib/phoenix"
	if h.Cfg != nil && h.Cfg.UpdateDir != "" {
		base = h.Cfg.UpdateDir
	}
	return filepath.Join(base, "update-request"), filepath.Join(base, "update-status")
}

// updatesSupported reports whether the installer set up the updater here.
func (h *Handler) updatesSupported() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	req, st := h.updateDirs()
	if _, err := os.Stat(filepath.Join(st, "enabled")); err != nil {
		return false
	}
	info, err := os.Stat(req)
	return err == nil && info.IsDir()
}

func (h *Handler) updateStatus(w http.ResponseWriter, r *http.Request) error {
	req, st := h.updateDirs()
	out := map[string]any{
		"current": version.Version, "latest": nil, "update_available": false, "url": nil,
		"supported": h.updatesSupported(), "pending": false, "status": nil, "log": "",
	}
	if os.Getenv("PHOENIX_UPDATE_CHECK") != "false" {
		if tag, url := latestRelease(r.Context()); tag != "" {
			out["latest"], out["url"], out["update_available"] = tag, url, newer(version.Version, tag)
		}
	}
	if _, err := os.Stat(filepath.Join(req, "request")); err == nil {
		out["pending"] = true
	}
	if b, err := os.ReadFile(filepath.Join(st, "status.json")); err == nil {
		var s UpdateState
		if json.Unmarshal(b, &s) == nil {
			out["status"] = s
		}
	}
	if f, err := os.Open(filepath.Join(st, "log")); err == nil {
		defer f.Close()
		if info, err := f.Stat(); err == nil && info.Size() > logTail {
			_, _ = f.Seek(-logTail, io.SeekEnd)
		}
		b, _ := io.ReadAll(io.LimitReader(f, logTail))
		out["log"] = stripANSI(string(b))
	}
	w.Header().Set("Cache-Control", "no-store")
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
	return nil
}

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

func (h *Handler) requestUpdate(w http.ResponseWriter, r *http.Request) error {
	if !h.updatesSupported() {
		return api.Display("DisplayException", "Updates from the admin area are not set up on this server. Run the installer again (as root) to update, or to set this page up.")
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	ver := strings.TrimSpace(in.String("version"))
	if ver == "" {
		ver = "latest"
	}
	if !updateVersionRe.MatchString(ver) {
		return api.Display("DisplayException", "That is not a Phoenix version.")
	}
	req, st := h.updateDirs()
	if b, err := os.ReadFile(filepath.Join(st, "status.json")); err == nil {
		var s UpdateState
		// A run that claims to be going for over half an hour has died.
		if json.Unmarshal(b, &s) == nil && s.State == "running" {
			if started, err := time.Parse(time.RFC3339, s.StartedAt); err == nil && time.Since(started) < 30*time.Minute {
				return api.Display("DisplayException", "An update is already running.")
			}
		}
	}
	tmp, err := os.CreateTemp(req, ".request-")
	if err != nil {
		return err
	}
	_, werr := tmp.WriteString(ver + "\n")
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), filepath.Join(req, "request"))
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		if errors.Is(werr, os.ErrPermission) {
			return api.Display("DisplayException", "Phoenix may not write to "+req+". Run the installer again to fix its permissions.")
		}
		return werr
	}
	h.Log.Info("update requested from the admin area", "version", ver)
	api.WriteJSON(w, http.StatusAccepted, map[string]any{"data": map[string]string{"version": ver}})
	return nil
}
