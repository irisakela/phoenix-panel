package drive

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/malware"
)

// Phoenix: files written through a mounted drive are scanned like uploads
// from the file manager when malware scanning is on.

func (s *Service) scanEnabled(ctx context.Context) bool { return s.Malware.Enabled(ctx) }

func (s *Service) scan(ctx context.Context, sess *Session, name, path string, _ int64) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	f, err := malware.FromPath(name, path)
	if err != nil {
		return err
	}
	res, err := s.Malware.Scan(ctx, f)
	var unavailable *malware.UnavailableError
	if errors.As(err, &unavailable) {
		s.Log.Warn("drive upload blocked: it could not be scanned", "file", name, "reason", unavailable.Reason)
		return fail(http.StatusServiceUnavailable, name+" could not be checked for malware ("+unavailable.Reason+"), so it was not saved.")
	}
	if err != nil {
		return err
	}
	if !res.Infected {
		return nil
	}
	s.Log.Warn("drive upload blocked: malware detected", "file", name, "detections", res.Summary())
	sess.Log("server:file.upload-blocked", Prop{"via", "drive"}, Prop{"files", []map[string]string{{"file": name, "detections": res.Summary()}}})
	return fail(http.StatusForbidden, "Malware was found in "+name+" ("+res.Summary()+"), so it was not saved.")
}
