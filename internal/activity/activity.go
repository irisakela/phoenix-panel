// Package activity writes the activity log (activity_logs and
// activity_log_subjects) the way Pterodactyl's ActivityLogService does, so
// both panels show the same history.
package activity

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/orderedmap"
)

// Subject is a model the event is about.
type Subject struct {
	Type string
	ID   uint64
}

// Entry is one activity log event.
type Entry struct {
	Event       string
	Description *string
	IP          string
	// ActorID/ActorType default to the authenticated user.
	ActorID   *uint64
	ActorType *string
	Anonymous bool
	APIKeyID  *uint32
	Subjects  []Subject
	// Properties is serialized as a JSON object ([] when empty, as PHP does).
	Properties *orderedmap.Map
	Batch      *string
}

// Logger writes entries.
type Logger struct {
	DB *sqlx.DB
	// OnLog, when set, is called after an entry was saved (for webhooks).
	OnLog func(ctx context.Context, e *Entry)
}

// FromRequest starts an entry with the request IP, actor and API key filled
// in, as ActivityLogService::getActivity does.
func FromRequest(r *http.Request, event string) *Entry {
	e := &Entry{Event: event, IP: auth.ClientIP(r), Properties: orderedmap.New()}
	if p := auth.FromContext(r.Context()); p != nil {
		id := uint64(p.User.ID)
		t := models.MorphUser
		e.ActorID, e.ActorType = &id, &t
		if p.Key != nil {
			kid := p.Key.ID
			e.APIKeyID = &kid
		}
	}
	return e
}

// Subject adds subjects, skipping duplicates.
func (e *Entry) Subject(typ string, id uint64) *Entry {
	for _, s := range e.Subjects {
		if s.Type == typ && s.ID == id {
			return e
		}
	}
	e.Subjects = append(e.Subjects, Subject{typ, id})
	return e
}

// Property sets a property.
func (e *Entry) Property(key string, value any) *Entry {
	e.Properties.Set(key, value)
	return e
}

// Log saves the entry.
func (l *Logger) Log(ctx context.Context, e *Entry) error {
	props := []byte("[]")
	if e.Properties.Len() > 0 {
		b, err := json.Marshal(e.Properties)
		if err != nil {
			return err
		}
		props = b
	}
	actorID, actorType := e.ActorID, e.ActorType
	if e.Anonymous {
		actorID, actorType = nil, nil
	}
	tx, err := l.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.ExecContext(ctx,
		"INSERT INTO activity_logs (batch, event, ip, description, actor_type, actor_id, api_key_id, properties, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		e.Batch, e.Event, e.IP, e.Description, actorType, actorID, e.APIKeyID, string(props), time.Now().UTC())
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	for _, s := range e.Subjects {
		if _, err := tx.ExecContext(ctx, "INSERT INTO activity_log_subjects (activity_log_id, subject_id, subject_type) VALUES (?, ?, ?)", id, s.ID, s.Type); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if l.OnLog != nil {
		l.OnLog(ctx, e)
	}
	return nil
}

// WithRequestMetadata adds the request's IP and user agent as properties
// (ActivityLogService::withRequestMetadata).
func (e *Entry) WithRequestMetadata(r *http.Request) *Entry {
	var ua any
	if v := r.UserAgent(); v != "" {
		ua = v
	}
	return e.Property("ip", auth.ClientIP(r)).Property("useragent", ua)
}

// Actor sets the user who performed the event.
func (e *Entry) Actor(userID uint32) *Entry {
	id := uint64(userID)
	t := models.MorphUser
	e.ActorID, e.ActorType = &id, &t
	return e
}
